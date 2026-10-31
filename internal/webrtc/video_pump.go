package webrtc

import (
	"context"
	"io"
	"log"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

// paramSetInterval: periodicidade do reenvio de SPS/PPS em frames que não são
// keyframe. Barato (~30 bytes) e garante que um client que entre no meio do
// stream — ou que perca o IDR — consiga inicializar o decoder em ~1s.
const paramSetInterval = time.Second

// staleBacklogFor decide, a partir da CAPACIDADE da fila, quando um P-frame é
// considerado obsoleto e descartado em vez de enviado.
//
// Tem de ser relativo, não uma constante: a profundidade da fila vem do perfil
// de latência (ultra=2, balanced=3, smooth=6 frames). Um limiar fixo de 3
// descartava sem parar justamente no perfil "smooth" — cuja fila é 6 e que
// existe para SUAVIZAR — jogando fora 123 frames numa sessão de 2 minutos e
// produzindo o engasgo que deveria evitar.
//
// O descarte existe só para o caso patológico: a captura trava por contenção de
// GPU e depois despeja o represado de uma vez (medido: fps=378 num segundo).
// Enviar essa avalanche entrega imagem velha e trava a TV. Disparar apenas
// quando a fila está praticamente cheia mantém o comportamento normal intacto.
func staleBacklogFor(queueCap int) int {
	if queueCap <= 0 {
		return staleBacklogFloor
	}
	// Um frame esperando na fila é latência pura: a 60fps, cada posição ocupada
	// custa ~16.7ms na tela. Deixar a fila INTEIRA como espaço operacional
	// (tentativa anterior) fez com que ela vivesse cheia — 6 frames = 100ms
	// fixos de atraso, com gapEnvio medido em 50-83ms. O usuário sentiu como
	// "lag de 1s" somado ao buffer da TV.
	//
	// O equilíbrio é permitir folga para absorver jitter, mas não a fila toda:
	// acima da metade, o excedente é atraso acumulado e sai fora.
	t := queueCap / 2
	if t < staleBacklogFloor {
		t = staleBacklogFloor
	}
	return t
}

// staleBacklogFloor: piso do limiar. Com filas curtas (perfil ultra, fila=2)
// um limiar menor que isto descartaria em operação normal.
const staleBacklogFloor = 3

// pumpVideo lê NAL units do H.264 Annex-B, agrupa-as em access units (frames)
// e entrega cada frame completo ao Pion como um único media.Sample.
//
// Por que agrupar: h264reader.NextNAL() devolve UMA NAL por chamada, mas um
// frame de vídeo é um access unit composto por várias NALs (ex.: SPS+PPS+IDR
// num keyframe). Enviar cada NAL como um sample separado — cada um com a
// duração de um frame inteiro — faz o timestamp RTP avançar errado e o decoder
// do browser congela na primeira imagem. O Duration só pode ser contado uma vez
// por frame, e todas as NALs do mesmo frame compartilham o mesmo timestamp.
//
// Pacing: o FFmpeg/ddagrab entrega frames em RAJADA (gap de chegada medido
// 28-72ms num alvo de 16.6ms). A profundidade da fila e o teto de hold do pacer
// agora vêm do TuningProfile (config.Tuning), derivados do fps — regra única que
// escala para todas as resoluções. Ver internal/config/tuning.go.

type videoPumpStats struct {
	readFrames      atomic.Int64
	sentFrames      atomic.Int64
	keyframes       atomic.Int64
	bytes           atomic.Int64
	maxFrameBytes   atomic.Int64
	maxReadGapNs    atomic.Int64
	maxSendGapNs    atomic.Int64
	maxWriteNs      atomic.Int64
	maxQueueDepth   atomic.Int64
	maxQueueBlockNs atomic.Int64
	droppedFrames   atomic.Int64
	lateFrames      atomic.Int64
}

// superviseVideo mantém a captura viva pelo tempo da sessão, reiniciando o
// FFmpeg quando o pipeline de captura morre.
//
// Por que é necessário: o ddagrab (Desktop Duplication) é derrubado pelo Windows
// quando a swapchain do desktop é recriada — o caso comum é um jogo entrando em
// tela cheia exclusiva ou trocando a resolução/monitor. O FFmpeg reporta
// "Error during demuxing: Generic error in an external library" e encerra.
//
// Antes, pumpVideo simplesmente retornava: a PeerConnection continuava
// conectada, o áudio seguia tocando e o vídeo ficava PRETO para sempre, sem
// nenhuma chance de recuperação a não ser reconectar na mão. Como a sessão
// segue perfeitamente utilizável, o certo é levantar a captura de novo.
//
// stream pode ser nil quando o pré-aquecimento falhou: nesse caso o supervisor
// começa direto pelas tentativas de reinício.
func (s *Session) superviseVideo(stream io.ReadCloser, track sampleWriter) {
	attempt := 0
	for {
		if stream != nil {
			s.pumpVideo(stream, track)
			stream = nil
		}

		// A sessão acabou (usuário saiu, conexão caiu): não reinicia nada.
		if s.closed.Load() {
			return
		}

		attempt++
		if attempt > captureRestartLimit {
			log.Printf("[capture] captura falhou %d vezes seguidas; desistindo. "+
				"Reconecte para tentar novamente.", captureRestartLimit)
			return
		}

		delay := captureRestartDelay * time.Duration(attempt)
		if delay > captureRestartMaxDelay {
			delay = captureRestartMaxDelay
		}
		log.Printf("[capture] pipeline de vídeo parado (jogo em tela cheia ou troca de "+
			"modo de display?); reiniciando em %s (tentativa %d/%d)", delay, attempt, captureRestartLimit)

		select {
		case <-time.After(delay):
		case <-s.done:
			return
		}

		next, ok := s.restartCapture()
		if !ok {
			continue
		}
		log.Println("[capture] captura restabelecida")
		stream = next
		attempt = 0 // recuperou: zera o contador para futuras quedas
	}
}

// restartCapture sobe um FFmpeg novo e o instala como capturador da sessão.
// A troca é feita sob s.mu e reavalia closed: se a sessão fechou enquanto o
// FFmpeg subia, o processo novo é encerrado em vez de ficar órfão.
func (s *Session) restartCapture() (io.ReadCloser, bool) {
	next := newCapturer(s.cfg)
	stream, err := next.Start(context.Background())
	if err != nil {
		log.Printf("[capture] falha ao reiniciar: %v", err)
		return nil, false
	}

	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()
		next.Stop()
		return nil, false
	}
	old := s.cap
	s.cap = next
	s.mu.Unlock()
	if old != nil {
		old.Stop()
	}
	return stream, true
}

