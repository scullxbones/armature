package main

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// revVerifyFix is the remediation named on every failure. #571 is the call
// site that first appended ^{commit} so an absent full sha takes the
// missing-object path. ^{object} is the same existence check when the caller
// must get that object's own id back.
const revVerifyFix = "append ^{commit} so an absent full sha fails; see #571. " +
	"Use ^{object} when the caller must get that same object's id back (annotated tag, tree, or blob)."

// objectForcingTail matches a git revision suffix that cannot succeed unless
// the named object exists. ^{object} and ^{commit} are the peels from #571.
// A parent (^, ^N) or ancestor (~, ~N) suffix also reads the object.
var objectForcingTail = regexp.MustCompile(
	`(?:\^\{(?:commit|object|tree|blob|tag)\}|\^\{\}|\^[0-9]*|~[0-9]*)$`,
)

func checkRevVerify(root string, stdout, stderr io.Writer) error {
	if err := requireGoMod(root); err != nil {
		fmt.Fprintf(stderr, "FAIL: %v\n", err)
		return err
	}
	hits, err := revVerifyGo(root)
	if err != nil {
		fmt.Fprintf(stderr, "FAIL: %v\n", err)
		return err
	}
	scriptHits, err := revVerifyScripts(root)
	if err != nil {
		fmt.Fprintf(stderr, "FAIL: %v\n", err)
		return err
	}
	hits = append(hits, scriptHits...)
	if len(hits) > 0 {
		fmt.Fprintln(stderr, "FAIL: git rev-parse --verify without an object peel:")
		for _, h := range hits {
			fmt.Fprintln(stderr, h)
		}
		fmt.Fprintln(stderr, revVerifyFix)
		return fmt.Errorf("rev-verify")
	}
	fmt.Fprintln(stdout, "OK: rev-parse --verify revisions force the object to exist")
	return nil
}

func objectForcingRevision(s string) bool {
	return objectForcingTail.MatchString(s)
}

func constSuffix(expr ast.Expr, strs map[string]string) (string, bool) {
	if s, ok := foldString(expr, strs); ok {
		return s, true
	}
	switch e := expr.(type) {
	case *ast.BinaryExpr:
		if e.Op.String() != "+" {
			return "", false
		}
		return constSuffix(e.Y, strs)
	case *ast.ParenExpr:
		return constSuffix(e.X, strs)
	default:
		return "", false
	}
}

type rvArg struct {
	expr   ast.Expr
	known  bool
	val    string
	forces bool // peel was visible when this slice element was copied
}

func rvArgFromExpr(e ast.Expr, env *factEnv) rvArg {
	if s, ok := foldString(e, env.strs); ok {
		return rvArg{expr: e, known: true, val: s}
	}
	return rvArg{expr: e}
}

func forcesFromArg(a rvArg, strs map[string]string) bool {
	if a.forces {
		return true
	}
	if a.known && objectForcingRevision(a.val) {
		return true
	}
	if a.expr == nil {
		return false
	}
	s, ok := constSuffix(a.expr, strs)
	return ok && objectForcingRevision(s)
}

// snapshotArg freezes a slice element at the composite or append that copies it.
// A later assignment to the source identifier does not change the copy.
func snapshotArg(e ast.Expr, env *factEnv) rvArg {
	if s, ok := foldString(e, env.strs); ok {
		return rvArg{known: true, val: s, forces: objectForcingRevision(s)}
	}
	if s, ok := constSuffix(e, env.strs); ok && objectForcingRevision(s) {
		return rvArg{forces: true}
	}
	return rvArg{}
}

func snapshotSlice(expr ast.Expr, env *factEnv) ([]rvArg, bool) {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return snapshotSlice(e.X, env)
	case *ast.Ident:
		if e.Name == "nil" {
			return []rvArg{}, true
		}
		snap, ok := env.sliceSnap[e.Name]
		if !ok {
			return nil, false
		}
		return append([]rvArg(nil), snap...), true
	case *ast.CompositeLit:
		out := make([]rvArg, 0, len(e.Elts))
		for _, elt := range e.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elt = kv.Value
			}
			out = append(out, snapshotArg(elt, env))
		}
		return out, true
	case *ast.CallExpr:
		if !isAppend(e.Fun) || len(e.Args) == 0 {
			return nil, false
		}
		base, ok := snapshotSlice(e.Args[0], env)
		if !ok {
			return nil, false
		}
		for i, a := range e.Args[1:] {
			spread := e.Ellipsis.IsValid() && i == len(e.Args[1:])-1
			if spread {
				more, mok := snapshotSlice(a, env)
				if !mok {
					return nil, false
				}
				base = append(base, more...)
				continue
			}
			base = append(base, snapshotArg(a, env))
		}
		return base, true
	default:
		return nil, false
	}
}

