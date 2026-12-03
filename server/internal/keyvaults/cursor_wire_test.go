package keyvaults

import (
	"reflect"
	"testing"

	"github.com/google/uuid"
)

// A cursor a browser holds outlives a deploy: each list must still read
// the cursors it gave out before, byte for byte, and give out the same
// ones. These were given out before the lists shared a codec.
func TestCursorsStayWireCompatible(t *testing.T) {
	id := uuid.MustParse("6f1c3a52-9d4e-4b7a-8c21-0e5f4d3b2a19")

	t.Run("unregistered vaults", func(t *testing.T) {
		const old = "eyJsIjo0MiwiYiI6MywidSI6Imh0dHBzOi8vZXhhbXBsZS52YXVsdC5henVyZS5uZXQvIn0"
		want := unregisteredCursor{List: 42, Bindings: 3, URI: "https://example.vault.azure.net/"}
		got, ok := decodeCursor[unregisteredCursor](old, 42)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("decode = %+v, %v; want %+v", got, ok, want)
		}
		if enc := encodeCursor(want); enc != old {
			t.Errorf("encode = %q, want %q", enc, old)
		}
		if _, ok := decodeCursor[unregisteredCursor](old, 43); ok {
			t.Error("another list's cursor was read")
		}
	})

	t.Run("a Registered vault's bindings", func(t *testing.T) {
		const old = "eyJsIjo0MiwiciI6dHJ1ZSwibiI6InBheW1lbnRzIGFwaSIsInMiOiJjbGllbnQtc2VjcmV0IiwiaSI6IjZmMWMzYTUyLTlkNGUtNGI3YS04YzIxLTBlNWY0ZDNiMmExOSJ9"
		want := bindingCursor{List: 42, Registered: true, Name: "payments api", Secret: "client-secret", ID: id}
		got, ok := decodeCursor[bindingCursor](old, 42)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("decode = %+v, %v; want %+v", got, ok, want)
		}
		if enc := encodeCursor(want); enc != old {
			t.Errorf("encode = %q, want %q", enc, old)
		}
	})
}
