import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

import { defaultPalette, palettes } from "./palettes";
import {
  blockBody,
  customProperties,
  defaultBlocks,
  normalize,
  paletteBlocks,
  readCss,
  themes,
  type Tokens,
} from "./test/cssTokens";

// docs/design/direction.md is the source of truth for the colour tokens
// (§2.1) and the shadows (§2.4); index.css must define exactly its tokens,
// with its values, in the light block and both dark blocks. Each other
// colour scheme, a palette in the code, has its table in §2.5 and a file in
// palettes/, which must set the same colour tokens, with its table's
// values, and no shadows, which are shared.
// Change both in the same commit.

const direction = readFileSync(join(import.meta.dirname, "../../docs/design/direction.md"), "utf8");
const css = readCss("index.css");

function backticked(cell: string) {
  return [...cell.matchAll(/`([^`]+)`/g)].map((m) => m[1] ?? "");
}

/**
 * Reads the token table under a heading of direction.md, as far as the next
 * heading. A row can hold a pair, such as `--danger` / `-fg`, whose second
 * name is a suffix of the first.
 */
function directionTokens(heading: string): { light: Tokens; dark: Tokens } {
  const start = direction.indexOf(`\n${heading}\n`);
  const end = direction.indexOf("\n#", start + 1);
  if (start < 0 || end < 0) throw new Error(`direction.md has no '${heading}' section`);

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

const colours = directionTokens("### 2.1 Colour");
const shadows = directionTokens("### 2.4 Elevation and surfaces");
const expected = {
  light: { ...colours.light, ...shadows.light },
  dark: { ...colours.dark, ...shadows.dark },
};
// A palette sets every colour token, the mark's among them; the shadows are shared.
const paletteTokens = Object.keys(colours.light).sort();

describe("the design tokens", () => {
  it("reads a full colour table from direction.md", () => {
    expect(Object.keys(colours.light).length).toBeGreaterThan(20);
    expect(Object.keys(shadows.light)).toEqual(["--shadow-sm", "--shadow-md", "--shadow-lg"]);
    expect(Object.keys(expected.dark)).toEqual(Object.keys(expected.light));
  });

  const blocks = defaultBlocks();

  it("match direction.md in the light block", () => {
    expect(blocks.light).toEqual(expected.light);
  });

  it("match direction.md in the dark block for a browser that prefers dark", () => {
    expect(blocks.darkPreferred).toEqual(expected.dark);
  });

  it("match direction.md in the dark block for a stored Dark choice", () => {
    expect(blocks.darkChosen).toEqual(expected.dark);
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

  // So that the picker's preview can show the default inside the page while
  // another palette is chosen.
  it("answer to the default palette's name, in each block", () => {
    const p = `\\[data-palette="${defaultPalette}"\\]`;
    expect(css).toMatch(new RegExp(`^${p},\\n:root \\{`, "m"));
    expect(css).toMatch(
      new RegExp(`:root:not\\(\\[data-theme="light"\\]\\) ${p},\\n\\s*:root:not\\(`),
    );
    expect(css).toMatch(new RegExp(`^:root\\[data-theme="dark"\\] ${p},\\n:root\\[`, "m"));
  });
});

describe("the palettes", () => {
  const others = palettes.filter((p) => p.id !== defaultPalette);
  const dir = join(import.meta.dirname, "palettes");

  it("start with the default, and have names of their own", () => {
    expect(palettes[0].id).toBe(defaultPalette);
    expect(new Set(palettes.map((p) => p.id)).size).toBe(palettes.length);
    for (const p of palettes) expect(p.id).toMatch(/^[a-z]+$/);
  });

  it("each have a file, and every file is a palette", () => {
    const files = readdirSync(dir).filter((f) => f.endsWith(".css"));
    expect(files.sort()).toEqual(others.map((p) => `${p.id}.css`).sort());
  });

  it("are each imported by index.css", () => {
    const imports = [...css.matchAll(/^@import "\.\/palettes\/([\w-]+)\.css";$/gm)].map(
      (m) => m[1],
    );
    expect(imports.sort()).toEqual(others.map((p) => p.id).sort());
  });

  describe.each(others)("$name", ({ id, name }) => {
    const table = directionTokens(`#### ${name}`);
    const blocks = paletteBlocks(id);

    it("has direction.md §2.5's table, with every colour token", () => {
      expect(Object.keys(table.light).sort()).toEqual(paletteTokens);
      expect(Object.keys(table.dark).sort()).toEqual(paletteTokens);
    });

    it("sets exactly the default's colour tokens, in each of its blocks", () => {
      for (const theme of themes) {
        expect(Object.keys(blocks[theme]).sort(), theme).toEqual(paletteTokens);
      }
    });

    it("matches direction.md, in light and in both dark blocks", () => {
      expect(blocks.light).toEqual(table.light);
      expect(blocks.darkPreferred).toEqual(table.dark);
      expect(blocks.darkChosen).toEqual(table.dark);
    });

    it("has only its three blocks", () => {
      const source = readCss(`palettes/${id}.css`);
      // The two dark blocks, the light one and the @media around one.
      expect(source.match(/\{/g)).toHaveLength(4);
      expect(source).not.toMatch(/(^|[;{\s])color-scheme\s*:/);
    });
  });
});
