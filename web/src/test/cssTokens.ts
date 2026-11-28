import { readFileSync } from "node:fs";
import { join } from "node:path";

// Reads the colour tokens from index.css and the palette files, for
// tokens.test.ts and contrast.test.ts, the way the browser would choose
// them: the default's three blocks, and each palette's three.

export type Tokens = Record<string, string>;

export type Theme = "light" | "darkPreferred" | "darkChosen";

export const themes: readonly Theme[] = ["light", "darkPreferred", "darkChosen"];

const src = join(import.meta.dirname, "..");

/** A CSS file under web/src, without its comments. */
export function readCss(path: string) {
  return readFileSync(join(src, path), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
}

/** Makes equal values compare equal: case, spacing, #fff, .45. */
export function normalize(value: string) {
  return value
    .toLowerCase()
    .replace(/\s+/g, "")
    .replace(/^#([0-9a-f])([0-9a-f])([0-9a-f])$/, "#$1$1$2$2$3$3")
    .replace(/(^|[^0-9])\.(\d)/g, (_, before: string, digit: string) => `${before}0.${digit}`);
}

/** The body of the first block that opens with `opening`, braces matched. */
export function blockBody(source: string, opening: RegExp) {
  const match = opening.exec(source);
  if (!match) throw new Error(`no CSS block matches ${String(opening)}`);
  const open = source.indexOf("{", match.index);
  let depth = 0;
  for (let i = open; i < source.length; i++) {
    if (source[i] === "{") depth++;
    if (source[i] === "}" && --depth === 0) return source.slice(open + 1, i);
  }
  throw new Error(`an unclosed CSS block at ${String(opening)}`);
}

export function customProperties(body: string): Tokens {
  const tokens: Tokens = {};
  for (const [, name = "", value = ""] of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
    tokens[name] = normalize(value);
  }
  return tokens;
}

const darkMedia = /^@media \(prefers-color-scheme: dark\)\s*\{/m;

/** The default palette's three blocks, in index.css. */
export function defaultBlocks(): Record<Theme, Tokens> {
  const css = readCss("index.css");
  return {
    light: customProperties(blockBody(css, /^:root\s*\{/m)),
    darkPreferred: customProperties(
      blockBody(blockBody(css, darkMedia), /:root:not\(\[data-theme="light"\]\)\s*\{/),
    ),
    darkChosen: customProperties(blockBody(css, /^:root\[data-theme="dark"\]\s*\{/m)),
  };
}

/**
 * Another palette's three blocks, in palettes/<id>.css, each found by its
 * exact selectors (direction.md §2.5): on <html>, and on an element inside
 * the page.
 */
export function paletteBlocks(id: string): Record<Theme, Tokens> {
  const css = readCss(`palettes/${id}.css`);
  const p = `\\[data-palette="${id}"\\]`;
  const notLight = `:root:not\\(\\[data-theme="light"\\]\\)`;
  const dark = `:root\\[data-theme="dark"\\]`;
  return {
    light: customProperties(blockBody(css, new RegExp(`^:root${p},\\s*${p}\\s*\\{`, "m"))),
    darkPreferred: customProperties(
      blockBody(
        blockBody(css, darkMedia),
        new RegExp(`${notLight}${p},\\s*${notLight} ${p}\\s*\\{`),
      ),
    ),
    darkChosen: customProperties(
      blockBody(css, new RegExp(`^${dark}${p},\\s*${dark} ${p}\\s*\\{`, "m")),
    ),
  };
}

/** A palette's blocks, the default's or another's. */
export function blocksOf(id: string, defaultId: string) {
  return id === defaultId ? defaultBlocks() : paletteBlocks(id);
}
