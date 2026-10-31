#!/usr/bin/env bash
# Build offline (usa vendor/). No Windows prefira scripts/build.ps1, que também
# valida o cliente, roda os testes e regenera os metadados do executável.
#
# CGO_ENABLED=0 é o build padrão e completo: o gamepad virtual (ViGEm) é
# carregado em runtime via ViGEmClient.dll, sem cgo. O rsrc_windows_amd64.syso
# versionado em cmd/host embute VERSIONINFO, manifest e ícone automaticamente.
#
#   GOOS=windows GOARCH=amd64 ./build.sh
set -euo pipefail
version="$(git describe --tags --always 2>/dev/null || echo dev)"
out="tether-host"
[ "${GOOS:-$(go env GOOS)}" = "windows" ] && out="tether-host.exe"
CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags "-X main.version=${version#v}" -o "$out" ./cmd/host
echo "OK -> ./$out (${version})"
