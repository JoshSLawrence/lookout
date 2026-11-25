package prevsecret

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// What the query answers is used only while there's time left, even if the hour
// ends as it runs, and one that doesn't open is there, but can't be used.
func TestFound(t *testing.T) {
	opened := 0
	open := func(int32, []byte) (logging.Secret, error) {
		opened++
		return "value", nil
	}
	for _, micros := range []int64{0, -1, -3_600_000_000} {
		if p, err := found(dbq.GetPreviousEntraClientSecretRow{UsableMicros: micros}, nil, open); p != nil || err != nil || opened != 0 {
			t.Errorf("%d µs left: %+v, %v, opened %d times", micros, p, err, opened)
		}
	}
	if p, err := found(dbq.GetPreviousEntraClientSecretRow{UsableMicros: 1}, nil, open); err != nil || p == nil || p.ClientSecret != "value" || p.UsableFor != time.Microsecond {
		t.Errorf("1 µs left: %+v, %v", p, err)
	}
	if p, err := found(dbq.GetPreviousEntraClientSecretRow{}, pgx.ErrNoRows, open); p != nil || err != nil {
		t.Errorf("none: %+v, %v", p, err)
	}
	down := errors.New("down")
	if p, err := found(dbq.GetPreviousEntraClientSecretRow{}, down, open); p != nil || !errors.Is(err, down) {
		t.Errorf("the database down: %+v, %v", p, err)
	}
	p, err := found(dbq.GetPreviousEntraClientSecretRow{UsableMicros: 1}, nil, func(int32, []byte) (logging.Secret, error) { return "", down })
	if p == nil || p.ClientSecret != "" || !errors.Is(err, down) {
		t.Errorf("doesn't open: %+v, %v", p, err)
	}
}
