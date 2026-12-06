package portfake

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/ports"
)

func TestDiskMethodsCoverThePort(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	d := Disk{}
	if err := d.MkdirAll(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sub", "f.txt")
	if err := d.WriteFile(path, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := d.ReadFile(path)
	if err != nil || string(got) != "hi" {
		t.Fatalf("ReadFile=%q %v", got, err)
	}
	ok, dirBit, err := d.Stat(path)
	if err != nil || !ok || dirBit {
		t.Fatalf("Stat file ok=%v dir=%v err=%v", ok, dirBit, err)
	}
	ok, dirBit, err = d.Stat(filepath.Join(dir, "sub"))
	if err != nil || !ok || !dirBit {
		t.Fatalf("Stat dir ok=%v dir=%v err=%v", ok, dirBit, err)
	}
	ok, _, err = d.Stat(filepath.Join(dir, "missing"))
	if err != nil || ok {
		t.Fatalf("missing stat ok=%v err=%v", ok, err)
	}
	if !d.StatFile(path) || d.StatFile(filepath.Join(dir, "nope")) {
		t.Fatal("StatFile")
	}
	logPath := filepath.Join(dir, "ops.log")
	if err := d.Append(logPath, []byte("{\"a\":1}\n")); err != nil {
		t.Fatal(err)
	}
	wrote, err := d.AppendIf(logPath, []byte("{\"b\":2}\n"), func() (bool, error) { return true, nil })
	if err != nil || !wrote {
		t.Fatalf("AppendIf wrote=%v err=%v", wrote, err)
	}
	lines, err := d.ReadLogFromOffset(logPath, 0)
	if err != nil || len(lines) != 2 {
		t.Fatalf("lines=%q err=%v", lines, err)
	}
	ops := filepath.Join(dir, "logs")
	if err := d.MkdirAll(ops, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := d.WriteFile(filepath.Join(ops, "w.log"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	names, err := d.ListLogFiles(ops)
	if err != nil || len(names) != 1 {
		t.Fatalf("logs=%v %v", names, err)
	}
	if err := d.WriteIssueJSON(dir, "T1", map[string]int{"n": 1}); err != nil {
		t.Fatal(err)
	}
	var payload map[string]int
	if err := d.LoadIssueJSON(filepath.Join(dir, "T1.json"), &payload); err != nil || payload["n"] != 1 {
		t.Fatalf("issue %+v %v", payload, err)
	}
	ids, err := d.ReadIssuesDir(dir)
	if err != nil || len(ids) == 0 {
		t.Fatalf("issues %v %v", ids, err)
	}
	if err := d.RemoveIssueJSON(dir, "T1"); err != nil {
		t.Fatal(err)
	}
	ckpt := filepath.Join(dir, "ckpt.json")
	if err := d.WriteCheckpointJSON(ckpt, map[string]int{"n": 3}); err != nil {
		t.Fatal(err)
	}
	var ck map[string]int
	if err := d.LoadCheckpointJSON(ckpt, &ck); err != nil || ck["n"] != 3 {
		t.Fatal(err)
	}
	if err := d.WriteManifestFile(dir, []byte("manifest")); err != nil {
		t.Fatal(err)
	}
	if raw, err := d.ReadManifestFile(dir); err != nil || string(raw) != "manifest" {
		t.Fatalf("manifest %q %v", raw, err)
	}
	if err := d.WriteCacheFile(dir, "abc", []byte("cached")); err != nil {
		t.Fatal(err)
	}
	if raw, err := d.ReadCacheFile(dir, "abc"); err != nil || string(raw) != "cached" {
		t.Fatalf("cache %q %v", raw, err)
	}
	cfg := filepath.Join(dir, "cfg.json")
	if err := d.WriteConfigFile(cfg, map[string]string{"mode": "dual"}); err != nil {
		t.Fatal(err)
	}
	cov := filepath.Join(dir, "cov.json")
	if err := d.WriteCoverageFile(cov, map[string]int{"total": 1}); err != nil {
		t.Fatal(err)
	}
	if raw, err := d.ReadCoverageFile(cov); err != nil || !bytes.Contains(raw, []byte("total")) {
		t.Fatalf("cov %q %v", raw, err)
	}
	if err := SimulatePendingMarker(logPath, 0, []byte("{\"a\":1}\n")); err != nil {
		t.Fatal(err)
	}
}

func TestHooksExecute(t *testing.T) {
	t.Parallel()
	h := Hooks{}
	if err := h.Execute("pre", nil, ports.HookInput{}); err != nil {
		t.Fatal(err)
	}
	allow := writeHook(t, `{"allowed":true}`)
	if err := h.Execute("pre", []string{allow}, ports.HookInput{IssueID: "T1"}); err != nil {
		t.Fatal(err)
	}
	reject := writeHook(t, `{"allowed":false,"message":"no"}`)
	if err := h.Execute("pre", []string{reject}, ports.HookInput{}); err == nil {
		t.Fatal("reject")
	}
	bad := writeHook(t, `not-json`)
	if err := h.Execute("pre", []string{bad}, ports.HookInput{}); err == nil {
		t.Fatal("invalid output")
	}
	if err := h.Execute("pre", []string{"/nonexistent/hook-bin"}, ports.HookInput{}); err == nil {
		t.Fatal("missing binary")
	}
	io := IO()
	if io.FS == nil || io.Git == nil || io.Exec == nil || io.Hooks == nil {
		t.Fatal("IO bundle")
	}
}

func writeHook(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hook.sh")
	script := "#!/bin/sh\nprintf '%s\\n' '" + body + "'\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(context.Background(), path)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	var probe map[string]any
	_ = json.Unmarshal([]byte(body), &probe)
	return path
}
