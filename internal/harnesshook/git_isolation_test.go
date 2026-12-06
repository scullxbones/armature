package harnesshook

import (
	"os"
	"testing"
	"time"

	"github.com/scullxbones/armature/internal/gittest"
)

func TestMain(m *testing.M) {
	code := gittest.Main(m)
	// Gremlins cancels a mutant when coverage time times the coefficient
	// elapses, and that budget has no floor. A warm cache makes it shorter
	// than process startup, so every mutant is reported timed out.
	time.Sleep(2 * time.Second)
	os.Exit(code)
}
