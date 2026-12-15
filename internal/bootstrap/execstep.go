package bootstrap

import "fmt"

// ExecStep runs one repo-setup effect chosen by kind. The callbacks are the
// shell's filesystem, git, and print effects. scope, msg, source, and stage
// are the fields Drive.At already returned for this step. An unknown kind is
// an error. This function does not touch git, the filesystem, or the clock.
func ExecStep(
	kind, scope, msg, source string,
	stage []string,
	prepare func(stage []string) error,
	warn func(),
	note func(msg string),
	printStatus func(),
	copyLegacy func(msg string) error,
	writeConfig func(source string) error,
	commit func(kind, scope, msg string, stage []string) error,
	gitignore func() error,
	schema func() error,
	hookTemplates func() error,
	installHooks func() error,
	obsoleteHooks func() error,
	worker func() error,
	collapse func() error,
	scaffolding func() error,
) error {
	switch kind {
	case "prepare-dirs", "warn-legacy-config", "note-backups", "print-status", "copy-legacy", "write-config", "write-init-config":
		return execStepSetup(kind, msg, source, stage, prepare, warn, note, printStatus, copyLegacy, writeConfig)
	default:
		return execStepCommit(kind, scope, msg, stage, commit, gitignore, schema, hookTemplates, installHooks, obsoleteHooks, worker, collapse, scaffolding)
	}
}

func execStepSetup(
	kind, msg, source string,
	stage []string,
	prepare func([]string) error,
	warn func(),
	note func(string),
	printStatus func(),
	copyLegacy func(string) error,
	writeConfig func(string) error,
) error {
	switch kind {
	case "prepare-dirs":
		return prepare(stage)
	case "warn-legacy-config":
		warn()
		return nil
	case "note-backups":
		note(msg)
		return nil
	case "print-status":
		printStatus()
		return nil
	case "copy-legacy":
		return copyLegacy(msg)
	case "write-config", "write-init-config":
		return writeConfig(source)
	default:
		return fmt.Errorf("unknown repo setup step %s", kind)
	}
}

func execStepCommit(
	kind, scope, msg string,
	stage []string,
	commit func(string, string, string, []string) error,
	gitignore, schema, hookTemplates, installHooks, obsoleteHooks, worker, collapse, scaffolding func() error,
) error {
	switch kind {
	case "commit-migrated", "commit-init-config":
		return commit(kind, scope, msg, stage)
	case "write-gitignore":
		return gitignore()
	case "write-schema":
		return schema()
	case "write-hook-templates":
		return hookTemplates()
	case "install-hooks":
		return installHooks()
	case "commit-obsolete-hooks":
		return obsoleteHooks()
	case "ensure-worker":
		return worker()
	case "chain-collapse":
		return collapse()
	case "commit-scaffolding":
		return scaffolding()
	default:
		return fmt.Errorf("unknown repo setup step %s", kind)
	}
}