func expandArgv(exprs []ast.Expr, ellipsis bool, env *factEnv) []rvArg {
	if len(exprs) == 0 {
		return nil
	}
	if ellipsis && len(exprs) == 1 {
		if snap, ok := snapshotSlice(exprs[0], env); ok {
			return snap
		}
		if sv, ok := evalSlice(exprs[0], env); ok {
			out := make([]rvArg, len(sv))
			for i, el := range sv {
				out[i] = rvArg{known: el.known, val: el.val, forces: el.known && objectForcingRevision(el.val)}
			}
			return out
		}
		return []rvArg{{expr: exprs[0]}}
	}
	var out []rvArg
	for i, e := range exprs {
		if ellipsis && i == len(exprs)-1 {
			out = append(out, expandArgv([]ast.Expr{e}, true, env)...)
			continue
		}
		out = append(out, rvArgFromExpr(e, env))
	}
	return out
}

func revVerifyGo(root string) ([]string, error) {
	files, fset, err := parseProdGo(root)
	if err != nil {
		return nil, err
	}
	byDir := map[string][]parsedFile{}
	for _, pf := range files {
		dir := dirOf(pf.rel)
		byDir[dir] = append(byDir[dir], pf)
	}
	forwarders := map[string]map[string]builderRef{}
	for dir, pfs := range byDir {
		forwarders[dir] = discoverForwarders(pfs)
	}
	var hits []string
	for _, pf := range files {
		base := fileFacts(pf.file)
		dir := dirOf(pf.rel)
		for _, decl := range pf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name == nil || fn.Body == nil {
				continue
			}
			env := base.clone()
			walkBlock(fn.Body, env, walkCtx{
				fn:         fn.Name.Name,
				rel:        pf.rel,
				imports:    pf.imports,
				forwarders: forwarders[dir],
				fset:       fset,
				skipNet:    true,
				enterLit:   true,
				onArgv: func(call *ast.CallExpr, argv []ast.Expr, ellipsis bool, env *factEnv) {
					args := expandArgv(argv, ellipsis, env)
					problem := revVerifyArgv(args, env.strs)
					if problem == "" {
						return
					}
					hits = append(hits, formatHit(fset, call.Pos(), pf.rel, problem))
				},
			})
		}
	}
	return hits, nil
}

func revVerifyArgv(args []rvArg, strs map[string]string) string {
	sawParse, sawVerify := false, false
	for _, a := range args {
		if !a.known {
			continue
		}
		if a.val == "rev-parse" {
			sawParse = true
		}
		if a.val == "--verify" {
			sawVerify = true
		}
	}
	if !sawParse || !sawVerify {
		return ""
	}
	return classifyRevVerify(args, strs)
}

func classifyRevVerify(args []rvArg, strs map[string]string) string {
	i := 0
	for i < len(args) {
		a := args[i]
		if !a.known {
			return "unclassifiable git arguments before the subcommand"
		}
		if !strings.HasPrefix(a.val, "-") {
			break
		}
		name, attached := splitOpt(a.val)
		if attached {
			if !knownGitOpt(name) && !knownRevParseOpt(name) {
				return "unclassifiable git option " + name
			}
			i++
			continue
		}
		if gitOptTakesValue(name) {
			if i+1 >= len(args) {
				return "unclassifiable git option " + name
			}
			i += 2
			continue
		}
		if gitGlobalNoValue(name) {
			i++
			continue
		}
		return "unclassifiable git option " + name
	}
	if i >= len(args) || !args[i].known || args[i].val != "rev-parse" {
		return "unclassifiable rev-parse --verify invocation"
	}
	i++
	sawVerify := false
	var revs []rvArg
	for i < len(args) {
		a := args[i]
		if a.known && a.val == "--" {
			revs = append(revs, args[i+1:]...)
			break
		}
		if a.known && strings.HasPrefix(a.val, "-") {
			name, attached := splitOpt(a.val)
			if name == "--verify" {
				sawVerify = true
			}
			if attached {
				if !knownRevParseOpt(name) {
					return "unclassifiable rev-parse option " + name
				}
				i++
				continue
			}
			if name == "--short" && i+1 < len(args) && args[i+1].known && allDigits(args[i+1].val) {
				i += 2
				continue
			}
			if revParseNoValue(name) {
				i++
				continue
			}
			if revParseTakesValue(name) {
				if i+1 >= len(args) {
					return "unclassifiable rev-parse option " + name
				}
				i += 2
				continue
			}
			return "unclassifiable rev-parse option " + name
		}
		revs = append(revs, a)
		i++
	}
	if !sawVerify {
		return ""
	}
	if len(revs) == 0 {
		return "rev-parse --verify has no revision"
	}
	for _, r := range revs {
		if forcesFromArg(r, strs) {
			continue
		}
		shown := "revision"
		if r.known {
			shown = r.val
		}
		return "revision " + shown + " lacks an object peel"
	}
	return ""
}

func splitOpt(tok string) (string, bool) {
	name, _, ok := strings.Cut(tok, "=")
	return name, ok
}

