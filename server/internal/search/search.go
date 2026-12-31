// Package search is Lookout's one search, for every list, picker and filter
// (docs/design/proposals/lists-at-scale.md §5): its matching rules, its
// ranking, and its close matches, as SQL for a list's query to add.
//
// A searched table has a search_text column: its searched fields, folded by
// search_fold (migration 00069), with a trigram index on it. What was typed is
// folded by the same function, in the same query, so the two sides are
// folded alike: case and accents ignored, spaces trimmed and collapsed. Go
// only splits it into words.
//
// A list adds three things to its query: Match in WHERE, Tier first in ORDER
// BY, unless the person chose a sort, and count(*) OVER () for its total.
// When nothing matches and CloseMatches allows it, it asks again with
// CloseMatch instead, in a transaction whose threshold CloseMatch pins, for
// up to CloseMatchLimit rows, which aren't paged or counted.
//
// web/src/search.ts has the same rules in the browser, and
// testdata/search-cases.json, in this package, holds both to them.
package search

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout/server/internal/db/dbq"
)

const (
	// MaxLength is the most characters a search may have, spaces included.
	MaxLength = 200
	// CloseMatchMinLength is how many characters, words and the spaces
	// between them, a search needs before close matches are looked for.
	CloseMatchMinLength = 4
	// CloseMatchLimit is the most close matches a list shows.
	CloseMatchLimit = 20
	// CloseMatchThreshold is how near a row must be to what was typed to be
	// a close match: pg_trgm's word similarity, from 0 to 1. 0.6 is
	// pg_trgm's default. It's to be chosen on the demo, with real names:
	// at 0.6 a missing letter is found, but not two letters swapped mid-way
	// through a short name, which 0.5 finds.
	CloseMatchThreshold = 0.6
)

// ErrTooLong means a search has more than MaxLength characters.
var ErrTooLong = fmt.Errorf("a search has at most %d characters: shorten it", MaxLength)

// Query is what was typed, split into words.
type Query struct {
	words []string
}

// Parse splits what was typed into words, at any run of white space. A
// search of only spaces is no search: its Query is empty. Its white space is
// JavaScript's, as web/src/search.ts splits on it and search_fold collapses
// it: Go's, but for U+0085, and with U+FEFF.
//
// MaxLength counts characters (runes), as the browser counts code points.
func Parse(q string) (Query, error) {
	if utf8.RuneCountInString(q) > MaxLength {
		return Query{}, ErrTooLong
	}
	return Query{words: strings.FieldsFunc(q, IsSpace)}, nil
}

// IsSpace reports whether r is white space, as JavaScript's \s has it.
func IsSpace(r rune) bool {
	return r == '\uFEFF' || (r != '\u0085' && unicode.IsSpace(r))
}

// Terms returns the words of what was typed, as Parse splits them.
func Terms(q string) ([]string, error) {
	query, err := Parse(q)
	return query.Words(), err
}

// Words returns the query's words, unfolded: SQL folds them.
func (q Query) Words() []string { return append([]string(nil), q.words...) }

// Empty reports whether there's no search.
func (q Query) Empty() bool { return len(q.words) == 0 }

// Text returns the query's words with one space between each: what a row's
// name is compared with, for its tier.
func (q Query) Text() string { return strings.Join(q.words, " ") }

// CloseMatches reports whether close matches may be looked for, when nothing
// matches: once CloseMatchMinLength characters were typed (§5.2).
func (q Query) CloseMatches() bool {
	return utf8.RuneCountInString(q.Text()) >= CloseMatchMinLength
}

// TrigramMinLength is how many characters a word needs before a trigram
// index can narrow a search for it: LIKE '%ab%' has no trigram of its
// own, so the index would return every row.
const TrigramMinLength = 3

// Narrows reports whether a trigram index on search_text can narrow Match:
// whether some word has a run of TrigramMinLength letters or digits or
// more. pg_trgm takes trigrams only from such runs, so a word such as
// "..." or three combining accents, however long, gives it none. A list
// searched for words with no such run reads its own rows, such as an
// Organization's, rather than the index's, which would be every row of
// the table. It counts characters as typed, so a word that folds longer,
// such as "æb", is taken as short, which is only slower.
func (q Query) Narrows() bool {
	for _, w := range q.words {
		run := 0
		for _, r := range w {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				run = 0
				continue
			}
			if run++; run >= TrigramMinLength {
				return true
			}
		}
	}
	return false
}

// contains is a LIKE pattern, in SQL, that matches a text containing arg,
// folded then escaped: folded first, as unaccent turns some letters into
// LIKE's wildcards and its escape, such as the fullwidth ％ into %.
func contains(arg string) string {
	return "'%' || " + folded(arg) + " || '%'"
}

// folded is arg, in SQL, folded by search_fold, then escaped for LIKE. It's
// a scalar subquery, which PostgreSQL computes once for the query, as an
// InitPlan, rather than once for each row it compares, as a generic plan
// would the bare call.
func folded(arg string) string {
	return "(SELECT search_like_escape(search_fold(@" + arg + "::text)))"
}

