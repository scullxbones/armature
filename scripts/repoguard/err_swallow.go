package main

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"sort"
	"strings"
)

const errSwallowFix = "Discard the error at the call: _ = call() //nolint:errcheck // <why this site ignores the error>. " +
	"nolintlint requires the reason. A helper that drops an error parameter, or whose only effect is discarding a call, hides the call from errcheck."

// checkErrSwallow fails when a function, method, or function literal only
// discards an error. Assigning an error parameter to blank is invisible to
// errcheck (the parameter is not a call), so every call site of that helper
// launders the real call. The same is true of a wrapper whose body only
// discards Close or another call. The visible form is a blank assignment of
// the call plus a //nolint:errcheck reason.
func checkErrSwallow(root string, stdout, stderr io.Writer) error {
	if err := requireGoMod(root); err != nil {
		fmt.Fprintf(stderr, "FAIL: %v\n", err)
		return err
	}
	mod, err := modulePath(root)
	if err != nil {
		fmt.Fprintf(stderr, "FAIL: %v\n", err)
		return err
	}
	files, fset, err := parseGoTree(root, false)
	if err != nil {
		fmt.Fprintf(stderr, "FAIL: %v\n", err)
		return err
	}
	groups := map[string][]parsedFile{}
	var order []string
	for _, pf := range files {
		key := pkgKey(pf.rel, pf.pkg)
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], pf)
	}
	imp := importer.ForCompiler(fset, "source", nil)
	var analyzed []swallowPkg
	for _, key := range order {
		analyzed = append(analyzed, analyzeSwallowPkg(fset, groups[key], mod, imp))
	}
	exported := map[string]bool{}
	for _, pkg := range analyzed {
		if pkg.externalTest {
			continue
		}
		for name := range pkg.funcNames {
			if name != "" && name[0] >= 'A' && name[0] <= 'Z' {
				exported[pkg.importPath+"."+name] = true
			}
		}
	}
	var hits []string
	for _, pkg := range analyzed {
		hits = append(hits, pkg.defHits(fset)...)
		for _, pf := range pkg.files {
			hits = append(hits, swallowCallHits(fset, pf, pkg.funcNames, pkg.methodNames, exported)...)
		}
	}
	sort.Strings(hits)
	if len(hits) > 0 {
		fmt.Fprintln(stderr, "FAIL: errcheck laundering via a swallow helper:")
		for _, h := range hits {
			fmt.Fprintln(stderr, h)
		}
		fmt.Fprintln(stderr, errSwallowFix)
		return fmt.Errorf("err-swallow")
	}
	fmt.Fprintln(stdout, "OK: no swallow helper discards errors off the errcheck path")
	return nil
}

func modulePath(root string) (string, error) {
	data, err := os.ReadFile(root + "/go.mod")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			return fields[1], nil
		}
	}
	return "", fmt.Errorf("module path missing from go.mod")
}

type swallowShape struct {
	rel      string
	name     string
	recv     string
	pos      token.Pos
	fnType   *ast.FuncType
	body     *ast.BlockStmt
	assigned bool
	isLit    bool
	facts    *errFacts
}

// errFacts is package-wide type information for the swallow check.
// names includes predeclared error plus aliases and defined types whose
// underlying type is error. info is nil when the package does not typecheck;
// a discarded call is an error discard only when info says so, or when the
// call is Close or a known swallow.
type errFacts struct {
	names map[string]bool
	info  *types.Info
}

type swallowPkg struct {
	files        []parsedFile
	shapes       []swallowShape
	kinds        map[int]string
	funcNames    map[string]bool
	methodNames  map[string]bool
	importPath   string
	externalTest bool
}

func analyzeSwallowPkg(fset *token.FileSet, files []parsedFile, mod string, imp types.Importer) swallowPkg {
	pkg := swallowPkg{
		files:       files,
		funcNames:   map[string]bool{},
		methodNames: map[string]bool{},
	}
	if len(files) == 0 {
		return pkg
	}
	pkg.externalTest = strings.HasSuffix(files[0].pkg, "_test")
	pkg.importPath = moduleImport(mod, files[0].rel)
	for _, pf := range files {
		pkg.shapes = append(pkg.shapes, collectShapes(pf)...)
	}
	facts := newErrFacts(fset, pkg.files, pkg.importPath, imp)
	for i := range pkg.shapes {
		pkg.shapes[i].facts = facts
	}
	pkg.kinds = classifyShapes(pkg.shapes)
	for i, s := range pkg.shapes {
		// Only declarations participate in call resolution. A local literal
		// named cleanup must not flag every other cleanup call in the package.
		if pkg.kinds[i] == "" || s.name == "" || s.isLit {
			continue
		}
		if s.recv != "" {
			pkg.methodNames[s.name] = true
			continue
		}
		pkg.funcNames[s.name] = true
	}
	return pkg
}

