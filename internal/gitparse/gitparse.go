// Package gitparse turns git command stdout into the port values adapters
// and the gittest double both return.
package gitparse

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/scullxbones/armature/internal/ports"
)

// LogPretty is the NUL-delimited `git log --format` adapters and gittest share.
const LogPretty = "%H%x00%s%x00%ae%x00%ai%x00%P"

// WalkFormat is the TAB-separated commit-walk header format.
const WalkFormat = "%H%x09%ct%x09%P"

// Lines splits trimmed newline-delimited git output. Empty output is an empty slice.
func Lines(out []byte) []string {
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return []string{}
	}
	return strings.Split(raw, "\n")
}

// SplitNUL splits NUL-delimited git output. Empty output is an empty slice.
func SplitNUL(out []byte) []string {
	raw := strings.TrimRight(string(out), "\x00")
	if raw == "" {
		return []string{}
	}
	return strings.Split(raw, "\x00")
}

// Log parses LogPretty output. Malformed lines are skipped.
func Log(out []byte) []ports.LogEntry {
	lines := Lines(out)
	if len(lines) == 0 {
		return []ports.LogEntry{}
	}
	entries := make([]ports.LogEntry, 0, len(lines))
	for _, line := range lines {
		parts := strings.Split(line, "\x00")
		if len(parts) != 5 {
			continue
		}
		var parents []string
		if parts[4] != "" {
			parents = strings.Fields(parts[4])
		}
		entries = append(entries, ports.LogEntry{
			SHA:     parts[0],
			Subject: parts[1],
			Author:  parts[2],
			Date:    parts[3],
			Parents: parents,
		})
	}
	return entries
}

// NameStatusZ parses `git diff --name-status -z` output, including rename and copy triples.
func NameStatusZ(out []byte) []ports.DiffStatusEntry {
	raw := strings.TrimRight(string(out), "\x00")
	if raw == "" {
		return []ports.DiffStatusEntry{}
	}
	fields := strings.Split(raw, "\x00")
	entries := make([]ports.DiffStatusEntry, 0, len(fields))
	i := 0
	for i < len(fields) {
		status := fields[i]
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if i+2 >= len(fields) {
				break
			}
			entries = append(entries, ports.DiffStatusEntry{Status: status, OldPath: fields[i+1], Path: fields[i+2]})
			i = i + 3
			continue
		}
		if i+1 >= len(fields) {
			break
		}
		entries = append(entries, ports.DiffStatusEntry{Status: status, Path: fields[i+1]})
		i = i + 2
	}
	return entries
}

// DirtyPorcelain parses `git status --porcelain --ignored`. The first-column
// space on unstaged lines is kept: trimming the whole blob would shift paths.
func DirtyPorcelain(out []byte) []ports.DirtyEntry {
	var entries []ports.DirtyEntry
	for line := range strings.SplitSeq(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" || len(line) < 4 {
			continue
		}
		rest := line[3:]
		path := rest
		oldPath := ""
		if idx := strings.Index(rest, " -> "); idx >= 0 {
			oldPath = rest[:idx]
			path = rest[idx+len(" -> "):]
		}
		entries = append(entries, ports.DirtyEntry{
			Path:      path,
			OldPath:   oldPath,
			Untracked: strings.HasPrefix(line, "??"),
			Ignored:   strings.HasPrefix(line, "!!"),
		})
	}
	return entries
}

