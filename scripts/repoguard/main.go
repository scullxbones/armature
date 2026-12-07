// Repo guards over Go syntax and constant-folded values, not rg/awk text.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	check := "all"
	root := "."
	names := checkNames()
	for len(args) > 0 {
		switch args[0] {
		case "-check":
			if len(args) < 2 {
				fmt.Fprintf(stderr, "FAIL: -check requires %s\n", names)
				return 2
			}
			check = args[1]
			args = args[2:]
		case "-h", "-help", "--help":
			fmt.Fprintf(stderr, "usage: repoguard [-check %s] [repo-root]\n", names)
			return 0
		default:
			if strings.HasPrefix(args[0], "-") {
				fmt.Fprintf(stderr, "FAIL: unknown flag %s\n", args[0])
				return 2
			}
			root = args[0]
			args = args[1:]
		}
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		fmt.Fprintf(stderr, "FAIL: %v\n", err)
		return 1
	}
	root = abs

	var failed bool
	known := false
	for _, g := range guardList(allowlist()) {
		if check != "all" && check != g.name {
			continue
		}
		known = true
		if err := g.run(root, stdout, stderr); err != nil {
			failed = true
		}
	}
	if !known {
		fmt.Fprintf(stderr, "FAIL: unknown check %s\n", check)
		return 2
	}
	if failed {
		return 1
	}
	return 0
}

func checkNames() string {
	gs := guardList(nil)
	names := make([]string, 0, len(gs)+1)
	for _, g := range gs {
		names = append(names, g.name)
	}
	names = append(names, "all")
	return strings.Join(names, "|")
}