const (
	// captureRestartLimit: tentativas seguidas antes de desistir. Sem teto, uma
	// falha permanente (GPU removida, driver caído) viraria um laço infinito de
	// processos FFmpeg.
	captureRestartLimit = 5
	// captureRestartDelay: espera base entre tentativas, multiplicada pelo número
	// da tentativa. Dá tempo ao Windows de terminar a troca de modo de display
	// antes de tentarmos capturar de novo.
	captureRestartDelay    = 700 * time.Millisecond
	captureRestartMaxDelay = 3 * time.Second
)

func (s *Session) pumpVideo(stream io.ReadCloser, track sampleWriter) {
	defer stream.Close()

	tune := s.cfg.Tuning()
	frameDur := time.Second / time.Duration(s.cfg.FPS)
	frames := make(chan encodedFrame, tune.FrameQueueDepth)
	var stats videoPumpStats

	go func() {
		defer close(frames)
		if err := readH264AccessUnits(stream, frameDur, frames, &stats); err != nil {
			log.Printf("[video] leitura H.264: %v", err)
		}
	}()

	if err := writeVideoFrames(frames, track, frameDur, tune.PacerMaxHold, &stats, s.takeParamResend); err != nil {
		log.Printf("[video] WriteSample: %v", err)
	}
}

// takeParamResend consome (e limpa) o pedido de reenvio de parâmetros vindo do
// PLI/FIR do receptor.
func (s *Session) takeParamResend() bool {
	return s.paramResend.Swap(false)
}

// bindWaiter é satisfeito pela track real; permite ao pump saber se o RTP já tem
// para onde ir. Tracks de teste que não implementam a interface são tratadas
// como sempre ligadas.
type bindWaiter interface {
	Bound() bool
}

