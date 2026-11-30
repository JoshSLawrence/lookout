/**
 * The one search's rules in the browser (lists-at-scale.md §5): for
 * narrowing the rows on screen while the server answers, for searching a
 * list the browser holds whole, and for marking the match. The server's copy
 * is server/internal/search, with PostgreSQL's search_fold, and
 * server/internal/search/testdata/search-cases.json holds the two to the same
 * cases.
 */

/** The most characters a search may have, spaces included. */
export const MAX_SEARCH_LENGTH = 200;

/**
 * text's first MAX_SEARCH_LENGTH characters: code points, as the server
 * counts runes, so a cut never splits a surrogate pair, as an emoji's.
 */
export function cutToMaxLength(text: string): string {
  return Array.from(text).slice(0, MAX_SEARCH_LENGTH).join("");
}

/** How many characters a search needs before close matches are looked for. */
export const CLOSE_MATCH_MIN_LENGTH = 4;

/** What a word in a name starts after, for tier 2. */
export const WORD_SEPARATORS = [" ", "-", "_", ".", "/"] as const;

/**
 * How well a row's name matches, best first (§5.3): 0 it's what was typed,
 * 1 it starts with it, 2 a word in it does, 3 it contains it elsewhere, 4
 * the row matched only in another field, or word by word.
 */
export type Tier = 0 | 1 | 2 | 3 | 4;

/**
 * Letters and marks that PostgreSQL's unaccent folds and Unicode
 * decomposition doesn't, among those names and addresses use. Rarer ones
 * fold differently, and a row the server found may then arrive unmarked
 * (§5.4); it's still the right row.
 */
const FOLDS: Readonly<Record<string, string>> = {
  ß: "ss",
  æ: "ae",
  œ: "oe",
  ø: "o",
  ð: "d",
  đ: "d",
  þ: "th",
  ł: "l",
  ŀ: "l",
  ħ: "h",
  ı: "i",
  ĳ: "ij",
  ŋ: "n",
  ŧ: "t",
  ſ: "s",
  ŉ: "'n",
  ĸ: "q",
  // Digraphs, as letter pairs, which lower case makes of their capitals.
  ǆ: "dz",
  ǳ: "dz",
  ǉ: "lj",
  ǌ: "nj",
  // LIKE's wildcards and escape, as their fullwidth and small forms.
  "％": "%",
  "﹪": "%",
  "＿": "_",
  "＼": "\\",
  "﹨": "\\",
  "∖": "\\",
  ʻ: "'",
  ʼ: "'",
  "‘": "'",
  "’": "'",
  "‛": "'",
  "′": "'",
  "“": '"',
  "”": '"',
  "‟": '"',
  "″": '"',
  "„": ",,",
  "‐": "-",
  "‑": "-",
  "‒": "-",
  "–": "-",
  "—": "-",
  "―": "-",
  "…": "...",
  ﬀ: "ff",
  ﬁ: "fi",
  ﬂ: "fl",
  ﬃ: "ffi",
  ﬄ: "ffl",
  ﬅ: "st",
  ﬆ: "st",
};

/**
 * Letters that keep their marks, as unaccent leaves them: Cyrillic ones
 * whose mark makes another letter, such as й, and a few whose base letter
 * unaccent doesn't know.
 */
const KEEPS = new Set("йїўѐѓќѝѷӂӑӓӗӛӝӟӣӥӧӫӭӯӱӳӵӹǣǯǽǿẛϓϔ΅");

/** A combining mark, which decomposition leaves after its letter. */
const MARK = /\p{M}/gu;

/** One character folded, its case and accents removed. */
function foldChar(c: string): string {
  const lower = c.toLowerCase();
  if (KEEPS.has(lower)) return lower;
  const bare = lower.normalize("NFD").replace(MARK, "");
  return FOLDS[bare] ?? bare;
}

/** text with each character folded, its spaces as they are. */
function foldChars(text: string): string {
  let out = "";
  for (const c of text) out += foldChar(c);
  return out;
}

/**
 * The matching rules' folding (§5.2), as search_fold has it: lower case,
 * accents removed, spaces trimmed and collapsed. "Müller" is "muller".
 */
export function fold(text: string): string {
  return foldChars(text).replace(/\s+/g, " ").trim();
}

/** What was typed, split into words. A search of only spaces has none. */
export function words(query: string): string[] {
  return query.split(/\s+/).filter((w) => w !== "");
}

/**
 * Whether a row matches what was typed: every word is found, folded, in one
 * of its fields, the name among them, in any order. Anything matches no
 * words.
 */
export function matches(fields: readonly (string | null | undefined)[], query: string): boolean {
  const haystack = fold(fields.filter((f) => f != null).join(" "));
  return words(query).every((w) => haystack.includes(fold(w)));
}

/**
 * A matching row's tier, from its name: how its name compares with the whole
 * of what was typed, its words joined by one space. No words is tier 4.
 */
export function tier(name: string, query: string): Tier {
  const typed = fold(words(query).join(" "));
  if (typed === "") return 4;
  const n = fold(name);
  if (n === typed) return 0;
  if (n.startsWith(typed)) return 1;
  if (WORD_SEPARATORS.some((sep) => n.includes(sep + typed))) return 2;
  if (n.includes(typed)) return 3;
  return 4;
}

/** Whether close matches may be looked for, when nothing matches (§5.2). */
export function closeMatchesAllowed(query: string): boolean {
  // Counted in characters, as the server counts them, not UTF-16 units.
  const characters = words(query).join(" ").match(/./gsu)?.length ?? 0;
  return characters >= CLOSE_MATCH_MIN_LENGTH;
}

/** A run of text, marked where it matched or not. */
export interface Segment {
  text: string;
  match: boolean;
}

/**
 * text in runs, each word typed marked where it's first found, folded
 * (§5.4). Words that overlap make one mark. A close match, which isn't what
 * was typed, is marked nowhere, and so is text whose folding changes a
 * letter's length, such as "ß" to "ss", as its marks would be out of place.
 */
export function highlight(
  text: string,
  query: string,
  { closeMatch = false }: { closeMatch?: boolean } = {},
): Segment[] {
  const plain = text === "" ? [] : [{ text, match: false }];
  const terms = [...new Set(words(query).map(fold))].filter((t) => t !== "");
  if (closeMatch || terms.length === 0) return plain;
  let folded = "";
  for (const c of text) {
    const f = foldChar(c);
    if (f.length !== c.length) return plain;
    folded += f;
  }
  const marked = new Array<boolean>(text.length).fill(false);
  for (const term of terms) {
    const at = folded.indexOf(term);
    if (at >= 0) marked.fill(true, at, at + term.length);
  }
  const segments: Segment[] = [];
  for (let i = 0; i < text.length;) {
    let end = i;
    while (end < text.length && marked[end] === marked[i]) end++;
    segments.push({ text: text.slice(i, end), match: marked[i] ?? false });
    i = end;
  }
  return segments;
}