func knownGitOpt(name string) bool {
	return gitOptTakesValue(name) || gitGlobalNoValue(name)
}

func knownRevParseOpt(name string) bool {
	return revParseNoValue(name) || revParseTakesValue(name)
}

func gitGlobalNoValue(opt string) bool {
	switch opt {
	case "--bare", "--no-replace-objects", "--literal-pathspecs", "--glob-pathspecs",
		"--noglob-pathspecs", "--icase-pathspecs", "-p", "--paginate", "--no-pager",
		"--no-optional-locks":
		return true
	default:
		return false
	}
}

func revParseNoValue(opt string) bool {
	switch opt {
	case "--verify", "--quiet", "-q", "--end-of-options", "--revs-only", "--no-revs",
		"--flags", "--no-flags", "--symbolic", "--symbolic-full-name", "--sq", "--sq-quote",
		"--abbrev-ref", "--keep-dashdash", "--stop-at-non-option", "--stuck-long",
		"--absolute-git-dir", "--is-inside-work-tree", "--is-bare-repository",
		"--is-inside-git-dir", "--show-cdup", "--show-prefix", "--show-toplevel",
		"--show-superproject-working-tree", "--shared-index-path", "--git-common-dir",
		"--local-env-vars", "--short":
		return true
	default:
		return false
	}
}

func revParseTakesValue(opt string) bool {
	switch opt {
	case "--default", "--prefix", "--path-format", "--output-encoding", "--since",
		"--after", "--until", "--before", "--resolve-git-dir", "--git-path":
		return true
	default:
		return false
	}
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func revVerifyScripts(root string) ([]string, error) {
	rels, err := trackedRels(root)
	if err != nil {
		return nil, err
	}
	var hits []string
	for _, rel := range rels {
		hits = append(hits, scanScriptRel(root, rel)...)
	}
	return hits, nil
}

// trackedRels is the script input. A directory that is not a git work tree has
// no tracked files, so ignored trees such as .worktrees/ are not scanned.
// ls-files failure inside a work tree is an error, not an empty pass.
func trackedRels(root string) ([]string, error) {
	out, err := exec.CommandContext(context.Background(), "git", "-C", root, "rev-parse", "--is-inside-work-tree").Output()
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return nil, nil
	}
	ls, err := exec.CommandContext(context.Background(), "git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	var rels []string
	for _, p := range bytes.Split(ls, []byte{0}) {
		if len(p) == 0 {
			continue
		}
		rels = append(rels, string(p))
	}
	return rels, nil
}

func scanScriptRel(root, rel string) []string {
	path := filepath.Join(root, filepath.FromSlash(rel))
	src, isScript, err := readScript(path)
	if err != nil {
		return []string{rel + ": " + err.Error()}
	}
	if !isScript {
		return nil
	}
	if !utf8.Valid(src) || bytes.Contains(src, []byte{0}) {
		return []string{rel + ": unscannable script (non-utf8 or NUL)"}
	}
	return scriptRevVerifyHits(rel, string(src))
}

func scriptExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".sh", ".bash", ".py", ".pyw":
		return true
	default:
		return false
	}
}

func readScript(path string) ([]byte, bool, error) {
	if scriptExt(path) {
		src, err := os.ReadFile(path)
		return src, err == nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	prefix := make([]byte, 512)
	n, readErr := f.Read(prefix)
	if cerr := f.Close(); cerr != nil && readErr == nil {
		readErr = cerr
	}
	if n == 0 {
		if readErr == nil || readErr == io.EOF {
			return nil, false, nil
		}
		return nil, false, readErr
	}
	if readErr != nil && readErr != io.EOF {
		return nil, false, readErr
	}
	if !shebangScript(prefix[:n]) {
		return nil, false, nil
	}
	src, err := os.ReadFile(path)
	return src, err == nil, err
}

func shebangScript(prefix []byte) bool {
	line := prefix
	if i := bytes.IndexByte(prefix, '\n'); i >= 0 {
		line = prefix[:i]
	}
	if bytes.Contains(line, []byte{0}) || !bytes.HasPrefix(line, []byte("#!")) {
		return false
	}
	for _, field := range strings.Fields(string(line)) {
		base := field
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		switch base {
		case "sh", "bash", "dash", "ksh", "zsh", "python", "python2", "python3":
			return true
		}
		if strings.HasPrefix(base, "python") {
			return true
		}
	}
	return false
}

func scriptRevVerifyHits(rel, src string) []string {
	if pythonFile(rel, src) {
		return pythonRevVerifyHits(rel, src)
	}
	return shellRevVerifyHits(rel, src)
}

func pythonFile(rel, src string) bool {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".py", ".pyw":
		return true
	case ".sh", ".bash":
		return false
	default:
		line := src
		if i := strings.IndexByte(src, '\n'); i >= 0 {
			line = src[:i]
		}
		return shebangScript([]byte(line)) && strings.Contains(line, "python")
	}
}

