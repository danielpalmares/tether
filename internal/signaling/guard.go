package signaling

import (
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Guard protege o servidor HTTP do navegador como vetor de ataque.
//
// Modelo de ameaça: o host escuta em todas as interfaces (a TV precisa
// alcançá-lo) e o /ws entrega captura de tela + injeção de teclado e mouse.
// Com CheckOrigin liberado, QUALQUER página aberta num navegador — inclusive no
// próprio PC — podia abrir ws://localhost:8787/ws, negociar WebRTC, assistir à
// tela e digitar comandos (Cross-Site WebSocket Hijacking). O mesmo valia para
// POST /api/config.
//
// Duas checagens fecham isso sem mudar o fluxo da TV:
//   - Origin: o cliente legítimo é servido pelo próprio host, então sua origem é
//     um IP de LAN/loopback ou o nome desta máquina. Origem de site público é
//     recusada.
//   - Host: evita DNS rebinding (evil.com resolvendo para 192.168.x.x), em que a
//     origem e o Host batem entre si mas apontam para um domínio do atacante.
//
// Fora do escopo: um dispositivo malicioso na MESMA rede, que fala HTTP direto
// sem navegador. Isso exige pareamento/token (ver SECURITY.md).
type Guard struct {
	machine string // hostname da máquina, minúsculo
}

// NewGuard cria o guarda para esta máquina.
func NewGuard(machineHostname string) *Guard {
	return &Guard{machine: strings.ToLower(strings.TrimSpace(machineHostname))}
}

// Middleware aplica as checagens a todas as rotas e resolve o CORS: em vez de
// "Access-Control-Allow-Origin: *", reflete só origens já aprovadas. Isso
// mantém a descoberta de hosts (o cliente de um PC sonda o /api/info de outro)
// e bloqueia leitura cross-site por páginas da internet.
func (g *Guard) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.HostAllowed(r.Host) {
			g.reject(w, r, "host não permitido")
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" {
			if !g.OriginAllowed(origin) {
				g.reject(w, r, "origem não permitida")
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Add("Vary", "Origin")
		}
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			h := w.Header()
			h.Set("Access-Control-Allow-Methods", "GET, POST")
			h.Set("Access-Control-Allow-Headers", "Content-Type")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CheckOrigin é o predicado do websocket.Upgrader. O upgrade do WebSocket não
// passa por preflight de CORS, então esta é a ÚNICA barreira do /ws.
func (g *Guard) CheckOrigin(r *http.Request) bool {
	if !g.HostAllowed(r.Host) {
		return false
	}
	origin := r.Header.Get("Origin")
	// Sem Origin = cliente nativo (não navegador). Navegadores sempre enviam
	// Origin no upgrade de WebSocket.
	return origin == "" || g.OriginAllowed(origin)
}

// HostAllowed aceita IP literal (um navegador usando IP não está sob DNS
// rebinding), localhost e o nome desta máquina (com ou sem sufixo de DNS
// doméstico, ex. "dan-laptop.lan").
func (g *Guard) HostAllowed(hostport string) bool {
	host := hostOnly(hostport)
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	return g.isLocalName(host)
}

// OriginAllowed aceita origens http(s) cujo host seja loopback, endereço de
// rede local ou o nome desta máquina.
func (g *Guard) OriginAllowed(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); ip != nil {
		return isLocalIP(ip)
	}
	return g.isLocalName(host)
}

func (g *Guard) isLocalName(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if g.machine == "" {
		return false
	}
	if host == g.machine {
		return true
	}
	// Só sufixos de DNS doméstico. Aceitar qualquer domínio cujo primeiro rótulo
	// seja o nome da máquina deixaria passar "dan-laptop.evil.com", um subdomínio
	// que o atacante controla.
	for _, suffix := range localDNSSuffixes {
		if host == g.machine+suffix {
			return true
		}
	}
	return false
}

// localDNSSuffixes são os domínios que roteadores domésticos e o mDNS anexam ao
// nome da máquina.
var localDNSSuffixes = []string{".local", ".lan", ".home", ".home.arpa", ".localdomain", ".internal"}

func (g *Guard) reject(w http.ResponseWriter, r *http.Request, reason string) {
	log.Printf("[security] recusado %s %s de %s (host=%q origin=%q): %s",
		r.Method, r.URL.Path, r.RemoteAddr, r.Host, r.Header.Get("Origin"), reason)
	http.Error(w, reason, http.StatusForbidden)
}

// cgnat é 100.64.0.0/10 (RFC 6598): não roteável na internet e usado por VPNs
// de malha como Tailscale.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func isLocalIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip)
}

func hostOnly(hostport string) string {
	hostport = strings.TrimSpace(hostport)
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return strings.ToLower(h)
	}
	return strings.ToLower(strings.Trim(hostport, "[]"))
}
