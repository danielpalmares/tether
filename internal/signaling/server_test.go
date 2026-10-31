package signaling

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"tether/internal/config"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	return newServer("dan-laptop", "test", path), path
}

func TestConfigPostRequiresJSONContentType(t *testing.T) {
	s, _ := newTestServer(t)
	// text/plain é um "simple request": sem preflight, qualquer página poderia
	// enviá-lo. Tem de ser recusado mesmo com corpo válido.
	req := httptest.NewRequest(http.MethodPost, "/api/config", strings.NewReader(`{"width":1280,"height":720}`))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	s.HandleConfig(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("code = %d, want 415", rec.Code)
	}
}

func TestConfigPostNormalizesAndPersists(t *testing.T) {
	s, path := newTestServer(t)
	body := `{"width":3840,"height":2160,"fps":144,"bitrate":999999999,"codec":"h264_nvenc","display":-3}`
	req := httptest.NewRequest(http.MethodPost, "/api/config", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	rec := httptest.NewRecorder()
	s.HandleConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body)
	}

	var got config.StreamConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.FPS != 60 || got.Bitrate != config.MaxBitrateKbps || got.Display != 0 {
		t.Fatalf("config not normalized: %+v", got)
	}

	saved, err := config.Load(path)
	if err != nil {
		t.Fatalf("config not persisted: %v", err)
	}
	if saved.Width != 3840 || saved.Bitrate != config.MaxBitrateKbps {
		t.Fatalf("persisted config = %+v", saved)
	}
}

func TestConfigPostRejectsOversizedBody(t *testing.T) {
	s, _ := newTestServer(t)
	body := `{"width":1920,"pad":"` + strings.Repeat("x", maxConfigBody) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/config", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.HandleConfig(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
}

func TestRecommendRejectsNaN(t *testing.T) {
	s, _ := newTestServer(t)
	for _, q := range []string{"NaN", "Inf", "-1", "abc", ""} {
		rec := httptest.NewRecorder()
		s.HandleRecommend(rec, httptest.NewRequest(http.MethodGet, "/api/recommend?mbps="+q, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("mbps=%q: code = %d, want 400", q, rec.Code)
		}
	}
}

func TestInfoReportsVersion(t *testing.T) {
	s, _ := newTestServer(t)
	rec := httptest.NewRecorder()
	s.HandleInfo(rec, httptest.NewRequest(http.MethodGet, "/api/info", nil))
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info["app"] != "Tether" || info["version"] != "test" {
		t.Fatalf("info = %v", info)
	}
}
