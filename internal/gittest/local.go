package gittest

import (
	"io"

	"github.com/scullxbones/armature/internal/gitlocal"
	"github.com/scullxbones/armature/internal/ports"
)

type repoGit struct{ r *Repo }

func (g repoGit) Output(args ...string) ([]byte, error) {
	out, err := g.r.output(args...)
	if err != nil {
		return out, err
	}
	return out, nil
}

func (g repoGit) CombinedOutput(args ...string) ([]byte, error) {
	out, err := g.r.cmd(args...).CombinedOutput()
	if err != nil {
		return out, err
	}
	return out, nil
}

func (g repoGit) Run(args ...string) error {
	err := g.r.cmd(args...).Run()
	if err != nil {
		return err
	}
	return nil
}

func (g repoGit) OutputStdin(stdin io.Reader, args ...string) ([]byte, error) {
	cmd := g.r.cmd(args...)
	cmd.Stdin = stdin
	out, err := cmd.Output()
	if err != nil {
		return out, err
	}
	return out, nil
}

func (g repoGit) Start(args ...string) (gitlocal.Proc, error) {
	return g.r.cmd(args...), nil
}

func (r *Repo) local() *gitlocal.Repo {
	return gitlocal.Open(r.dir, repoGit{r})
}

func (r *Repo) CurrentBranch() (string, error) { return r.local().CurrentBranch() }

func (r *Repo) MergeBase(rev1, rev2 string) (string, error) {
	return r.local().MergeBase(rev1, rev2)
}

func (r *Repo) DirtyEntries() ([]ports.DirtyEntry, error) {
	return r.local().DirtyEntries()
}

func (r *Repo) SetGitConfig(key, value string) error {
	return r.local().SetGitConfig(key, value)
}

func (r *Repo) SetGitConfigWorktree(key, value string) error {
	return r.local().SetGitConfigWorktree(key, value)
}

func (r *Repo) ReadGitConfigWorktree(key string) (string, error) {
	return r.local().ReadGitConfigWorktree(key)
}

func (r *Repo) CommonGitDir() (string, error) { return r.local().CommonGitDir() }

func (r *Repo) ReadGitConfig(key string) (string, error) {
	return r.local().ReadGitConfig(key)
}

func (r *Repo) UnsetGitConfig(key string) error { return r.local().UnsetGitConfig(key) }

func (r *Repo) RevListCount(rangeSpec string) (int, error) {
	return r.local().RevListCount(rangeSpec)
}

func (r *Repo) LogRange(base, head string) ([]ports.LogEntry, error) {
	return r.local().LogRange(base, head)
}

func (r *Repo) ListFilesAtCommit(sha string) ([]string, error) {
	return r.local().ListFilesAtCommit(sha)
}

func (r *Repo) ShowFileAtCommit(sha, path string) ([]byte, error) {
	return r.local().ShowFileAtCommit(sha, path)
}

func (r *Repo) BlobExists(rev, path string) bool { return r.local().BlobExists(rev, path) }

func (r *Repo) HeadSHA() (string, error) { return r.local().HeadSHA() }

func (r *Repo) DiffNameStatusRange(baseSHA, head string) ([]ports.DiffStatusEntry, error) {
	return r.local().DiffNameStatusRange(baseSHA, head)
}

func (r *Repo) ResolveRevision(rev string) (string, error) {
	return r.local().ResolveRevision(rev)
}

func (r *Repo) DiffNameOnlyRange(base, head string) ([]string, error) {
	return r.local().DiffNameOnlyRange(base, head)
}

func (r *Repo) RevListReverse(rev string) ([]string, error) {
	return r.local().RevListReverse(rev)
}

func (r *Repo) CommitterUnixRange(rangeSpec string) ([]int64, error) {
	return r.local().CommitterUnixRange(rangeSpec)
}

func (r *Repo) CommitWalkReverse(rev string) ([]ports.CommitWalkEntry, error) {
	return r.local().CommitWalkReverse(rev)
}

func (r *Repo) BeginFilesBatch() (ports.BlobBatch, error) {
	return r.local().BeginFilesBatch()
}

func (r *Repo) IsAncestor(anc, desc string) (bool, error) {
	return r.local().IsAncestor(anc, desc)
}

func (r *Repo) UpdateRef(ref, sha string) error { return r.local().UpdateRef(ref, sha) }

func (r *Repo) DeleteRef(ref string) error { return r.local().DeleteRef(ref) }

func (r *Repo) FirstParentAfter(base, head string) ([]string, error) {
	return r.local().FirstParentAfter(base, head)
}

func (r *Repo) DiffTwoDot(base, tip string) (string, error) {
	return r.local().DiffTwoDot(base, tip)
}

func (r *Repo) DiffNameOnlyTwoDot(base, tip string) ([]string, error) {
	return r.local().DiffNameOnlyTwoDot(base, tip)
}

func (r *Repo) StablePatchID(diff string) (string, error) {
	return r.local().StablePatchID(diff)
}

func (r *Repo) CommitDiff(sha string) (string, error) { return r.local().CommitDiff(sha) }

func (r *Repo) TreeEntry(rev, path string) (mode, oid string, err error) {
	return r.local().TreeEntry(rev, path)
}
