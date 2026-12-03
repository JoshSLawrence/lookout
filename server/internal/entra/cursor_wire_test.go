package entra

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A cursor a browser holds outlives a deploy: the master list must still
// read the cursors it gave out before, byte for byte, and give out the
// same ones. This was given out before the lists shared a codec.
func TestCursorStaysWireCompatible(t *testing.T) {
	const old = "eyJzIjoibmFtZSIsImQiOnRydWUsIm4iOiJwYXltZW50cyBhcGkiLCJjIjozLCJyIjoyLCJxIjo5OSwiaSI6IjZmMWMzYTUyLTlkNGUtNGI3YS04YzIxLTBlNWY0ZDNiMmExOSIsInQiOiIyMDI2LTExLTAyVDEwOjMwOjAwLjEyMzQ1NloifQ"
	want := listCursor{
		Sort: SortName, Desc: true, Name: "payments api", Count: 3, Tier: 2, Search: 99,
		ID: uuid.MustParse("6f1c3a52-9d4e-4b7a-8c21-0e5f4d3b2a19"), Now: time.Date(2026, 11, 2, 10, 30, 0, 123456000, time.UTC),
	}
	got, err := decodeListCursor(old)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("decode = %+v, %v; want %+v", got, err, want)
	}
	if enc := want.encode(); enc != old {
		t.Errorf("encode = %q, want %q", enc, old)
	}
}
