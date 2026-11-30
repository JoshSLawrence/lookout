import { readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

import {
  closeMatchesAllowed,
  fold,
  highlight,
  matches,
  MAX_SEARCH_LENGTH,
  tier,
  words,
  type Segment,
} from "./search";

// The cases the server's copy, server/internal/search, is held to too.
interface SharedCases {
  about: string;
  folds: { text: string; folded: string }[];
  cases: {
    note?: string;
    query: string;
    name: string;
    fields: string[];
    matches: boolean;
    tier: number | null;
  }[];
}

const shared = JSON.parse(
  readFileSync(
    join(import.meta.dirname, "../../server/internal/search/testdata/search-cases.json"),
    "utf8",
  ),
) as SharedCases;

describe("the shared cases", () => {
  it("has some of each", () => {
    expect(shared.folds.length).toBeGreaterThan(0);
    expect(shared.cases.length).toBeGreaterThan(0);
  });

  it.each(shared.folds)("folds $text as search_fold does", ({ text, folded }) => {
    expect(fold(text)).toBe(folded);
  });

  it.each(shared.cases)(
    "$query against $name $fields: matches $matches, in tier $tier",
    ({ query, name, fields, matches: want, tier: wantTier }) => {
      const got = matches([name, ...fields], query);
      expect(got).toBe(want);
      if (got) expect(tier(name, query)).toBe(wantTier);
    },
  );
});

describe("words", () => {
  it("splits at any run of white space, and a search of spaces has none", () => {
    expect(words("  ana \t Schmidt\n")).toEqual(["ana", "Schmidt"]);
    expect(words("   ")).toEqual([]);
    expect(words("")).toEqual([]);
  });
});

describe("matches", () => {
  it("matches anything with no words, and skips missing fields", () => {
    expect(matches(["Ana"], "   ")).toBe(true);
    expect(matches(["Ana", null, undefined, "ana@contoso.example"], "contoso ana")).toBe(true);
  });
});

describe("closeMatchesAllowed", () => {
  it("needs 4 characters, the spaces between words counted", () => {
    expect(closeMatchesAllowed("and")).toBe(false);
    expect(closeMatchesAllowed("  and  ")).toBe(false);
    expect(closeMatchesAllowed("a b")).toBe(false);
    expect(closeMatchesAllowed("a bc")).toBe(true);
    expect(closeMatchesAllowed("ande")).toBe(true);
    // Characters, not UTF-16 units.
    expect(closeMatchesAllowed("😀😀")).toBe(false);
  });
});

it("allows 200 characters, as the server does", () => {
  expect(MAX_SEARCH_LENGTH).toBe(200);
});

/** The segments, with each match in brackets. */
function marked(segments: Segment[]): string {
  return segments.map((s) => (s.match ? `[${s.text}]` : s.text)).join("");
}

describe("highlight", () => {
  it("marks each word where it's first found, once", () => {
    expect(marked(highlight("Ana Schmidt", "sch ana"))).toBe("[Ana] [Sch]midt");
    expect(marked(highlight("Anna Ana", "ana"))).toBe("Anna [Ana]");
    expect(marked(highlight("banana", "an"))).toBe("b[an]ana");
  });

  it("marks a word found folded in the text as it's written", () => {
    expect(marked(highlight("Zoë Müller", "MULLER zoe"))).toBe("[Zoë] [Müller]");
    expect(marked(highlight("José", "jos"))).toBe("[Jos]é");
  });

  it("makes one mark of words that overlap or touch", () => {
    expect(marked(highlight("Andersson", "ander erss"))).toBe("[Anderss]on");
    expect(marked(highlight("Andersson", "and ers"))).toBe("[Anders]son");
  });

  it("marks the text it was found in, not every field the row has", () => {
    expect(marked(highlight("ana.schmidt@fabrikam.example", "ana fabrikam"))).toBe(
      "[ana].schmidt@[fabrikam].example",
    );
    expect(marked(highlight("Ana Schmidt", "ana fabrikam"))).toBe("[Ana] Schmidt");
  });

  it("marks nothing for a close match", () => {
    expect(highlight("Jan Andersson", "jan andersn", { closeMatch: true })).toEqual([
      { text: "Jan Andersson", match: false },
    ]);
  });

  it("marks nothing for no words, or words not found", () => {
    expect(highlight("Ana Schmidt", "  ")).toEqual([{ text: "Ana Schmidt", match: false }]);
    expect(highlight("Ana Schmidt", "zed")).toEqual([{ text: "Ana Schmidt", match: false }]);
    expect(highlight("", "ana")).toEqual([]);
  });

  it("returns plain text for text whose folding changes its length", () => {
    expect(highlight("Straße", "stra")).toEqual([{ text: "Straße", match: false }]);
    expect(highlight("Ægir", "gir")).toEqual([{ text: "Ægir", match: false }]);
    // Decomposed, ü is two characters, which fold to one.
    expect(highlight("Müller", "ller")).toEqual([{ text: "Müller", match: false }]);
  });

  it("finds %, _ and \\ as themselves", () => {
    expect(marked(highlight("50% off", "50%"))).toBe("[50%] off");
    expect(marked(highlight("a_b axb", "a_b"))).toBe("[a_b] axb");
    expect(marked(highlight("a\\b", "\\"))).toBe("a[\\]b");
  });

  it("keeps the text whole", () => {
    for (const [text, query] of [
      ["Zoë Ångström", "ang zo"],
      ["mobile_pay-Pal", "pay pal"],
      ["😀 Émoji 😀", "emoji"],
    ] as const) {
      expect(
        highlight(text, query)
          .map((s) => s.text)
          .join(""),
      ).toBe(text);
    }
  });
});
