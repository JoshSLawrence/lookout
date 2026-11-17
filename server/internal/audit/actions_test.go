package audit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// Every claim request action is in ClaimRequestActions, so the claim
// requests a member may not see stay out of their Activity, and nothing
// else is.
func TestClaimRequestActions(t *testing.T) {
	for _, a := range actionConstants(t) {
		listed := slices.Contains(audit.ClaimRequestActions, a)
		if strings.HasPrefix(string(a), audit.TargetClaimRequest+".") != listed {
			t.Errorf("%s: in ClaimRequestActions is %v", a, listed)
		}
	}
}

// actionConstants returns every constant of type Action that this
// package's source declares, by value.
func actionConstants(t *testing.T) []audit.Action {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []audit.Action
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				v := spec.(*ast.ValueSpec)
				if ident, ok := v.Type.(*ast.Ident); !ok || ident.Name != "Action" {
					continue
				}
				for _, value := range v.Values {
					lit, ok := value.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						t.Fatalf("%s: an Action constant that isn't a string literal", fset.Position(value.Pos()))
					}
					s, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					out = append(out, audit.Action(s))
				}
			}
		}
	}
	if len(out) < 40 {
		t.Fatalf("found only %d Action constants: has the way they're declared changed?", len(out))
	}
	return out
}

// A new action has to be listed, with its group and the related objects
// its entries must name, before Record will write it, and before the filter
// offers it.
func TestEveryActionIsListed(t *testing.T) {
	declared := actionConstants(t)
	listed := map[audit.Action]bool{}
	for _, g := range audit.Groups(true) {
		if len(g.Actions) == 0 {
			t.Errorf("group %s has no actions", g.Group)
		}
		for _, a := range g.Actions {
			if listed[a] {
				t.Errorf("%s is in two groups", a)
			}
			listed[a] = true
			if audit.GroupOf(a) != g.Group {
				t.Errorf("GroupOf(%s) = %s, want %s", a, audit.GroupOf(a), g.Group)
			}
		}
	}
	for _, a := range declared {
		if !listed[a] {
			t.Errorf("action %s isn't listed in specs (actions.go): list it with its group and the related objects its entries must name", a)
		}
	}
	if len(listed) != len(declared) {
		t.Errorf("specs lists %d actions, but the package declares %d", len(listed), len(declared))
	}
	for _, a := range audit.PlatformActions {
		if !audit.Known(a) {
			t.Errorf("platform action %s isn't listed", a)
		}
	}
}

// Record refuses an entry that leaves out a related object its action
// requires, and an action it doesn't know, and writes the related objects
// it's given.
func TestRecordRequiresRelatedObjects(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	q := dbq.New(pool)
	org := uuid.New()
	app, team, tenant := uuid.New(), uuid.New(), uuid.New()
	full := audit.ForAppRegistration(app, tenant, &team)
	for _, g := range audit.Groups(true) {
		for _, a := range g.Actions {
			e := audit.Entry{Organization: &org, Actor: audit.System(), Action: a, TargetType: "test", TargetID: "x"}
			if audit.Requires(a) != 0 {
				if err := audit.Record(ctx, q, e); err == nil || !strings.Contains(err.Error(), "Entry.Related") {
					t.Errorf("%s with no related objects: %v, want it refused", a, err)
				}
			}
			e.Related = full
			if err := audit.Record(ctx, q, e); err != nil {
				t.Errorf("%s with every related object: %v", a, err)
			}
		}
	}
	err := audit.Record(ctx, q, audit.Entry{Organization: &org, Actor: audit.System(), Action: "made.up", TargetType: "test", TargetID: "x"})
	if err == nil || !strings.Contains(err.Error(), "specs") {
		t.Errorf("an unknown action: %v, want it refused", err)
	}

	page, err := audit.ListOrganization(ctx, pool, org, audit.Filter{Action: audit.AppRegistrationClaimed}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 1 {
		t.Fatalf("%d app_registration.claimed entries, want 1", len(page.Entries))
	}
	e := page.Entries[0]
	if e.AppRegistrationID == nil || *e.AppRegistrationID != app || e.TeamID == nil || *e.TeamID != team ||
		e.EntraTenantID == nil || *e.EntraTenantID != tenant {
		t.Errorf("recorded %v, %v, %v; want %s, %s, %s", e.AppRegistrationID, e.TeamID, e.EntraTenantID, app, team, tenant)
	}
}