func trackBound(track sampleWriter) bool {
	if bw, ok := track.(bindWaiter); ok {
		return bw.Bound()
	}
	return true
}

func writeVideoFrames(frames <-chan encodedFrame, track sampleWriter, frameDur, maxHold time.Duration, stats *videoPumpStats, paramResendRequested func() bool) error {
	logTicker := time.NewTicker(time.Second)
	defer logTicker.Stop()

	var lastSend time.Time

	send := func(frame encodedFrame) error {
		start := time.Now()
		if err := track.WriteSample(media.Sample{Data: frame.data, Duration: frame.duration}); err != nil {
			return err
		}
		now := time.Now()
		if stats != nil {
			stats.sentFrames.Add(1)
			recordMaxDuration(&stats.maxWriteNs, now.Sub(start))
			if !lastSend.IsZero() {
				recordMaxDuration(&stats.maxSendGapNs, now.Sub(lastSend))
			}
			lastSend = now
		}
		return nil
	}

	// Anti-jitter de saída (NÃO é o pacing de atraso fixo de [[no-pacing-immediate-send]]):
	// o ddagrab entrega frames com chegada irregular. O pacer SÓ apara frames que
	// chegaram ADIANTADOS em relação ao relógio de saída, e por no máximo meio
	// frameDur (maxHold). NUNCA impõe cadência — tentar impor cadência somava
	// espera em cima do jitter natural do WriteSample (picos de ~50ms medidos) e
	// PIOROU o engasgo, além de adicionar lag de input.
	//
	// Invariante anti-backlog: se a fila tem outros frames esperando (backlog>0),
	// o pipeline está em rajada — drenamos imediato e realinhamos o relógio ao
	// agora. Frame atrasado nunca espera. Latência adicionada em regime: zero
	// quando em dia; no pior caso < maxHold (meio frame).
	var nextSlot time.Time

	// Gate de início: enquanto a track não estiver ligada (Bind), o WriteSample é
	// descartado silenciosamente pelo Pion. O stream é pré-aquecido antes do
	// handshake, então os primeiros frames — INCLUSIVE o IDR inicial que carrega
	// SPS/PPS — cairiam no vazio, e a TV ficaria sem parâmetros de decode (tela
	// preta) até o próximo keyframe do GOP. Guardamos o último SPS/PPS visto e só
	// começamos a emitir a partir de um keyframe, prefixando os parâmetros se o
	// keyframe vier sem eles.
	started := false
	var paramSets []byte
	var lastParamSend time.Time

	// Limiar de obsolescência relativo à fila deste perfil de latência.
	staleBacklog := staleBacklogFor(cap(frames))

	paced := func(frame encodedFrame, backlog int) error {
		if ps := extractParameterSets(frame.data); len(ps) > 0 {
			paramSets = ps
		}

		if !started {
			// Espera a track ligar (durante o pré-aquecimento o RTP não tem para
			// onde ir) E um ponto de entrada válido para o decoder.
			if !trackBound(track) {
				return nil
			}
			// O ponto de entrada TEM de ser um keyframe: um P-frame depende de
			// referências que o decoder não tem, e prefixá-lo com SPS/PPS não muda
			// isso — daria imagem quebrada em vez de imagem nenhuma.
			//
			// O custo de esperar é real (até um GOP inteiro de tela preta), e por
			// isso o GOP foi encurtado — ver gopSecondsFor em tuning.go.
			if !frame.keyframe {
				return nil
			}
			started = true
		}

		// Descarte de frames OBSOLETOS. Quando a captura engasga (contenção de GPU:
		// o ddagrab para de entregar e depois despeja o represado de uma vez —
		// medido fps=378 num segundo, com pico de 114 Mbps num teto de 24), enviar
		// tudo é contraproducente: são imagens do passado que chegam atrasadas,
		// estouram o buffer da TV e travam justamente o que deveriam mostrar.
		// Numa live, o frame mais recente é o único que importa.
		//
		// Só descartamos P-frames: soltar um keyframe quebraria a referência do
		// decoder. E só quando o backlog passa do limiar, para não interferir na
		// operação normal (backlog típico medido: 1-3).
		if backlog > staleBacklog && !frame.keyframe {
			if stats != nil {
				stats.droppedFrames.Add(1)
			}
			return nil
		}

		// Reenvio periódico de SPS/PPS: sem isso, os parâmetros só trafegam junto
		// do IDR (a cada GOP). Se ESSE pacote se perde no Wi-Fi, a TV fica sem como
		// inicializar o decoder e exibe tela preta até o próximo keyframe — ou para
		// sempre, se a perda se repetir. Reemitir a cada ~1s custa ~30 bytes/s e
		// torna o stream auto-recuperável em qualquer ponto de entrada.
		now := time.Now()
		if hasParameterSets(frame.data) {
			// O frame já carrega os parâmetros (keyframe): serve como reenvio e
			// satisfaz qualquer PLI pendente.
			lastParamSend = now
			if paramResendRequested != nil {
				paramResendRequested()
			}
		} else if len(paramSets) > 0 {
			// Só consome o pedido de PLI quando ele pode de fato ser atendido —
			// consumi-lo num frame que já tinha SPS/PPS perderia o sinal.
			forced := paramResendRequested != nil && paramResendRequested()
			if forced || lastParamSend.IsZero() || now.Sub(lastParamSend) >= paramSetInterval {
				frame.data = append(append([]byte(nil), paramSets...), frame.data...)
				lastParamSend = now
			}
		}

		if nextSlot.IsZero() {
			nextSlot = now
		}

		wait := nextSlot.Sub(now)
		if backlog == 0 && wait > 0 {
			if wait > maxHold {
				wait = maxHold
			}
			time.Sleep(wait)
			nextSlot = time.Now().Add(frameDur)
		} else {
			// Rajada (backlog>0) ou frame atrasado: vai imediato, relógio realinha.
			nextSlot = now.Add(frameDur)
		}
		return send(frame)
	}

	for {
		select {
		case frame, ok := <-frames:
			if !ok {
				logVideoPumpStats(stats)
				return nil
			}
			if err := paced(frame, len(frames)); err != nil {
				return err
			}

		case <-logTicker.C:
			logVideoPumpStats(stats)
		}
	}
}