// CommonDir resolves `git rev-parse --git-common-dir` output against repoPath.
func CommonDir(repoPath string, revParseOut []byte) (string, error) {
	dir := strings.TrimSpace(string(revParseOut))
	if dir == "" {
		return "", fmt.Errorf("git common dir empty")
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(repoPath, dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
		abs = resolved
	}
	return filepath.Clean(abs), nil
}

// CommitterUnix parses `git log --format=%ct` lines for rangeSpec.
func CommitterUnix(rangeSpec string, out []byte) ([]int64, error) {
	lines := Lines(out)
	if len(lines) == 0 {
		return []int64{}, nil
	}
	outUnix := make([]int64, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n, convErr := strconv.ParseInt(line, 10, 64)
		if convErr != nil {
			return nil, fmt.Errorf("parse committer unix in range %s: %q: %w", rangeSpec, line, convErr)
		}
		outUnix = append(outUnix, n)
	}
	return outUnix, nil
}

// TreeEntry parses `git ls-tree -z rev -- path` output. Empty output is a miss.
func TreeEntry(rev, path string, out []byte) (mode, oid string, err error) {
	raw := strings.TrimRight(string(out), "\x00")
	if raw == "" {
		return "", "", nil
	}
	line, _, _ := strings.Cut(raw, "\x00")
	modeType, _, ok := strings.Cut(line, "\t")
	if !ok {
		return "", "", fmt.Errorf("git ls-tree %s -- %s: malformed output", rev, path)
	}
	fields := strings.Fields(modeType)
	if len(fields) < 3 {
		return "", "", fmt.Errorf("git ls-tree %s -- %s: malformed output", rev, path)
	}
	return fields[0], fields[2], nil
}

// CommitWalk parses `git log -z --name-only --format=WalkFormat` output.
// A merge SHA repeated per parent keeps the first parent block only.
func CommitWalk(out []byte) ([]ports.CommitWalkEntry, error) {
	if len(out) == 0 {
		return []ports.CommitWalkEntry{}, nil
	}
	parts := bytes.Split(out, []byte{0})
	var entries []ports.CommitWalkEntry
	seen := map[string]struct{}{}
	readingFiles := false
	var sha string
	var ct int64
	var firstParent string
	var files []string
	flush := func() {
		if _, dup := seen[sha]; dup {
			return
		}
		seen[sha] = struct{}{}
		if files == nil {
			files = []string{}
		}
		entries = append(entries, ports.CommitWalkEntry{
			SHA:           sha,
			CommitterUnix: ct,
			FirstParent:   firstParent,
			ChangedFiles:  files,
		})
	}
	for _, raw := range parts {
		if !readingFiles {
			if len(raw) == 0 {
				continue
			}
			if !isCommitWalkHeader(raw) {
				return nil, fmt.Errorf("expected commit header, got %q", truncateForErr(raw))
			}
			var herr error
			sha, ct, firstParent, herr = parseCommitWalkHeader(raw)
			if herr != nil {
				return nil, herr
			}
			files = nil
			readingFiles = true
			continue
		}
		if len(raw) == 0 {
			flush()
			readingFiles = false
			continue
		}
		if isCommitWalkHeader(raw) {
			flush()
			var herr error
			sha, ct, firstParent, herr = parseCommitWalkHeader(raw)
			if herr != nil {
				return nil, herr
			}
			files = nil
			continue
		}
		path := strings.TrimPrefix(string(raw), "\n")
		if path != "" {
			files = append(files, path)
		}
	}
	if readingFiles {
		flush()
	}
	return entries, nil
}

func isCommitWalkHeader(raw []byte) bool {
	if oidTab(raw, gitoid.LenSHA1) {
		return gitoid.Valid(string(raw[:gitoid.LenSHA1]))
	}
	if oidTab(raw, gitoid.LenSHA256) {
		return gitoid.Valid(string(raw[:gitoid.LenSHA256]))
	}
	return false
}

func oidTab(raw []byte, n int) bool {
	return len(raw) > n && raw[n] == '\t'
}

func parseCommitWalkHeader(raw []byte) (sha string, ct int64, firstParent string, err error) {
	fields := bytes.SplitN(raw, []byte{'\t'}, 3)
	if len(fields) != 3 {
		return "", 0, "", fmt.Errorf("commit header %q: want sha, ct, parents", truncateForErr(raw))
	}
	sha = string(fields[0])
	if !gitoid.Valid(sha) {
		return "", 0, "", fmt.Errorf("commit header oid %q: want 40- or 64-hex object id", sha)
	}
	ct, convErr := strconv.ParseInt(string(fields[1]), 10, 64)
	if convErr != nil {
		return "", 0, "", fmt.Errorf("committer unix for %s: %w", sha, convErr)
	}
	if parents := strings.Fields(string(fields[2])); len(parents) > 0 {
		if !gitoid.Valid(parents[0]) {
			return "", 0, "", fmt.Errorf("commit header parent oid %q: want 40- or 64-hex object id", parents[0])
		}
		firstParent = parents[0]
	}
	return sha, ct, firstParent, nil
}

func truncateForErr(b []byte) string {
	const max = 96
	if len(b) <= max {
		return string(b)
	}
	return string(b[:max]) + "…"
}
