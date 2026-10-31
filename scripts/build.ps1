#requires -version 5.1
<#
.SYNOPSIS
  Build de release do tether-host.exe (reprodutível, com metadados do Windows).

.DESCRIPTION
  1. Valida o front (sintaxe compatível com o Chromium 76 da TV Tizen).
  2. Roda go vet e os testes.
  3. Regenera o recurso do Windows (VERSIONINFO, manifest, ícone) com a versão
     do git, se o go-winres estiver instalado.
  4. Compila com -trimpath e a versão injetada. NÃO usa -s -w: remover a tabela
     de símbolos de um binário Go é um dos sinais que as heurísticas de
     antivírus pesam contra (o host já foi posto em quarentena pelo Defender).

  Uso:
    powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1
    .\scripts\build.ps1 -Version 1.2.0 -SkipTests
#>
[CmdletBinding()]
param(
  [string]$Version,
  [string]$Output = 'tether-host.exe',
  [switch]$SkipTests
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Push-Location $root
try {
  if (-not $Version) {
    $tag = (git describe --tags --always 2>$null)
    $Version = if ($tag) { $tag.TrimStart('v') } else { 'dev' }
  }
  # VERSIONINFO só aceita números: 1.2.0-3-gabc vira 1.2.0.
  $numeric = ($Version -replace '^(\d+(\.\d+){0,3}).*$', '$1')
  if ($numeric -notmatch '^\d') { $numeric = '0.0.0' }

  Write-Host "[*] tether-host $Version" -ForegroundColor Cyan
  $env:CGO_ENABLED = '0'

  Write-Host '[*] validando scripts do cliente (Tizen/Chromium 76)'
  node scripts/check-client.js
  if ($LASTEXITCODE -ne 0) { throw 'cliente com sintaxe incompatível com a TV' }

  if (-not $SkipTests) {
    Write-Host '[*] go vet + testes'
    go vet -mod=vendor ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet falhou' }
    go test -mod=vendor -count=1 ./...
    if ($LASTEXITCODE -ne 0) { throw 'testes falharam' }
  }

  # Só regenera o .syso numa release (-Version explícito): em builds de dev o
  # recurso versionado basta, e regenerar a cada build sujaria o git.
  $winres = $null
  if ($PSBoundParameters.ContainsKey('Version')) {
    $winres = Get-Command go-winres -ErrorAction SilentlyContinue
    if (-not $winres) { $winres = Get-Command (Join-Path (go env GOPATH) 'bin\go-winres.exe') -ErrorAction SilentlyContinue }
    if (-not $winres) { Write-Warning 'go-winres ausente: usando o rsrc_windows_amd64.syso versionado (go install github.com/tc-hib/go-winres@latest)' }
  }
  if ($winres) {
    Write-Host "[*] recursos do Windows (versão $numeric)"
    Push-Location cmd/host
    try {
      & $winres.Source make --arch amd64 --in winres/winres.json --product-version $numeric --file-version $numeric
      if ($LASTEXITCODE -ne 0) { throw 'go-winres falhou' }
    } finally { Pop-Location }
  }

  Write-Host "[*] compilando $Output"
  go build -mod=vendor -trimpath -ldflags "-X main.version=$Version" -o $Output ./cmd/host
  if ($LASTEXITCODE -ne 0) { throw 'go build falhou' }

  $info = (Get-Item $Output).VersionInfo
  Write-Host "    OK  $Output · $($info.ProductName) $($info.FileVersion)" -ForegroundColor Green
} finally {
  Pop-Location
}
