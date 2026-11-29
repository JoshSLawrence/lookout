// Package paralleltest keeps a package's tests parallel: from one of its
// tests, Check fails when another runs on its own without saying why.
package paralleltest

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// Serial are the tests that run one at a time, before the parallel ones, by
// name, each with why it can't run beside others.
type Serial map[string]string

// Check fails the test unless each of its package's other tests starts by
// calling t.Parallel, or one of helpers, or is in serial. A helper is a
// function of the package's that takes the test's *testing.T and calls its
// Parallel. Check reads the package's source, so it covers tests that build
// tags leave out, and those that aren't run this time. golangci-lint's
// paralleltest doesn't know a helper, and has only comments for exceptions.
func Check(t *testing.T, serial Serial, helpers ...string) {
	t.Helper()
	// go test runs tests in their package's directory.
	problems, err := check(".", serial, helpers)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}

func check(dir string, serial Serial, helpers []string) (problems []string, err error) {
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	tests := map[string]bool{}
	helperFound := map[string]bool{}
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("read the package's tests: %w", err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil {
				continue
			}
			if slices.Contains(helpers, fn.Name.Name) {
				helperFound[fn.Name.Name] = callsParallel(fn)
			}
			if !isTest(fn) {
				continue
			}
			tests[fn.Name.Name] = true
			why, exempt := serial[fn.Name.Name]
			parallel := startsParallel(fn, helpers)
			at := fset.Position(fn.Pos())
			switch {
			case exempt && parallel:
				problems = append(problems, fmt.Sprintf("%s: %s is parallel, so remove it from the serial tests", at, fn.Name.Name))
			case exempt && strings.TrimSpace(why) == "":
				problems = append(problems, fmt.Sprintf("%s: %s is serial: say why it can't run beside other tests", at, fn.Name.Name))
			case !exempt && !parallel:
				problems = append(problems, fmt.Sprintf("%s: %s must start with %s, so that it runs beside other tests. "+
					"If it really can't, add it to the serial tests and say why", at, fn.Name.Name, calls(helpers)))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(serial)) {
		if !tests[name] {
			problems = append(problems, name+" is one of the serial tests, but there's no such test: remove it")
		}
	}
	for _, name := range helpers {
		if !helperFound[name] {
			problems = append(problems, name+" makes no test parallel: no function of that name calls its *testing.T's Parallel")
		}
	}
	if len(tests) == 0 {
		return nil, errors.New("found no tests in the package's directory, so this checks nothing")
	}
	return problems, nil
}

// CheckTests fails the test for each of names, as t.Name() gives it, whose part
// before its first slash isn't one of its package's tests: a stale entry of the
// list called list, which a test checks names against at run time, would
// otherwise go unnoticed. It can't tell whether a subtest exists, so a name
// with a slash passes whenever its test does.
func CheckTests(t *testing.T, list string, names ...string) {
	t.Helper()
	problems, err := checkTests(".", list, names)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}

func checkTests(dir, list string, names []string) (problems []string, err error) {
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	tests := map[string]bool{}
	for _, name := range files {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("read the package's tests: %w", err)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && isTest(fn) {
				tests[fn.Name.Name] = true
			}
		}
	}
	if len(tests) == 0 {
		return nil, errors.New("found no tests in the package's directory, so this checks nothing")
	}
	for _, name := range slices.Sorted(slices.Values(names)) {
		if top, _, _ := strings.Cut(name, "/"); !tests[top] {
			problems = append(problems, fmt.Sprintf("%s is one of %s, but there's no such test: remove it", name, list))
		}
	}
	return problems, nil
}

// calls names the calls a test may start with.
func calls(helpers []string) string {
	out := []string{"t.Parallel()"}
	for _, h := range helpers {
		out = append(out, h+"(t)")
	}
	return strings.Join(out, " or ")
}

// isTest reports whether go test runs fn as a test, rather than as TestMain,
// which takes a *testing.M.
func isTest(fn *ast.FuncDecl) bool {
	rest, ok := strings.CutPrefix(fn.Name.Name, "Test")
	if !ok || paramOf(fn) == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || !unicode.IsLower(r)
}

// paramOf is the name of fn's one parameter, if it's a *testing.T, or _.
func paramOf(fn *ast.FuncDecl) string {
	if fn.Type.Params.NumFields() != 1 {
		return ""
	}
	p := fn.Type.Params.List[0]
	star, ok := p.Type.(*ast.StarExpr)
	if !ok {
		return ""
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "T" {
		return ""
	}
	if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "testing" {
		return ""
	}
	if len(p.Names) == 0 {
		return "_"
	}
	return p.Names[0].Name
}

// startsParallel reports whether fn's first statement makes it parallel.
func startsParallel(fn *ast.FuncDecl, helpers []string) bool {
	if len(fn.Body.List) == 0 {
		return false
	}
	stmt, ok := fn.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	t := paramOf(fn)
	call, ok := stmt.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	if isParallelCall(call, t) {
		return true
	}
	helper, ok := call.Fun.(*ast.Ident)
	if !ok || !slices.Contains(helpers, helper.Name) || len(call.Args) != 1 {
		return false
	}
	arg, ok := call.Args[0].(*ast.Ident)
	return ok && arg.Name == t
}

// callsParallel reports whether fn calls its *testing.T's Parallel, whatever
// happens.
func callsParallel(fn *ast.FuncDecl) bool {
	t := paramOf(fn)
	return t != "" && slices.ContainsFunc(fn.Body.List, func(s ast.Stmt) bool {
		stmt, ok := s.(*ast.ExprStmt)
		if !ok {
			return false
		}
		call, ok := stmt.X.(*ast.CallExpr)
		return ok && isParallelCall(call, t)
	})
}

func isParallelCall(call *ast.CallExpr, t string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Parallel" {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name == t
}