func moduleImport(mod, rel string) string {
	dir := dirOf(rel)
	if dir == "." || dir == "" {
		return mod
	}
	return mod + "/" + dir
}

func (pkg swallowPkg) defHits(fset *token.FileSet) []string {
	var hits []string
	for i, s := range pkg.shapes {
		kind := pkg.kinds[i]
		if kind == "" || !reportShape(s, kind) {
			continue
		}
		hits = append(hits, formatHit(fset, s.pos, s.rel, shapeMessage(s, kind)))
	}
	return hits
}

func reportShape(s swallowShape, kind string) bool {
	if !s.isLit {
		return true
	}
	if kind == "error-param" {
		return true
	}
	return s.assigned
}

func shapeMessage(s swallowShape, kind string) string {
	name := s.name
	if s.recv != "" && name != "" {
		name = "(" + s.recv + ")." + name
	}
	if name == "" {
		name = "function literal"
	} else {
		name = "func " + name
	}
	switch kind {
	case "error-param":
		return name + " discards an error parameter"
	case "closer":
		return name + " only discards a Close error"
	default:
		return name + " only discards a call error"
	}
}

func collectShapes(pf parsedFile) []swallowShape {
	var shapes []swallowShape
	for _, decl := range pf.file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Type == nil {
			continue
		}
		name := ""
		if fn.Name != nil {
			name = fn.Name.Name
		}
		shapes = append(shapes, swallowShape{
			rel:    pf.rel,
			name:   name,
			recv:   recvTypeName(fn.Recv),
			pos:    fn.Pos(),
			fnType: fn.Type,
			body:   fn.Body,
		})
	}
	ast.Inspect(pf.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.FuncLit)
		if !ok || lit.Body == nil || lit.Type == nil {
			return true
		}
		name, assigned := litName(pf.file, lit)
		shapes = append(shapes, swallowShape{
			rel:      pf.rel,
			name:     name,
			pos:      lit.Pos(),
			fnType:   lit.Type,
			body:     lit.Body,
			assigned: assigned,
			isLit:    true,
		})
		return true
	})
	return shapes
}

func litName(file *ast.File, lit *ast.FuncLit) (string, bool) {
	name := ""
	assigned := false
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if len(x.Lhs) == 1 && len(x.Rhs) == 1 && x.Rhs[0] == lit {
				assigned = true
				if id, ok := x.Lhs[0].(*ast.Ident); ok {
					name = id.Name
				}
			}
		case *ast.ValueSpec:
			for i, v := range x.Values {
				if v != lit {
					continue
				}
				assigned = true
				if i < len(x.Names) && x.Names[i] != nil {
					name = x.Names[i].Name
				}
			}
		}
		return true
	})
	return name, assigned
}

func recvTypeName(fl *ast.FieldList) string {
	if fl == nil || len(fl.List) != 1 {
		return ""
	}
	t := fl.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	id, ok := t.(*ast.Ident)
	if !ok {
		return ""
	}
	return id.Name
}

func classifyShapes(shapes []swallowShape) map[int]string {
	kinds := map[int]string{}
	known := map[string]bool{}
	for {
		progress := false
		for i, s := range shapes {
			if kinds[i] != "" {
				continue
			}
			kind := kindOf(s, known)
			if kind == "" {
				continue
			}
			kinds[i] = kind
			if s.name != "" {
				known[s.name] = true
			}
			progress = true
		}
		if !progress {
			return kinds
		}
	}
}

func kindOf(s swallowShape, known map[string]bool) string {
	if s.fnType == nil || s.body == nil || hasResults(s.fnType) {
		return ""
	}
	if launderedErrorParam(s.body, s.fnType, s.facts, known) {
		return "error-param"
	}
	params := errorParamSet(s.fnType, s.facts)
	ok, closer, wrapper := discardOnly(s.body, params, known, s.facts)
	if !ok {
		return ""
	}
	if closer {
		return "closer"
	}
	if wrapper {
		return "discard-wrapper"
	}
	// Object flow already decided a resolved error parameter is used.
	// This only covers a discard-shaped body whose parameter objects
	// were not recorded.
	if len(params) > 0 && len(errorParamObjects(s.fnType, s.facts, factsInfo(s.facts))) == 0 {
		return "error-param"
	}
	return ""
}

