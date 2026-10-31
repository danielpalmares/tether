package config

import (
	"os"
	"testing"
)

// Os testes de tuning dependem do encoder (NVENC e libx264 têm janelas
// diferentes). Fixar o NVENC evita que o resultado dependa da GPU da máquina
// que roda os testes.
func TestMain(m *testing.M) {
	os.Setenv(EnvCodec, "nvenc")
	os.Exit(m.Run())
}
