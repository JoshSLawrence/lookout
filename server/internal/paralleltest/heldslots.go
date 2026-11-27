package paralleltest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Owners are the tests that take a slot and have subtests that take slots too,
// because they use their own, by name, each with why.
type Owners map[string]string

// CheckHeldSlots fails the test for each of its package's other tests that
// takes a slot, by calling one of takers, and has a subtest that takes one too,
// unless it's in owners. takers are the package's functions that take one of a
// limited number of slots, which the test keeps until it ends, its subtests
// included. Such a test holds its slot while its subtests wait for theirs, so
// enough tests like it hold them all, and the package deadlocks. A test whose
// subtests take the slots, and that uses none itself, calls t.Parallel instead.
// A function that calls a taker, or one that does, takes a slot too.
func CheckHeldSlots(t *testing.T, owners Owners, takers ...string) {
	t.Helper()
	// go test runs tests in their package's directory.
	problems, err := checkHeldSlots(".", owners, takers)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}

func checkHeldSlots(dir string, owners Owners, takers []string) (problems []string, err error) {
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	funcs := map[string]*ast.FuncDecl{}
	var tests []*ast.FuncDecl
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
			funcs[fn.Name.Name] = fn
			if isTest(fn) {
				tests = append(tests, fn)
			}
		}
	}
	for _, name := range takers {
		if funcs[name] == nil {
			problems = append(problems, name+" takes no slot: the package has no function of that name")
		}
	}
	s := slotTakers{funcs: funcs, takers: takers, takes: map[string]bool{}}
	holders := map[string]bool{}
	for _, fn := range tests {
		name := fn.Name.Name
		if !s.calls(fn.Body, false) || !s.subtestTakes(fn.Body) {
			continue
		}
		holders[name] = true
		why, owner := owners[name]
		at := fset.Position(fn.Pos())
		switch {
		case !owner:
			problems = append(problems, fmt.Sprintf("%s: %s takes a slot, and so do its subtests, which wait for theirs while it holds its own: "+
				"enough tests like it hold every slot, and the package deadlocks. Call t.Parallel instead, so that only its subtests take slots. "+
				"If it uses a slot itself, add it to the owners and say why", at, name))
		case strings.TrimSpace(why) == "":
			problems = append(problems, fmt.Sprintf("%s: %s is one of the owners: say why it takes a slot of its own", at, name))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(owners)) {
		if !holders[name] {
			problems = append(problems, name+" is one of the owners, but no such test takes a slot and has subtests that take one: remove it")
		}
	}
	return problems, nil
}

// slotTakers finds what takes slots in a package's functions.
type slotTakers struct {
	funcs  map[string]*ast.FuncDecl
	takers []string
	// takes is whether each function of the package takes a slot, once
	// known, or is being found out.
	takes map[string]bool
}

// calls reports whether body calls a taker, or a function of the package that
// does. Unless intoLiterals, it leaves out function literals, such as
// subtests.
func (s *slotTakers) calls(body ast.Node, intoLiterals bool) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		switch n := n.(type) {
		case *ast.FuncLit:
			return intoLiterals
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && s.funcTakes(id.Name) {
				found = true
			}
		}
		return true
	})
	return found
}

// funcTakes reports whether the package's function called name takes a slot.
func (s *slotTakers) funcTakes(name string) bool {
	if slices.Contains(s.takers, name) {
		return true
	}
	fn := s.funcs[name]
	if fn == nil {
		return false
	}
	if takes, known := s.takes[name]; known {
		return takes
	}
	// Recursion finds nothing new.
	s.takes[name] = false
	s.takes[name] = s.calls(fn.Body, true)
	return s.takes[name]
}

// subtestTakes reports whether body runs a subtest, with t.Run, whose function
// takes a slot.
func (s *slotTakers) subtestTakes(body ast.Node) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if found || !ok {
			return !found
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Run" || len(call.Args) != 2 {
			return true
		}
		switch f := call.Args[1].(type) {
		case *ast.FuncLit:
			found = s.calls(f.Body, true)
		case *ast.Ident:
			found = s.funcTakes(f.Name)
		}
		return !found
	})
	return found
}