func factsInfo(facts *errFacts) *types.Info {
	if facts == nil {
		return nil
	}
	return facts.info
}

func hasResults(t *ast.FuncType) bool {
	return t.Results != nil && len(t.Results.List) > 0
}

func errorParamSet(t *ast.FuncType, facts *errFacts) map[string]bool {
	out := map[string]bool{}
	if t == nil || t.Params == nil {
		return out
	}
	for _, f := range t.Params.List {
		if !isErrorType(f.Type, facts) {
			continue
		}
		if len(f.Names) == 0 {
			out[""] = true
			continue
		}
		for _, n := range f.Names {
			if n != nil {
				out[n.Name] = true
			}
		}
	}
	return out
}

func isErrorType(e ast.Expr, facts *errFacts) bool {
	switch t := e.(type) {
	case *ast.Ident:
		if t.Name == "error" {
			return true
		}
		if facts != nil && facts.names[t.Name] {
			return true
		}
		return namedTypeIsError(t, facts)
	case *ast.Ellipsis:
		return isErrorType(t.Elt, facts)
	case *ast.StarExpr:
		return isErrorType(t.X, facts)
	case *ast.SelectorExpr:
		return namedTypeIsError(t, facts)
	default:
		return false
	}
}

func namedTypeIsError(e ast.Expr, facts *errFacts) bool {
	if facts == nil || facts.info == nil {
		return false
	}
	if id := identOf(e); id != nil {
		if tn, ok := facts.info.Uses[id].(*types.TypeName); ok && typeIsError(tn.Type()) {
			return true
		}
	}
	if tv, ok := facts.info.Types[e]; ok && tv.IsType() {
		return typeIsError(tv.Type)
	}
	return false
}

func identOf(e ast.Expr) *ast.Ident {
	switch t := e.(type) {
	case *ast.Ident:
		return t
	case *ast.SelectorExpr:
		return t.Sel
	default:
		return nil
	}
}

func launderedErrorParam(body *ast.BlockStmt, fnType *ast.FuncType, facts *errFacts, known map[string]bool) bool {
	if signatureDropsError(fnType, facts) {
		return true
	}
	info := (*types.Info)(nil)
	if facts != nil {
		info = facts.info
	}
	params := errorParamObjects(fnType, facts, info)
	if len(params) == 0 || body == nil {
		return false
	}
	bindings := singleValueBindings(body, info)
	carriers := map[types.Object]bool{}
	for _, obj := range params {
		carriers[obj] = true
	}
	for {
		progress := false
		for _, b := range bindings {
			if carriers[b.src] && b.dst != nil && !carriers[b.dst] {
				carriers[b.dst] = true
				progress = true
			}
		}
		if !progress {
			break
		}
	}
	parents := nodeParents(body)
	real := map[types.Object]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || id == nil {
			return true
		}
		obj := objectOf(info, id)
		if obj == nil || !carriers[obj] {
			return true
		}
		if flowSink(id, parents, info, known, carriers) {
			return true
		}
		real[obj] = true
		return true
	})
	for _, obj := range params {
		if !flowReachesRealUse(obj, bindings, carriers, real) {
			return true
		}
	}
	return false
}

// signatureDropsError is an error parameter that cannot be named: `func(error)`
// or `func(_ error)`. The received value has no object a caller can observe.
func signatureDropsError(fnType *ast.FuncType, facts *errFacts) bool {
	if fnType == nil || fnType.Params == nil {
		return false
	}
	for _, f := range fnType.Params.List {
		if !isErrorType(f.Type, facts) {
			continue
		}
		if len(f.Names) == 0 {
			return true
		}
		for _, n := range f.Names {
			if n == nil || n.Name == "" || n.Name == "_" {
				return true
			}
		}
	}
	return false
}

