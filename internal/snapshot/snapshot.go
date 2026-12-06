// Package snapshot captures point-in-time views of materialized task state.
package snapshot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/ports"
)

type Snapshot struct {
	State           *materialize.State
	Index           materialize.Index
	Issues          map[string]*materialize.Issue
	Warnings        []string
	MaterializedOps []ops.Op
}

// Store is not safe for concurrent use.
type Store struct {
	opsDir      string
	stateDir    string
	opsWorktree string
	current     *Snapshot
	pio         ports.IO
}

func NewStore(pio ports.IO, opsDir, stateDir string) *Store {
	return &Store{
		opsDir:   opsDir,
		stateDir: stateDir,
		pio:      pio,
	}
}

// WithOpsWorktree sets the ops checkout Load materializes from.
func (s *Store) WithOpsWorktree(opsWorktree string) *Store {
	s.opsWorktree = opsWorktree
	return s
}

func (s *Store) Load(ctx context.Context) (*Snapshot, error) {
	return s.load(true)
}

// LoadReadOnly materializes in memory without writing checkpoint, index, or
// issue state files.
func (s *Store) LoadReadOnly(ctx context.Context) (*Snapshot, error) {
	return s.load(false)
}

func (s *Store) load(writeStateFiles bool) (*Snapshot, error) {
	if strings.TrimSpace(s.stateDir) == "" {
		return nil, fmt.Errorf("snapshot: state dir is required (refusing cwd materialization)")
	}
	if strings.TrimSpace(s.opsWorktree) == "" {
		return nil, fmt.Errorf("snapshot: ops worktree is required for committed-order load")
	}

	loaded, err := ops.LoadFromDirValidated(s.pio, s.opsDir)
	if err != nil {
		return nil, fmt.Errorf("load ops: %w", err)
	}

	allOps := ops.ExtractOps(loaded.Items)
	if allOps == nil {
		allOps = []ops.Op{}
	}

	opsWorktree := s.opsWorktree
	if _, err := os.Stat(filepath.Join(opsWorktree, ".git")); err != nil {
		opsWorktree = ""
	}
	state, result, err := materialize.Run(s.stateDir, allOps, loaded.PhysicalEOF, materialize.Options{
		WriteStateFiles: writeStateFiles,
		OpsWorktree:     opsWorktree,
		Ports:           s.pio,
	})
	if err != nil {
		return nil, fmt.Errorf("materialize: %w", err)
	}

	issues := state.Issues
	if issues == nil {
		issues = make(map[string]*materialize.Issue)
	}

	var index materialize.Index
	if writeStateFiles {
		index, err = materialize.LoadIndex(s.pio, filepath.Join(s.stateDir, "index.json"))
		if err != nil {
			return nil, fmt.Errorf("load index: %w", err)
		}
	} else {
		index = state.BuildIndex()
	}

	snap := &Snapshot{
		State:           state,
		Index:           index,
		Issues:          issues,
		Warnings:        append(loaded.Warnings, result.Warnings...),
		MaterializedOps: allOps,
	}
	s.current = snap
	return snap, nil
}

func (s *Store) Issue(id string) *materialize.Issue {
	if s.current == nil {
		return nil
	}
	return s.current.Issues[id]
}

func (s *Store) Index() materialize.Index {
	if s.current == nil {
		return make(materialize.Index)
	}
	return s.current.Index
}

func (s *Store) ReadIndex() (materialize.Index, error) {
	return materialize.LoadIndex(s.pio, s.IndexPath())
}

func (s *Store) ReadIssue(id string) (*materialize.Issue, error) {
	issue, err := materialize.LoadIssue(s.pio, s.IssuePath(id))
	if err != nil {
		return nil, err
	}
	return &issue, nil
}

func (s *Store) IssuePath(id string) string {
	issuesDir := filepath.Join(s.stateDir, "issues")
	return filepath.Join(issuesDir, id+".json")
}

func (s *Store) IndexPath() string {
	return filepath.Join(s.stateDir, "index.json")
}

func (s *Store) StatePath(name string) string {
	return filepath.Join(s.stateDir, name)
}
