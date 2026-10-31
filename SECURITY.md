# Segurança

O host do Tether captura a tela do PC e injeta teclado, mouse e gamepad a
partir de comandos recebidos pela rede. Na prática, quem fala com ele controla
o computador. Este documento descreve o que está protegido, o que não está e
como reportar problemas.

## Modelo de ameaça

| Vetor | Status | Como |
|---|---|---|
| **Página web maliciosa** aberta em qualquer navegador da rede (inclusive no próprio PC) abrindo `ws://localhost:8787/ws` | **Bloqueado** | `Origin` validado em toda rota e no upgrade do WebSocket: só loopback, IP de rede local (RFC 1918, link-local, CGNAT/Tailscale) ou o nome desta máquina. |
| **DNS rebinding** (`evil.com` resolvendo para `192.168.x.x`) | **Bloqueado** | `Host` precisa ser IP literal, `localhost` ou o nome da máquina (com sufixo `.local`, `.lan`, `.home`, `.home.arpa`, `.localdomain` ou `.internal`). |
| **CSRF** no `POST /api/config` | **Bloqueado** | Origem validada + `Content-Type: application/json` obrigatório (força preflight de CORS). |
| **Leitura cross-site** das APIs | **Bloqueado** | CORS reflete só origens aprovadas (nada de `*`). |
| **Clickjacking** do painel | **Bloqueado** | `X-Frame-Options: DENY`. |
| **Slowloris / corpo gigante** | **Mitigado** | `ReadHeaderTimeout`, `MaxHeaderBytes`, corpo de config ≤ 16 KB, mensagem de signaling ≤ 256 KB, arrays de gamepad truncados. |
| **DLL planting** do `ViGEmClient.dll` | **Bloqueado** | DLL carregada só por caminho absoluto, ancorado no executável ou em pastas de instalação; nunca pelo diretório corrente. |
| **XSS** via nome de host descoberto na rede | **Bloqueado** | Nomes vindos de `/api/info` são inseridos com `textContent`. |
| **Dispositivo malicioso na mesma rede** falando HTTP/WebSocket direto, sem navegador | **NÃO protegido** | Não há pareamento/autenticação. Qualquer aparelho na LAN pode abrir uma sessão. |
| **Tráfego em texto claro** na LAN (HTTP/WS de signaling) | **NÃO protegido** | A mídia e o input vão por WebRTC (DTLS-SRTP, cifrados); a página e o signaling não. |

### Recomendação de uso

- Rode o host **apenas em redes confiáveis** (casa). Em rede pública, de hotel ou
  de escritório compartilhado, feche o host quando não estiver jogando.
- O Firewall do Windows deve deixar a porta `8787` aberta só para o perfil
  **Rede privada**, nunca para **Rede pública**.

### Próximos passos planejados

1. **Pareamento por PIN**: o painel do PC (localhost) exibe um código; o cliente o
   informa uma vez e passa a guardar um token. Fecha o vetor "dispositivo na
   mesma rede".
2. **HTTPS local** com certificado auto-assinado (também habilita a instalação do
   PWA na TV).

## Antivírus (falso positivo)

O Windows Defender já colocou o `tether-host.exe` em quarentena como
`Trojan:Win32/Bearfoos.A!ml`. O sufixo `!ml` indica uma decisão do modelo de
machine learning, não uma assinatura: captura de tela, injeção de input,
servidor de rede e prioridade alta formam o perfil de uma ferramenta de acesso
remoto.

Mitigações no build: o executável carrega VERSIONINFO, manifest e ícone
(`cmd/host/winres`), é compilado com `-trimpath` e sem `-s -w`, e abre URLs via
`ShellExecute` em vez de `cmd /c start`. A solução definitiva é **assinatura de
código** (Azure Trusted Signing ou SignPath Foundation para projetos open
source).

Se o executável sumir: `Get-MpThreatDetection` confirma a quarentena. Para liberar
a pasta (PowerShell como Administrador):

```powershell
Add-MpPreference -ExclusionPath "C:\caminho\do\tether"
```

Falsos positivos podem ser enviados em
<https://www.microsoft.com/en-us/wdsi/filesubmission> (opção "Software developer").

## Verificação contínua

```powershell
go vet ./...
go test ./...
govulncheck ./...            # golang.org/x/vuln/cmd/govulncheck
staticcheck ./...            # honnef.co/go/tools/cmd/staticcheck
node scripts/check-client.js # sintaxe compatível com o Chromium 76 da TV
```

A toolchain é fixada em `go.mod` (`toolchain go1.26.10`) para que o binário
publicado não carregue uma biblioteca padrão com vulnerabilidades conhecidas.

## Reportar uma vulnerabilidade

Abra um **security advisory privado** no GitHub
(`Security` ▸ `Report a vulnerability` em
<https://github.com/danielpalmares/tether>). Não publique detalhes em issues
abertas antes da correção.
