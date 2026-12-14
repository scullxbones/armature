package main

import "io"

// guard is one repo check. guardList is the only enrollment list: CLI names,
// dispatch, and the fail-closed contract all read it.
type guard struct {
	name string
	run  func(root string, stdout, stderr io.Writer) error
}

func guardList(allows []allowEntry) []guard {
	return []guard{
		{name: "source-manifest", run: checkSourceManifest},
		{name: "test-executables", run: checkTestExecutables},
		{name: "git-hermetic", run: func(root string, stdout, stderr io.Writer) error {
			return checkGitHermetic(root, allows, stdout, stderr)
		}},
		{name: "gochecknoglobals-probe", run: checkGochecknoglobalsProbe},
		{name: "golangci-in-tests", run: checkGolangciInTests},
		{name: "object-id", run: func(root string, stdout, stderr io.Writer) error {
			return checkObjectID(root, allows, stdout, stderr)
		}},
		{name: "residual-trls", run: func(root string, stdout, stderr io.Writer) error {
			return checkResidualTrls(root, allows, stdout, stderr)
		}},
		{name: "git-network", run: checkGitNetwork},
		{name: "err-swallow", run: checkErrSwallow},
		{name: "rev-verify", run: checkRevVerify},
	}
}