// Match returns a condition that searchText, a search_text column, contains
// every word: a LIKE for each, which its trigram index serves. It adds the
// words to args as name_0, name_1, and so on. An empty query matches every
// row.
func (q Query) Match(searchText, name string, args pgx.NamedArgs) string {
	if q.Empty() {
		return "true"
	}
	conds := make([]string, len(q.words))
	for i, w := range q.words {
		arg := name + "_" + strconv.Itoa(i)
		args[arg] = w
		conds[i] = searchText + " LIKE " + contains(arg)
	}
	return "(" + strings.Join(conds, " AND ") + ")"
}

// Tiers, best first (§5.3). A row that matches is in one of them.
const (
	// TierExact: the row's name is what was typed.
	TierExact = 0
	// TierPrefix: the name starts with it.
	TierPrefix = 1
	// TierWordPrefix: a word in the name starts with it, after a space, -,
	// _, . or /.
	TierWordPrefix = 2
	// TierContains: the name contains it elsewhere.
	TierContains = 3
	// TierOther: the name doesn't contain it, and the row matched in
	// another field, or word by word.
	TierOther = 4
)

// WordSeparators are what a word in a name starts after, for TierWordPrefix.
const WordSeparators = " -_./"

// Tier returns an expression of a matching row's tier, from foldedName, the
// row's name folded by search_fold. foldedName is read several times, so
// it's to be a column, such as a Team's search_text, or a lateral join's,
// which folds the name once a row, never a call of search_fold. It compares
// the whole of what was typed, its words joined by one space, with the name,
// and adds it to args as name. It's TierOther for an empty query, and for
// one that folds to nothing, such as only a combining accent, which matches
// every row, as the browser has it.
func (q Query) Tier(foldedName, name string, args pgx.NamedArgs) string {
	if q.Empty() {
		return strconv.Itoa(TierOther)
	}
	args[name] = q.Text()
	e := folded(name)
	var wordStarts []string
	for _, sep := range WordSeparators {
		// _ is LIKE's; the others are themselves.
		p := strings.ReplaceAll(string(sep), "_", `\_`)
		wordStarts = append(wordStarts, foldedName+" LIKE '%"+p+"' || "+e+" || '%'")
	}
	// Without a wildcard, LIKE is equality, and the escapes are undone.
	return fmt.Sprintf("CASE WHEN %[2]s = '' THEN %[8]d"+
		" WHEN %[1]s LIKE %[2]s THEN %[3]d"+
		" WHEN %[1]s LIKE %[2]s || '%%' THEN %[4]d"+
		" WHEN %[5]s THEN %[6]d"+
		" WHEN %[1]s LIKE '%%' || %[2]s || '%%' THEN %[7]d"+
		" ELSE %[8]d END",
		foldedName, e, TierExact, TierPrefix, strings.Join(wordStarts, " OR "), TierWordPrefix, TierContains, TierOther)
}

// CloseMatch returns a condition that searchText is near what was typed,
// and an expression of how near, for ordering, nearest first, for a query
// to run in tx. It adds what was typed to args as name. The condition is
// pg_trgm's <%, which the trigram index serves, and which takes its
// threshold from the setting pg_trgm.word_similarity_threshold, so it first
// sets that to CloseMatchThreshold until tx ends (PinCloseMatchThreshold),
// whatever the server's is: a caller can't have the one without the other.
func (q Query) CloseMatch(ctx context.Context, tx pgx.Tx, searchText, name string, args pgx.NamedArgs) (cond, nearness string, err error) {
	if err := PinCloseMatchThreshold(ctx, tx); err != nil {
		return "", "", err
	}
	cond, nearness = q.closeMatch(searchText, name, args)
	return cond, nearness, nil
}

// closeMatch is CloseMatch's SQL, without the pin.
func (q Query) closeMatch(searchText, name string, args pgx.NamedArgs) (cond, nearness string) {
	args[name] = q.Text()
	t := "(SELECT search_fold(@" + name + "::text))"
	return t + " <% " + searchText, "word_similarity(" + t + ", " + searchText + ")"
}

// PinCloseMatchThreshold sets pg_trgm.word_similarity_threshold, which
// CloseMatch's <% uses, to CloseMatchThreshold until tx ends, as SET LOCAL
// does, so a server, database or role that sets another can't change which
// rows are close matches.
func PinCloseMatchThreshold(ctx context.Context, tx pgx.Tx) error {
	err := dbq.New(tx).PinCloseMatchThreshold(ctx, strconv.FormatFloat(CloseMatchThreshold, 'f', -1, 64))
	if err != nil {
		return fmt.Errorf("set the close-match threshold: check that the database has the pg_trgm extension (docs/self-hosting/upgrading.md, \"Upgrading to the search extensions\"): %w", err)
	}
	return nil
}
