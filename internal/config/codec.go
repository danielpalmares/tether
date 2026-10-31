package config

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"tether/internal/ffmpeg"
)

// DetectCodec escolhe o encoder H.264 sozinho, testando o que ESTA máquina
// consegue de fato codificar.
//
// Isso deixou de ser opção do painel de propósito: "h264_nvenc" vs "h264_x264"
// não significa nada para quem só quer jogar na TV, e escolher errado resulta em
// tela preta (NVENC sem placa NVIDIA) ou em CPU a 100% (libx264 num PC com
// NVIDIA disponível). A máquina sabe responder isso melhor que o usuário.
//
// Por que um encode de teste e não `ffmpeg -encoders`: o build "full" do
// FFmpeg (gyan.dev, o que o launcher instala) LISTA h264_nvenc, h264_amf e
// h264_qsv em qualquer PC, tenha ou não o hardware. A versão anterior lia essa
// lista e escolhia NVENC num notebook AMD — exatamente a tela preta que a
// detecção automática existia para evitar. Medido nesta máquina (RTX 3050): o
// h264_amf aparece na lista mas falha ao abrir; o h264_nvenc codifica em ~300ms.
//
// Ordem: GPU NVIDIA primeiro (não rouba CPU do jogo, que é o ponto de um host
// de streaming), libx264 como último recurso universal. AMF/QSV ficam de fora
// até a captura ganhar flags próprias para eles (ver docs/PROJECT.md, roadmap).
func DetectCodec() string {
	codecDetectOnce.Do(func() {
		if forced := forcedCodec(os.Getenv(EnvCodec)); forced != "" {
			detectedCodec = forced
			return
		}
		detectedCodec = detectCodec(probeEncoder)
	})
	return detectedCodec
}

// EnvCodec força o encoder sem sondar o hardware: "nvenc" ou "x264". Útil para
// diagnosticar (comparar GPU vs CPU na mesma máquina) e para testes herméticos.
const EnvCodec = "TETHER_CODEC"

func forcedCodec(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "nvenc", CodecH264NVENC:
		return CodecH264NVENC
	case "x264", "libx264", "cpu", CodecH264X264:
		return CodecH264X264
	default:
		return ""
	}
}

var (
	codecDetectOnce sync.Once
	detectedCodec   string
)

// codecCandidates em ordem de preferência. O último é o fallback incondicional.
var codecCandidates = []string{
	CodecH264NVENC, // NVIDIA
	CodecH264X264,  // CPU, sempre disponível
}

func detectCodec(probe func(encoder string) bool) string {
	for _, c := range codecCandidates[:len(codecCandidates)-1] {
		if probe(ffmpegEncoderName(c)) {
			return c
		}
	}
	return codecCandidates[len(codecCandidates)-1]
}

// probeTimeout cobre a inicialização do driver NVENC (~300ms medidos) com folga
// para máquinas lentas, sem travar o boot se o FFmpeg pendurar.
const probeTimeout = 8 * time.Second

// probeEncoder codifica um único frame sintético com o encoder. Sucesso
// significa que o hardware e o driver respondem, não só que o FFmpeg foi
// compilado com suporte.
func probeEncoder(encoder string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	err := ffmpeg.Command(ctx,
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=black:s=320x240:r=30",
		"-frames:v", "1",
		"-c:v", encoder,
		"-f", "null", "-",
	).Run()
	return err == nil
}

// ffmpegEncoderName traduz o identificador interno no nome do encoder no FFmpeg.
func ffmpegEncoderName(codec string) string {
	switch codec {
	case CodecH264X264:
		return "libx264"
	default:
		return codec
	}
}

// CodecLabel descreve o encoder em uso para exibição no painel (informativo, já
// que a escolha é automática).
func CodecLabel(codec string) string {
	switch codec {
	case CodecH264NVENC:
		return "NVIDIA NVENC (GPU)"
	case CodecH264X264:
		return "CPU (libx264)"
	default:
		return codec
	}
}