func shellRevVerifyHits(rel, src string) []string {
	var hits []string
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); {
		if term, stripTabs, kind, quoted, ok := heredocOpen(lines[i]); ok {
			bodyStart := i + 1
			bodyEnd := bodyStart
			var body strings.Builder
			for bodyEnd < len(lines) {
				check := lines[bodyEnd]
				if stripTabs {
					check = strings.TrimLeft(check, "\t")
				}
				if check == term {
					break
				}
				body.WriteString(lines[bodyEnd])
				body.WriteByte('\n')
				bodyEnd++
			}
			hits = append(hits, shellCommandLine(rel, i+1, lines[i])...)
			if !quoted {
				hits = append(hits, shellExpansionHits(rel, i+2, body.String())...)
			}
			switch kind {
			case "sh":
				hits = append(hits, shellRevVerifyHits(rel, body.String())...)
			case "py":
				hits = append(hits, pythonRevVerifyHits(rel, body.String())...)
			}
			if bodyEnd < len(lines) {
				i = bodyEnd + 1
			} else {
				i = bodyEnd
			}
			continue
		}
		start := i + 1
		var b strings.Builder
		for {
			piece, more := trimLineContinue(lines[i])
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(piece)
			i++
			if !more || i >= len(lines) {
				break
			}
		}
		hits = append(hits, shellCommandLine(rel, start, b.String())...)
	}
	return hits
}

func shellCommandLine(rel string, n int, text string) []string {
	text = stripScriptComment(text)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var hits []string
	for _, seg := range scriptSegments(scriptTokens(text)) {
		problem := scriptSegmentProblem(seg)
		if problem == "" {
			continue
		}
		hits = append(hits, fmt.Sprintf("%s:%d: %s", rel, n, problem))
	}
	return hits
}

func heredocOpen(line string) (term string, stripTabs bool, kind string, quoted bool, ok bool) {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '\\' && !inSingle && i+1 < len(line) {
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble || c != '<' || i+1 >= len(line) || line[i+1] != '<' {
			continue
		}
		if i > 0 && line[i-1] == '<' {
			continue
		}
		rest := line[i+2:]
		if strings.HasPrefix(rest, "<") {
			// <<< is a here-string, not a heredoc.
			i += 2
			continue
		}
		stripTabs = strings.HasPrefix(rest, "-")
		if stripTabs {
			rest = rest[1:]
		}
		rest = strings.TrimSpace(rest)
		term, quoted, ok = heredocWord(rest)
		if !ok {
			return "", false, "", false, false
		}
		kind = heredocKind(line[:i])
		return term, stripTabs, kind, quoted, true
	}
	return "", false, "", false, false
}

func heredocWord(rest string) (string, bool, bool) {
	if rest == "" {
		return "", false, false
	}
	switch rest[0] {
	case '\'':
		end := strings.IndexByte(rest[1:], '\'')
		if end < 0 {
			return "", false, false
		}
		return rest[1 : 1+end], true, true
	case '"':
		end := strings.IndexByte(rest[1:], '"')
		if end < 0 {
			return "", false, false
		}
		return rest[1 : 1+end], true, true
	case '\\':
		rest = rest[1:]
		term, _, ok := heredocWord(rest)
		return term, true, ok
	}
	end := 0
	for end < len(rest) && isHeredocNameByte(rest[end]) {
		end++
	}
	if end == 0 {
		return "", false, false
	}
	return rest[:end], false, true
}

// shellExpansionHits classifies command substitutions in an unquoted heredoc.
// The parent shell runs $(...) and backticks before the body is data.
func shellExpansionHits(rel string, startLine int, body string) []string {
	var hits []string
	for i, line := range strings.Split(body, "\n") {
		for _, sub := range commandSubs(line) {
			hits = append(hits, shellCommandLine(rel, startLine+i, sub)...)
		}
	}
	return hits
}

func commandSubs(line string) []string {
	var out []string
	for i := 0; i < len(line); i++ {
		if shellEscaped(line, i) {
			continue
		}
		if line[i] == '`' {
			end := strings.IndexByte(line[i+1:], '`')
			if end < 0 {
				out = append(out, line[i+1:])
				break
			}
			out = append(out, line[i+1:i+1+end])
			i += end + 1
			continue
		}
		if line[i] != '$' || i+1 >= len(line) || line[i+1] != '(' {
			continue
		}
		inner, n, ok := takeDollarParen(line, i)
		if !ok {
			out = append(out, line[i+2:])
			break
		}
		out = append(out, inner)
		i += n - 1
	}
	return out
}

// shellEscaped reports whether a backslash quotes this character.
// An unquoted heredoc treats \$, \`, and \\ as escapes, so an odd run of
// backslashes leaves the following character literal.
func shellEscaped(line string, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && line[j] == '\\'; j-- {
		n++
	}
	return n%2 == 1
}

