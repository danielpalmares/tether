package webrtc

import (
	"strings"
	"testing"

	"tether/internal/input"
)

type recordingInjector struct {
	states   []input.GamepadState
	commands []input.Command
}

func (r *recordingInjector) Apply(s input.GamepadState) error {
	r.states = append(r.states, s)
	return nil
}
func (r *recordingInjector) Command(c input.Command) error {
	r.commands = append(r.commands, c)
	return nil
}
func (r *recordingInjector) Close() error { return nil }

func TestHandleInputMessageDispatchesByType(t *testing.T) {
	inj := &recordingInjector{}
	s := &Session{injector: inj}

	msgs := []string{
		`{"buttons":[true,false],"axes":[0.5,-0.5]}`, // client antigo, sem type
		`{"type":"gamepad","buttons":[false],"axes":[]}`,
		`{"type":"key","code":"KeyW","down":true}`,
		`{"type":"mouseMove","dx":3,"dy":-2}`,
		`{"type":"mouseButton","button":2,"down":true}`,
		`{"type":"wheel","deltaY":120}`,
		`{"type":"unknown"}`,
	}
	for _, m := range msgs {
		if err := s.handleInputMessage([]byte(m)); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}

	if len(inj.states) != 2 {
		t.Fatalf("gamepad states = %d, want 2", len(inj.states))
	}
	if len(inj.commands) != 4 {
		t.Fatalf("commands = %d, want 4 (unknown type ignored)", len(inj.commands))
	}
	if c := inj.commands[1]; c.Type != "mouseMove" || c.DX != 3 || c.DY != -2 {
		t.Fatalf("mouseMove decoded as %+v", c)
	}
	if got := s.input.gamepad.Load(); got != 2 {
		t.Fatalf("gamepad stats = %d", got)
	}
	if got := s.input.mouse.Load(); got != 2 {
		t.Fatalf("mouse stats = %d", got)
	}
}

func TestHandleInputMessageTruncatesOversizedGamepadArrays(t *testing.T) {
	inj := &recordingInjector{}
	s := &Session{injector: inj}

	buttons := strings.TrimSuffix(strings.Repeat("true,", 500), ",")
	axes := strings.TrimSuffix(strings.Repeat("0.1,", 500), ",")
	msg := `{"type":"gamepad","buttons":[` + buttons + `],"axes":[` + axes + `]}`
	if err := s.handleInputMessage([]byte(msg)); err != nil {
		t.Fatal(err)
	}
	got := inj.states[0]
	if len(got.Buttons) != maxGamepadButtons || len(got.Axes) != maxGamepadAxes {
		t.Fatalf("buttons=%d axes=%d, want %d/%d", len(got.Buttons), len(got.Axes), maxGamepadButtons, maxGamepadAxes)
	}
}

func TestHandleInputMessageRejectsMalformedJSON(t *testing.T) {
	s := &Session{injector: &recordingInjector{}}
	if err := s.handleInputMessage([]byte(`{"type":`)); err == nil {
		t.Fatal("malformed JSON must return an error")
	}
}
