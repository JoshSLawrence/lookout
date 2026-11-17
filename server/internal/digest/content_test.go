package digest

import (
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// TestCountsHaveTones: every count a digest section shows has a pill tone
// of its own in the email, so a renamed count can't turn neutral unnoticed.
func TestCountsHaveTones(t *testing.T) {
	var labels []string
	for _, k := range sinceKinds {
		labels = append(labels, k.count)
	}
	for _, c := range upcomingCounts {
		labels = append(labels, c.count)
	}
	for _, l := range labels {
		if _, ok := notify.DigestCountTone(l); !ok {
			t.Errorf("the count %q has no pill tone: add it to notify's digestCountTones", l)
		}
	}
}
