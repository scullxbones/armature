package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"io"
	"io/fs"
	"os"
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
	expr  ast.Expr
	known bool
	val   string
}

func rvArgFromExpr(e ast.Expr, env *factEnv) rvArg {
	if s, ok := foldString(e, env.strs); ok {
		return rvArg{expr: e, known: true, val: s}
	}
	return rvArg{expr: e}
}

func forcesFromArg(a rvArg, strs map[string]string) bool {
	if a.known && objectForcingRevision(a.val) {
		return true
	}
	if a.expr == nil {
		return false
	}
	s, ok := constSuffix(a.expr, strs)
	return ok && objectForcingRevision(s)
}

func literalSliceExprs(expr ast.Expr, env *factEnv) ([]ast.Expr, bool) {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return literalSliceExprs(e.X, env)
	case *ast.Ident:
		if e.Name == "nil" {
			return []ast.Expr{}, true
		}
		exprs, ok := env.sliceExpr[e.Name]
		if !ok {
			return nil, false
		}
		return append([]ast.Expr(nil), exprs...), true
	case *ast.CompositeLit:
		out := make([]ast.Expr, 0, len(e.Elts))
		for _, elt := range e.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elt = kv.Value
			}
			out = append(out, elt)
		}
		return out, true
	case *ast.CallExpr:
		if !isAppend(e.Fun) || len(e.Args) == 0 {
			return nil, false
		}
		base, ok := literalSliceExprs(e.Args[0], env)
		if !ok {
			return nil, false
		}
		for i, a := range e.Args[1:] {
			spread := e.Ellipsis.IsValid() && i == len(e.Args[1:])-1
			if spread {
				more, mok := literalSliceExprs(a, env)
				if !mok {
					return nil, false
				}
				base = append(base, more...)
				continue
			}
			base = append(base, a)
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
		if stored, ok := literalSliceExprs(exprs[0], env); ok {
			out := make([]rvArg, len(stored))
			for i, e := range stored {
				out[i] = rvArgFromExpr(e, env)
			}
			return out
		}
		if sv, ok := evalSlice(exprs[0], env); ok {
			out := make([]rvArg, len(sv))
			for i, el := range sv {
				out[i] = rvArg{known: el.known, val: el.val}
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
	var hits []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && skipScriptDir(name) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		src, isScript, err := readScript(path)
		if err != nil {
			return err
		}
		if !isScript {
			return nil
		}
		if !utf8.Valid(src) || bytes.Contains(src, []byte{0}) {
			hits = append(hits, rel+": unscannable script (non-utf8 or NUL)")
			return nil
		}
		hits = append(hits, scriptRevVerifyHits(rel, string(src))...)
		return nil
	})
	return hits, err
}

func skipScriptDir(name string) bool {
	switch name {
	case ".git", "testdata", "vendor", "node_modules":
		return true
	default:
		return false
	}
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
	var hits []string
	for _, line := range scriptLogicalLines(src) {
		text := stripScriptComment(line.text)
		if strings.TrimSpace(text) == "" {
			continue
		}
		for _, seg := range scriptSegments(scriptTokens(text)) {
			problem := scriptSegmentProblem(seg)
			if problem == "" {
				continue
			}
			hits = append(hits, fmt.Sprintf("%s:%d: %s", rel, line.n, problem))
		}
	}
	return hits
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
	case strings.HasPrefix(s, "&&"), strings.HasPrefix(s, "||"), strings.HasPrefix(s, ">>"),
		strings.HasPrefix(s, "2>"), strings.HasPrefix(s, "1>"), strings.HasPrefix(s, "&>"):
		return s[:2], 2
	case strings.HasPrefix(s, ";"), strings.HasPrefix(s, "|"), strings.HasPrefix(s, "&"),
		strings.HasPrefix(s, "("), strings.HasPrefix(s, ")"), strings.HasPrefix(s, "["),
		strings.HasPrefix(s, "]"), strings.HasPrefix(s, ","), strings.HasPrefix(s, ">"),
		strings.HasPrefix(s, "<"):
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
	case "&&", "||", ";", "|", "&":
		return true
	default:
		return false
	}
}

func scriptSegmentProblem(tokens []string) string {
	tokens = joinPlus(tokens)
	gitAt := -1
	for i, tok := range tokens {
		word := argvWord(tok)
		if word == "git" || strings.HasSuffix(word, "/git") {
			gitAt = i
			break
		}
	}
	if gitAt < 0 {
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