func errorParamObjects(fnType *ast.FuncType, facts *errFacts, info *types.Info) []types.Object {
	var out []types.Object
	if fnType == nil || fnType.Params == nil {
		return out
	}
	for _, f := range fnType.Params.List {
		if !isErrorType(f.Type, facts) {
			continue
		}
		for _, n := range f.Names {
			if n == nil || n.Name == "" || n.Name == "_" {
				continue
			}
			if obj := objectOf(info, n); obj != nil {
				out = append(out, obj)
			}
		}
	}
	return out
}

func objectOf(info *types.Info, id *ast.Ident) types.Object {
	if info == nil || id == nil {
		return nil
	}
	if obj := info.Defs[id]; obj != nil {
		return obj
	}
	return info.Uses[id]
}

type valueBind struct {
	dst types.Object
	src types.Object
}

// singleValueBindings is every `dst := src`, `dst = src`, and `var dst [T] = src`
// whose right-hand side is one identifier. Multi-value bindings are not included.
func singleValueBindings(body *ast.BlockStmt, info *types.Info) []valueBind {
	var out []valueBind
	if body == nil || info == nil {
		return out
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if x.Tok != token.ASSIGN && x.Tok != token.DEFINE {
				return true
			}
			if len(x.Lhs) != 1 || len(x.Rhs) != 1 {
				return true
			}
			dstID, okDst := x.Lhs[0].(*ast.Ident)
			srcID, okSrc := x.Rhs[0].(*ast.Ident)
			if !okDst || !okSrc || dstID == nil || srcID == nil || dstID.Name == "" || dstID.Name == "_" {
				return true
			}
			dst := objectOf(info, dstID)
			src := objectOf(info, srcID)
			if dst != nil && src != nil {
				out = append(out, valueBind{dst: dst, src: src})
			}
		case *ast.ValueSpec:
			if len(x.Names) != 1 || len(x.Values) != 1 {
				return true
			}
			dstID := x.Names[0]
			srcID, ok := x.Values[0].(*ast.Ident)
			if !ok || dstID == nil || srcID == nil || dstID.Name == "" || dstID.Name == "_" {
				return true
			}
			dst := objectOf(info, dstID)
			src := objectOf(info, srcID)
			if dst != nil && src != nil {
				out = append(out, valueBind{dst: dst, src: src})
			}
		}
		return true
	})
	return out
}

func flowReachesRealUse(param types.Object, bindings []valueBind, carriers, real map[types.Object]bool) bool {
	reach := map[types.Object]bool{param: true}
	for {
		progress := false
		for _, b := range bindings {
			if reach[b.src] && carriers[b.dst] && !reach[b.dst] {
				reach[b.dst] = true
				progress = true
			}
		}
		if !progress {
			break
		}
	}
	for obj := range reach {
		if real[obj] {
			return true
		}
	}
	return false
}

// flowSink is a use that does not observe the error: the target or source of a
// single-value binding into another carrier, a blank assignment, or an argument
// of an already-known swallow.
func flowSink(id *ast.Ident, parents map[ast.Node]ast.Node, info *types.Info, known map[string]bool, carriers map[types.Object]bool) bool {
	switch p := parents[id].(type) {
	case *ast.AssignStmt:
		if p.Tok != token.ASSIGN && p.Tok != token.DEFINE {
			return false
		}
		if len(p.Lhs) == 1 && len(p.Rhs) == 1 {
			if lhs, ok := p.Lhs[0].(*ast.Ident); ok && lhs == id && lhs.Name != "_" {
				return true
			}
			if rhs, ok := p.Rhs[0].(*ast.Ident); ok && rhs == id {
				lhs, ok := p.Lhs[0].(*ast.Ident)
				if !ok || lhs == nil {
					return false
				}
				if lhs.Name == "_" {
					return true
				}
				dst := objectOf(info, lhs)
				return dst != nil && carriers[dst]
			}
		}
		if !identOnRHS(id, p) {
			return false
		}
		for _, lhs := range p.Lhs {
			l, ok := lhs.(*ast.Ident)
			if !ok || l.Name != "_" {
				return false
			}
		}
		return len(p.Lhs) > 0
	case *ast.ValueSpec:
		for _, n := range p.Names {
			if n == id {
				return true
			}
		}
		if len(p.Names) == 1 && len(p.Values) == 1 && p.Values[0] == id && p.Names[0] != nil && p.Names[0].Name != "_" {
			dst := objectOf(info, p.Names[0])
			return dst != nil && carriers[dst]
		}
		return false
	case *ast.CallExpr:
		if !identIsArg(id, p) {
			return false
		}
		return swallowCallee(p, known)
	default:
		return false
	}
}

