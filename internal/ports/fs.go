package ports

// FS is the filesystem port domain code uses for state, logs, and config.
// Perm values are Unix mode bits.
type FS interface {
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte, perm uint32) error
	MkdirAll(path string, perm uint32) error
	// Stat reports whether path exists. A missing path is exists=false, err=nil.
	Stat(path string) (exists bool, isDir bool, err error)
	StatFile(path string) bool
	ListLogFiles(opsDir string) ([]string, error)
	ReadLogFromOffset(logPath string, offset int64) ([][]byte, error)
	Append(path string, buf []byte) error
	AppendIf(path string, buf []byte, proceed func() (bool, error)) (wrote bool, err error)
	WriteIssueJSON(issuesDir, issueID string, data any) error
	RemoveIssueJSON(issuesDir, issueID string) error
	LoadIssueJSON(path string, v any) error
	ReadIssuesDir(issuesDir string) ([]string, error)
	WriteCheckpointJSON(path string, data any) error
	LoadCheckpointJSON(path string, v any) error
	ReadManifestFile(path string) ([]byte, error)
	WriteManifestFile(path string, data []byte) error
	WriteCacheFile(path, id string, data []byte) error
	ReadCacheFile(path, id string) ([]byte, error)
	WriteConfigFile(path string, data any) error
	WriteCoverageFile(path string, data any) error
	ReadCoverageFile(path string) ([]byte, error)
}

// Git is the git port bound to one repository. *adapters.Client implements it;
// domain tests use a fake.
type Git interface {
	CurrentBranch() (string, error)
	MergeBase(rev1, rev2 string) (string, error)
	DirtyEntries() ([]DirtyEntry, error)
	CheckIgnoreSource(path string) (source string, ignored bool, err error)
	SetGitConfig(key, value string) error
	SetGitConfigWorktree(key, value string) error
	ReadGitConfigWorktree(key string) (string, error)
	CommonGitDir() (string, error)
	ReadGitConfig(key string) (string, error)
	UnsetGitConfig(key string) error
	FetchTrackingRefWithoutMovingHEAD(branch string) error
	FetchBranchToRef(branch, dstRef string) error
	RevListCount(rangeSpec string) (int, error)
	LogRange(base, head string) ([]LogEntry, error)
	ShowFileAtCommit(sha, path string) ([]byte, error)
	BlobExists(rev, path string) bool
	HeadSHA() (string, error)
	DiffNameStatusRange(baseSHA, head string) ([]DiffStatusEntry, error)
	ResolveRevision(rev string) (string, error)
	DiffNameOnlyRange(base, head string) ([]string, error)
	RevListReverse(rev string) ([]string, error)
	CommitterUnixRange(rangeSpec string) ([]int64, error)
	CommitWalkReverse(rev string) ([]CommitWalkEntry, error)
	BeginFilesBatch() (BlobBatch, error)
	IsAncestor(anc, desc string) (bool, error)
	UpdateRef(ref, sha string) error
	DeleteRef(ref string) error
	FirstParentAfter(base, head string) ([]string, error)
	DiffTwoDot(base, tip string) (string, error)
	DiffNameOnlyTwoDot(base, tip string) ([]string, error)
	StablePatchID(diff string) (string, error)
	CommitDiff(sha string) (string, error)
	TreeEntry(rev, path string) (mode, oid string, err error)
}

// BlobBatch is one cat-file batch session.
type BlobBatch interface {
	Read(ref BlobRef) (BlobResult, error)
	Close() error
}

// GitOpener opens a Git port for a repository path.
type GitOpener interface {
	Open(repoPath string) Git
}

// GitExec runs git commands that are not bound to a Client: worktree listing,
// hook rev-parse, and repo-level config or log queries.
type GitExec interface {
	CommandOutput(environ []string, args ...string) ([]byte, error)
	NonInteractiveOutput(repoPath string, args ...string) ([]byte, error)
	GitConfig(repoPath, key string) (string, error)
	GitLog(repoPath string, args ...string) (string, error)
}

// Hooks runs pre-transition hook commands.
type Hooks interface {
	Execute(name string, command []string, input HookInput) error
}

// IO is the bundle the composition root fills with concrete adapters.
// Domain functions take the fields they need.
type IO struct {
	FS    FS
	Git   GitOpener
	Exec  GitExec
	Hooks Hooks
}
