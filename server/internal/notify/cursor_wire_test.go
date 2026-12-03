package notify

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A cursor a browser holds outlives a deploy: the delivery log must still
// read the cursors it gave out before, byte for byte, and give out the
// same ones. This was given out before the lists shared a codec.
func TestCursorStaysWireCompatible(t *testing.T) {
	const old = "eyJhIjoiMjAyNi0xMS0wMlQxMDozMDowMC4xMjM0NTZaIiwiaSI6IjZmMWMzYTUyLTlkNGUtNGI3YS04YzIxLTBlNWY0ZDNiMmExOSJ9"
	want := deliveryCursor{At: time.Date(2026, 11, 2, 10, 30, 0, 123456000, time.UTC), ID: uuid.MustParse("6f1c3a52-9d4e-4b7a-8c21-0e5f4d3b2a19")}
	got, ok := decodeDeliveryCursor(old)
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("decode = %+v, %v; want %+v", got, ok, want)
	}
	if enc := want.encode(); enc != old {
		t.Errorf("encode = %q, want %q", enc, old)
	}
}
