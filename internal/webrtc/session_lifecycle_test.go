package webrtc

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"tether/internal/config"
)

// Close é chamado ao mesmo tempo pelo callback de estado do Pion, pela troca de
// config e pelo desligamento do host. O onClose (que solta o controle virtual
// do ViGEm) tem de rodar exatamente uma vez, e nenhum Close pode voltar antes
// de a sessão estar de fato encerrada.
func TestCloseIsIdempotentUnderConcurrency(t *testing.T) {
	var calls atomic.Int32
	stopped := &countingCapturer{}
	s := &Session{done: make(chan struct{}), cap: stopped, onClose: func() { calls.Add(1) }}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Close()
		}()
	}
	wg.Wait()

	if n := calls.Load(); n != 1 {
		t.Fatalf("onClose ran %d times, want 1", n)
	}
	if n := stopped.stops.Load(); n != 1 {
		t.Fatalf("capturer stopped %d times, want 1", n)
	}
	select {
	case <-s.done:
	default:
		t.Fatal("done must be closed")
	}
}

// Antes, uma falha no pré-aquecimento (NVENC ainda ocupado pela sessão
// anterior, troca de modo de display) deixava a sessão sem vídeo para sempre:
// o supervisor só nascia se o primeiro Start desse certo.
func TestSuperviseVideoRetriesWhenPrewarmFailed(t *testing.T) {
	flaky := &flakyCapturer{failures: 1}
	orig := newCapturer
	newCapturer = func(config.StreamConfig) streamCapturer { return flaky }
	defer func() { newCapturer = orig }()

	s := &Session{cfg: config.Default(), done: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		s.superviseVideo(nil, &recordingSampleWriter{})
		close(done)
	}()

	deadline := time.After(4 * time.Second)
	for flaky.starts.Load() < 2 {
		select {
		case <-deadline:
			t.Fatalf("supervisor did not retry after the prewarm failure (starts=%d)", flaky.starts.Load())
		case <-time.After(20 * time.Millisecond):
		}
	}
	s.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("supervisor did not stop after Close")
	}
}

// Se a sessão fecha enquanto o FFmpeg novo sobe, o processo novo tem de ser
// parado, não instalado numa sessão morta.
func TestRestartCaptureStopsNewCapturerWhenSessionClosedMeanwhile(t *testing.T) {
	s := &Session{cfg: config.Default(), done: make(chan struct{})}
	slow := &closingCapturer{session: s}
	orig := newCapturer
	newCapturer = func(config.StreamConfig) streamCapturer { return slow }
	defer func() { newCapturer = orig }()

	if _, ok := s.restartCapture(); ok {
		t.Fatal("restart must report failure when the session closed during Start")
	}
	if slow.stops.Load() != 1 {
		t.Fatalf("new capturer stopped %d times, want 1", slow.stops.Load())
	}
	if s.cap != nil {
		t.Fatal("closed session must not adopt the new capturer")
	}
}

type countingCapturer struct{ stops atomic.Int32 }

func (c *countingCapturer) Start(context.Context) (io.ReadCloser, error) {
	return io.NopCloser(emptyReader{}), nil
}
func (c *countingCapturer) Stop() { c.stops.Add(1) }

type flakyCapturer struct {
	failures int32
	starts   atomic.Int32
}

func (f *flakyCapturer) Start(context.Context) (io.ReadCloser, error) {
	if f.starts.Add(1) <= f.failures {
		return nil, errors.New("NVENC ocupado")
	}
	return io.NopCloser(emptyReader{}), nil
}
func (f *flakyCapturer) Stop() {}

// closingCapturer fecha a sessão durante o Start, simulando o usuário saindo
// enquanto o FFmpeg ainda inicializa.
type closingCapturer struct {
	session *Session
	stops   atomic.Int32
}

func (c *closingCapturer) Start(context.Context) (io.ReadCloser, error) {
	c.session.Close()
	return io.NopCloser(emptyReader{}), nil
}
func (c *closingCapturer) Stop() { c.stops.Add(1) }
