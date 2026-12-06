package portfake

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"

	"github.com/scullxbones/armature/internal/gittest"
	"github.com/scullxbones/armature/internal/ports"
)

// Hooks runs hook commands the way the production adapter does.
type Hooks struct{}

func (Hooks) Execute(name string, command []string, input ports.HookInput) error {
	if len(command) == 0 {
		return nil
	}
	inputJSON, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("marshal hook input: %w", err)
	}
	cmd := exec.CommandContext(context.Background(), command[0], command[1:]...) //nolint:gosec // test double of the hook port
	cmd.Stdin = bytes.NewReader(inputJSON)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("hook %q failed: %s", name, err)
	}
	var result ports.HookResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		return fmt.Errorf("hook %q failed: invalid output: %s", name, err)
	}
	if !result.Allowed {
		return fmt.Errorf("hook %q rejected transition: %s", name, result.Message)
	}
	return nil
}

// IO is the port bundle domain tests pass instead of concrete adapters.
func IO() ports.IO {
	return ports.IO{
		FS:    Disk{},
		Git:   gittest.Opener{},
		Exec:  gittest.Exec{},
		Hooks: Hooks{},
	}
}