func nodeParents(root ast.Node) map[ast.Node]ast.Node {
	parents := map[ast.Node]ast.Node{}
	var stack []ast.Node
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			return false
		}
		if len(stack) > 0 {
			parents[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		return true
	})
	return parents
}

func identOnRHS(id *ast.Ident, as *ast.AssignStmt) bool {
	for _, rhs := range as.Rhs {
		if rhs == id {
			return true
		}
	}
	return false
}

func identIsArg(id *ast.Ident, call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		if arg == id {
			return true
		}
	}
	return false
}

func swallowCallee(call *ast.CallExpr, known map[string]bool) bool {
	name := calleeName(call)
	return name != "" && known[name]
}

func calleeName(call *ast.CallExpr) string {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		if fun.Sel != nil {
			return fun.Sel.Name
		}
	}
	return ""
}

type discardWalk struct {
	params       map[string]bool
	known        map[string]bool
	facts        *errFacts
	closer       bool
	wrapper      bool
	sawErrorBind bool
	// bound names are results of a call that must only be blanked afterwards.
	// Using one of them (other than `_ = name`) means the function does real work.
	bound map[string]bool
}

func discardOnly(body *ast.BlockStmt, params, known map[string]bool, facts *errFacts) (ok, closer, wrapper bool) {
	d := &discardWalk{params: params, known: known, facts: facts, bound: map[string]bool{}}
	if body == nil || !d.stmts(body.List) || !d.bindsOK(body) {
		return false, false, false
	}
	return true, d.closer, d.wrapper
}

func (d *discardWalk) stmts(list []ast.Stmt) bool {
	for _, s := range list {
		if !d.stmt(s) {
			return false
		}
	}
	return true
}

func (d *discardWalk) stmt(stmt ast.Stmt) bool {
	switch s := stmt.(type) {
	case *ast.BlockStmt:
		return d.stmts(s.List)
	case *ast.ReturnStmt:
		return len(s.Results) == 0
	case *ast.IfStmt:
		if s.Init != nil && !d.stmt(s.Init) {
			return false
		}
		if !pureExpr(s.Cond) {
			return false
		}
		if !d.stmt(s.Body) {
			return false
		}
		if s.Else != nil && !d.stmt(s.Else) {
			return false
		}
		return true
	case *ast.ForStmt:
		if s.Init != nil && !d.stmt(s.Init) {
			return false
		}
		if s.Cond != nil && !pureExpr(s.Cond) {
			return false
		}
		if s.Post != nil && !d.stmt(s.Post) {
			return false
		}
		return d.stmt(s.Body)
	case *ast.SwitchStmt:
		return d.switchOK(s)
	case *ast.ExprStmt:
		return d.bareCall(s.X)
	case *ast.DeferStmt:
		return d.invoked(s.Call)
	case *ast.GoStmt:
		return d.invoked(s.Call)
	case *ast.AssignStmt:
		return d.assign(s)
	case *ast.DeclStmt:
		return d.varCopy(s)
	default:
		return false
	}
}

func (d *discardWalk) switchOK(s *ast.SwitchStmt) bool {
	if s.Init != nil && !d.stmt(s.Init) {
		return false
	}
	if s.Tag != nil && !pureExpr(s.Tag) {
		return false
	}
	if s.Body == nil {
		return true
	}
	for _, st := range s.Body.List {
		cc, ok := st.(*ast.CaseClause)
		if !ok {
			return false
		}
		for _, e := range cc.List {
			if !pureExpr(e) {
				return false
			}
		}
		if !d.stmts(cc.Body) {
			return false
		}
	}
	return true
}

