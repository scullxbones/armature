package gitparse

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLinesAndSplitNUL(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []string{}, Lines(nil))
	assert.Equal(t, []string{}, Lines([]byte("  \n")))
	assert.Equal(t, []string{"a", "b"}, Lines([]byte("a\nb\n")))
	assert.Equal(t, []string{}, SplitNUL(nil))
	assert.Equal(t, []string{"a", "b"}, SplitNUL([]byte("a\x00b\x00")))
}

func TestLogSkipsMalformedLines(t *testing.T) {
	t.Parallel()
	assert.Empty(t, Log(nil))
	raw := "sha\x00subj\x00a@b\x00date\x00p1 p2\nnot-enough\n"
	got := Log([]byte(raw))
	require.Len(t, got, 1)
	assert.Equal(t, "sha", got[0].SHA)
	assert.Equal(t, []string{"p1", "p2"}, got[0].Parents)
	root := Log([]byte("sha\x00subj\x00a@b\x00date\x00\n"))
	require.Len(t, root, 1)
	assert.Nil(t, root[0].Parents)
}

func TestNameStatusZRenameAndPlain(t *testing.T) {
	t.Parallel()
	assert.Empty(t, NameStatusZ(nil))
	got := NameStatusZ([]byte("M\x00a.go\x00R100\x00old.go\x00new.go\x00"))
	require.Len(t, got, 2)
	assert.Equal(t, "M", got[0].Status)
	assert.Equal(t, "a.go", got[0].Path)
	assert.Equal(t, "old.go", got[1].OldPath)
	assert.Equal(t, "new.go", got[1].Path)
	assert.Empty(t, NameStatusZ([]byte("R100\x00only-old\x00")))
	assert.Empty(t, NameStatusZ([]byte("M\x00")))
	copied := NameStatusZ([]byte("C100\x00old.go\x00copy.go\x00"))
	require.Len(t, copied, 1)
	assert.Equal(t, "old.go", copied[0].OldPath)
	assert.Equal(t, "copy.go", copied[0].Path)
	one := NameStatusZ([]byte("M\x00only.go\x00"))
	require.Len(t, one, 1)
	assert.Equal(t, "only.go", one[0].Path)
	rename := NameStatusZ([]byte("R100\x00old.go\x00new.go\x00"))
	require.Len(t, rename, 1)
	assert.Equal(t, "new.go", rename[0].Path)
}

func TestDirtyPorcelainKeepsLeadingSpaceAndRename(t *testing.T) {
	t.Parallel()
	out := []byte(" M tracked.txt\n?? new.txt\n!! skip.log\nR  old.txt -> new.txt\nxx\n")
	got := DirtyPorcelain(out)
	require.Len(t, got, 4)
	assert.Equal(t, "tracked.txt", got[0].Path)
	assert.True(t, got[1].Untracked)
	assert.True(t, got[2].Ignored)
	assert.Equal(t, "old.txt", got[3].OldPath)
	assert.Equal(t, "new.txt", got[3].Path)
	short := DirtyPorcelain([]byte("?? a\nxxx\nR   -> dest\n"))
	require.Len(t, short, 2)
	assert.Equal(t, "a", short[0].Path)
	assert.Equal(t, "", short[1].OldPath)
	assert.Equal(t, "dest", short[1].Path)
}

func TestCommonDirResolvesRelativeAndEmpty(t *testing.T) {
	t.Parallel()
	_, err := CommonDir(t.TempDir(), []byte("\n"))
	require.EqualError(t, err, "git common dir empty")
	repo := t.TempDir()
	got, err := CommonDir(repo, []byte(".git\n"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(filepath.Join(repo, ".git")), got)
	abs := filepath.Join(repo, "abs-git")
	got, err = CommonDir(repo, []byte(abs+"\n"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(abs), got)
}

func TestCommonDirEvalSymlinks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	real := filepath.Join(root, "real")
	require.NoError(t, os.Mkdir(real, 0o750))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(real, link))
	got, err := CommonDir(root, []byte(link+"\n"))
	require.NoError(t, err)
	resolved, err := filepath.EvalSymlinks(real)
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(resolved), got)
}

