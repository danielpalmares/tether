package webrtc

import (
	"os"
	"strings"

	"github.com/pion/interceptor"
	"github.com/pion/webrtc/v4"

	"tether/internal/audio"
	"tether/internal/config"
)

// h264PayloadType é o payload type dinâmico do vídeo. Fixo para que a SDP do
// host seja estável entre sessões (facilita comparar logs de negociação).
const h264PayloadType = 102

// newH264Codec define o codec H.264 ÚNICO do host. O mesmo valor é usado no
// RegisterCodec, na track e no SetCodecPreferences — os três PRECISAM ser
// idênticos byte a byte.
//
// profile-level-id dinâmico:
// 42c02a = Baseline + profile-iop 0xc0 + level 4.2 (1080p60)
// 42c033 = Baseline + profile-iop 0xc0 + level 5.1 (1440p60)
// 42c034 = Baseline + profile-iop 0xc0 + level 5.2 (2160p60)
// O profile-iop reflete os constraint_set flags reais do SPS H.264 Baseline,
// medidos com trace_headers: constraint_set0=1, set1=1, set2=0 -> 0b11000000 = 0xc0.
// Decoders de TV (Samsung Tizen) configuram o pipeline pelo profile-level-id da
// SDP; se o SPS diverge — ou se a SDP anuncia um LEVEL menor que o bitstream —
// o decoder de hardware estoura e congela. Chrome/Android toleram; a TV não.
func newH264Codec(cfg config.StreamConfig, nack bool) webrtc.RTPCodecParameters {
	return webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:     webrtc.MimeTypeH264,
			ClockRate:    90000,
			SDPFmtpLine:  "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=" + cfg.H264ProfileLevelID(),
			RTCPFeedback: videoRTCPFeedback(nack),
		},
		PayloadType: h264PayloadType,
	}
}

// newOpusCodec: Opus estéreo sem FEC in-band. O FEC aumenta o pacote e o
// atraso do decoder para proteger contra perda que, numa LAN, quase não ocorre.
func newOpusCodec() webrtc.RTPCodecParameters {
	return webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:    webrtc.MimeTypeOpus,
			ClockRate:   48000,
			Channels:    2,
			SDPFmtpLine: "minptime=10;useinbandfec=0;stereo=1;sprop-stereo=1",
		},
		PayloadType: audio.RTPPayloadType,
	}
}

// newMediaAPI monta a API do Pion com SOMENTE os codecs do host, a extensão
// playout-delay e os interceptors de NACK/RTCP.
//
// Não usa RegisterDefaultInterceptors: ele liga TWCC e incha a SDP sem que o
// host faça controle de congestionamento com isso.
func newMediaAPI(h264, opus webrtc.RTPCodecParameters, nack bool) (*webrtc.API, error) {
	m := &webrtc.MediaEngine{}
	if err := m.RegisterCodec(h264, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, err
	}
	if err := m.RegisterCodec(opus, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	if err := m.RegisterHeaderExtension(
		webrtc.RTPHeaderExtensionCapability{URI: playoutDelayExtensionURI},
		webrtc.RTPCodecTypeVideo,
		webrtc.RTPTransceiverDirectionSendonly,
	); err != nil {
		return nil, err
	}

	// NACK evita que uma perda pontual em frame de referência deixe o decoder
	// da TV preso enquanto o áudio continua. Se algum firmware voltar a inflar o
	// jitter target por causa de retransmissão, TETHER_VIDEO_NACK=0 desliga.
	ir := &interceptor.Registry{}
	if nack {
		if err := webrtc.ConfigureNack(m, ir); err != nil {
			return nil, err
		}
	}
	if err := webrtc.ConfigureRTCPReports(ir); err != nil {
		return nil, err
	}

	return webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(ir)), nil
}

// restrictToCodec FORÇA o transceiver do sender a ofertar/aceitar SOMENTE o
// codec dado.
//
// Sem isto, o Pion ao processar a offer faz match parcial por MIME type e
// ADICIONA à negociação todos os perfis H264 que o client oferece (42001f,
// 42e01f, ...). O 42001f (Level 3.1 = 720p30) acabava na posição preferencial
// da answer; a TV casava esse payload, configurava o decoder para 720p e recebia
// o bitstream 1080p60 do host — estouro de level -> descarte de frames e
// congelamento. (Pion: SetCodecPreferences ANTES do CreateAnswer.)
func restrictToCodec(pc *webrtc.PeerConnection, sender *webrtc.RTPSender, codec webrtc.RTPCodecParameters) error {
	for _, t := range pc.GetTransceivers() {
		if t.Sender() == sender {
			return t.SetCodecPreferences([]webrtc.RTPCodecParameters{codec})
		}
	}
	return nil
}

func videoNackEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TETHER_VIDEO_NACK"))) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

func videoRTCPFeedback(enableNack bool) []webrtc.RTCPFeedback {
	if !enableNack {
		return nil
	}
	return []webrtc.RTCPFeedback{
		{Type: "nack"},
		{Type: "nack", Parameter: "pli"},
	}
}
