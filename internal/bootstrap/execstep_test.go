package bootstrap

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type stepLog struct {
	got  []string
	fail string
}

func (s *stepLog) err(op string) error {
	if s.fail == op {
		return errors.New(op + " broke")
	}
	return nil
}

func (s *stepLog) prepare(stage []string) error {
	s.got = append(s.got, "prepare:"+strings.Join(stage, ","))
	return s.err("prepare")
}

func (s *stepLog) warn() { s.got = append(s.got, "warn") }

func (s *stepLog) note(msg string) { s.got = append(s.got, "note:"+msg) }

func (s *stepLog) printStatus() { s.got = append(s.got, "print") }

func (s *stepLog) copyLegacy(msg string) error {
	s.got = append(s.got, "copy:"+msg)
	return s.err("copy")
}

func (s *stepLog) writeConfig(source string) error {
	s.got = append(s.got, "config:"+source)
	return s.err("config")
}

func (s *stepLog) commit(kind, scope, msg string, stage []string) error {
	s.got = append(s.got, "commit:"+kind+"|"+scope+"|"+msg+"|"+strings.Join(stage, ","))
	return s.err("commit")
}

func (s *stepLog) gitignore() error {
	s.got = append(s.got, "gitignore")
	return s.err("gitignore")
}

func (s *stepLog) schema() error {
	s.got = append(s.got, "schema")
	return s.err("schema")
}

func (s *stepLog) hooks() error {
	s.got = append(s.got, "hooks")
	return s.err("hooks")
}

func (s *stepLog) install() error {
	s.got = append(s.got, "install")
	return s.err("install")
}

func (s *stepLog) obsolete() error {
	s.got = append(s.got, "obsolete")
	return s.err("obsolete")
}

func (s *stepLog) worker() error {
	s.got = append(s.got, "worker")
	return s.err("worker")
}

func (s *stepLog) collapse() error {
	s.got = append(s.got, "collapse")
	return s.err("collapse")
}

func (s *stepLog) scaffolding() error {
	s.got = append(s.got, "scaffolding")
	return s.err("scaffolding")
}

func (s *stepLog) run(kind, scope, msg, source string, stage []string) error {
	return execStep(kind, scope, msg, source, stage,
		s.prepare, s.warn, s.note, s.printStatus, s.copyLegacy, s.writeConfig, s.commit,
		s.gitignore, s.schema, s.hooks, s.install, s.obsolete, s.worker, s.collapse, s.scaffolding,
	)
}

func TestExecStepDispatchesEachKind_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	stage := []string{"ops", "hooks"}
	cases := []struct {
		kind string
		want string
	}{
		{kind: "prepare-dirs", want: "prepare:ops,hooks"},
		{kind: "warn-legacy-config", want: "warn"},
		{kind: "note-backups", want: "note:note-msg"},
		{kind: "print-status", want: "print"},
		{kind: "copy-legacy", want: "copy:note-msg"},
		{kind: "write-config", want: "config:legacy"},
		{kind: "write-init-config", want: "config:legacy"},
		{kind: "commit-migrated", want: "commit:commit-migrated|scope|note-msg|ops,hooks"},
		{kind: "commit-init-config", want: "commit:commit-init-config|scope|note-msg|ops,hooks"},
		{kind: "write-gitignore", want: "gitignore"},
		{kind: "write-schema", want: "schema"},
		{kind: "write-hook-templates", want: "hooks"},
		{kind: "install-hooks", want: "install"},
		{kind: "commit-obsolete-hooks", want: "obsolete"},
		{kind: "ensure-worker", want: "worker"},
		{kind: "chain-collapse", want: "collapse"},
		{kind: "commit-scaffolding", want: "scaffolding"},
	}
	for _, tc := range cases {
		log := &stepLog{}
		require.NoError(t, log.run(tc.kind, "scope", "note-msg", "legacy", stage), tc.kind)
		require.Equal(t, []string{tc.want}, log.got, tc.kind)
	}
}

func TestExecStepSetupRejectsUnroutedKind_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	err := execStepSetup("nope", "msg", "legacy", nil, nil, nil, nil, nil, nil, nil)
	require.EqualError(t, err, "unknown repo setup step nope")
}

func TestExecStepUnknownKind_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	log := &stepLog{}
	err := log.run("exclude", "scope", "msg", "default", nil)
	require.EqualError(t, err, "unknown repo setup step exclude")
	require.Empty(t, log.got)
}

func TestExecStepReturnsEffectError_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	for _, op := range []struct{ kind, fail, text string }{
		{"prepare-dirs", "prepare", "prepare broke"},
		{"copy-legacy", "copy", "copy broke"},
		{"write-config", "config", "config broke"},
		{"commit-migrated", "commit", "commit broke"},
		{"write-gitignore", "gitignore", "gitignore broke"},
		{"write-schema", "schema", "schema broke"},
		{"write-hook-templates", "hooks", "hooks broke"},
		{"install-hooks", "install", "install broke"},
		{"commit-obsolete-hooks", "obsolete", "obsolete broke"},
		{"ensure-worker", "worker", "worker broke"},
		{"chain-collapse", "collapse", "collapse broke"},
		{"commit-scaffolding", "scaffolding", "scaffolding broke"},
	} {
		log := &stepLog{fail: op.fail}
		err := log.run(op.kind, "scope", "msg", "legacy", []string{"ops"})
		require.EqualError(t, err, op.text, op.kind)
	}
}