func TestCommitterUnix(t *testing.T) {
	t.Parallel()
	got, err := CommitterUnix("HEAD", nil)
	require.NoError(t, err)
	assert.Equal(t, []int64{}, got)
	got, err = CommitterUnix("HEAD", []byte("10\n20\n"))
	require.NoError(t, err)
	assert.Equal(t, []int64{10, 20}, got)
	_, err = CommitterUnix("HEAD", []byte("nope\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse committer unix in range HEAD")
	got, err = CommitterUnix("HEAD", []byte("10\n\n20\n"))
	require.NoError(t, err)
	assert.Equal(t, []int64{10, 20}, got)
}

func TestTreeEntry(t *testing.T) {
	t.Parallel()
	mode, oid, err := TreeEntry("HEAD", "f", nil)
	require.NoError(t, err)
	assert.Empty(t, mode)
	assert.Empty(t, oid)
	mode, oid, err = TreeEntry("HEAD", "f", []byte("100644 blob abc123\tf\x00"))
	require.NoError(t, err)
	assert.Equal(t, "100644", mode)
	assert.Equal(t, "abc123", oid)
	_, _, err = TreeEntry("HEAD", "f", []byte("nontab\x00"))
	require.EqualError(t, err, "git ls-tree HEAD -- f: malformed output")
	_, _, err = TreeEntry("HEAD", "f", []byte("100644 blob\tf\x00"))
	require.EqualError(t, err, "git ls-tree HEAD -- f: malformed output")
}

func TestCommitWalkKeepsFirstParentMergeBlock(t *testing.T) {
	t.Parallel()
	merge := gitoid.PadSHA1("a")
	p1 := gitoid.PadSHA1("b")
	p2 := gitoid.PadSHA1("c")
	next := gitoid.PadSHA1("d")
	raw := merge + "\t100\t" + p1 + " " + p2 + "\x00" +
		"\nfrom-first-parent.txt\x00" +
		merge + "\t100\t" + p1 + " " + p2 + "\x00" +
		"\nfrom-second-parent.txt\x00" +
		next + "\t200\t" + merge + "\x00"
	got, err := CommitWalk([]byte(raw))
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, merge, got[0].SHA)
	assert.Equal(t, p1, got[0].FirstParent)
	assert.Equal(t, []string{"from-first-parent.txt"}, got[0].ChangedFiles)
	assert.Equal(t, next, got[1].SHA)
}

func TestCommitWalkHeaderDetectsSHA256(t *testing.T) {
	t.Parallel()
	sha1 := gitoid.PadSHA1("a")
	sha256 := gitoid.PadSHA256("a")
	assert.True(t, isCommitWalkHeader([]byte(sha1+"\t1\t")))
	assert.True(t, isCommitWalkHeader([]byte(sha256+"\t1\t")))
	assert.False(t, isCommitWalkHeader([]byte(sha1[:len(sha1)-1]+"\t1\t")))
	assert.False(t, isCommitWalkHeader([]byte(sha256+"x1\t")))
	assert.False(t, oidTab([]byte("short"), gitoid.LenSHA1))
	assert.False(t, oidTab([]byte(sha1), gitoid.LenSHA1))
	assert.False(t, oidTab([]byte(sha256), gitoid.LenSHA256))
	assert.True(t, oidTab([]byte(sha1+"\t"), gitoid.LenSHA1))
	assert.False(t, oidTab([]byte(sha1+"x"), gitoid.LenSHA1))
}

func TestTruncateForErrBoundary(t *testing.T) {
	t.Parallel()
	exact := strings.Repeat("a", 96)
	assert.Equal(t, exact, truncateForErr([]byte(exact)))
	assert.Equal(t, exact+"…", truncateForErr([]byte(exact+"b")))
}

func TestCommitWalkSHA256AndErrors(t *testing.T) {
	t.Parallel()
	got, err := CommitWalk(nil)
	require.NoError(t, err)
	assert.Empty(t, got)

	merge := gitoid.PadSHA256("a")
	p1 := gitoid.PadSHA256("b")
	raw := merge + "\t100\t" + p1 + "\x00\nops/worker.log\x00"
	got, err = CommitWalk([]byte(raw))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, merge, got[0].SHA)

	_, err = CommitWalk([]byte("not-a-header\x00"))
	require.Error(t, err)
	_, err = CommitWalk([]byte(gitoid.PadSHA1("a") + "\tnotint\t\x00"))
	require.Error(t, err)
	_, err = CommitWalk([]byte(gitoid.PadSHA1("a") + "\t1\tnot-an-oid\x00"))
	require.Error(t, err)
	_, err = CommitWalk([]byte(strings.Repeat("x", 120) + "\x00"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "…")
	_, err = CommitWalk([]byte(gitoid.PadSHA1("a") + "\t1\x00"))
	require.Error(t, err)

	sha := gitoid.PadSHA1("e")
	got, err = CommitWalk([]byte("\x00" + sha + "\t3\t\x00"))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, []string{}, got[0].ChangedFiles)
	assert.Empty(t, got[0].FirstParent)

	got, err = CommitWalk([]byte(sha + "\t4\t"))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, sha, got[0].SHA)
}
