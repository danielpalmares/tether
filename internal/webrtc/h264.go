package webrtc

import (
	"bytes"
	"io"
	"log"
	"time"

	"github.com/pion/webrtc/v4/pkg/media/h264reader"
)

// Tipos de NAL relevantes para o agrupamento por access unit (H.264).
const (
	nalTypeNonIDR = 1 // slice de frame não-IDR (P-frame)
	nalTypeIDR    = 5 // slice de keyframe (IDR)
	nalTypeSEI    = 6
	nalTypeSPS    = 7
	nalTypePPS    = 8
	nalTypeAUD    = 9 // access unit delimiter
)

const annexBStartCode = "\x00\x00\x00\x01"

func readH264AccessUnits(stream io.Reader, frameDur time.Duration, out chan encodedFrame, stats *videoPumpStats) error {
	h264, err := h264reader.NewReader(stream)
	if err != nil {
		return err
	}

	var au []byte     // access unit em construção (Annex-B)
	haveVCL := false  // já vimos uma slice (VCL) no AU atual?
	auHasIDR := false // o AU atual contém um keyframe?
	auHasAUD := false // o AU atual começou com AUD; nesse caso AUD marca o frame

	var lastRead time.Time

	// flush publica o access unit acumulado como um frame completo.
	flush := func() {
		if len(au) == 0 || !haveVCL {
			return
		}

		frame := encodedFrame{
			data:     au,
			duration: frameDur,
			keyframe: auHasIDR,
		}
		au = nil

		if stats != nil {
			stats.readFrames.Add(1)
			stats.bytes.Add(int64(len(frame.data)))
			recordMaxInt(&stats.maxFrameBytes, int64(len(frame.data)))
			if frame.keyframe {
				stats.keyframes.Add(1)
			}
			now := time.Now()
			if !lastRead.IsZero() {
				gap := now.Sub(lastRead)
				recordMaxDuration(&stats.maxReadGapNs, gap)
				// Conta os frames que chegaram FORA da cadência (mais de 2x o
				// intervalo esperado). O máximo por segundo sozinho engana: um
				// único pico de 100ms produz a mesma leitura de uma rajada
				// constante, e são situações opostas. O que o olho percebe como
				// "não suave" é a FREQUÊNCIA de frames irregulares, não o pior.
				if gap > 2*frameDur {
					stats.lateFrames.Add(1)
				}
			}
			lastRead = now
		}

		if stats != nil {
			recordMaxInt(&stats.maxQueueDepth, boundedQueueDepth(len(out)+1, cap(out)))
		}
		enqueueStart := time.Now()
		out <- frame
		if stats != nil {
			recordMaxDuration(&stats.maxQueueBlockNs, time.Since(enqueueStart))
		}
		haveVCL = false
		auHasIDR = false
		auHasAUD = false
	}

	for {
		nal, err := h264.NextNAL()
		if err != nil {
			if err == io.EOF {
				log.Println("[video] fim do stream")
				flush()
				return nil
			} else {
				flush()
				return err
			}
		}

		nalType := nal.UnitType
		vcl := isVCL(byte(nalType))

		// Fronteira de access unit: se o encoder emite AUD, ele é a fonte de
		// verdade. Isso importa para x264, que pode emitir múltiplas slices VCL
		// para o mesmo frame; sem respeitar o AUD, cada slice vira um "frame" e o
		// RTP sai a centenas de fps. Encoders sem AUD continuam no heurístico
		// antigo por nova NAL de parâmetro/slice.
		boundary := nalType == nalTypeAUD ||
			(haveVCL && !auHasAUD && (vcl || nalType == nalTypeSPS || nalType == nalTypePPS || nalType == nalTypeSEI))
		if boundary {
			flush()
		}

		// Reconstrói o Annex-B (o h264reader remove o start code).
		au = append(au, []byte(annexBStartCode)...)
		au = append(au, nal.Data...)
		if nalType == nalTypeAUD {
			auHasAUD = true
		}
		if vcl {
			haveVCL = true
		}
		if nalType == nalTypeIDR {
			auHasIDR = true
		}
	}
}

var startCode3 = []byte{0, 0, 1}

// nextStartCode acha o próximo start code Annex-B a partir de from. Um zero
// imediatamente antes de 00 00 01 faz parte do start code de 4 bytes da NAL
// SEGUINTE — tratá-lo como cauda da NAL anterior (versão antiga) devolvia SPS
// e PPS com um 0x00 sobrando no fim.
func nextStartCode(b []byte, from int) (pos, size int) {
	i := bytes.Index(b[from:], startCode3)
	if i < 0 {
		return -1, 0
	}
	i += from
	if i > from && b[i-1] == 0 {
		return i - 1, 4
	}
	return i, 3
}

// forEachNAL percorre as NALs de um buffer Annex-B chamando fn(tipo, nal com
// start code). fn devolve false para encerrar a varredura.
func forEachNAL(au []byte, fn func(nalType byte, nal []byte) bool) {
	pos, size := nextStartCode(au, 0)
	for pos >= 0 {
		payload := pos + size
		if payload >= len(au) {
			return
		}
		nextPos, nextSize := nextStartCode(au, payload)
		end := len(au)
		if nextPos >= 0 {
			end = nextPos
		}
		if payload < end && !fn(au[payload]&0x1f, au[pos:end]) {
			return
		}
		pos, size = nextPos, nextSize
	}
}

// isVCL diz se a NAL é uma slice de imagem.
func isVCL(nalType byte) bool {
	return nalType == nalTypeNonIDR || nalType == nalTypeIDR
}

// extractParameterSets devolve SPS+PPS (com start codes) presentes no access
// unit, na ordem em que aparecem.
//
// A varredura para na primeira slice: o H.264 não permite parâmetros depois da
// última slice do quadro, e os encoders do host (NVENC, x264) os emitem sempre
// ANTES da primeira. Isso importa porque a função roda em todo frame — num
// frame 4K de ~250KB, varrer até o fim custava duas passadas completas por
// frame só para olhar um cabeçalho de dezenas de bytes.
func extractParameterSets(au []byte) []byte {
	var out []byte
	forEachNAL(au, func(nalType byte, nal []byte) bool {
		if nalType == nalTypeSPS || nalType == nalTypePPS {
			out = append(out, nal...)
		}
		return !isVCL(nalType)
	})
	return out
}

func hasParameterSets(au []byte) bool {
	found := false
	forEachNAL(au, func(nalType byte, _ []byte) bool {
		if nalType == nalTypeSPS {
			found = true
		}
		return !found && !isVCL(nalType)
	})
	return found
}
