package materialize

import (
	"github.com/scullxbones/armature/internal/adapters"
)

const currentStateVersion = 2

// checkpoint is the replay cursor stored in checkpoint.json.
type checkpoint struct {
	LastCommitSHA string `json:"last_materialized_commit"`
	// StateVersion is the currentStateVersion of the build that wrote the issue
	// snapshots this checkpoint accompanies. Absent (0) in checkpoints written
	// before versioning existed.
	StateVersion int              `json:"state_version,omitempty"`
	ByteOffsets  map[string]int64 `json:"byte_offsets"`
}

func writeCheckpoint(path string, cp checkpoint) error {
	cp.StateVersion = currentStateVersion
	return adapters.WriteCheckpointJSON(path, cp)
}

func LoadCheckpoint(path string) (checkpoint, error) {
	var cp checkpoint
	if err := adapters.LoadCheckpointJSON(path, &cp); err != nil {
		return checkpoint{}, err
	}
	if cp.ByteOffsets == nil {
		cp.ByteOffsets = make(map[string]int64)
	}
	return cp, nil
}
