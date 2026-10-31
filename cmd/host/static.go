package main

import (
	"net/http"
	"strings"
)

// cacheControl aplica no-store ao HTML/CSS/JS e um cache curto aos assets PWA.
//
// A TV Samsung Tizen cacheia HTML/JS de forma agressiva. Sem no-store, mudanças
// no client.html (jitter buffer, playout-delay) não chegam ao firmware — ele
// segue rodando a versão antiga, o que mascara qualquer correção aplicada no
// front. EXCEÇÃO: os assets PWA (manifest, service worker, ícones) precisam de
// cache curto — não no-store — senão o navegador não instala/registra o app.
func cacheControl(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if isPWAAsset(r.URL.Path) {
			// cache curto: permite instalação, mas atualiza rápido em LAN.
			h.Set("Cache-Control", "public, max-age=300")
			if strings.HasSuffix(r.URL.Path, ".js") {
				h.Set("Content-Type", "application/javascript; charset=utf-8")
			} else if strings.HasSuffix(r.URL.Path, ".webmanifest") {
				h.Set("Content-Type", "application/manifest+json; charset=utf-8")
			}
		} else {
			h.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
			h.Set("Pragma", "no-cache")
			h.Set("Expires", "0")
		}
		// O cliente não carrega nada de terceiros; nosniff e o bloqueio de
		// framing impedem que outra página embuta o painel e induza cliques
		// (clickjacking no botão de aplicar config, por exemplo).
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func isPWAAsset(path string) bool {
	return path == "/sw.js" ||
		path == "/manifest.webmanifest" ||
		strings.HasPrefix(path, "/icons/")
}
