package signaling

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestGuardOriginMatrix(t *testing.T) {
	g := NewGuard("Dan-Laptop")
	for origin, want := range map[string]bool{
		"http://192.168.29.16:8787":  true,  // cliente servido pelo host na LAN
		"http://10.0.0.5:8787":       true,  // outra faixa privada
		"http://127.0.0.1:8787":      true,  // painel local
		"http://localhost:8787":      true,  // painel local
		"http://dan-laptop:8787":     true,  // nome da máquina
		"http://dan-laptop.lan:8787": true,  // nome com sufixo de DNS local
		"http://100.101.1.2:8787":    true,  // Tailscale (CGNAT)
		"https://evil.example":       false, // site público
		"http://8.8.8.8":             false, // IP público
		"http://dan-laptop.evil.com": false, // subdomínio controlado pelo atacante
		"http://dan-laptop.local":    true,  // mDNS
		"http://other-pc:8787":       false, // nome de outra máquina
		"null":                       false, // file:// ou sandbox
		"chrome-extension://abc":     false,
	} {
		if got := g.OriginAllowed(origin); got != want {
			t.Errorf("OriginAllowed(%q) = %v, want %v", origin, got, want)
		}
	}
}

func TestGuardHostBlocksDNSRebinding(t *testing.T) {
	g := NewGuard("dan-laptop")
	for host, want := range map[string]bool{
		"192.168.29.16:8787": true,
		"[::1]:8787":         true,
		"localhost:8787":     true,
		"dan-laptop:8787":    true,
		"evil.example:8787":  false, // rebinding: domínio do atacante apontando para a LAN
		"":                   false,
	} {
		if got := g.HostAllowed(host); got != want {
			t.Errorf("HostAllowed(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestMiddlewareRejectsForeignOriginAndReflectsLANOrigin(t *testing.T) {
	g := NewGuard("dan-laptop")
	called := false
	h := g.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))

	req := httptest.NewRequest(http.MethodPost, "http://192.168.29.16:8787/api/config", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || called {
		t.Fatalf("foreign origin: code=%d called=%v, want 403 and handler skipped", rec.Code, called)
	}

	req = httptest.NewRequest(http.MethodGet, "http://192.168.29.10:8787/api/info", nil)
	req.Header.Set("Origin", "http://192.168.29.16:8787")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !called {
		t.Fatalf("LAN origin should reach the handler")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://192.168.29.16:8787" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want the reflected LAN origin", got)
	}
}

func TestMiddlewareAnswersPreflight(t *testing.T) {
	g := NewGuard("dan-laptop")
	h := g.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("preflight must not reach the handler")
	}))
	req := httptest.NewRequest(http.MethodOptions, "http://192.168.29.10:8787/api/config", nil)
	req.Header.Set("Origin", "http://192.168.29.16:8787")
	req.Header.Set("Access-Control-Request-Method", "POST")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight code = %d, want 204", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Content-Type") {
		t.Fatalf("preflight must allow Content-Type for the JSON config POST")
	}
}

// Regressão do CSWSH: antes, CheckOrigin devolvia sempre true e qualquer site
// aberto no PC podia abrir o /ws e controlar a máquina.
func TestSignalWebSocketRejectsForeignOrigin(t *testing.T) {
	s := newServer("dan-laptop", "test", t.TempDir()+"/config.json")
	ts := httptest.NewServer(s.Routes(http.NotFoundHandler()))
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"

	_, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"https://evil.example"}})
	if err == nil {
		t.Fatalf("foreign origin must not upgrade")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin: resp=%v, want 403", resp)
	}

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"http://127.0.0.1:8787"}})
	if err != nil {
		t.Fatalf("local origin should upgrade: %v", err)
	}
	_ = conn.Close()
}
