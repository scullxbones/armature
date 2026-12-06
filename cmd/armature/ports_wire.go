package main

import (
	"context"
	"os"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/ports"
)

// armIO is the composition root: domain ports backed by concrete adapters.
func armIO() ports.IO {
	return ports.IO{
		FS:    cmdFS{},
		Git:   cmdGit{},
		Exec:  cmdExec{},
		Hooks: cmdHooks{},
	}
}

type cmdFS struct{}

func (cmdFS) ReadFile(path string) ([]byte, error) { return adapters.ReadFile(path) }

func (cmdFS) WriteFile(path string, data []byte, perm uint32) error {
	return adapters.WriteFile(path, data, os.FileMode(perm))
}

func (cmdFS) MkdirAll(path string, perm uint32) error {
	return adapters.MkdirAll(path, os.FileMode(perm))
}

func (cmdFS) Stat(path string) (bool, bool, error) {
	info, err := adapters.Stat(path)
	if err != nil || info == nil {
		return false, false, err
	}
	return true, info.IsDir(), nil
}

func (cmdFS) StatFile(path string) bool { return adapters.StatFile(path) }

func (cmdFS) ListLogFiles(opsDir string) ([]string, error) { return adapters.ListLogFiles(opsDir) }

func (cmdFS) ReadLogFromOffset(logPath string, offset int64) ([][]byte, error) {
	return adapters.ReadLogFromOffset(logPath, offset)
}

func (cmdFS) Append(path string, buf []byte) error {
	return adapters.NewAppendLog(path).Append(buf)
}

func (cmdFS) AppendIf(path string, buf []byte, proceed func() (bool, error)) (bool, error) {
	return adapters.NewAppendLog(path).AppendIf(buf, proceed)
}

func (cmdFS) WriteIssueJSON(issuesDir, issueID string, data any) error {
	return adapters.WriteIssueJSON(issuesDir, issueID, data)
}

func (cmdFS) RemoveIssueJSON(issuesDir, issueID string) error {
	return adapters.RemoveIssueJSON(issuesDir, issueID)
}

func (cmdFS) LoadIssueJSON(path string, v any) error { return adapters.LoadIssueJSON(path, v) }

func (cmdFS) ReadIssuesDir(issuesDir string) ([]string, error) {
	return adapters.ReadIssuesDir(issuesDir)
}

func (cmdFS) WriteCheckpointJSON(path string, data any) error {
	return adapters.WriteCheckpointJSON(path, data)
}

func (cmdFS) LoadCheckpointJSON(path string, v any) error {
	return adapters.LoadCheckpointJSON(path, v)
}

func (cmdFS) ReadManifestFile(path string) ([]byte, error) { return adapters.ReadManifestFile(path) }

func (cmdFS) WriteManifestFile(path string, data []byte) error {
	return adapters.WriteManifestFile(path, data)
}

func (cmdFS) WriteCacheFile(path, id string, data []byte) error {
	return adapters.WriteCacheFile(path, id, data)
}

func (cmdFS) ReadCacheFile(path, id string) ([]byte, error) {
	return adapters.ReadCacheFile(path, id)
}

func (cmdFS) WriteConfigFile(path string, data any) error {
	return adapters.WriteConfigFile(path, data)
}

func (cmdFS) WriteCoverageFile(path string, data any) error {
	return adapters.WriteCoverageFile(path, data)
}

func (cmdFS) ReadCoverageFile(path string) ([]byte, error) { return adapters.ReadCoverageFile(path) }

type cmdGit struct{}

func (cmdGit) Open(repoPath string) ports.Git { return adapters.New(repoPath) }

type cmdExec struct{}

func (cmdExec) CommandOutput(environ []string, args ...string) ([]byte, error) {
	cmd := adapters.CommandGit(context.Background(), environ, args...)
	return cmd.Output()
}

func (cmdExec) NonInteractiveOutput(repoPath string, args ...string) ([]byte, error) {
	cmd := adapters.NonInteractiveGitCommand(repoPath, args...)
	return cmd.Output()
}

func (cmdExec) GitConfig(repoPath, key string) (string, error) {
	return adapters.GitConfig(repoPath, key)
}

func (cmdExec) GitLog(repoPath string, args ...string) (string, error) {
	return adapters.GitLog(repoPath, args...)
}

type cmdHooks struct{}

func (cmdHooks) Execute(name string, command []string, input ports.HookInput) error {
	return adapters.ExecuteHook(name, command, input)
}
