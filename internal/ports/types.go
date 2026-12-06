package ports

// HookInput is the JSON document a pre-transition hook reads on stdin.
type HookInput struct {
	IssueID    string `json:"issue_id"`
	FromStatus string `json:"from_status"`
	ToStatus   string `json:"to_status"`
	WorkerID   string `json:"worker_id"`
}

// HookResult is the JSON document a hook writes on stdout.
type HookResult struct {
	Allowed bool   `json:"allowed"`
	Message string `json:"message"`
}

// DirtyEntry is one porcelain status row.
type DirtyEntry struct {
	Path      string
	OldPath   string
	Untracked bool
	Ignored   bool
}

// LogEntry is one commit from a git log range.
type LogEntry struct {
	SHA     string
	Subject string
	Author  string
	Date    string
	// Parents holds the SHAs of this commit's parent commits. Empty for the
	// root commit, one entry for an ordinary commit, two or more for a merge.
	Parents []string
}

// ParentCount returns the number of parent commits this entry has.
func (e LogEntry) ParentCount() int {
	return len(e.Parents)
}

// DiffStatusEntry is one row of a name-status diff.
// Status is the raw git status code. For renames, OldPath is the source and
// Path is the destination; otherwise OldPath is empty.
type DiffStatusEntry struct {
	Status  string
	Path    string
	OldPath string
}

// CommitWalkEntry is one commit from a reverse walk: identity, committer time,
// first parent (empty for roots), and paths changed versus that parent.
type CommitWalkEntry struct {
	SHA           string
	CommitterUnix int64
	FirstParent   string
	ChangedFiles  []string
}

// BlobRef names a tree path at a revision.
type BlobRef struct {
	Rev  string
	Path string
}

// BlobResult is one blob read. OK is false when the path is missing at Rev.
type BlobResult struct {
	Content []byte
	OK      bool
}

// AppendMetaDirName is the sidecar directory beside an ops log. The ops
// gitignore and the append-log adapter both use this name.
const AppendMetaDirName = ".arm-append-meta"

// OpsGitignore is the ignore body bootstrap writes into the ops worktree
// .gitignore (ops.GenerateOpsGitignore prefixes the scaffolding version).
const OpsGitignore = `# Materialized state — derived from ops logs, regenerated locally by each worker.
# Never commit. See architecture.md §2 (Directory Structure).
state/

# Gate-run logs and reviewer assessment JSON. Local sidecars; durable
# records are gate-evidence and assessment-attested ops. Never commit.
gates/
review/

# Hook templates, regenerated from this binary's constants on every bootstrap
# and read only by the bootstrap that wrote them. Local; never commit, so two
# clones on different versions cannot fight over them (architecture.md I3).
hooks/*.sh.template

# Lock and pending-marker sidecar files for AppendRawLines. Never commit;
# these are ephemeral, worker-local coordination files, not ops state.
**/` + AppendMetaDirName + `/
`
