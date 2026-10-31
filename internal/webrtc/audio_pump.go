package webrtc

import (
	"log"
	"math/rand"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"

	"tether/internal/audio"
)

// audioFrameDuration é a cadência alvo de saída do áudio. O FFmpeg empacota Opus
// em frames de 20ms (frame_duration=20), mas o muxer RTP os emite em RAJADA —
// vários pacotes colados (<2ms) seguidos de silêncio de ~90ms (medido: 77% dos
// pacotes saem agrupados). Essa rajada infla o jitter buffer de áudio da TV e,
// via sincronismo A/V, arrasta o vídeo junto (lip-sync). Nenhuma flag do FFmpeg
// corrige (testadas max_delay/muxdelay/muxpreload/avioflags=direct/pkt_size). A
// correção é re-pacear no host: ler o socket sem bloquear e escrever cada pacote
// no ritmo de 20ms.
const audioFrameDuration = 20 * time.Millisecond

// audioPaceQueueDepth é a folga máxima antes de descartar. Mantém latência baixa:
// se a fila passa disto, preferimos soltar o pacote mais antigo a acumular atraso.
// Fila de 16 (~320ms): espaço para a rajada do FFmpeg sem o LEITOR ter de
// descartar. O controle de latência é feito no escritor (audioBacklogTarget),
// que decide com critério; o leitor descartando por fila cheia perdia áudio bom
// só porque a saída estava momentaneamente ocupada.
const audioPaceQueueDepth = 16

// audioBacklogTarget é a folga tolerada na fila de áudio (em pacotes de 20ms)
// ANTES de considerar que há atraso acumulado. Só o que exceder isso é
// descartado; o resto é ENVIADO, não jogado fora.
//
// Cuidado ao mexer: o ticker do Go no Windows tem resolução de ~15.6ms, então um
// NewTicker(20ms) dispara ~24x/s, não 50x/s. Emitir 1 pacote por tick limita a
// vazão a ~24 pkt/s — metade do necessário — e o áudio fica entrecortado
// (medido: 24 pkt/s, 40kbps de 96kbps, 480ms de áudio por segundo real). Por
// isso o writer drena TODOS os pacotes prontos a cada tick.
// 5 pacotes = 100ms de folga: absorve a rajada natural do FFmpeg (medida em
// ~80ms) sem descartar áudio bom, e ainda assim limita o atraso acumulado.
const audioBacklogTarget = 5

// audioSamplesPerFrame: 20ms a 48kHz = 960 amostras por frame Opus. É o passo do
// timestamp RTP reescrito no envio.
const audioSamplesPerFrame = 960

func (s *Session) pumpAudio(stream *audio.RTPStream, track *webrtc.TrackLocalStaticRTP) {
	defer stream.Close()

	// Leitor: drena o socket UDP o mais rápido possível para o buffer não
	// transbordar durante as rajadas do FFmpeg. Nunca bloqueia no pacing.
	queue := make(chan []byte, audioPaceQueueDepth)
	go func() {
		defer close(queue)
		for {
			raw, err := stream.ReadPacket()
			if err != nil {
				log.Printf("[audio] leitura RTP: %v", err)
				return
			}
			select {
			case queue <- raw:
			default:
				// Fila cheia: descarta o pacote mais antigo e enfileira o novo.
				// Áudio em tempo real prefere perder um frame velho a atrasar.
				select {
				case <-queue:
				default:
				}
				select {
				case queue <- raw:
				default:
				}
			}
		}
	}()

	// Escritor: suaviza a rajada do FFmpeg num fluxo de 20ms/pacote SEM depender
	// da resolução do timer do SO.
	//
	// Um time.Ticker(20ms) no Windows dispara só ~24x/s (resolução de ~15.6ms):
	// como cada disparo escoava um pacote, a vazão ficava travada em ~24 pkt/s
	// contra os 50 necessários — metade do áudio se perdia e o som saía
	// entrecortado. Aqui o relógio de saída é ABSOLUTO (nextSlot += 20ms por
	// pacote), então o atraso de um sleep não reduz a vazão: ele apenas faz o
	// pacote seguinte sair imediatamente, e a média se mantém em 50 pkt/s.
	logTicker := time.NewTicker(time.Second)
	defer logTicker.Stop()

	var nextSlot time.Time

	var packets, bytes, dropped int64
	var maxGap time.Duration
	var last time.Time

	// Sequência/timestamp próprios: ver a reescrita no envio. Começam em valores
	// aleatórios como manda o RFC 3550 para não colidir entre sessões.
	audioSeq := uint16(rand.Uint32())
	audioTS := rand.Uint32()

	for {
		// Log é oportunista: não pode atrasar o áudio, então roda entre pacotes.
		select {
		case <-logTicker.C:
			log.Printf("[audio] enviados=%d pkt/s desc=%d taxa=%d KB/s gapMax=%s fila=%d/%d", packets, dropped, bytes/1024, maxGap, len(queue), audioPaceQueueDepth)
			packets = 0
			bytes = 0
			dropped = 0
			maxGap = 0
		default:
		}

		// Bloqueia esperando o próximo pacote: a cadência é ditada pelo FFmpeg
		// (que já produz 50 frames/s de 20ms), não por um timer do SO.
		raw, ok := <-queue
		if !ok {
			return
		}

		// Anti-atraso: se a fila acumulou acima do alvo, o excedente é backlog
		// real (a saída não está acompanhando a entrada) e vira latência
		// permanente. Só nesse caso descartamos, ficando com o pacote mais novo.
		for len(queue) > audioBacklogTarget {
			select {
			case newer, okk := <-queue:
				if !okk {
					return
				}
				dropped++
				raw = newer
			default:
			}
		}

		var pkt rtp.Packet
		if err := pkt.Unmarshal(raw); err != nil {
			log.Printf("[audio] pacote RTP inválido: %v", err)
			continue
		}

		// Como podemos ter descartado excedente, os sequence numbers do FFmpeg
		// ficam com buracos — e um buraco é indistinguível de PERDA para o
		// receptor, que dispara NACK e ocultação de erro (chiado). Reescrevemos
		// sequence e timestamp para um fluxo contínuo: o que sai é sempre
		// consecutivo, avançando 20ms de relógio Opus (48kHz) por pacote.
		pkt.Header.SequenceNumber = audioSeq
		pkt.Header.Timestamp = audioTS
		audioSeq++
		audioTS += audioSamplesPerFrame

		// Pacing por relógio ABSOLUTO: espera só o que falta para o slot do
		// pacote. Um sleep que durma demais (resolução do timer) não reduz a
		// vazão — o próximo pacote sai na hora, e a média fica em 50 pkt/s.
		// Se estamos atrasados, envia imediato e realinha o relógio.
		now := time.Now()
		if nextSlot.IsZero() {
			nextSlot = now
		}
		if wait := nextSlot.Sub(now); wait > 0 {
			if wait > audioFrameDuration {
				wait = audioFrameDuration
			}
			time.Sleep(wait)
			nextSlot = nextSlot.Add(audioFrameDuration)
		} else {
			nextSlot = time.Now().Add(audioFrameDuration)
		}

		if err := track.WriteRTP(&pkt); err != nil {
			log.Printf("[audio] WriteRTP: %v", err)
			return
		}

		sent := time.Now()
		if !last.IsZero() && sent.Sub(last) > maxGap {
			maxGap = sent.Sub(last)
		}
		last = sent
		packets++
		bytes += int64(len(raw))
	}
}
