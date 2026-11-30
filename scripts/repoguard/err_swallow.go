package main

import (
	"fmt"
	"go/ast"
	"go/token"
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
	var analyzed []swallowPkg
	for _, key := range order {
		analyzed = append(analyzed, analyzeSwallowPkg(groups[key], mod))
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

func analyzeSwallowPkg(files []parsedFile, mod string) swallowPkg {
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
	params := errorParamSet(s.fnType)
	if launderedErrorParam(s.body, params, known) {
		return "error-param"
	}
	ok, closer, wrapper := discardOnly(s.body, params, known)
	if !ok {
		return ""
	}
	if closer {
		return "closer"
	}
	if wrapper {
		return "discard-wrapper"
	}
	if len(params) > 0 {
		return "error-param"
	}
	return ""
}

func hasResults(t *ast.FuncType) bool {
	return t.Results != nil && len(t.Results.List) > 0
}

func errorParamSet(t *ast.FuncType) map[string]bool {
	out := map[string]bool{}
	if t == nil || t.Params == nil {
		return out
	}
	for _, f := range t.Params.List {
		if !isErrorType(f.Type) {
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

func isErrorType(e ast.Expr) bool {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name == "error"
	case *ast.Ellipsis:
		return isErrorType(t.Elt)
	case *ast.StarExpr:
		return isErrorType(t.X)
	default:
		return false
	}
}

func launderedErrorParam(body *ast.BlockStmt, params, known map[string]bool) bool {
	if len(params) == 0 || body == nil {
		return false
	}
	for name := range params {
		if name == "" || name == "_" {
			return true
		}
	}
	parents := nodeParents(body)
	real := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || id == nil || !params[id.Name] {
			return true
		}
		if !discardIdentUse(id, parents, known) {
			real[id.Name] = true
		}
		return true
	})
	for name := range params {
		if name == "" || name == "_" {
			continue
		}
		if !real[name] {
			return true
		}
	}
	return false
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

func discardIdentUse(id *ast.Ident, parents map[ast.Node]ast.Node, known map[string]bool) bool {
	switch p := parents[id].(type) {
	case *ast.AssignStmt:
		if !identOnRHS(id, p) {
			return false
		}
		for _, lhs := range p.Lhs {
			l, ok := lhs.(*ast.Ident)
			if !ok || l.Name != "_" {
				return false
			}
		}
		return true
	case *ast.CallExpr:
		if !identIsArg(id, p) {
			return false
		}
		return swallowCallee(p, known)
	default:
		return false
	}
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
	params  map[string]bool
	known   map[string]bool
	closer  bool
	wrapper bool
	// bound names are results of a call that must only be blanked afterwards.
	// Using one of them (other than `_ = name`) means the function does real work.
	bound map[string]bool
}

func discardOnly(body *ast.BlockStmt, params, known map[string]bool) (ok, closer, wrapper bool) {
	d := &discardWalk{params: params, known: known, bound: map[string]bool{}}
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
	// `err := call()` is a discard only when every named result is later blanked.
	if len(s.Rhs) != 1 {
		return false
	}
	call, ok := s.Rhs[0].(*ast.CallExpr)
	if !ok || isExcludedCall(call) {
		return false
	}
	for _, lhs := range s.Lhs {
		id, ok := lhs.(*ast.Ident)
		if ok && id.Name != "_" {
			d.bound[id.Name] = true
		}
	}
	if isCloseCall(call) || callContainsClose(call) {
		d.closer = true
	}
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
		if blankedOrDefined(id, parents) {
			return true
		}
		ok = false
		return false
	})
	if !ok {
		return false
	}
	d.wrapper = true
	return true
}

func blankedOrDefined(id *ast.Ident, parents map[ast.Node]ast.Node) bool {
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
	if isCloseCall(call) || callContainsClose(call) {
		d.closer = true
	}
	d.wrapper = true
	return true
}

func (d *discardWalk) noteLit(lit *ast.FuncLit) bool {
	if launderedErrorParam(lit.Body, errorParamSet(lit.Type), d.known) {
		d.wrapper = true
		return true
	}
	ok, closer, wrapper := discardOnly(lit.Body, errorParamSet(lit.Type), d.known)
	if !ok {
		return false
	}
	if closer {
		d.closer = true
	}
	if wrapper {
		d.wrapper = true
	}
	if len(errorParamSet(lit.Type)) > 0 {
		d.wrapper = true
	}
	return closer || wrapper || len(errorParamSet(lit.Type)) > 0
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
