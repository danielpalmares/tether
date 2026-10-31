package signaling

import (
	"os"
	"testing"

	"tether/internal/config"
)

// Fixa o encoder para os testes não sondarem a GPU via FFmpeg.
func TestMain(m *testing.M) {
	os.Setenv(config.EnvCodec, "nvenc")
	os.Exit(m.Run())
}