func (d *discardWalk) assign(s *ast.AssignStmt) bool {
	if s.Tok != token.ASSIGN && s.Tok != token.DEFINE {
		return false
	}
	allBlank := true
	for _, lhs := range s.Lhs {
		id, ok := lhs.(*ast.Ident)
		if !ok || id == nil {
			return false
		}
		if id.Name != "_" {
			allBlank = false
		}
	}
	if allBlank {
		for _, rhs := range s.Rhs {
			switch x := rhs.(type) {
			case *ast.CallExpr:
				if !d.noteDiscardedCall(x) {
					return false
				}
			case *ast.Ident:
			default:
				return false
			}
		}
		return true
	}
	// `kept := err` carries the error forward. A later blank of kept is the discard.
	if len(s.Lhs) == 1 && len(s.Rhs) == 1 {
		dst, dstOK := s.Lhs[0].(*ast.Ident)
		src, srcOK := s.Rhs[0].(*ast.Ident)
		if dstOK && srcOK && dst != nil && src != nil && dst.Name != "" && dst.Name != "_" &&
			(d.bound[src.Name] || d.params[src.Name]) {
			d.bound[dst.Name] = true
			d.sawErrorBind = true
			return true
		}
	}
	// `err := call()` is a discard only when every named result is later blanked.
	if len(s.Rhs) != 1 {
		return false
	}
	call, ok := s.Rhs[0].(*ast.CallExpr)
	if !ok || isExcludedCall(call) {
		return false
	}
	known, yes := callResultIsError(call, d.facts)
	if known && !yes && !isCloseCall(call) && !callContainsClose(call) && !swallowCallee(call, d.known) {
		// A bool (or other non-error) result is not a swallow, and it must
		// not hide a later blanked error in the same body.
		return true
	}
	if !d.noteErrorCall(call) {
		return false
	}
	for _, lhs := range s.Lhs {
		id, ok := lhs.(*ast.Ident)
		if ok && id.Name != "_" {
			d.bound[id.Name] = true
		}
	}
	return true
}

func (d *discardWalk) varCopy(s *ast.DeclStmt) bool {
	gd, ok := s.Decl.(*ast.GenDecl)
	if !ok || gd.Tok != token.VAR || len(gd.Specs) != 1 {
		return false
	}
	vs, ok := gd.Specs[0].(*ast.ValueSpec)
	if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 {
		return false
	}
	dst := vs.Names[0]
	src, ok := vs.Values[0].(*ast.Ident)
	if !ok || dst == nil || src == nil || dst.Name == "" || dst.Name == "_" {
		return false
	}
	if !d.bound[src.Name] && !d.params[src.Name] {
		return false
	}
	d.bound[dst.Name] = true
	d.sawErrorBind = true
	return true
}

func (d *discardWalk) bindsOK(body *ast.BlockStmt) bool {
	if len(d.bound) == 0 {
		return true
	}
	parents := nodeParents(body)
	ok := true
	ast.Inspect(body, func(n ast.Node) bool {
		id, isIdent := n.(*ast.Ident)
		if !isIdent || id == nil || !d.bound[id.Name] {
			return true
		}
		if blankedOrDefined(id, parents, d.bound) {
			return true
		}
		ok = false
		return false
	})
	if !ok {
		return false
	}
	if d.sawErrorBind {
		d.wrapper = true
	}
	return true
}

func blankedOrDefined(id *ast.Ident, parents map[ast.Node]ast.Node, bound map[string]bool) bool {
	if vs, ok := parents[id].(*ast.ValueSpec); ok {
		for _, n := range vs.Names {
			if n == id {
				return true
			}
		}
		if len(vs.Names) == 1 && len(vs.Values) == 1 && vs.Values[0] == id && vs.Names[0] != nil {
			return vs.Names[0].Name != "_" && bound[vs.Names[0].Name]
		}
		return false
	}
	as, ok := parents[id].(*ast.AssignStmt)
	if !ok {
		return false
	}
	for _, lhs := range as.Lhs {
		if lhs == id {
			return true
		}
	}
	if !identOnRHS(id, as) {
		return false
	}
	if len(as.Lhs) == 1 && len(as.Rhs) == 1 {
		dst, ok := as.Lhs[0].(*ast.Ident)
		if ok && dst != nil && dst.Name != "_" && bound[dst.Name] {
			if _, isIdent := as.Rhs[0].(*ast.Ident); isIdent {
				return true
			}
		}
	}
	for _, lhs := range as.Lhs {
		l, ok := lhs.(*ast.Ident)
		if !ok || l.Name != "_" {
			return false
		}
	}
	return true
}

func (d *discardWalk) bareCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	return d.noteBare(call)
}

func (d *discardWalk) invoked(call *ast.CallExpr) bool {
	if call == nil {
		return false
	}
	return d.noteBare(call)
}

