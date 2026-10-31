package webrtc

import (
	"encoding/json"
	"log"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"

	"tether/internal/input"
)

// inputChannelLabel é o DataChannel (não confiável, sem retransmissão) que o
// client abre para o input. Estado de gamepad velho não serve para nada: perder
// um pacote é melhor que esperar a retransmissão dele.
const inputChannelLabel = "input"

const (
	// maxGamepadButtons / maxGamepadAxes limitam os arrays vindos do client. A
	// Gamepad API padrão tem 17 botões e 4 eixos (alguns controles expõem eixos
	// extras para LT/RT); o resto é lixo que só custaria CPU por mensagem.
	maxGamepadButtons = 32
	maxGamepadAxes    = 16
)

type inputWireMessage struct {
	Type    string    `json:"type"`
	Buttons []bool    `json:"buttons"`
	Axes    []float64 `json:"axes"`
	Code    string    `json:"code"`
	Down    bool      `json:"down"`
	Button  int       `json:"button"`
	DX      int32     `json:"dx"`
	DY      int32     `json:"dy"`
	DeltaY  float64   `json:"deltaY"`
}

type inputStats struct {
	gamepad atomic.Int64
	key     atomic.Int64
	mouse   atomic.Int64
	wheel   atomic.Int64
	lastNs  atomic.Int64
}

// handleDataChannel liga o canal de input negociado pelo client.
func (s *Session) handleDataChannel(dc *webrtc.DataChannel) {
	if dc.Label() != inputChannelLabel {
		return
	}
	log.Println("[webrtc] data channel de input aberto")
	s.input.lastNs.Store(time.Now().UnixNano())
	stopInputLog := make(chan struct{})
	go logInputStats(&s.input, stopInputLog)
	dc.OnClose(func() {
		close(stopInputLog)
		log.Println("[webrtc] data channel de input fechado")
	})
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		if err := s.handleInputMessage(msg.Data); err != nil {
			log.Printf("[input] apply: %v", err)
		}
	})
}

func (s *Session) handleInputMessage(raw []byte) error {
	if s.injector == nil {
		return nil
	}

	var msg inputWireMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return err
	}

	kind := inputKind(msg.Type)
	switch kind {
	case "":
		return nil
	case "gamepad":
		s.recordInput(kind)
		return s.injector.Apply(input.GamepadState{
			Buttons: truncate(msg.Buttons, maxGamepadButtons),
			Axes:    truncate(msg.Axes, maxGamepadAxes),
		})
	default:
		s.recordInput(kind)
		return s.injector.Command(input.Command{
			Type:   msg.Type,
			Code:   msg.Code,
			Down:   msg.Down,
			Button: msg.Button,
			DX:     msg.DX,
			DY:     msg.DY,
			DeltaY: msg.DeltaY,
		})
	}
}

// inputKind agrupa o tipo da mensagem na categoria das estatísticas. Vazio
// significa tipo desconhecido, ignorado.
func inputKind(msgType string) string {
	switch msgType {
	case "", "gamepad":
		// "" = clients antigos que mandavam só o estado do gamepad.
		return "gamepad"
	case "key":
		return "key"
	case "mouseMove", "mouseButton":
		return "mouse"
	case "wheel":
		return "wheel"
	default:
		return ""
	}
}

func truncate[T any](v []T, max int) []T {
	if len(v) > max {
		return v[:max]
	}
	return v
}

func (s *Session) recordInput(kind string) {
	s.input.lastNs.Store(time.Now().UnixNano())
	switch kind {
	case "gamepad":
		s.input.gamepad.Add(1)
	case "key":
		s.input.key.Add(1)
	case "mouse":
		s.input.mouse.Add(1)
	case "wheel":
		s.input.wheel.Add(1)
	}
}

func logInputStats(stats *inputStats, stop <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			gamepad := stats.gamepad.Swap(0)
			key := stats.key.Swap(0)
			mouse := stats.mouse.Swap(0)
			wheel := stats.wheel.Swap(0)
			lastNs := stats.lastNs.Load()
			idle := time.Duration(0)
			if lastNs > 0 {
				idle = time.Since(time.Unix(0, lastNs))
			}
			log.Printf("[input] gamepad=%d/s key=%d/s mouse=%d/s wheel=%d/s idle=%s", gamepad, key, mouse, wheel, idle.Round(time.Millisecond))
		case <-stop:
			return
		}
	}
}
