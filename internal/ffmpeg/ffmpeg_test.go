package ffmpeg

import (
	"errors"
	"path/filepath"
	"testing"
)

type fakeEnv struct {
	vars  map[string]string
	path  string // resultado do LookPath; vazio = não encontrado
	exe   string
	files map[string]bool
	globs map[string][]string
}

func (f fakeEnv) Getenv(k string) string { return f.vars[k] }
func (f fakeEnv) LookPath(string) (string, error) {
	if f.path == "" {
		return "", errors.New("not found")
	}
	return f.path, nil
}
func (f fakeEnv) Executable() (string, error) { return f.exe, nil }
func (f fakeEnv) IsFile(p string) bool        { return f.files[p] }
func (f fakeEnv) Glob(p string) []string      { return f.globs[p] }

func TestResolvePrefersExplicitEnv(t *testing.T) {
	got := resolve(fakeEnv{
		vars: map[string]string{EnvPath: `D:\tools\ffmpeg.exe`},
		path: `C:\bin\ffmpeg.exe`,
	})
	if got != `D:\tools\ffmpeg.exe` {
		t.Fatalf("got %q, want the TETHER_FFMPEG override", got)
	}
}

func TestResolveUsesPATHBeforeKnownFolders(t *testing.T) {
	exeDir := filepath.Join("app")
	got := resolve(fakeEnv{
		path:  `C:\bin\ffmpeg.exe`,
		exe:   filepath.Join(exeDir, "tether-host.exe"),
		files: map[string]bool{filepath.Join(exeDir, binaryName()): true},
	})
	if got != `C:\bin\ffmpeg.exe` {
		t.Fatalf("got %q, want the PATH hit", got)
	}
}

func TestResolveFindsBinaryNextToExecutable(t *testing.T) {
	exeDir := filepath.Join("app")
	want := filepath.Join(exeDir, binaryName())
	got := resolve(fakeEnv{
		exe:   filepath.Join(exeDir, "tether-host.exe"),
		files: map[string]bool{want: true},
	})
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// O launch.ps1 extrai o build do gyan.dev em %LOCALAPPDATA%\Tether\ffmpeg\ffmpeg-*\bin
// e só atualiza o PATH de consoles NOVOS. O host precisa achar o binário mesmo
// rodando no console antigo.
func TestResolveFindsLauncherInstallWithoutPATH(t *testing.T) {
	local := filepath.Join("Users", "x", "AppData", "Local")
	root := filepath.Join(local, "Tether", "ffmpeg")
	want := filepath.Join(root, "ffmpeg-8.1-full_build", "bin", binaryName())
	got := resolve(fakeEnv{
		vars:  map[string]string{"LOCALAPPDATA": local},
		exe:   filepath.Join("app", "tether-host.exe"),
		files: map[string]bool{want: true},
		globs: map[string][]string{filepath.Join(root, "*", "bin", binaryName()): {want}},
	})
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveFallsBackToBareNameSoExecErrorStaysExplicit(t *testing.T) {
	if got := resolve(fakeEnv{exe: filepath.Join("app", "tether-host.exe")}); got != "ffmpeg" {
		t.Fatalf("got %q, want bare name", got)
	}
}