func (d *discardWalk) noteBare(call *ast.CallExpr) bool {
	if lit, ok := call.Fun.(*ast.FuncLit); ok {
		return d.noteLit(lit)
	}
	if callUsesErrParam(call, d.params) && !swallowCallee(call, d.known) && !isCloseCall(call) {
		return false
	}
	if isExcludedCall(call) {
		return true
	}
	if isCloseCall(call) {
		d.closer = true
		return true
	}
	if swallowCallee(call, d.known) {
		d.wrapper = true
		if callContainsClose(call) {
			d.closer = true
		}
		return true
	}
	return false
}

func (d *discardWalk) noteDiscardedCall(call *ast.CallExpr) bool {
	if lit, ok := call.Fun.(*ast.FuncLit); ok {
		return d.noteLit(lit)
	}
	if isExcludedCall(call) {
		return true
	}
	if !d.noteErrorCall(call) {
		// A discarded non-error result is not errcheck laundering.
		return true
	}
	return true
}

// noteErrorCall records a Close, swallow, or typechecked error result.
// It returns false when the call is known not to return an error.
func (d *discardWalk) noteErrorCall(call *ast.CallExpr) bool {
	if isCloseCall(call) || callContainsClose(call) {
		d.closer = true
		d.sawErrorBind = true
		return true
	}
	if swallowCallee(call, d.known) {
		d.wrapper = true
		d.sawErrorBind = true
		if callContainsClose(call) {
			d.closer = true
		}
		return true
	}
	known, yes := callResultIsError(call, d.facts)
	if !known {
		return false
	}
	if !yes {
		return false
	}
	d.wrapper = true
	d.sawErrorBind = true
	return true
}

func (d *discardWalk) noteLit(lit *ast.FuncLit) bool {
	params := errorParamSet(lit.Type, d.facts)
	if launderedErrorParam(lit.Body, lit.Type, d.facts, d.known) {
		d.wrapper = true
		return true
	}
	ok, closer, wrapper := discardOnly(lit.Body, params, d.known, d.facts)
	if !ok {
		return false
	}
	if closer {
		d.closer = true
	}
	if wrapper {
		d.wrapper = true
	}
	unresolved := len(params) > 0 && len(errorParamObjects(lit.Type, d.facts, factsInfo(d.facts))) == 0
	if unresolved {
		d.wrapper = true
	}
	return closer || wrapper || unresolved
}

func callUsesErrParam(call *ast.CallExpr, params map[string]bool) bool {
	for _, arg := range call.Args {
		id, ok := arg.(*ast.Ident)
		if ok && params[id.Name] {
			return true
		}
	}
	return false
}

func isCloseCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil || sel.Sel.Name != "Close" || len(call.Args) != 0 {
		return false
	}
	return true
}

func callContainsClose(call *ast.CallExpr) bool {
	found := false
	ast.Inspect(call, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if ok && isCloseCall(c) {
			found = true
			return false
		}
		return true
	})
	return found
}

func isExcludedCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil {
		return false
	}
	switch sel.Sel.Name {
	case "Fprint", "Fprintf", "Fprintln":
		id, ok := sel.X.(*ast.Ident)
		return ok && id.Name == "fmt"
	case "GetBool", "GetInt", "GetString", "GetStringSlice", "Set", "MarkFlagRequired":
		return true
	default:
		return false
	}
}

func pureExpr(e ast.Expr) bool {
	if e == nil {
		return true
	}
	pure := true
	ast.Inspect(e, func(n ast.Node) bool {
		if _, ok := n.(*ast.CallExpr); ok {
			pure = false
			return false
		}
		return true
	})
	return pure
}

func swallowCallHits(fset *token.FileSet, pf parsedFile, funcNames, methodNames, exported map[string]bool) []string {
	var hits []string
	ast.Inspect(pf.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if _, ok := call.Fun.(*ast.FuncLit); ok {
			return true
		}
		name, hit := swallowCallName(call, pf.imports, funcNames, methodNames, exported)
		if !hit {
			return true
		}
		hits = append(hits, formatHit(fset, call.Pos(), pf.rel, "call to "+name+" hides the error from errcheck"))
		return true
	})
	return hits
}

func newErrFacts(fset *token.FileSet, files []parsedFile, path string, imp types.Importer) *errFacts {
	info := typecheckParsed(fset, files, path, imp)
	return &errFacts{names: errorTypeNames(files, info), info: info}
}

