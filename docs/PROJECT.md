# Tether — Documentação do Projeto

> Streaming de jogos em **baixa latência** na rede local (LAN). Host em Windows
> (captura + encode H.264 por NVENC ou libx264), client em navegador (foco: TV
> Samsung Tizen 6.5+ e celular). Transporte WebRTC. Estado atual: **v1 de teste**.

---

## 1. Arquitetura

```
┌───────────────────────────── HOST (Windows) ──────────────────────────────┐
│                                                                            │
│  ddagrab (DXGI) ──► H.264 encoder ─► Annex-B ─► pumpVideo ─► WebRTC track   │
│  WASAPI loopback ─► Opus (FFmpeg) ─────────► pumpAudio ──► WebRTC track     │
│                                                                            │
│  HTTP/WS signaling (porta 8787)  ·  painel host.html  ·  client.html (PWA) │
│  DataChannel "input" ◄── teclado/mouse/gamepad do client                   │
└────────────────────────────────────────────────────────────────────────────┘
```

### Componentes (Go)
| Pacote | Papel |
|---|---|
| `cmd/host` | entrypoint, `http.Server` com timeouts, desligamento limpo, headers de cache/segurança (`static.go`), embed do `web/` |
| `internal/signaling` | rotas (`Routes`), **`Guard`** (Origin/Host/CORS), WebSocket de offer/answer, config, painel (opções, stats, teste de banda) |
| `internal/config` | `StreamConfig` (normalização e limites), presets, perfis de latência, **`Tuning()`**, detecção de encoder por encode de teste |
| `internal/capture` | comando FFmpeg ddagrab→NVENC/libx264 (D3D11 direto, fallback CPU), sonda de monitores |
| `internal/ffmpeg` | resolve o binário (`TETHER_FFMPEG`, PATH, pasta do exe, winget, launcher) |
| `internal/webrtc` | `session.go` (ciclo de vida), `media.go` (codecs/SDP), `video_pump.go` (supervisor, pacer, gate de keyframe), `audio_pump.go`, `input_channel.go`, `h264.go` |
| `internal/audio` | WASAPI loopback → PCM → FFmpeg Opus/RTP local; DirectShow como fallback |
| `internal/input` | ViGEm (Xbox 360 virtual, DLL carregada por caminho absoluto) / SendInput |
| `internal/netutil` | IP da LAN, ignorando VPN e adaptadores virtuais |
| `internal/platform` | abre URLs/protocolos via `ShellExecute` |
| `internal/gpu` | diagnóstico núcleo vs encoder via `nvidia-smi` |
| `internal/steam` | abre o Big Picture ao conectar |

### Fluxo de uma sessão
1. O client abre `ws://host:8787/ws` (o Guard valida Origin/Host) e envia a offer SDP.
2. `signaling.handleOffer` fecha a sessão anterior, cria o injetor e chama `webrtc.NewSession`.
3. `NewSession` monta a API do Pion com **um único codec H.264**, adiciona as tracks
   (`tether-video`/`tether-audio` em streams separados) e **pré-aquece a captura**.
4. `HandleOffer` responde com a answer completa (non-trickle, ICE com teto de 10s).
5. Ao conectar: Big Picture abre e, se a offer tinha `m=audio`, o áudio sobe.
6. `superviseVideo` mantém o FFmpeg vivo (reinicia com backoff se o ddagrab morrer,
   inclusive quando o pré-aquecimento falhou).
7. `Close` é idempotente: para captura e áudio (Kill + Wait), fecha o PeerConnection
   e solta o controle virtual uma única vez.

### Client (`cmd/host/web/`)
- `client.html` — app do jogador (TV/celular): descoberta, controle, streaming, PWA.
- `host.html` — painel de configuração no PC host.
- `style.css`, `manifest.webmanifest`, `sw.js`, `icons/`.

---

## 2. Algoritmo de tuning adaptativo (`internal/config/tuning.go`)

**Princípio (inspirado no Steam Link):** os parâmetros do encoder e do
transporte são **derivados de `bitrate × resolução × fps`**, nunca constantes.
Fonte única de verdade: `StreamConfig.Tuning() TuningProfile`.

| Parâmetro | Regra | Porquê |
|---|---|---|
| **GOP** | `GOPSeconds` do perfil de latência (2s) × fps | o keyframe é o único ponto de entrada: o GOP limita a tela preta ao conectar/recuperar. Com VBR o IDR deixou de ser um pico caro. |
| **Rate control** | VBR com `-maxrate == -b:v` | CBR enchia 89% da banda com NAL de filler (tipo 12). |
| **VBV** | ms de bitrate: 1080p=30, 2K=55, 4K=75 (x264: 20) | janela temporal p/ o rate control achatar o IDR em vez de despejá-lo em lote. Frame maior → janela maior. |
| **surfaces** | por megapixels: 8 / 10 / 12 | buffers de trabalho do NVENC (sem reordenação com `-bf 0 -delay 0`); 3 surfaces deixavam 13% dos frames fora da cadência, 8 → 10%. |
| **spatial-aq / temporal-aq** | ligados | redistribui bits dentro e entre frames → achata picos de tamanho. |
| **FrameQueueDepth** | `QueueMillis` do perfil (ultra 35 / equilibrado 40 / suave 50 ms) × fps, piso 2 | fila curta: cada frame parado custa ~16,7ms de lag. |
| **PacerMaxHold** | `PacerHoldPercent` do perfil (0/50/100%) × escala da resolução (1080p ×1, 2K ×1,5, 4K ×2) | teto de espera do pacer; frame grande chega mais irregular. O perfil ultra fica sempre em 0. |