func takeDollarParen(line string, start int) (string, int, bool) {
	depth := 0
	for i := start + 1; i < len(line); i++ {
		switch line[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return line[start+2 : i], i - start + 1, true
			}
		}
	}
	return "", 0, false
}

func isHeredocNameByte(c byte) bool {
	return c == '_' || c == '-' ||
		(c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9')
}

func heredocKind(before string) string {
	tokens := scriptTokens(stripScriptComment(before))
	start, ok := commandStart(tokens)
	if !ok {
		return ""
	}
	word := argvWord(tokens[start])
	if i := strings.LastIndex(word, "/"); i >= 0 {
		word = word[i+1:]
	}
	switch word {
	case "sh", "bash", "dash", "ksh", "zsh":
		return "sh"
	case "python", "python2", "python3":
		return "py"
	default:
		return ""
	}
}

func pythonRevVerifyHits(rel, src string) []string {
	var hits []string
	for _, stmt := range pythonStatements(src) {
		problem := pythonStmtProblem(stmt.text)
		if problem == "" {
			continue
		}
		hits = append(hits, fmt.Sprintf("%s:%d: %s", rel, stmt.n, problem))
	}
	return hits
}

var pyGitCall = regexp.MustCompile(
	`(?:subprocess\.(?:run|call|check_call|check_output|Popen)|` +
		`os\.(?:system|popen|execvpe|execvp|execlp|execve|execv|execl|execle))\s*\(`,
)

func pythonStmtProblem(stmt string) string {
	masked := maskPythonStrings(stmt)
	offset := 0
	for offset < len(masked) {
		loc := pyGitCall.FindStringIndex(masked[offset:])
		if loc == nil {
			return ""
		}
		open := offset + loc[1] - 1
		problem := pythonCallProblem(stmt, open)
		if problem != "" {
			return problem
		}
		offset += loc[1]
	}
	return ""
}

func maskPythonStrings(s string) string {
	b := []byte(s)
	maskPythonCode(b, 0, len(b))
	return string(b)
}

func maskPythonCode(b []byte, start, end int) {
	for i := start; i < end; {
		if quoteLen(b, i, end) > 0 {
			i = maskPythonString(b, i, end)
			continue
		}
		i++
	}
}

func quoteLen(b []byte, i, end int) int {
	if i >= end || (b[i] != '\'' && b[i] != '"') {
		return 0
	}
	if i+2 < end && b[i+1] == b[i] && b[i+2] == b[i] {
		return 3
	}
	return 1
}

func fStringAt(b []byte, quoteAt int) bool {
	i := quoteAt - 1
	sawF := false
	n := 0
	for i >= 0 && n < 3 && isPyPrefixByte(b[i]) {
		if b[i] == 'f' || b[i] == 'F' {
			sawF = true
		}
		i--
		n++
	}
	if !sawF {
		return false
	}
	if i >= 0 && isPyNameByte(b[i]) {
		return false
	}
	return true
}

func isPyPrefixByte(c byte) bool {
	switch c {
	case 'b', 'B', 'r', 'R', 'f', 'F', 'u', 'U':
		return true
	default:
		return false
	}
}

func maskPythonString(b []byte, quoteAt, end int) int {
	n := quoteLen(b, quoteAt, end)
	if n == 0 {
		return quoteAt + 1
	}
	q := b[quoteAt : quoteAt+n]
	i := quoteAt + n
	if !fStringAt(b, quoteAt) {
		for i < end {
			if i+n <= end && bytes.Equal(b[i:i+n], q) {
				return i + n
			}
			if b[i] == '\\' && n == 1 && i+1 < end {
				b[i] = ' '
				b[i+1] = ' '
				i += 2
				continue
			}
			b[i] = ' '
			i++
		}
		return end
	}
	for i < end {
		if i+n <= end && bytes.Equal(b[i:i+n], q) {
			return i + n
		}
		if b[i] == '\\' && i+1 < end {
			b[i] = ' '
			b[i+1] = ' '
			i += 2
			continue
		}
		if b[i] == '{' && i+1 < end && b[i+1] == '{' {
			b[i] = ' '
			b[i+1] = ' '
			i += 2
			continue
		}
		if b[i] == '}' && i+1 < end && b[i+1] == '}' {
			b[i] = ' '
			b[i+1] = ' '
			i += 2
			continue
		}
		if b[i] == '{' {
			close := matchingBrace(b, i, end)
			maskPythonCode(b, i+1, close)
			if close < end {
				i = close + 1
			} else {
				i = end
			}
			continue
		}
		b[i] = ' '
		i++
	}
	return end
}

func matchingBrace(b []byte, open, end int) int {
	depth := 0
	for i := open; i < end; {
		if n := quoteLen(b, i, end); n > 0 {
			i = maskPythonString(b, i, end)
			continue
		}
		switch b[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	if end == 0 {
		return 0
	}
	return end - 1
}

func pythonCallProblem(stmt string, open int) string {
	if open < 0 || open >= len(stmt) || stmt[open] != '(' {
		return "unclassifiable rev-parse --verify invocation"
	}
	inner, ok := takeDelim(stmt, open, '(', ')')
	if !ok {
		if strings.Contains(stmt[open:], "rev-parse") && strings.Contains(stmt[open:], "--verify") {
			return "unclassifiable rev-parse --verify invocation"
		}
		return ""
	}
	switch pyCallBase(stmt, open) {
	case "execv", "execve", "execvp", "execvpe":
		args := splitCallArgs(inner)
		if len(args) < 2 {
			return pyUnclassified(inner)
		}
		return classifyPyArg(strings.TrimSpace(args[1]))
	case "execl", "execlp", "execle", "execlpe":
		args := splitCallArgs(inner)
		if len(args) < 2 {
			return pyUnclassified(inner)
		}
		words := args[1:]
		base := pyCallBase(stmt, open)
		if (base == "execle" || base == "execlpe") && len(words) > 0 {
			words = words[:len(words)-1]
		}
		return scriptSegmentProblem(scriptTokens(strings.Join(words, " ")))
	default:
		arg := strings.TrimSpace(inner)
		if comma := topLevelComma(arg); comma >= 0 {
			arg = strings.TrimSpace(arg[:comma])
		}
		return classifyPyArg(arg)
	}
}

func isPyNameByte(c byte) bool {
	return c == '.' || c == '_' ||
		(c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9')
}

func pyCallBase(stmt string, open int) string {
	i := open - 1
	for i >= 0 && (stmt[i] == ' ' || stmt[i] == '\t') {
		i--
	}
	end := i + 1
	for i >= 0 && isPyNameByte(stmt[i]) {
		i--
	}
	name := stmt[i+1 : end]
	if dot := strings.LastIndex(name, "."); dot >= 0 {
		name = name[dot+1:]
	}
	return name
}

func pyUnclassified(inner string) string {
	if strings.Contains(inner, "rev-parse") && strings.Contains(inner, "--verify") {
		return "unclassifiable rev-parse --verify invocation"
	}
	return ""
}

func classifyPyArg(arg string) string {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return ""
	}
	if (strings.HasPrefix(arg, "f") || strings.HasPrefix(arg, "F")) && len(arg) > 1 && (arg[1] == '"' || arg[1] == '\'') {
		arg = arg[1:]
	}
	switch arg[0] {
	case '[':
		body, ok := takeDelim(arg, 0, '[', ']')
		if !ok {
			return "unclassifiable rev-parse --verify invocation"
		}
		return scriptSegmentProblem(scriptTokens(body))
	case '"', '\'':
		body, ok := takeString(arg, 0)
		if !ok {
			return "unclassifiable rev-parse --verify invocation"
		}
		return scriptSegmentProblem(scriptTokens(body))
	default:
		return pyUnclassified(arg)
	}
}

func topLevelComma(s string) int {
	depth := 0
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func splitCallArgs(inner string) []string {
	var args []string
	for inner != "" {
		inner = strings.TrimSpace(inner)
		if inner == "" {
			break
		}
		comma := topLevelComma(inner)
		if comma < 0 {
			args = append(args, inner)
			break
		}
		args = append(args, strings.TrimSpace(inner[:comma]))
		inner = inner[comma+1:]
	}
	return args
}

func pythonStatements(src string) []scriptLine {
	var out []scriptLine
	var b strings.Builder
	start := 1
	line := 1
	inSingle, inDouble := false, false
	inTripleS, inTripleD := false, false
	depth := 0
	flush := func() {
		text := stripScriptComment(b.String())
		if strings.TrimSpace(text) != "" {
			out = append(out, scriptLine{n: start, text: text})
		}
		b.Reset()
	}
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c == '\n' {
			line++
			if depth == 0 && !inSingle && !inDouble && !inTripleS && !inTripleD {
				flush()
				start = line
				continue
			}
			b.WriteByte(' ')
			continue
		}
		if inTripleS {
			b.WriteByte(c)
			if strings.HasPrefix(src[i:], "'''") {
				b.WriteString("''")
				i += 2
				inTripleS = false
			}
			continue
		}
		if inTripleD {
			b.WriteByte(c)
			if strings.HasPrefix(src[i:], `"""`) {
				b.WriteString(`""`)
				i += 2
				inTripleD = false
			}
			continue
		}
		if inSingle {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
				continue
			}
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		if c == '#' {
			for i+1 < len(src) && src[i+1] != '\n' {
				i++
			}
			continue
		}
		if strings.HasPrefix(src[i:], "'''") {
			inTripleS = true
			b.WriteString("'''")
			i += 2
			continue
		}
		if strings.HasPrefix(src[i:], `"""`) {
			inTripleD = true
			b.WriteString(`"""`)
			i += 2
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		}
		b.WriteByte(c)
	}
	flush()
	return out
}

func takeDelim(s string, open int, left, right byte) (string, bool) {
	if open >= len(s) || s[open] != left {
		return "", false
	}
	depth := 0
	inSingle, inDouble := false, false
	for i := open; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case left:
			depth++
		case right:
			depth--
			if depth == 0 {
				return s[open+1 : i], true
			}
		}
	}
	return "", false
}

func takeString(s string, open int) (string, bool) {
	if open >= len(s) {
		return "", false
	}
	q := s[open]
	if q != '"' && q != '\'' {
		return "", false
	}
	var b strings.Builder
	for i := open + 1; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i++
			b.WriteByte(s[i])
			continue
		}
		if c == q {
			return b.String(), true
		}
		b.WriteByte(c)
	}
	return "", false
}

