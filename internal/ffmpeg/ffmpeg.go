// Package ffmpeg localiza o executável do FFmpeg e cria os processos que o
// usam. Captura de vídeo, áudio, sonda de monitores e detecção de encoder
// passam todos por aqui, para que a resolução do binário seja uma só.
//
// Por que não confiar só no PATH: o launch.ps1 instala o FFmpeg (winget ou
// download) e atualiza o PATH do usuário, mas um console já aberto não enxerga
// a mudança. O host subia, o WebRTC conectava e a TV ficava em tela preta sem
// nenhum erro visível além de "executable file not found". Procurar nos locais
// onde o próprio instalador coloca o binário elimina essa classe de falha.
package ffmpeg

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// EnvPath permite apontar um binário específico (ex.: build com outro conjunto
// de encoders) sem mexer no PATH.
const EnvPath = "TETHER_FFMPEG"

var (
	resolveOnce  sync.Once
	resolvedPath string
)

// Path devolve o caminho do FFmpeg, resolvido uma única vez por processo.
func Path() string {
	resolveOnce.Do(func() {
		resolvedPath = resolve(osEnv{})
	})
	return resolvedPath
}

// Command cria um *exec.Cmd para o FFmpeg resolvido.
func Command(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, Path(), args...)
}

// env abstrai o sistema para que a ordem de busca seja testável.
type env interface {
	Getenv(key string) string
	LookPath(file string) (string, error)
	Executable() (string, error)
	IsFile(path string) bool
	Glob(pattern string) []string
}

// resolve aplica a ordem de busca. Devolve "ffmpeg" quando nada é encontrado,
// para que o erro do exec ("executable file not found") continue explícito.
func resolve(e env) string {
	if p := strings.TrimSpace(e.Getenv(EnvPath)); p != "" {
		return p
	}
	if p, err := e.LookPath(binaryName()); err == nil {
		return p
	}
	for _, p := range candidates(e) {
		if e.IsFile(p) {
			return p
		}
	}
	return "ffmpeg"
}

// candidates lista, em ordem, os locais onde o host e o launcher costumam
// deixar o binário.
func candidates(e env) []string {
	name := binaryName()
	var out []string

	if exe, err := e.Executable(); err == nil {
		dir := filepath.Dir(exe)
		out = append(out,
			filepath.Join(dir, name),
			filepath.Join(dir, "ffmpeg", "bin", name),
		)
	}

	if local := e.Getenv("LOCALAPPDATA"); local != "" {
		// Atalho criado pelo winget (Gyan.FFmpeg).
		out = append(out, filepath.Join(local, "Microsoft", "WinGet", "Links", name))
		// Fallback do launch.ps1: build gyan.dev extraído em ffmpeg-*/bin.
		for _, root := range []string{
			filepath.Join(local, "Tether", "ffmpeg"),
			filepath.Join(local, "Programs", "Tether", "ffmpeg"),
		} {
			out = append(out, filepath.Join(root, name), filepath.Join(root, "bin", name))
			out = append(out, e.Glob(filepath.Join(root, "*", "bin", name))...)
		}
		out = append(out, e.Glob(filepath.Join(local, "Microsoft", "WinGet", "Packages", "Gyan.FFmpeg*", "*", "bin", name))...)
	}
	return out
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "ffmpeg.exe"
	}
	return "ffmpeg"
}

type osEnv struct{}

func (osEnv) Getenv(key string) string             { return os.Getenv(key) }
func (osEnv) LookPath(file string) (string, error) { return exec.LookPath(file) }
func (osEnv) Executable() (string, error)          { return os.Executable() }

func (osEnv) IsFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (osEnv) Glob(pattern string) []string {
	matches, _ := filepath.Glob(pattern)
	return matches
}
