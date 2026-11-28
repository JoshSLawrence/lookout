package tenancy

import "testing"

// TestLettersInOrder builds the LIKE pattern of a fuzzy Team search: its
// characters in order, spaces left out, with LIKE's own escaped.
func TestLettersInOrder(t *testing.T) {
	for q, want := range map[string]string{
		"":        "%",
		"pay":     "%p%a%y%",
		"plat eu": "%p%l%a%t%e%u%",
		"a\tb":    "%a%b%",
		"%_":      `%\%%\_%`,
		`a\b`:     `%a%\\%b%`,
		"é":       "%é%",
	} {
		if got := lettersInOrder(q); got != want {
			t.Errorf("lettersInOrder(%q) = %q, want %q", q, got, want)
		}
	}
}