type scriptLine struct {
	n    int
	text string
}

func scriptLogicalLines(src string) []scriptLine {
	raw := strings.Split(src, "\n")
	var out []scriptLine
	var b strings.Builder
	start := 1
	joining := false
	for i, line := range raw {
		if !joining {
			start = i + 1
			b.Reset()
		} else {
			b.WriteByte(' ')
		}
		piece, more := trimLineContinue(line)
		b.WriteString(piece)
		if more {
			joining = true
			continue
		}
		joining = false
		out = append(out, scriptLine{n: start, text: b.String()})
	}
	if joining {
		out = append(out, scriptLine{n: start, text: b.String()})
	}
	return out
}

func trimLineContinue(line string) (string, bool) {
	if strings.HasSuffix(line, "\\") && !strings.HasSuffix(line, "\\\\") {
		return strings.TrimSuffix(line, "\\"), true
	}
	return line, false
}

func stripScriptComment(line string) string {
	var b strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '\\' && !inSingle && i+1 < len(line) {
			b.WriteByte(c)
			i++
			b.WriteByte(line[i])
			continue
		}
		switch c {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return b.String()
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

func scriptTokens(line string) []string {
	var toks []string
	var b strings.Builder
	inSingle, inDouble := false, false
	flush := func() {
		if b.Len() == 0 {
			return
		}
		toks = append(toks, b.String())
		b.Reset()
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inSingle {
			b.WriteByte(c)
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(line) {
				i++
				b.WriteByte(line[i])
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
			b.WriteByte(c)
		case '"':
			inDouble = true
			b.WriteByte(c)
		case ' ', '\t', '\r':
			flush()
		default:
			if op, n := scriptOp(line[i:]); n > 0 {
				flush()
				toks = append(toks, op)
				i += n - 1
				continue
			}
			b.WriteByte(c)
		}
	}
	flush()
	return toks
}

func scriptOp(s string) (string, int) {
	switch {
	case strings.HasPrefix(s, "$("):
		return "$(", 2
	case strings.HasPrefix(s, "&&"), strings.HasPrefix(s, "||"), strings.HasPrefix(s, ">>"),
		strings.HasPrefix(s, "2>"), strings.HasPrefix(s, "1>"), strings.HasPrefix(s, "&>"):
		return s[:2], 2
	case strings.HasPrefix(s, ";"), strings.HasPrefix(s, "|"), strings.HasPrefix(s, "&"),
		strings.HasPrefix(s, "("), strings.HasPrefix(s, ")"), strings.HasPrefix(s, "["),
		strings.HasPrefix(s, "]"), strings.HasPrefix(s, ","), strings.HasPrefix(s, ">"),
		strings.HasPrefix(s, "<"), strings.HasPrefix(s, "`"):
		return s[:1], 1
	default:
		return "", 0
	}
}

func scriptSegments(tokens []string) [][]string {
	var segs [][]string
	var cur []string
	flush := func() {
		if len(cur) == 0 {
			return
		}
		segs = append(segs, cur)
		cur = nil
	}
	for _, tok := range tokens {
		if scriptSep(tok) {
			flush()
			continue
		}
		cur = append(cur, tok)
	}
	flush()
	return segs
}

func scriptSep(tok string) bool {
	switch tok {
	case "&&", "||", ";", "|", "&", "$(", "`":
		return true
	default:
		return false
	}
}

func commandStart(tokens []string) (int, bool) {
	for i := 0; i < len(tokens); {
		tok := tokens[i]
		if scriptPunct(tok) {
			i++
			continue
		}
		word := argvWord(tok)
		switch word {
		case "if", "then", "while", "until", "elif", "else", "do", "!", "{", "fi", "done",
			"time", "sudo", "command", "exec", "nohup", "builtin":
			i++
			continue
		case "env":
			i++
			for i < len(tokens) && isAssign(argvWord(tokens[i])) {
				i++
			}
			continue
		}
		if isAssign(word) {
			i++
			continue
		}
		if word == "" {
			i++
			continue
		}
		return i, true
	}
	return 0, false
}

func isAssign(word string) bool {
	if word == "" || strings.HasPrefix(word, "=") || strings.HasPrefix(word, "-") {
		return false
	}
	return strings.Contains(word, "=")
}

func scriptSegmentProblem(tokens []string) string {
	tokens = joinPlus(tokens)
	gitAt, ok := commandStart(tokens)
	if !ok {
		return ""
	}
	word := argvWord(tokens[gitAt])
	if word != "git" && !strings.HasSuffix(word, "/git") {
		return ""
	}
	var argv []string
	for _, tok := range tokens[gitAt+1:] {
		if scriptPunct(tok) {
			continue
		}
		if isRedirect(tok) {
			break
		}
		argv = append(argv, argvWord(tok))
	}
	if !stringSliceHas(argv, "rev-parse") || !stringSliceHas(argv, "--verify") {
		return ""
	}
	return classifyScriptArgv(argv)
}

func joinPlus(tokens []string) []string {
	var out []string
	for i := 0; i < len(tokens); i++ {
		if tokens[i] == "+" && len(out) > 0 && i+1 < len(tokens) {
			out[len(out)-1] += "+" + tokens[i+1]
			i++
			continue
		}
		out = append(out, tokens[i])
	}
	return out
}

func argvWord(tok string) string {
	tok = cleanTok(tok)
	return trimMatchingQuotes(tok)
}

func cleanTok(tok string) string {
	for {
		switch {
		case strings.HasPrefix(tok, "$("):
			tok = tok[2:]
		case strings.HasPrefix(tok, "("), strings.HasPrefix(tok, "["):
			tok = tok[1:]
		case strings.HasSuffix(tok, ")"), strings.HasSuffix(tok, "]"):
			tok = tok[:len(tok)-1]
		default:
			return tok
		}
	}
}

func trimMatchingQuotes(tok string) string {
	if len(tok) >= 2 {
		if (tok[0] == '"' && tok[len(tok)-1] == '"') || (tok[0] == '\'' && tok[len(tok)-1] == '\'') {
			return tok[1 : len(tok)-1]
		}
	}
	return tok
}

func scriptPunct(tok string) bool {
	switch tok {
	case "(", ")", "[", "]", ",", "{", "}":
		return true
	default:
		return false
	}
}

func isRedirect(tok string) bool {
	return strings.HasPrefix(tok, ">") || strings.HasPrefix(tok, "<") ||
		strings.HasPrefix(tok, "1>") || strings.HasPrefix(tok, "2>") ||
		strings.HasPrefix(tok, "&>")
}

func stringSliceHas(argv []string, want string) bool {
	for _, a := range argv {
		if a == want {
			return true
		}
	}
	return false
}

func classifyScriptArgv(argv []string) string {
	args := make([]rvArg, len(argv))
	for i, a := range argv {
		args[i] = rvArg{known: true, val: a}
	}
	problem := classifyRevVerify(args, nil)
	if problem == "" || !strings.Contains(problem, "lacks an object peel") {
		return problem
	}
	// A shell/Python word may be a concatenation whose right-hand literal peels.
	i := 0
	for i < len(args) && args[i].known && args[i].val != "rev-parse" {
		name, attached := splitOpt(args[i].val)
		if !strings.HasPrefix(args[i].val, "-") {
			break
		}
		if attached || gitGlobalNoValue(name) || revParseNoValue(name) {
			i++
			continue
		}
		i += 2
	}
	if i < len(args) && args[i].val == "rev-parse" {
		i++
	}
	for ; i < len(args); i++ {
		a := args[i]
		if a.val == "--" {
			for _, rev := range args[i+1:] {
				if !scriptArgForces(rev.val) {
					return "revision " + rev.val + " lacks an object peel"
				}
			}
			return ""
		}
		if strings.HasPrefix(a.val, "-") {
			continue
		}
		if scriptArgForces(a.val) {
			continue
		}
		return "revision " + a.val + " lacks an object peel"
	}
	return ""
}

func scriptArgForces(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	parts := splitPlusOutsideQuotes(raw)
	last := trimMatchingQuotes(strings.TrimSpace(parts[len(parts)-1]))
	last = strings.ReplaceAll(last, "{{", "{")
	last = strings.ReplaceAll(last, "}}", "}")
	return objectForcingRevision(last)
}

func splitPlusOutsideQuotes(s string) []string {
	var parts []string
	var b strings.Builder
	inSingle, inDouble := false, false
	flush := func() {
		parts = append(parts, b.String())
		b.Reset()
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			b.WriteByte(c)
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		if c == '\'' {
			inSingle = true
			b.WriteByte(c)
			continue
		}
		if c == '"' {
			inDouble = true
			b.WriteByte(c)
			continue
		}
		if c == '+' {
			flush()
			continue
		}
		b.WriteByte(c)
	}
	flush()
	if len(parts) == 0 {
		return []string{s}
	}
	return parts
}
