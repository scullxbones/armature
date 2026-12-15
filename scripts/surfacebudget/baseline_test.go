package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSameCountSwapFails_REQ_SURFBASE(t *testing.T) {
	t.Parallel()
	prev := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha", "Beta"}},
	}}
	current := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha", "Gamma"}},
	}}
	err := checkGrowth(prev, current)
	if err == nil {
		t.Fatal("same-count swap must fail")
	}
	msg := err.Error()
	if !strings.Contains(msg, "FAIL: internal/pkg exported surface grew 2 -> 2") {
		t.Fatalf("growth message: %s", msg)
	}
	if !strings.Contains(msg, "new identifiers: Gamma") {
		t.Fatalf("missing new name: %s", msg)
	}
}

func TestAddWithRemovalsFails_REQ_SURFBASE(t *testing.T) {
	t.Parallel()
	prev := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha", "Beta", "Delta"}},
	}}
	current := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha", "Gamma"}},
	}}
	err := checkGrowth(prev, current)
	if err == nil {
		t.Fatal("a new name must fail even when the count shrinks")
	}
	msg := err.Error()
	if !strings.Contains(msg, "FAIL: internal/pkg exported surface grew 3 -> 2") {
		t.Fatalf("growth message: %s", msg)
	}
	if !strings.Contains(msg, "Gamma") {
		t.Fatalf("missing new name: %s", msg)
	}
}

func TestGrowthReportsNameCounts_REQ_SURFBASE(t *testing.T) {
	t.Parallel()
	prev := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha", "Beta"}},
	}}
	current := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha", "Beta", "Gamma"}},
	}}
	err := checkGrowth(prev, current)
	if err == nil {
		t.Fatal("added name must fail")
	}
	if !strings.Contains(err.Error(), "FAIL: internal/pkg exported surface grew 2 -> 3") {
		t.Fatalf("growth message: %s", err.Error())
	}
}

func TestShrinkWithNoNewNamePasses_REQ_SURFBASE(t *testing.T) {
	t.Parallel()
	prev := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha", "Beta"}},
	}}
	current := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha"}},
	}}
	if err := checkGrowth(prev, current); err != nil {
		t.Fatal(err)
	}
}

func TestWriteOmitsCount_REQ_SURFBASE(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	pkgDir := filepath.Join(root, "internal", "pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := []byte("package pkg\n\nfunc Alpha() {}\n")
	if err := os.WriteFile(filepath.Join(pkgDir, "pkg.go"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanInternal(root)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, baselineRel)
	if err := writeBaseline(path, current); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"count"`)) {
		t.Fatalf("baseline still stores count:\n%s", data)
	}
	prev, err := readBaseline(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkGrowth(prev, current); err != nil {
		t.Fatal(err)
	}
	got := prev.Packages["internal/pkg"].Names
	if len(got) != 1 || got[0] != "Alpha" {
		t.Fatalf("names: %#v", got)
	}
}

func TestStoredCountDoesNotOverrideNames_REQ_SURFBASE(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "baseline.json")
	raw := []byte(`{"packages":{"internal/pkg":{"count":99,"names":["Alpha","Beta"]}}}`)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	prev, err := readBaseline(path)
	if err != nil {
		t.Fatal(err)
	}
	same := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha", "Beta"}},
	}}
	if err := checkGrowth(prev, same); err != nil {
		t.Fatalf("matching names must pass when a stored count disagrees: %v", err)
	}
	swapped := baseline{Packages: map[string]packageSurface{
		"internal/pkg": {Names: []string{"Alpha", "Gamma"}},
	}}
	err = checkGrowth(prev, swapped)
	if err == nil || !strings.Contains(err.Error(), "grew 2 -> 2") {
		t.Fatalf("stored count must not hide a swap: %v", err)
	}
}