### Pacer de vídeo (`internal/webrtc/video_pump.go`, `writeVideoFrames`)
- **Regra de ouro:** o pacer só **apara frames adiantados** (até `PacerMaxHold`).
  NUNCA impõe cadência fixa.
- Frame atrasado ou em rajada (`backlog>0`) → envia imediato e realinha o relógio.
- Garante latência adicionada **< 1 frame**, sem o lag de backlog.

> ⚠️ **Não repetir erros já cometidos** (vide histórico abaixo): impor cadência
> fixa no pacer, ou fila grande (250ms), PIORARAM o engasgo. A fila real raramente
> passa de 2-4 frames.

---

## 3. Decisões críticas de compatibilidade (TV Samsung Tizen)

Documentadas em detalhe na memória do agente; resumo:

1. **Codec H264 único forçado** com `SetCodecPreferences` antes do `CreateAnswer`.
   Sem isso o Pion ecoa perfis 720p na answer e a TV configura o decoder errado → congela.
2. **`profile-level-id` dinâmico** por resolução (`42c02a`/`42c033`/`42c034`),
   com `profile-iop 0xc0` casando os constraint flags reais do SPS H.264 Baseline.
3. **Baseline profile** (sem CABAC/B-frames): denominador comum de decoders de TV.
4. **playout-delay extension** com `max=1` (não 0): a Tizen interpreta `max=0`
   como "sem limite" e infla o jitter buffer p/ ~160ms.
5. **`jitterBufferTarget` em ms** (não segundos) no client.
6. **Re-pacing do áudio** a 20ms no host: o muxer RTP do FFmpeg emite Opus em
   rajada (gap ~90ms) que arrasta o vídeo via lip-sync.
7. **`Cache-Control: no-store`** no HTML/CSS/JS: a Tizen cacheia agressivo e
   ignora fixes do front sem isso.

---

## 4. UX do client

- **Descoberta automática**: varre a sub-rede (`/api/info`), com banner de status
  visual em 3 estados — `procurando` (pulsa) → `✓ encontrado/vinculado` → `● CONECTADO`.
- **Acessibilidade por controle**: na tela de setup, D-pad/stick movem o foco
  entre campos/botões com auto-scroll; A/Start ativam. Realce `gp-focus`.
- **Fullscreen preservado no reconnect**: ao salvar config a stream reinicia sem
  sair do fullscreen (reentrar exigiria novo gesto do usuário).
- **Cursor auto-hide** durante o streaming; **pointer lock** para mouse relativo.

---

## 5. PWA (instalável)

- `manifest.webmanifest` — `display: fullscreen`, ícones 192/512/maskable, tema escuro.
- `sw.js` — app shell offline-first; **nunca** cacheia `/api/*` nem `/ws`.
- Ícones gerados em `icons/` (anel acid + elo ciano).
- `main.go` serve assets PWA com cache curto (300s) e MIME correto; resto fica `no-store`.
- Instalar: abrir `http://IP:8787/client.html` na TV/celular → "Adicionar à tela inicial".

> ⚠️ Service worker exige contexto seguro (https **ou** localhost). Em HTTP LAN,
> alguns firmwares de TV aceitam; outros não registram o SW (o app funciona, só
> não instala offline). Avaliar HTTPS local (cert auto-assinado) se for requisito.

---

## 6. Problemas conhecidos

| # | Sintoma | Status / hipótese |
|---|---|---|
| P1 | **2K/4K ainda sem leveza visível** | tuning ajustado não resolveu na percepção. Provável limite do decoder/painel da TV ou pico de `writeMax` na escrita RTP (não mais o encoder). |
| P2 | **Stats mostram 1080p em 4K** | o HUD exibe `inbound-rtp.frameWidth/Height` (real). Indica que a **TV decodifica/escala em 1080p** de fato, não bug do client. Confirmar capacidade de decode 4K do firmware. |
| P3 | `writeMax` pico isolado ~610ms em 4K | raro; provável renegociação/reattach de stream. |
| P4 | 4K 50Mbps trava | config extrema; aceito como limite atual. |
| P5 | **Sem pareamento** | qualquer aparelho na mesma LAN pode abrir sessão (páginas web e DNS rebinding já são bloqueados). Ver `SECURITY.md`. |
| P6 | **Falso positivo do Defender** | `Trojan:Win32/Bearfoos.A!ml`; mitigado com VERSIONINFO/ShellExecute; resolver de vez com assinatura de código. |
| P7 | **Sem fallback x264 em runtime** | se o NVENC passou no teste de boot mas falhar ao iniciar a captura (sessões NVENC esgotadas), o supervisor tenta de novo com NVENC, não com libx264. |

