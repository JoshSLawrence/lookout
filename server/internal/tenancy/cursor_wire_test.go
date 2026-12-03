package tenancy

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/cursor"
)

// A cursor a browser holds outlives a deploy: each list must still read
// the cursors it gave out before, byte for byte, and give out the same
// ones. These were given out by the lists before they shared a codec.
func TestCursorsStayWireCompatible(t *testing.T) {
	id := uuid.MustParse("6f1c3a52-9d4e-4b7a-8c21-0e5f4d3b2a19")
	at := time.Date(2026, 11, 2, 10, 30, 0, 123456000, time.UTC)

	t.Run("Teams list", func(t *testing.T) {
		const old = "eyJsIjoxMjM0NTY3ODkwMTIzNDU2Nzg5MCwidCI6MSwibiI6InBheW1lbnRzIDIiLCJpIjoiNmYxYzNhNTItOWQ0ZS00YjdhLThjMjEtMGU1ZjRkM2IyYTE5In0"
		want := listCursor{List: 12345678901234567890, Tier: 1, Name: "payments 2", ID: id}
		got, ok := cursor.Decode(old, listCursorOf(want.List, 0, maxTeamCursorName))
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("decode = %+v, %v; want %+v", got, ok, want)
		}
		if enc := cursor.Encode(want); enc != old {
			t.Errorf("encode = %q, want %q", enc, old)
		}
	})

	t.Run("a Team's members", func(t *testing.T) {
		const old = "eyJsIjo0MiwidCI6MiwiciI6MSwibiI6ImFuYSBhbmRlcnNzb24iLCJpIjoiNmYxYzNhNTItOWQ0ZS00YjdhLThjMjEtMGU1ZjRkM2IyYTE5In0"
		want := listCursor{List: 42, Tier: 2, Role: roleRankMember, Name: "ana andersson", ID: id}
		got, ok := cursor.Decode(old, listCursorOf(42, roleRankMember, maxMemberCursorName))
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("decode = %+v, %v; want %+v", got, ok, want)
		}
		if enc := cursor.Encode(want); enc != old {
			t.Errorf("encode = %q, want %q", enc, old)
		}
		// The member directory has no role rank: a Team's members' cursor
		// isn't one of its own.
		if _, ok := cursor.Decode(old, listCursorOf(42, 0, maxMemberCursorName)); ok {
			t.Error("the member directory read a cursor with a role rank")
		}
		if _, ok := cursor.Decode(old, listCursorOf(43, roleRankMember, maxMemberCursorName)); ok {
			t.Error("another list's cursor was read")
		}
	})

	t.Run("Invitations", func(t *testing.T) {
		const old = "eyJsIjo0MiwidCI6MSwiYSI6IjIwMjYtMTEtMDJUMTA6MzA6MDAuMTIzNDU2WiIsImkiOiI2ZjFjM2E1Mi05ZDRlLTRiN2EtOGMyMS0wZTVmNGQzYjJhMTkifQ"
		want := invitationCursor{List: 42, Tier: 1, At: at, ID: id}
		got, ok := cursor.Decode(old, invitationCursorOf(42))
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("decode = %+v, %v; want %+v", got, ok, want)
		}
		if enc := cursor.Encode(want); enc != old {
			t.Errorf("encode = %q, want %q", enc, old)
		}
	})

	t.Run("requests", func(t *testing.T) {
		const old = "eyJsIjo0MiwiYSI6IjIwMjYtMTEtMDJUMTA6MzA6MDAuMTIzNDU2WiIsImsiOjEsImkiOiI2ZjFjM2E1Mi05ZDRlLTRiN2EtOGMyMS0wZTVmNGQzYjJhMTkifQ"
		want := requestCursor{List: 42, At: at, Kind: 1, ID: id}
		got, ok := cursor.Decode(old, requestCursorOf(42))
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("decode = %+v, %v; want %+v", got, ok, want)
		}
		if enc := cursor.Encode(want); enc != old {
			t.Errorf("encode = %q, want %q", enc, old)
		}
	})
}
