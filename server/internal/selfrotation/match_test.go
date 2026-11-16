package selfrotation

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMatch(t *testing.T) {
	saved := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	secret := func(hint string, start time.Time, months int) candidate {
		end := start.AddDate(0, months, 0)
		return candidate{KeyID: uuid.New(), Hint: &hint, Start: &start, End: &end}
	}
	a := secret("abc", saved.AddDate(0, -1, 0), 6)
	b := secret("abc", saved.AddDate(0, -2, 0), 3)
	other := secret("xyz", saved.AddDate(0, -1, 0), 6)
	later := secret("abc", saved.Add(time.Hour), 6)

	cases := []struct {
		name       string
		secrets    []candidate
		superseded []uuid.UUID
		want       string
		key        uuid.UUID
		soonest    *time.Time
	}{
		{"one client secret with the value's hint", []candidate{a, other}, nil, ExpiryKnown, a.KeyID, nil},
		{"several with the value's hint are ambiguous, expiring with the soonest", []candidate{a, b, other}, nil, ExpiryAmbiguous, uuid.Nil, b.End},
		{"superseded client secrets don't count", []candidate{a, b}, []uuid.UUID{b.KeyID}, ExpiryKnown, a.KeyID, nil},
		{"one that started after the value was saved can't be it", []candidate{a, later}, nil, ExpiryKnown, a.KeyID, nil},
		{"none with the value's hint", []candidate{other}, nil, ExpiryNotFound, uuid.Nil, nil},
		{"no client secrets", nil, nil, ExpiryNotFound, uuid.Nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, status, soonest := match("abcdefghijklmnop", c.secrets, saved, c.superseded)
			if status != c.want {
				t.Fatalf("status = %s, want %s", status, c.want)
			}
			if (found == nil) != (c.key == uuid.Nil) || (found != nil && found.KeyID != c.key) {
				t.Fatalf("found %+v, want key ID %s", found, c.key)
			}
			if (soonest == nil) != (c.soonest == nil) || (soonest != nil && !soonest.Equal(*c.soonest)) {
				t.Fatalf("soonest expiry %v, want %v", soonest, c.soonest)
			}
		})
	}
	if _, status, _ := match("ab", []candidate{a}, saved, nil); status != ExpiryNotFound {
		t.Fatalf("a value too short to have a hint matched %s", status)
	}
}
