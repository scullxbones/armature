package adapters

import (
	"io"

	"github.com/scullxbones/armature/internal/gitlocal"
	"github.com/scullxbones/armature/internal/ports"
)

type clientGit struct{ c *Client }

func (g clientGit) Output(args ...string) ([]byte, error) {
	out, err := g.c.cmd(args...).Output()
	if err != nil {
		return out, err
	}
	return out, nil
}

func (g clientGit) CombinedOutput(args ...string) ([]byte, error) {
	out, err := g.c.cmd(args...).CombinedOutput()
	if err != nil {
		return out, err
	}
	return out, nil
}

func (g clientGit) Run(args ...string) error {
	err := g.c.cmd(args...).Run()
	if err != nil {
		return err
	}
	return nil
}

func (g clientGit) OutputStdin(stdin io.Reader, args ...string) ([]byte, error) {
	cmd := g.c.cmd(args...)
	cmd.Stdin = stdin
	out, err := cmd.Output()
	if err != nil {
		return out, err
	}
	return out, nil
}

func (g clientGit) Start(args ...string) (gitlocal.Proc, error) {
	return g.c.cmd(args...), nil
}

func (c *Client) local() *gitlocal.Repo {
	return gitlocal.Open(c.repoPath, clientGit{c})
}

func (c *Client) CurrentBranch() (string, error) { return c.local().CurrentBranch() }

func (c *Client) MergeBase(rev1, rev2 string) (string, error) {
	return c.local().MergeBase(rev1, rev2)
}

func (c *Client) DirtyEntries() ([]DirtyEntry, error) {
	return c.local().DirtyEntries()
}

func (c *Client) SetGitConfig(key, value string) error {
	return c.local().SetGitConfig(key, value)
}

func (c *Client) SetGitConfigWorktree(key, value string) error {
	return c.local().SetGitConfigWorktree(key, value)
}

func (c *Client) ReadGitConfigWorktree(key string) (string, error) {
	return c.local().ReadGitConfigWorktree(key)
}

func (c *Client) CommonGitDir() (string, error) { return c.local().CommonGitDir() }

func (c *Client) ReadGitConfig(key string) (string, error) {
	return c.local().ReadGitConfig(key)
}

func (c *Client) UnsetGitConfig(key string) error { return c.local().UnsetGitConfig(key) }

func (c *Client) RevListCount(rangeSpec string) (int, error) {
	return c.local().RevListCount(rangeSpec)
}

func (c *Client) LogRange(base, head string) ([]LogEntry, error) {
	return c.local().LogRange(base, head)
}

func (c *Client) ListFilesAtCommit(sha string) ([]string, error) {
	return c.local().ListFilesAtCommit(sha)
}

func (c *Client) ShowFileAtCommit(sha, path string) ([]byte, error) {
	return c.local().ShowFileAtCommit(sha, path)
}

func (c *Client) BlobExists(rev, path string) bool { return c.local().BlobExists(rev, path) }

func (c *Client) HeadSHA() (string, error) { return c.local().HeadSHA() }

func (c *Client) DiffNameStatusRange(baseSHA, head string) ([]DiffStatusEntry, error) {
	return c.local().DiffNameStatusRange(baseSHA, head)
}

func (c *Client) ResolveRevision(rev string) (string, error) {
	return c.local().ResolveRevision(rev)
}

func (c *Client) DiffNameOnlyRange(base, head string) ([]string, error) {
	return c.local().DiffNameOnlyRange(base, head)
}

func (c *Client) RevListReverse(rev string) ([]string, error) {
	return c.local().RevListReverse(rev)
}

func (c *Client) CommitterUnixRange(rangeSpec string) ([]int64, error) {
	return c.local().CommitterUnixRange(rangeSpec)
}

func (c *Client) CommitWalkReverse(rev string) ([]CommitWalkEntry, error) {
	return c.local().CommitWalkReverse(rev)
}

func (c *Client) BeginFilesBatch() (ports.BlobBatch, error) {
	return c.local().BeginFilesBatch()
}

func (c *Client) IsAncestor(anc, desc string) (bool, error) {
	return c.local().IsAncestor(anc, desc)
}

func (c *Client) FirstParent(sha string) (parent string, ok bool, err error) {
	return c.local().FirstParent(sha)
}

func (c *Client) UpdateRef(ref, sha string) error { return c.local().UpdateRef(ref, sha) }

func (c *Client) DeleteRef(ref string) error { return c.local().DeleteRef(ref) }

func (c *Client) FirstParentAfter(base, head string) ([]string, error) {
	return c.local().FirstParentAfter(base, head)
}

func (c *Client) DiffTwoDot(base, tip string) (string, error) {
	return c.local().DiffTwoDot(base, tip)
}

func (c *Client) DiffNameOnlyTwoDot(base, tip string) ([]string, error) {
	return c.local().DiffNameOnlyTwoDot(base, tip)
}

func (c *Client) StablePatchID(diff string) (string, error) {
	return c.local().StablePatchID(diff)
}

func (c *Client) CommitDiff(sha string) (string, error) { return c.local().CommitDiff(sha) }

func (c *Client) TreeEntry(rev, path string) (mode, oid string, err error) {
	return c.local().TreeEntry(rev, path)
}
