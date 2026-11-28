import { describe, expect, it } from "vitest";

import { defaultPalette, palettes } from "./palettes";
import { blocksOf, themes } from "./test/cssTokens";

// Every colour scheme, in light and in both dark blocks, meets WCAG 2.x
// contrast on each pair of tokens the app draws together: 4.5:1 for text,
// 3:1 for what isn't text, such as the focus ring, the active tab's bar, the
// switch and a stat card's severity bar on its track. The pairs are the ones
// each scheme was checked with when it was proposed
// (docs/design/proposals/palette.md, the appendices' Contrast tables). A
// failing pair is fixed in the palette, never here.

const text = 4.5;
const nonText = 3;

const pairs: [foreground: string, background: string, needs: number][] = [
  ["fg", "bg", text],
  ["fg", "surface", text],
  ["fg", "surface-2", text],
  ["fg", "surface-3", text],
  ["fg-2", "bg", text],
  ["fg-2", "surface", text],
  ["fg-2", "surface-2", text],
  ["fg-2", "surface-3", text],
  ["fg-3", "bg", text],
  ["fg-3", "surface", text],
  ["fg-3", "surface-2", text],
  ["accent-fg", "accent", text],
  ["accent-fg", "accent-hover", text],
  ["accent-soft-fg", "accent-soft", text],
  ["fg", "accent-soft", text],
  ["link", "bg", text],
  ["link", "surface", text],
  ["link", "surface-2", text],
  ["danger", "bg", text],
  ["danger", "surface", text],
  ["danger", "surface-2", text],
  ["danger-fg", "danger", text],
  ["danger-soft-fg", "danger-soft", text],
  ["warning-soft-fg", "warning-soft", text],
  ["success-soft-fg", "success-soft", text],
  ["info-soft-fg", "info-soft", text],
  ["neutral-soft-fg", "neutral-soft", text],
  ["fg", "neutral-soft", text],
  ["danger-soft-fg", "surface", text],
  ["danger-soft-fg", "surface-2", text],
  ["warning-soft-fg", "surface", text],
  ["warning-soft-fg", "surface-2", text],
  ["success-soft-fg", "surface", text],
  ["success-soft-fg", "surface-2", text],
  ["link", "info-soft", text],
  ["link", "warning-soft", text],
  ["link", "danger-soft", text],
  ["link", "success-soft", text],
  ["ring", "bg", nonText],
  ["ring", "surface", nonText],
  ["ring", "surface-2", nonText],
  ["accent", "bg", nonText],
  ["accent", "surface", nonText],
  ["accent", "surface-2", nonText],
  ["fg-3", "surface-3", nonText],
  ["danger-soft-fg", "surface-3", nonText],
  ["warning-soft-fg", "surface-3", nonText],
  ["success-soft-fg", "surface-3", nonText],
  ["info-soft-fg", "surface", nonText],
];

/** WCAG 2.x relative luminance of a #rrggbb colour. */
function luminance(hex: string) {
  const match = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/.exec(hex);
  if (!match) throw new Error(`${hex} isn't a #rrggbb colour`);
  const [r = 0, g = 0, b = 0] = match.slice(1).map((channel) => {
    const c = parseInt(channel, 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string) {
  const [light, dark] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return ((light ?? 0) + 0.05) / ((dark ?? 0) + 0.05);
}

describe("contrast", () => {
  it("is computed as WCAG 2.x does", () => {
    expect(contrast("#000000", "#ffffff")).toBeCloseTo(21, 5);
    expect(contrast("#767676", "#ffffff")).toBeCloseTo(4.54, 2);
  });

  describe.each(palettes)("in $name", ({ id }) => {
    const blocks = blocksOf(id, defaultPalette);

    it.each(themes)("meets every pair's minimum in the %s block", (theme) => {
      const tokens = blocks[theme];
      const failing = pairs.flatMap(([fg, bg, needs]) => {
        const [a, b] = [tokens[`--${fg}`], tokens[`--${bg}`]];
        if (a === undefined || b === undefined) return [`${fg} on ${bg}: not set`];
        const ratio = contrast(a, b);
        return ratio >= needs
          ? []
          : [`${fg} on ${bg}: ${ratio.toFixed(2)}, needs ${needs.toFixed(1)}`];
      });
      expect(failing).toEqual([]);
    });
  });
});