func recordMaxDuration(target *atomic.Int64, d time.Duration) {
	n := int64(d)
	recordMaxInt(target, n)
}

func recordMaxInt(target *atomic.Int64, n int64) {
	for {
		old := target.Load()
		if n <= old || target.CompareAndSwap(old, n) {
			return
		}
	}
}

func boundedQueueDepth(depth, capacity int) int64 {
	if capacity > 0 && depth > capacity {
		return int64(capacity)
	}
	return int64(depth)
}

func logVideoPumpStats(stats *videoPumpStats) {
	if stats == nil {
		return
	}

	read := stats.readFrames.Swap(0)
	sent := stats.sentFrames.Swap(0)
	keyframes := stats.keyframes.Swap(0)
	bytes := stats.bytes.Swap(0)
	maxFrameBytes := stats.maxFrameBytes.Swap(0)
	maxReadGap := time.Duration(stats.maxReadGapNs.Swap(0))
	maxSendGap := time.Duration(stats.maxSendGapNs.Swap(0))
	maxWrite := time.Duration(stats.maxWriteNs.Swap(0))
	maxQueueDepth := stats.maxQueueDepth.Swap(0)
	maxQueueBlock := time.Duration(stats.maxQueueBlockNs.Swap(0))
	dropped := stats.droppedFrames.Swap(0)
	late := stats.lateFrames.Swap(0)

	if read == 0 && sent == 0 && keyframes == 0 && bytes == 0 {
		return
	}

	log.Printf("[video] lidos=%d fps enviados=%d fps desc=%d atras=%d keyframes=%d taxa=%d KB/s frameMax=%d KB gapMax leitura/envio=%s/%s writeMax=%s filaPicoMax=%d filaBloqMax=%s",
		read, sent, dropped, late, keyframes, bytes/1024, maxFrameBytes/1024, maxReadGap, maxSendGap, maxWrite, maxQueueDepth, maxQueueBlock)
}
