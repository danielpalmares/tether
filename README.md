# Tether · Transmissão Steam para navegador (LAN)

[![Site](https://img.shields.io/badge/site-tether-b6ff3a)](https://tether-lan.netlify.app)
[![Release](https://img.shields.io/github/v/release/danielpalmares/tether?color=2ad4ff)](https://github.com/danielpalmares/tether/releases/latest)
[![License: AGPL v3](https://img.shields.io/badge/license-AGPL--3.0-blue.svg)](LICENSE)
![Platform](https://img.shields.io/badge/host-Windows%2010%2F11-informational)

Streaming de jogos pela rede local com **app host nativo** (Go) e **client 100% no navegador** (WebRTC + Gamepad API). O host abre o **Steam Big Picture** automaticamente quando um client conecta, transmite a tela com baixa latência e recebe o input do controle Xbox de volta.

> **O seu PC na TV da sala. Um clique e jogou.** Sem nuvem, sem mensalidade.
> Conheça o projeto em **[tether-lan.netlify.app](https://tether-lan.netlify.app)**.

## Instalação rápida (host)

Abra o **PowerShell** e cole — baixa o app, instala FFmpeg + ViGEmBus e cria os atalhos:

```powershell
irm https://raw.githubusercontent.com/danielpalmares/tether/main/install.ps1 | iex
```

Depois abra o endereço LAN exibido (ex.: `http://192.168.0.10:8787/client.html`) no
navegador da TV/celular e aperte **iniciar streaming**. Detalhes em
[docs/INSTALL.md](docs/INSTALL.md).

```
HOST (Go, nativo)                          CLIENT (browser puro)
 ├─ serve painel web (localhost:8787)       ├─ abre client.html
 ├─ captura tela (DXGI/ddagrab)             ├─ recebe vídeo H.264 (WebRTC)
 ├─ encode H.264 (NVENC/libx264)       ───► ├─ lê controle (Gamepad API)
 ├─ servidor WebRTC (Pion)             ◄─── └─ envia input @60Hz (data channel)
 └─ injeta input (ViGEmBus → Xbox 360 virtual)
```

## Requisitos (host)

- **Windows 10/11**
- **GPU NVIDIA** para NVENC; em AMD/Intel o host detecta sozinho e usa **libx264 (CPU)**
- **FFmpeg** com `ddagrab` e `h264_nvenc` ou `libx264` (builds gyan.dev/BtbN têm). O host
  procura no PATH, ao lado do executável e nas pastas do winget/launcher; `TETHER_FFMPEG`
  aponta um binário específico.
- **ViGEmBus** instalado: https://github.com/ViGEm/ViGEmBus/releases
- **Go 1.24+** (para compilar; o `go.mod` baixa a toolchain corrigida automaticamente)
- **Steam** instalado e logado

## Requisitos (client)

- Qualquer navegador moderno (Chrome/Edge recomendados) na **mesma rede**
- Controle Xbox conectado

## Build

```powershell
# release: valida o cliente, roda vet + testes, gera VERSIONINFO e compila
.\scripts\build.ps1

# rápido (dev): vendor/ incluso, não precisa baixar módulos
go build -mod=vendor -trimpath -o tether-host.exe ./cmd/host
go test ./...
node scripts/check-client.js   # o client.html precisa rodar no Chromium 76 da TV
```

> O `rsrc_windows_amd64.syso` versionado em `cmd/host` embute VERSIONINFO,
> manifest e ícone em qualquer `go build`. Para regenerar:
> `go-winres make --arch amd64 --in cmd/host/winres/winres.json` (dentro de `cmd/host`).

## Segurança

O host controla o PC (tela + teclado/mouse/gamepad). Origem e Host são
validados contra páginas maliciosas e DNS rebinding, mas **não há pareamento**:
qualquer aparelho na mesma rede pode abrir uma sessão. Use em redes confiáveis.
Detalhes e o falso positivo do Windows Defender em [SECURITY.md](SECURITY.md).

## Uso

1. No **PC host**, rode `tether-host.exe`. O painel abre no navegador
   (`http://localhost:8787/host.html`). O terminal mostra o endereço LAN do
   client (ex.: `http://192.168.0.10:8787/client.html`).
2. No **client** (TV/celular/PC), abra esse endereço no navegador. O host é
   encontrado e vinculado sozinho; se houver mais de um na rede, escolha na lista.
3. Resolução e bitrate ficam no **painel de qualidade** do próprio client (com
   teste de rede que sugere o preset). O encoder é detectado automaticamente.
4. Conecte o controle Xbox e pressione um botão — o painel **HID · 02** mostra
   os inputs ao vivo.
5. Clique **iniciar streaming**. O Big Picture abre no host e o vídeo aparece
   em tela cheia no client.

## Limitações conhecidas

> ⚠️ **Jogo em tela preta no client.** A captura usa DXGI Desktop Duplication
> (`ddagrab`), que só enxerga o que o compositor do Windows (DWM) desenha. Jogos
> em **tela cheia exclusiva** desenham direto na GPU e a captura recebe um quadro
> vazio → tela preta (o áudio continua, pois vem por outro caminho). **Solução:**
> rode o jogo em **janela** ou **janela sem bordas (borderless)**.

> ⚠️ **Travamento em jogos pesados.** Em títulos que saturam a GPU, ela não sobra
> margem para a captura, e o desktop passa a ser composto de forma irregular — o
> stream chega engasgado na TV mesmo com o jogo fluido no monitor do PC. É uma
> **limitação de hardware** (contenção de GPU), não um bug. **Mitigação:** reduza
> o **bitrate** no painel do host e/ou **limite o FPS do jogo** (ex.: 30), para
> devolver folga à GPU.

> ⚠️ **`tether-host.exe` sumiu.** Provável quarentena do Windows Defender
> (falso positivo `Trojan:Win32/Bearfoos.A!ml`). Confirme com
> `Get-MpThreatDetection` e veja [SECURITY.md](SECURITY.md#antivírus-falso-positivo).
> O `launch.ps1` detecta e explica isso sozinho.

## Estado do MVP

| Componente | Status |
|---|---|
| Painel host (config) | ✅ funcional |
| Client web (UI/UX) | ✅ funcional |
| Signaling WebSocket | ✅ funcional |
| WebRTC vídeo (Pion) | ✅ pipeline pronto |
| Captura+encode (FFmpeg) | ✅ implementado (NVENC ou Universal CPU/teste no Windows) |
| Gamepad → data channel | ✅ funcional |
| Injeção Xbox 360 virtual | ✅ Windows sem cgo quando `ViGEmClient.dll` está disponível |
| Teclado/mouse | ✅ fallback Windows sem cgo via SendInput |
| Áudio | ✅ Opus/WebRTC via WASAPI loopback; DirectShow como fallback |
| Descoberta de hosts | ✅ varredura da sub-rede `/24` (mDNS no roadmap) |

## Estrutura

```
cmd/host/                   entry point, servidor HTTP, headers de cache, embed do web/
cmd/host/web/               client.html (TV/celular), host.html, PWA
cmd/host/winres/            VERSIONINFO, manifest e ícone do .exe (go-winres)
internal/config/            StreamConfig, presets, perfis de latência, Tuning(), detecção de encoder
internal/capture/           comando FFmpeg (ddagrab → NVENC/libx264), sonda de monitores
internal/ffmpeg/            localiza o binário do FFmpeg
internal/webrtc/            sessão Pion: mídia, pump de vídeo/áudio, input, parser H.264
internal/signaling/         rotas HTTP, WebSocket de signaling, Guard (Origin/Host)
internal/input/             injetor ViGEm (Xbox 360 virtual) / SendInput / noop
internal/audio/             WASAPI loopback (DirectShow fallback) → Opus/RTP
internal/netutil/           IP da LAN (ignora VPN/adaptadores virtuais)
internal/platform/          abre URLs (ShellExecute)
internal/gpu/               diagnóstico via nvidia-smi
internal/steam/             steam://open/bigpicture
scripts/                    build de release e validação do cliente
```

## Notas técnicas

- **Annex-B → WebRTC:** o FFmpeg emite H.264 Annex-B; o host agrupa as NAL units
  em access units (um sample por frame, usando o AUD como fronteira). GOP de 2s
  (perfil equilibrado), Baseline e `-bf 0` (sem B-frames) para minimizar latência.
- **Input não-confiável:** o data channel usa `ordered:false, maxRetransmits:0`
  (UDP-like) — perder um pacote de input é melhor que esperar retransmissão.
- **Input:** no build padrão (`CGO_ENABLED=0`), o host procura
  `ViGEmClient.dll` ao lado do executável, em `bin/` e
  `internal/input/vigem/bin/` relativos ao executável, em
  `%LOCALAPPDATA%\Tether\bin`, ou no caminho definido por `TETHER_VIGEM_DLL`
  (nunca no diretório corrente).
  Com a DLL presente, o gamepad do client vira um Xbox 360 virtual real via
  ViGEmBus. Sem a DLL, o host cai para SendInput e registra isso no log; esse
  fallback só serve para navegação/teclado, não para jogos que exigem XInput.
- **Áudio:** tenta WASAPI loopback nativo primeiro, capturando o dispositivo de
  reprodução padrão do Windows e enviando PCM para o FFmpeg codificar Opus/RTP.
  Para forçar DirectShow, defina `TETHER_AUDIO_BACKEND=dshow`; se a fonte não
  aparecer automaticamente, defina `TETHER_AUDIO_DEVICE` com o nome do
  dispositivo DirectShow.
- **Y invertido:** a Gamepad API usa +Y para baixo; o XInput espera o oposto —
  já tratado no injetor.

## Roadmap

1. Fluxo explícito de setup para baixar/posicionar `ViGEmClient.dll`
2. Descoberta mDNS (`_tether._tcp.local`) para listar hosts automaticamente
3. Captura/encode nativos (DXGI + NVENC via cgo) para cortar o overhead do FFmpeg
4. H.265/AV1 quando o browser do client suportar

## Licença

[GNU AGPL-3.0](LICENSE). Software livre e de código aberto: você pode usar,
estudar, modificar e redistribuir. Em contrapartida, qualquer trabalho derivado
— inclusive quando oferecido pela rede como serviço — **deve permanecer aberto
sob a mesma licença AGPL-3.0**. Não é permitido fechar o código nem revender
como produto proprietário.
