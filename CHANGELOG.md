# Changelog

Formato baseado em [Keep a Changelog](https://keepachangelog.com/pt-BR/1.1.0/);
versões seguem [SemVer](https://semver.org/lang/pt-BR/).

## [Não lançado] — 1.2.0

### Segurança
- **Crítico:** o WebSocket `/ws` aceitava qualquer origem. Qualquer página aberta
  num navegador da rede, inclusive no próprio PC, podia negociar WebRTC, ver a
  tela e digitar no host. Agora `Origin` e `Host` são validados em todas as rotas
  (bloqueia sequestro de WebSocket, DNS rebinding e CSRF). Ver `SECURITY.md`.
- 18 vulnerabilidades conhecidas corrigidas: `gorilla/websocket` 1.5.3,
  `pion/dtls` 3.1.4, `pion/stun` 3.1.5 e toolchain `go1.26.10` (15 avisos da
  biblioteca padrão). `govulncheck`: 0.
- `ViGEmClient.dll` carregada só por caminho absoluto (fim do DLL planting via
  diretório corrente e do `SetDllDirectory`).
- XSS no cliente: nomes de host descobertos na rede eram inseridos como HTML.
- Timeouts e limites no servidor HTTP, no signaling e no corpo da config.

### Corrigido
- **Detecção de encoder:** o FFmpeg "full" lista `h264_nvenc` em qualquer PC; a
  detecção escolhia NVENC em máquinas AMD/Intel → tela preta. Agora codifica um
  frame de teste.
- **FFmpeg fora do PATH** (console aberto antes da instalação) deixava a TV em
  tela preta: o host procura o binário nas pastas do winget e do launcher.
- Processos FFmpeg não eram recolhidos (`Wait`) e vazavam a cada reinício de
  captura.
- Falha no pré-aquecimento da captura deixava a sessão sem vídeo para sempre;
  agora o supervisor tenta de novo.
- Corridas de dados em `Session` (`audioOn`, `audioCap`, `onClose`); `Close`
  concorrente soltava o controle virtual mais de uma vez ou nenhuma.
- FFmpeg de captura/áudio que terminava de subir depois do `Close` ficava órfão.
- `PeerConnection` vazava quando a criação da sessão falhava; espera do ICE
  gathering sem teto.
- `launch.ps1` não fazia parse no Windows PowerShell 5.1 (UTF-8 sem BOM).
- `/api/recommend?mbps=NaN` quebrava a resposta JSON.
- Configs salvas com `h264_amf`/`h264_qsv` (sem suporte na captura) agora caem
  na detecção automática.

### Desempenho
- Varredura de SPS/PPS por frame: de 213 µs para 9,7 µs num P-frame 4K, sem
  alocações (`BenchmarkParameterSetScan4KPFrame`).

### Alterado
- Executável com VERSIONINFO, manifest e ícone (mitiga falso positivo do
  Defender). Navegador e Big Picture abertos via `ShellExecute`.
- Ctrl+C / fechar o console encerra a sessão de forma limpa.
- `/api/info` e o banner informam a versão do build.
- Bitrate limitado a 1–150 Mbps e índice de monitor a 0–7.
- `TETHER_CODEC=nvenc|x264` força o encoder; `TETHER_FFMPEG` aponta o binário.

### Interno
- `internal/webrtc/session.go` (1.190 linhas) dividido por responsabilidade;
  novos pacotes `internal/ffmpeg`, `internal/netutil`, `internal/platform`.
- Código morto removido; `staticcheck` limpo.
- Testes novos: segurança HTTP/WS, ciclo de vida da sessão, input, H.264,
  resolução do FFmpeg, detecção de encoder, IP da LAN, headers de cache.
- `scripts/build.ps1` (build de release) e `scripts/check-client.js`
  (sintaxe compatível com a TV).

## [1.1.0] — 2026-06-08
- Modo **H.264 · Universal CPU (libx264)** para AMD/Intel.
- Landing atualizada; instalação one-line documentada na release.

## [1.0.0] — 2026-06-07
- Primeira versão pública: host Windows (ddagrab + NVENC, WASAPI, ViGEm),
  cliente no navegador (WebRTC + Gamepad API), PWA, launcher e instalador.
