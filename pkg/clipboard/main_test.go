package clipboard_test

import (
	"os"
	"testing"

	"github.com/neilberkman/clippy/internal/testenv"
)

func TestMain(m *testing.M) {
	restore := testenv.Isolate()
	code := m.Run()
	restore()
	os.Exit(code)
}
