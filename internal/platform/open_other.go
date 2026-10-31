//go:build !windows

// Package platform abre URLs e protocolos registrados no sistema.
package platform

import (
	"os/exec"
	"runtime"
)

// OpenURL entrega a URL ao handler registrado no sistema.
func OpenURL(url string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.Command(opener, url).Start()
}
