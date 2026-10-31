package webrtc

import (
	"context"
	"errors"
	"io"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"

	"tether/internal/audio"
	"tether/internal/capture"
	"tether/internal/config"
	"tether/internal/input"
	"tether/internal/steam"
)

// Session representa uma sessão de streaming com um client.
type Session struct {
	pc       *webrtc.PeerConnection
	cfg      config.StreamConfig
	injector input.Injector
	input    inputStats

	// audioOn é escrito pelo HandleOffer e lido no callback de estado do Pion,
	// que roda em outra goroutine.
	audioOn atomic.Bool

	// paramResend é armado pelo receptor de RTCP quando chega um PLI/FIR e
	// consumido pelo writer de vídeo, que prefixa SPS/PPS no próximo frame.
	paramResend atomic.Bool

	// mu protege cap/audioCap: o supervisor troca o capturador num reinício e o
	// áudio sobe numa goroutine própria, ambos concorrendo com Close.
	mu       sync.Mutex
	cap      streamCapturer
	audioCap audioCapturer

	// closed/done encerram o supervisor de captura junto com a sessão, para que
	// o fim da sessão não seja confundido com uma queda do ddagrab.
	closed    atomic.Bool
	done      chan struct{}
	closeOnce sync.Once
	onClose   func()
}

func (s *Session) requestParamResend() { s.paramResend.Store(true) }

type streamCapturer interface {
	Start(context.Context) (io.ReadCloser, error)
	Stop()
}

var newCapturer = func(cfg config.StreamConfig) streamCapturer {
	return capture.New(cfg)
}

type audioCapturer interface {
	Start(context.Context) (*audio.RTPStream, error)
	Stop()
}

var newAudioCapturer = func() audioCapturer {
	return audio.New()
}

// NewSession cria a peer connection, registra as tracks e pré-aquece a captura.
func NewSession(cfg config.StreamConfig, injector input.Injector, onClose func()) (*Session, error) {
	cfg = cfg.Normalize()
	nack := videoNackEnabled()
	h264Codec := newH264Codec(cfg, nack)
	opusCodec := newOpusCodec()

	api, err := newMediaAPI(h264Codec, opusCodec, nack)
	if err != nil {
		return nil, err
	}
	pc, err := api.NewPeerConnection(webrtc.Configuration{
		// Na LAN não precisamos de STUN/TURN; ICE resolve com candidatos locais.
		ICEServers: []webrtc.ICEServer{},
	})
	if err != nil {
		return nil, err
	}

	s := &Session{pc: pc, cfg: cfg, injector: injector, onClose: onClose, done: make(chan struct{})}
	videoTrack, audioTrack, err := s.addTracks(h264Codec, opusCodec)
	if err != nil {
		// A PeerConnection já abriu sockets e goroutines de ICE; sem Close elas
		// vazariam a cada offer que falhasse aqui.
		_ = pc.Close()
		return nil, err
	}

	// Pré-aquece a captura JÁ, em paralelo ao handshake WebRTC. O DXGI Desktop
	// Duplication tem ~750ms de custo de inicialização (criar device, primeiro
	// frame). Iniciando aqui — antes de "connected" — o pipeline FFmpeg já está
	// entregando 60fps quando a conexão sobe, eliminando o ramp-up visível no
	// começo do stream (qualidade Steam Link: vídeo fluido desde o frame 1).
	cap := newCapturer(cfg)
	s.cap = cap
	stream, capErr := cap.Start(context.Background())
	if capErr != nil {
		// Não desiste: o supervisor tenta de novo com backoff. Uma falha
		// transitória (sessão NVENC ainda ocupada pela sessão anterior, jogo
		// trocando de modo de display) virava tela preta permanente.
		log.Printf("[capture] erro ao pré-aquecer: %v", capErr)
		stream = nil
	}
	go s.superviseVideo(stream, videoTrack)

	pc.OnDataChannel(s.handleDataChannel)

	var startAudioOnce sync.Once
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		log.Printf("[webrtc] estado: %s", state)
		switch state {
		case webrtc.PeerConnectionStateConnected:
			// A captura já está rodando (pré-aquecida acima). Aqui só disparamos
			// o Big Picture e, se o client pediu, o áudio.
			log.Println("[steam] abrindo Big Picture")
			if err := steam.LaunchBigPicture(); err != nil {
				log.Printf("[steam] aviso: %v", err)
			}
			if s.audioOn.Load() {
				startAudioOnce.Do(func() { go s.runAudio(audioTrack) })
			}
		case webrtc.PeerConnectionStateFailed,
			webrtc.PeerConnectionStateClosed,
			webrtc.PeerConnectionStateDisconnected:
			s.Close()
		}
	})

	return s, nil
}

