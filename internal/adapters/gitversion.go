package adapters

import (
	"bytes"
	"context"
	"fmt"
)

// MinGitVersion is the documented and enforced Git floor. Armature requires
// Git 2.34+ (November 2021) so production walks can rely on
// --diff-merges=separate without older-git shims. Callers that need a
// higher feature gate (for example log.diffMerges=remerge, Git ≥2.36)
// should use Version.AtLeast.
func MinGitVersion() Version {
	return Version{Major: 2, Minor: 34, Patch: 0}
}

// DetectGitVersion runs `git --version` under environ (nil = process env)
// and parses the installed triple. Shared by the CLI min gate and by tests
// that feature-gate on higher versions (for example Git ≥2.36).
func DetectGitVersion(environ []string) (Version, error) {
	cmd := CommandGit(context.Background(), environ, "--version")
	out, err := cmd.Output()
	if err != nil {
		return Version{}, fmt.Errorf("git --version: %w", err)
	}
	return ParseGitVersionOutput(string(bytes.TrimSpace(out)))
}

// CheckMinGitVersion returns a clear error when have is below MinGitVersion.
// The message always names the installed and required versions.
func CheckMinGitVersion(have Version) error {
	if have.AtLeast(MinGitVersion()) {
		return nil
	}
	return fmt.Errorf("installed git %s is below the required minimum git %s", have, MinGitVersion())
}

// RequireMinGit detects the installed git and enforces MinGitVersion.
func RequireMinGit(environ []string) error {
	have, err := DetectGitVersion(environ)
	if err != nil {
		return err
	}
	return CheckMinGitVersion(have)
}