---

## 7. Próximos passos

### Curto prazo (pós-v1)
1. **Diagnóstico de resolução (P2)**: o client buscar `/api/config` e exibir no
   HUD **"alvo AxB · decode CxD"** — distingue "host envia 4K / TV escala 1080p"
   de "host envia 1080p". Confirma se o gargalo é o decoder da TV.
2. **Investigar `writeMax` (P1/P3)**: profilar `WriteSample` —
   packetização de keyframe grande? lock em `writePacketToBindings`? backpressure SRTP?
3. **mDNS / descoberta automática** real (hoje é varredura de sub-rede).

### Médio prazo
4. **Presets estilo Steam Link** no painel (Suave/Equilibrado/Rápido) como
   multiplicador sobre o `TuningProfile`.
5. **HEVC / AV1** se o decoder da TV suportar (melhor qualidade/bitrate).
6. **HTTPS local** (cert auto-assinado) p/ habilitar SW em todos os firmwares.
7. **Adaptação dinâmica de bitrate** por feedback de `packetsLost`/`nack` (REMB/TWCC).

### Longo prazo
8. Suporte a múltiplos clients / seleção de monitor melhorada.
9. Telemetria de latência fim-a-fim (glass-to-glass).

---

## 8. Build & Run

> **Instalação para usuário final e empacotamento de release:** ver
> [`docs/INSTALL.md`](INSTALL.md) — inclui o instalador one-line, distribuição
> do `.exe`, assinatura de código e passos para a landing page.

### Launcher automatizado (recomendado para o usuário final) — `launch.ps1`
Valida e instala as dependências do sistema, depois sobe o host:
```powershell
powershell -ExecutionPolicy Bypass -File .\launch.ps1
```
O que ele faz:
- **FFmpeg**: usa `winget` (Gyan.FFmpeg); se não houver, baixa o build de
  gyan.dev (.7z), extrai para `%LOCALAPPDATA%\Tether\ffmpeg` e adiciona ao PATH
  do usuário. (precisa de 7-Zip; instala via winget se faltar).
- **ViGEmBus**: se o driver não estiver presente, roda `libs/ViGEmBus_*.exe`
  com elevação UAC (gamepad virtual). Sem ele, o vídeo funciona; só o gamepad fica off.
- **GPU**: só aviso. O encoder é detectado no boot por um encode de teste
  (NVENC se funcionar, senão libx264).
- **Binário**: usa `tether-host.exe` se existir; senão compila (precisa de Go). Se o
  exe sumiu por quarentena do Defender, o launcher avisa e mostra como liberar.
- Flags: `-SkipChecks` (pula validação), `-Reinstall` (força reinstalar FFmpeg).
- Arquivo em UTF-8 **com BOM**: sem ele o Windows PowerShell 5.1 lê como ANSI e o
  travessão vira aspas, quebrando o parse.

> Distribuição: `scripts/build.ps1` e empacotar o exe junto de `launch.ps1` +
> `libs/` (ViGEmBus) + `ViGEmClient.dll`. O usuário final só roda o launcher.

### Build manual (dev)
```powershell
.\scripts\build.ps1                      # release: check do cliente, vet, testes, VERSIONINFO, -trimpath
go build -mod=vendor -trimpath -o tether-host.exe ./cmd/host
./tether-host.exe                        # sobe na porta 8787, abre o painel
go test ./...                            # testes unitários
node scripts/check-client.js             # client.html compatível com o Chromium 76 da TV
```

- Painel host: `http://localhost:8787/host.html`
- Client LAN: `http://<IP-do-host>:8787/client.html`

### Variáveis de ambiente
| Variável | Efeito |
|---|---|
| `TETHER_FFMPEG` | caminho do binário do FFmpeg |
| `TETHER_CODEC` | força o encoder: `nvenc` ou `x264` (pula a detecção) |
| `TETHER_FFMPEG_PIPELINE` | `d3d11` (só direto), `cpu` (só hwdownload), `auto` (padrão: direto com fallback) |
| `TETHER_VIDEO_NACK` | `0` desliga NACK/PLI do vídeo |
| `TETHER_AUDIO_BACKEND` | `dshow` força DirectShow no lugar do WASAPI |
| `TETHER_AUDIO_DEVICE` | nome do dispositivo DirectShow |
| `TETHER_VIGEM_DLL` / `TETHER_VIGEM_DIR` | localização do `ViGEmClient.dll` |

### PWA no client
O botão de instalar foi removido: Chrome/Edge/Tizen só instalam PWA via HTTPS.
O manifest e o service worker continuam no lugar para quando o host servir HTTPS.
