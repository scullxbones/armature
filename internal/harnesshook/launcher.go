package harnesshook

import (
	"fmt"

	"github.com/scullxbones/armature/internal/ports"
)

// NewAdapterForPlatform is the single registry for platform adapter selection.
func NewAdapterForPlatform(pio ports.IO, platform string) (platformAdapter, error) {
	switch platform {
	case "", "claude":
		return newClaudeAdapter(pio), nil
	case "codex":
		return newCodexAdapter(pio), nil
	case "devin":
		return newDevinAdapter(pio), nil
	default:
		return nil, fmt.Errorf("unknown harness hook platform %q", platform)
	}
}
