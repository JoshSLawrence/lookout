package httpapi_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

// jsonNames are the JSON names of a struct type's fields.
func jsonNames(t reflect.Type) []string {
	var out []string
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// TestListQueryCoversTheListsParameters holds the master list's query
// parameters and a bulk action's selection query to the same shape: every
// parameter but cursor and limit is in AppRegistrationListQuery, by the
// same name, and nothing else is; and each one set reaches the query, so a
// filter added to the list works for "all that match" (bulk-actions.md
// §4.5).
func TestListQueryCoversTheListsParameters(t *testing.T) {
	t.Parallel()
	params := slices.DeleteFunc(jsonNames(reflect.TypeFor[api.ListAppRegistrationsParams]()), func(n string) bool {
		return n == "cursor" || n == "limit"
	})
	if query := jsonNames(reflect.TypeFor[api.AppRegistrationListQuery]()); !slices.Equal(params, query) {
		t.Fatalf("the list's parameters %v and AppRegistrationListQuery's %v differ: change both in openapi.yaml", params, query)
	}

	// Every parameter set, to a value of its type, reaches the query.
	var p api.ListAppRegistrationsParams
	v := reflect.ValueOf(&p).Elem()
	for i := range v.NumField() {
		f := v.Field(i)
		elem := reflect.New(f.Type().Elem())
		switch e := elem.Interface().(type) {
		case *bool:
			*e = true
		case *int:
			*e = 7
		case *string:
			*e = "pay"
		case *uuid.UUID:
			*e = uuid.New()
		case *[]api.Management:
			*e = []api.Management{api.ManagementUnmanaged}
		default:
			elem.Elem().SetString("x")
		}
		f.Set(elem)
	}
	q, err := httpapi.ListQueryOf(p)
	if err != nil {
		t.Fatal(err)
	}
	var from, to map[string]any
	raw, _ := json.Marshal(p)
	_ = json.Unmarshal(raw, &from)
	raw, _ = json.Marshal(q)
	_ = json.Unmarshal(raw, &to)
	delete(from, "cursor")
	delete(from, "limit")
	if !reflect.DeepEqual(from, to) {
		t.Errorf("the list's parameters %v became the query %v, want each one carried over", from, to)
	}
}