func typecheckParsed(fset *token.FileSet, files []parsedFile, path string, imp types.Importer) *types.Info {
	if fset == nil || len(files) == 0 {
		return nil
	}
	asts := make([]*ast.File, 0, len(files))
	for _, pf := range files {
		asts = append(asts, pf.file)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Uses:  map[*ast.Ident]types.Object{},
		Defs:  map[*ast.Ident]types.Object{},
	}
	var typeErrs []error
	conf := types.Config{
		Importer: imp,
		Error: func(err error) {
			typeErrs = append(typeErrs, err)
		},
	}
	// Type errors are expected: module imports are not loaded. Partial Info
	// still classifies stdlib results and aliases. The slice is read below,
	// so the callback uses the error instead of discarding it.
	_, _ = conf.Check(path, fset, asts, info) //nolint:errcheck // type errors are expected; partial Info still classifies results
	for _, diag := range typeErrs {
		_ = diag.Error()
	}
	return info
}

func errorTypeNames(files []parsedFile, info *types.Info) map[string]bool {
	names := map[string]bool{"error": true}
	type spec struct {
		name string
		rhs  ast.Expr
	}
	var specs []spec
	for _, pf := range files {
		for _, decl := range pf.file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, s := range gd.Specs {
				ts, ok := s.(*ast.TypeSpec)
				if !ok || ts.Name == nil {
					continue
				}
				specs = append(specs, spec{ts.Name.Name, ts.Type})
			}
		}
	}
	facts := &errFacts{names: names}
	for {
		progress := false
		for _, s := range specs {
			if names[s.name] {
				continue
			}
			if isErrorType(s.rhs, facts) {
				names[s.name] = true
				progress = true
			}
		}
		if !progress {
			break
		}
	}
	if info != nil {
		for id, obj := range info.Defs {
			tn, ok := obj.(*types.TypeName)
			if !ok || id == nil || !typeIsError(tn.Type()) {
				continue
			}
			names[id.Name] = true
		}
	}
	return names
}

func typeIsError(t types.Type) bool {
	if t == nil || t == types.Typ[types.Invalid] {
		return false
	}
	errType := types.Universe.Lookup("error").Type()
	if tuple, ok := t.(*types.Tuple); ok {
		for i := 0; i < tuple.Len(); i++ {
			if typeIsError(tuple.At(i).Type()) {
				return true
			}
		}
		return false
	}
	return types.Identical(t.Underlying(), errType.Underlying())
}

func callResultIsError(call *ast.CallExpr, facts *errFacts) (known, yes bool) {
	if facts == nil || facts.info == nil {
		return false, false
	}
	tv, ok := facts.info.Types[call]
	if !ok || tv.Type == nil || tv.Type == types.Typ[types.Invalid] {
		return false, false
	}
	return discardedResultIsError(tv.Type)
}

// discardedResultIsError reports whether t is known and is error, an alias of
// error, or a type that implements error. A tuple counts when any element does.
// An invalid element makes the result unknown unless another element is an error.
func discardedResultIsError(t types.Type) (known, yes bool) {
	if t == nil || t == types.Typ[types.Invalid] {
		return false, false
	}
	t = types.Unalias(t)
	if t == nil || t == types.Typ[types.Invalid] {
		return false, false
	}
	if tup, ok := t.(*types.Tuple); ok {
		sawInvalid := false
		for i := 0; i < tup.Len(); i++ {
			k, y := discardedResultIsError(tup.At(i).Type())
			if y {
				return true, true
			}
			if !k {
				sawInvalid = true
			}
		}
		if sawInvalid {
			return false, false
		}
		return true, false
	}
	if typeIsError(t) {
		return true, true
	}
	errType := types.Universe.Lookup("error").Type()
	if errType == nil {
		return true, false
	}
	iface, ok := errType.Underlying().(*types.Interface)
	if !ok {
		return true, false
	}
	return true, types.Implements(t, iface)
}

func swallowCallName(call *ast.CallExpr, imports map[string]string, funcNames, methodNames, exported map[string]bool) (string, bool) {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		if fun.Name != "" && funcNames[fun.Name] {
			return fun.Name, true
		}
	case *ast.SelectorExpr:
		if fun.Sel == nil || fun.Sel.Name == "" {
			return "", false
		}
		if id, ok := fun.X.(*ast.Ident); ok {
			if path := imports[id.Name]; path != "" && exported[path+"."+fun.Sel.Name] {
				return fun.Sel.Name, true
			}
		}
		if methodNames[fun.Sel.Name] {
			return fun.Sel.Name, true
		}
	}
	return "", false
}