// addTracks registra vídeo e áudio na PeerConnection e inicia a leitura do RTCP
// de cada sender.
func (s *Session) addTracks(h264Codec, opusCodec webrtc.RTPCodecParameters) (*lowLatencyH264Track, *webrtc.TrackLocalStaticRTP, error) {
	// Áudio e vídeo em streams SEPARADOS (tether-audio / tether-video). Com o
	// mesmo stream id a TV faz sincronismo A/V e infla o buffer de vídeo até
	// ~160ms para acompanhar o áudio.
	audioTrack, err := webrtc.NewTrackLocalStaticRTP(opusCodec.RTPCodecCapability, "audio", "tether-audio")
	if err != nil {
		return nil, nil, err
	}
	audioSender, err := s.pc.AddTrack(audioTrack)
	if err != nil {
		return nil, nil, err
	}

	// A track carrega o MESMO capability do codec registrado.
	videoTrack := newLowLatencyH264Track(h264Codec.RTPCodecCapability, "video", "tether-video")
	videoSender, err := s.pc.AddTrack(videoTrack)
	if err != nil {
		return nil, nil, err
	}
	if err := restrictToCodec(s.pc, videoSender, h264Codec); err != nil {
		return nil, nil, err
	}

	go s.readVideoRTCP(videoSender)
	go drainRTCP(audioSender)
	return videoTrack, audioTrack, nil
}

// readVideoRTCP consome o RTCP do vídeo. O RTCP do receiver (PLI, NACK,
// Receiver Reports) chega NESTE sender, e é essa leitura que o entrega aos
// interceptors — sem o loop, o NACK responder nunca vê os pedidos de
// retransmissão e o feedback é ignorado em silêncio. Encerra com a sessão.
func (s *Session) readVideoRTCP(sender *webrtc.RTPSender) {
	for {
		packets, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		// PLI/FIR = "perdi o quadro de referência, me manda parâmetros e um
		// ponto de entrada". Antes esse feedback era lido e DESCARTADO, então a
		// TV só se recuperava no próximo IDR do GOP (até 3s de tela preta).
		// Agora ele arma o reenvio imediato de SPS/PPS no pump.
		for _, p := range packets {
			switch p.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				s.requestParamResend()
			}
		}
	}
}

// drainRTCP só alimenta os interceptors (Receiver Reports) do sender de áudio.
func drainRTCP(sender *webrtc.RTPSender) {
	buf := make([]byte, 1500)
	for {
		if _, _, err := sender.Read(buf); err != nil {
			return
		}
	}
}

// runAudio sobe a captura de áudio e bloqueia transmitindo até ela acabar.
func (s *Session) runAudio(track *webrtc.TrackLocalStaticRTP) {
	if s.pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
		return
	}
	ac := newAudioCapturer()
	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()
		return
	}
	s.audioCap = ac
	s.mu.Unlock()

	stream, err := ac.Start(context.Background())
	if err != nil {
		log.Printf("[audio] captura indisponível: %v", err)
		return
	}
	// Close pode ter rodado enquanto o FFmpeg subia (Start leva até ~2,5s
	// esperando o primeiro pacote): sem esta checagem o áudio ficaria capturando
	// para uma sessão morta.
	if s.closed.Load() {
		ac.Stop()
		return
	}
	s.pumpAudio(stream, track)
}

// handshakeTimeout limita a espera pelo ICE gathering. Na LAN ele termina em
// milissegundos; o teto existe para que um adaptador de rede problemático não
// pendure a goroutine de signaling para sempre.
const handshakeTimeout = 10 * time.Second

// HandleOffer processa a SDP offer do client e devolve a answer.
func (s *Session) HandleOffer(offer webrtc.SessionDescription) (webrtc.SessionDescription, error) {
	s.audioOn.Store(offerIncludesAudio(offer.SDP))
	if err := s.pc.SetRemoteDescription(offer); err != nil {
		return webrtc.SessionDescription{}, err
	}

	answer, err := s.pc.CreateAnswer(nil)
	if err != nil {
		return webrtc.SessionDescription{}, err
	}

	// Espera o ICE gathering completar para mandar uma answer "completa"
	// (non-trickle): o client não precisa implementar trickle ICE.
	gatherComplete := webrtc.GatheringCompletePromise(s.pc)
	if err := s.pc.SetLocalDescription(answer); err != nil {
		return webrtc.SessionDescription{}, err
	}
	select {
	case <-gatherComplete:
	case <-time.After(handshakeTimeout):
		// Segue com os candidatos já coletados; costuma bastar na LAN.
		log.Printf("[webrtc] ICE gathering não terminou em %s; enviando candidatos parciais", handshakeTimeout)
	case <-s.done:
		return webrtc.SessionDescription{}, errSessionClosed
	}

	return *s.pc.LocalDescription(), nil
}

var errSessionClosed = errors.New("sessão encerrada durante o handshake")

func offerIncludesAudio(sdp string) bool {
	return strings.Contains(sdp, "\nm=audio") || strings.Contains(sdp, "\r\nm=audio")
}

// Close encerra a sessão. É idempotente e seguro para chamadas concorrentes:
// o callback de estado do Pion, a troca de config e o desligamento do host
// podem chamá-lo ao mesmo tempo.
func (s *Session) Close() {
	// Sinaliza ANTES de parar a captura: assim o supervisor sabe que o fim do
	// stream é o encerramento da sessão, e não uma queda do ddagrab a recuperar.
	s.closed.Store(true)
	s.closeOnce.Do(func() {
		if s.done != nil {
			close(s.done)
		}

		s.mu.Lock()
		cap, audioCap := s.cap, s.audioCap
		s.mu.Unlock()
		if cap != nil {
			cap.Stop()
		}
		if audioCap != nil {
			audioCap.Stop()
		}
		if s.pc != nil {
			_ = s.pc.Close()
		}
		if s.onClose != nil {
			s.onClose()
		}
	})
}
