package selfrotation

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

func TestMatch(t *testing.T) {
	saved := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	secret := func(hint string, start time.Time) dbq.ClientSecretView {
		end := start.AddDate(0, 6, 0)
		return dbq.ClientSecretView{KeyID: uuid.New(), Hint: &hint, StartAt: &start, EndAt: &end}
	}
	a := secret("abc", saved.AddDate(0, -1, 0))
	b := secret("abc", saved.AddDate(0, -2, 0))
	other := secret("xyz", saved.AddDate(0, -1, 0))
	later := secret("abc", saved.Add(time.Hour))

	cases := []struct {
		name       string
		secrets    []dbq.ClientSecretView
		superseded []uuid.UUID
		want       string
		key        uuid.UUID
	}{
		{"one client secret with the value's hint", []dbq.ClientSecretView{a, other}, nil, ExpiryKnown, a.KeyID},
		{"several with the value's hint are ambiguous", []dbq.ClientSecretView{a, b, other}, nil, ExpiryAmbiguous, uuid.Nil},
		{"superseded client secrets don't count", []dbq.ClientSecretView{a, b}, []uuid.UUID{b.KeyID}, ExpiryKnown, a.KeyID},
		{"one that started after the value was saved can't be it", []dbq.ClientSecretView{a, later}, nil, ExpiryKnown, a.KeyID},
		{"none with the value's hint", []dbq.ClientSecretView{other}, nil, ExpiryNotFound, uuid.Nil},
		{"no client secrets", nil, nil, ExpiryNotFound, uuid.Nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, status := match("abcdefghijklmnop", c.secrets, saved, c.superseded)
			if status != c.want {
				t.Fatalf("status = %s, want %s", status, c.want)
			}
			if (found == nil) != (c.key == uuid.Nil) || (found != nil && found.KeyID != c.key) {
				t.Fatalf("found %+v, want key ID %s", found, c.key)
			}
		})
	}
	if _, status := match("ab", []dbq.ClientSecretView{a}, saved, nil); status != ExpiryNotFound {
		t.Fatalf("a value too short to have a hint matched %s", status)
	}
}
