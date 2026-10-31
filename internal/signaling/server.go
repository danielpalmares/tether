package signaling

import (
	"encoding/json"
	"log"
	"mime"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
	pionwebrtc "github.com/pion/webrtc/v4"

	"tether/internal/config"
	"tether/internal/input"
	"tether/internal/webrtc"
)

const (
	// maxSignalMessage limita uma mensagem do WebSocket de signaling. Uma offer
	// SDP real tem poucos KB; sem teto, o gorilla aceita mensagens de qualquer
	// tamanho e um cliente pode esgotar a memória do host.
	maxSignalMessage = 256 << 10
	// maxConfigBody limita o corpo do POST /api/config (um JSON de ~200 bytes).
	maxConfigBody = 16 << 10
)

// Server mantém o estado do host: a config corrente e a sessão ativa.
type Server struct {
	mu      sync.Mutex
	cfg     config.StreamConfig
	cfgPath string
	active  *webrtc.Session
	hostNm  string
	version string
	lanAddr string

	guard    *Guard
	upgrader websocket.Upgrader
}

// NewServer carrega a config persistida e prepara o servidor.
func NewServer(hostName, version string) *Server {
	return newServer(hostName, version, config.Path())
}

func newServer(hostName, version, cfgPath string) *Server {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		// arquivo ausente/inválido no primeiro boot: usa o default e tenta
		// persistir já, para a próxima execução carregar do disco.
		cfg = config.Default().Normalize()
		if saveErr := config.Save(cfgPath, cfg); saveErr != nil {
			log.Printf("[config] não foi possível criar %s: %v", cfgPath, saveErr)
		} else {
			log.Printf("[config] criado %s com perfil padrão", cfgPath)
		}
	} else {
		log.Printf("[config] carregada de %s: %dx%d@%dfps %dkbps", cfgPath, cfg.Width, cfg.Height, cfg.FPS, cfg.Bitrate)
	}

	guard := NewGuard(hostName)
	return &Server{
		cfg:      cfg,
		cfgPath:  cfgPath,
		hostNm:   hostName,
		version:  version,
		guard:    guard,
		upgrader: websocket.Upgrader{CheckOrigin: guard.CheckOrigin},
	}
}

// Routes monta o roteamento completo do host, com o Guard na frente de tudo
// (estáticos inclusive: sem ele, uma página de rebinding leria o client.html).
func (s *Server) Routes(static http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", static)
	mux.HandleFunc("/api/info", s.HandleInfo)
	mux.HandleFunc("/api/config", s.HandleConfig)
	// Painel único (no cliente): opções, saúde do host e teste de banda da LAN.
	mux.HandleFunc("/api/options", s.HandleOptions)
	mux.HandleFunc("/api/stats", s.HandleStats)
	mux.HandleFunc("/api/bandwidth", s.HandleBandwidth)
	mux.HandleFunc("/api/bandwidth/up", s.HandleBandwidthUp)
	mux.HandleFunc("/api/recommend", s.HandleRecommend)
	mux.HandleFunc("/ws", s.HandleSignal)
	return s.guard.Middleware(mux)
}

// SetLANAddress informa o IP pelo qual a TV alcança este host, para o painel
// exibir o endereço certo (ver netutil.LANAddress: a rota padrão pode ser a VPN).
func (s *Server) SetLANAddress(ip string) {
	s.mu.Lock()
	s.lanAddr = ip
	s.mu.Unlock()
}

// Shutdown encerra a sessão ativa. Chamado no desligamento do host para soltar
// o controle virtual do ViGEm e matar os processos FFmpeg filhos.
func (s *Server) Shutdown() {
	s.mu.Lock()
	active := s.active
	s.active = nil
	s.mu.Unlock()
	if active != nil {
		active.Close()
	}
}

