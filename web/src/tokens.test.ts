import { readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

// docs/design/direction.md is the source of truth for the colour tokens
// (§2.1) and the shadows (§2.4); index.css must define exactly its tokens,
// with its values, in the light block and both dark blocks. Change both in
// the same commit.

const direction = readFileSync(join(import.meta.dirname, "../../docs/design/direction.md"), "utf8");
const css = readFileSync(join(import.meta.dirname, "index.css"), "utf8").replace(
  /\/\*[\s\S]*?\*\//g,
  "",
);

type Tokens = Record<string, string>;

/** Makes equal values compare equal: case, spacing, #fff, .45. */
function normalize(value: string) {
  return value
    .toLowerCase()
    .replace(/\s+/g, "")
    .replace(/^#([0-9a-f])([0-9a-f])([0-9a-f])$/, "#$1$1$2$2$3$3")
    .replace(/(^|[^0-9])\.(\d)/g, (_, before: string, digit: string) => `${before}0.${digit}`);
}

function backticked(cell: string) {
  return [...cell.matchAll(/`([^`]+)`/g)].map((m) => m[1] ?? "");
}

/**
 * Reads the token table in a section of direction.md. A row can hold a
 * pair, such as `--danger` / `-fg`, whose second name is a suffix of the
 * first.
 */
function directionTokens(heading: string): { light: Tokens; dark: Tokens } {
  const start = direction.indexOf(`### ${heading}`);
  const end = direction.indexOf("\n### ", start + 1);
  if (start < 0 || end < 0) throw new Error(`direction.md has no '### ${heading}' section`);

  const light: Tokens = {};
  const dark: Tokens = {};
  for (const line of direction.slice(start, end).split("\n")) {
    if (!line.startsWith("| `--")) continue;
    const [names, lights, darks] = line
      .split("|")
      .slice(1, 4)
      .map((cell) => backticked(cell));
    if (!names || !lights || !darks) throw new Error(`Can't read the table row: ${line}`);
    const [base = ""] = names;
    const full = names.map((n) => (n.startsWith("--") ? n : base + n));
    if (lights.length !== full.length || darks.length !== full.length) {
      throw new Error(`The row's names and values don't pair up: ${line}`);
    }
    full.forEach((name, i) => {
      light[name] = normalize(lights[i] ?? "");
      dark[name] = normalize(darks[i] ?? "");
    });
  }
  return { light, dark };
}

/** The body of the first block that opens with `opening`, braces matched. */
function blockBody(source: string, opening: RegExp) {
  const match = opening.exec(source);
  if (!match) throw new Error(`index.css has no block matching ${String(opening)}`);
  const open = source.indexOf("{", match.index);
  let depth = 0;
  for (let i = open; i < source.length; i++) {
    if (source[i] === "{") depth++;
    if (source[i] === "}" && --depth === 0) return source.slice(open + 1, i);
  }
  throw new Error(`index.css has an unclosed block at ${String(opening)}`);
}

function customProperties(body: string): Tokens {
  const tokens: Tokens = {};
  for (const [, name = "", value = ""] of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
    tokens[name] = normalize(value);
  }
  return tokens;
}

const colours = directionTokens("2.1 Colour");
const shadows = directionTokens("2.4 Elevation and surfaces");
const expected = {
  light: { ...colours.light, ...shadows.light },
  dark: { ...colours.dark, ...shadows.dark },
};

describe("the design tokens", () => {
  it("reads a full colour table from direction.md", () => {
    expect(Object.keys(colours.light).length).toBeGreaterThan(20);
    expect(Object.keys(shadows.light)).toEqual(["--shadow-sm", "--shadow-md", "--shadow-lg"]);
    expect(Object.keys(expected.dark)).toEqual(Object.keys(expected.light));
  });

  it("match direction.md in the light block", () => {
    expect(customProperties(blockBody(css, /^:root\s*\{/m))).toEqual(expected.light);
  });

  it("match direction.md in the dark block for a browser that prefers dark", () => {
    const media = blockBody(css, /^@media \(prefers-color-scheme: dark\)\s*\{/m);
    const block = blockBody(media, /:root:not\(\[data-theme="light"\]\)\s*\{/);
    expect(customProperties(block)).toEqual(expected.dark);
  });

  it("match direction.md in the dark block for a stored Dark choice", () => {
    const block = blockBody(css, /^:root\[data-theme="dark"\]\s*\{/m);
    expect(customProperties(block)).toEqual(expected.dark);
  });

  it("each have a Tailwind utility", () => {
    const theme = customProperties(blockBody(css, /^@theme inline\s*\{/m));
    const utilities = [
      ...Object.keys(colours.light).map((name) => [name, `--color-${name.slice(2)}`]),
      ...Object.keys(shadows.light).map((name) => [name, name]),
    ];
    for (const [name = "", utility = ""] of utilities) {
      expect(theme, `@theme inline maps ${name}`).toHaveProperty(utility, `var(${name})`);
    }
  });
});
