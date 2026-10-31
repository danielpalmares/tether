//go:build windows

// Package platform abre URLs e protocolos registrados no sistema.
package platform

import "golang.org/x/sys/windows"

// OpenURL entrega a URL ao handler registrado no Windows (navegador padrão,
// steam:// etc.) via ShellExecute.
//
// Antes isto era `cmd /c start "" <url>`: além de criar um console extra, um
// binário que dispara cmd.exe com argumentos variáveis é um dos sinais que as
// heurísticas de antivírus pesam contra (o host já foi posto em quarentena pelo
// Defender como falso positivo). ShellExecute faz o mesmo sem processo
// intermediário.
func OpenURL(url string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}