type wsMsg struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// HandleSignal é o endpoint WebSocket de signaling do client.
func (s *Server) HandleSignal(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		// O Upgrader já respondeu (403 para origem recusada).
		log.Printf("[signal] upgrade recusado de %s: %v", r.RemoteAddr, err)
		return
	}
	defer conn.Close()
	conn.SetReadLimit(maxSignalMessage)

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg wsMsg
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}

		switch msg.Type {
		case "offer":
			log.Println("[signal] offer recebida do client")
			var offer pionwebrtc.SessionDescription
			if err := json.Unmarshal(msg.Data, &offer); err != nil {
				log.Printf("[signal] erro ao ler offer: %v", err)
				continue
			}
			s.handleOffer(conn, offer)
		}
	}
}

func (s *Server) handleOffer(conn *websocket.Conn, offer pionwebrtc.SessionDescription) {
	s.mu.Lock()
	old := s.active
	s.active = nil
	cfg := s.cfg
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}

	injector, err := input.NewInjector()
	if err != nil {
		log.Printf("[signal] injector: %v", err)
		return
	}

	var sess *webrtc.Session
	sess, err = webrtc.NewSession(cfg, injector, func() {
		_ = injector.Close()
		s.clearActive(sess)
	})
	if err != nil {
		// Sem sessão não há onClose para soltar o controle virtual: fecha aqui,
		// senão o Xbox 360 do ViGEm fica "plugado" no Windows até o host sair.
		_ = injector.Close()
		log.Printf("[signal] nova sessão: %v", err)
		return
	}

	s.mu.Lock()
	s.active = sess
	s.mu.Unlock()

	answer, err := sess.HandleOffer(offer)
	if err != nil {
		log.Printf("[signal] handle offer: %v", err)
		sess.Close()
		return
	}

	data, err := json.Marshal(answer)
	if err != nil {
		log.Printf("[signal] serializar answer: %v", err)
		sess.Close()
		return
	}
	if err := conn.WriteJSON(wsMsg{Type: "answer", Data: data}); err != nil {
		log.Printf("[signal] enviar answer: %v", err)
	}
}

func (s *Server) clearActive(sess *webrtc.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == sess {
		s.active = nil
	}
}

// HandleConfig expõe GET/POST da config de streaming (usado pelo painel).
func (s *Server) HandleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.mu.Lock()
		cfg := s.cfg
		s.mu.Unlock()
		writeJSON(w, cfg)
	case http.MethodPost:
		// Exigir JSON força o preflight de CORS em qualquer POST cross-origin: um
		// formulário ou fetch "simples" (text/plain) de outra página não chega
		// mais ao handler. Defesa em profundidade sobre o Guard.
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			http.Error(w, "Content-Type deve ser application/json", http.StatusUnsupportedMediaType)
			return
		}
		var c config.StreamConfig
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConfigBody)).Decode(&c); err != nil {
			http.Error(w, "config inválida", http.StatusBadRequest)
			return
		}
		c = c.Normalize()
		s.mu.Lock()
		active := s.active
		s.active = nil
		s.cfg = c
		path := s.cfgPath
		s.mu.Unlock()

		// persiste no disco para sobreviver a reinícios/rebuilds do host
		if err := config.Save(path, c); err != nil {
			log.Printf("[config] falha ao salvar em %s: %v", path, err)
		}

		if active != nil {
			log.Printf("[config] alterada para %dx%d@%dfps %dkbps; reiniciando live ativa", c.Width, c.Height, c.FPS, c.Bitrate)
			active.Close()
		} else {
			log.Printf("[config] alterada para %dx%d@%dfps %dkbps", c.Width, c.Height, c.FPS, c.Bitrate)
		}
		writeJSON(w, c)
	default:
		http.Error(w, "método não permitido", http.StatusMethodNotAllowed)
	}
}

// HandleInfo devolve metadados do host (nome, status) para descoberta do client.
func (s *Server) HandleInfo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	streaming := s.active != nil
	lan := s.lanAddr
	s.mu.Unlock()

	writeJSON(w, map[string]any{
		"app":       "Tether",
		"host":      s.hostNm,
		"version":   s.version,
		"streaming": streaming,
		// lan é o endereço que a TV deve usar; o painel do PC roda em localhost
		// e não tem como descobrir isso sozinho.
		"lan": lan,
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("[http] resposta JSON: %v", err)
	}
}
