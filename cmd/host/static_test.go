package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCacheControlKeepsTizenFromCachingTheClient(t *testing.T) {
	h := cacheControl(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/client.html", nil))
	if got := rec.Header().Get("Cache-Control"); got != "no-store, no-cache, must-revalidate, max-age=0" {
		t.Fatalf("client.html Cache-Control = %q", got)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("pages must not be frameable")
	}
}

func TestCacheControlLetsPWAAssetsInstall(t *testing.T) {
	h := cacheControl(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	for path, ctype := range map[string]string{
		"/sw.js":                "application/javascript; charset=utf-8",
		"/manifest.webmanifest": "application/manifest+json; charset=utf-8",
		"/icons/icon-192.png":   "",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=300" {
			t.Errorf("%s Cache-Control = %q", path, got)
		}
		if ctype != "" && rec.Header().Get("Content-Type") != ctype {
			t.Errorf("%s Content-Type = %q, want %q", path, rec.Header().Get("Content-Type"), ctype)
		}
	}
}
