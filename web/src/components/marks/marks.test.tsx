import { readFileSync } from "node:fs";
import { join } from "node:path";

import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { defaultPalette, palettes } from "../../palettes";
import { blocksOf } from "../../test/cssTokens";
import { RidgeMark } from "./RidgeMark";

// Lookout has one mark, which each colour scheme colours. It's drawn in the
// page by RidgeMark, coloured by the --mark-* tokens; in the browser's tab
// by each scheme's favicon, with the scheme's light values written in; and
// at 2x by assets/icon.svg, for the app icons, the email and the README, in
// Tidewater's. They must all agree, shape for shape.

const geometry = ["cx", "cy", "r", "x", "y", "width", "height", "rx", "d", "opacity"];

/** What each shape draws, in order: its geometry, and the colour it fills with. */
function shapes(root: Element, fillOf: (el: Element) => string) {
  return [...root.querySelectorAll("circle, rect, path")].map((el) => ({
    tag: el.tagName.toLowerCase(),
    ...Object.fromEntries(
      geometry.filter((a) => el.hasAttribute(a)).map((a) => [a, el.getAttribute(a)]),
    ),
    fill: fillOf(el),
  }));
}

/** Its shapes inside the tile: those of shapes(), less the clip and the edge. */
function tileShapes(root: Element, fillOf: (el: Element) => string) {
  const inside = [...root.querySelectorAll("circle, rect, path")].map(
    (el) => !el.closest("clipPath") && !el.matches(".edge, .stroke-mark-edge"),
  );
  return shapes(root, fillOf).filter((_, i) => inside[i]);
}

/** Parses an SVG file. */
function svgFile(path: string) {
  return new DOMParser().parseFromString(readFileSync(path, "utf8"), "image/svg+xml")
    .documentElement;
}

/** Rendered by each test, as the page is emptied after each. */
const drawn = () =>
  render(
    <svg>
      <RidgeMark id="mark" />
    </svg>,
  ).container;

/** The nearest fill on the element or an ancestor, as the favicon writes it. */
function faviconFill(el: Element) {
  const fill = el.closest("[fill]")?.getAttribute("fill") ?? "";
  return fill.startsWith("url(") ? "the sky" : fill.toLowerCase();
}

/** The drawing's fill: a fill-mark-* class on it or an ancestor, as `token` gives its value. */
function drawingFillIn(token: (name: string) => string) {
  return (el: Element) => {
    const fill = el.getAttribute("fill");
    if (fill?.startsWith("url(")) return "the sky";
    const classed = el.closest("[class*='fill-mark-']");
    const name = /fill-mark-([\w-]+)/.exec(classed?.getAttribute("class") ?? "")?.[1];
    return name ? token(name) : (fill ?? "");
  };
}

describe.each(palettes)("$name's mark", ({ id, favicon }) => {
  const light = blocksOf(id, defaultPalette).light;
  const dark = blocksOf(id, defaultPalette).darkPreferred;
  const token = (name: string) => light[`--mark-${name}`] ?? `no --mark-${name}`;

  const drawingFill = drawingFillIn(token);
  const icon = svgFile(join(import.meta.dirname, "../../../public", favicon));

  it("has a favicon of the mark's shapes, in its light colours", () => {
    expect(shapes(icon, faviconFill)).toEqual(shapes(drawn(), drawingFill));
  });

  it("has a favicon whose sky is its light sky", () => {
    const stops = (root: Element) =>
      [...root.querySelectorAll("stop")].map((s) => s.getAttribute("offset"));
    expect(stops(icon)).toEqual(stops(drawn()));
    expect(
      [...icon.querySelectorAll("stop")].map((s) => s.getAttribute("stop-color")?.toLowerCase()),
    ).toEqual([token("sky-1"), token("sky-2")]);
  });

  it("has a favicon whose edge shows only in a dark browser, at the dark --mark-edge", () => {
    const edge = icon.querySelector(".edge");
    expect(edge?.getAttribute("stroke-opacity")).toBe("0");
    const [, r = "", g = "", b = "", alpha = ""] =
      /^rgba\((\d+),(\d+),(\d+),([\d.]+)\)$/.exec(dark["--mark-edge"] ?? "") ?? [];
    const hex = `#${[r, g, b].map((c) => Number(c).toString(16).padStart(2, "0")).join("")}`;
    expect(edge?.getAttribute("stroke")?.toLowerCase()).toBe(hex);
    const style = icon.querySelector("style")?.textContent ?? "";
    expect(style).toMatch(
      new RegExp(
        `@media \\(prefers-color-scheme: dark\\) \\{ \\.edge \\{ stroke-opacity: ${String(Number(alpha))}; \\} \\}`,
      ),
    );
  });
});

describe("assets/icon.svg", () => {
  const light = blocksOf(defaultPalette, defaultPalette).light;
  const token = (name: string) => light[`--mark-${name}`] ?? `no --mark-${name}`;
  const icon = svgFile(join(import.meta.dirname, "../../../../assets/icon.svg"));

  it("is the mark at 2x, in the default scheme's light colours", () => {
    expect(icon.getAttribute("viewBox")).toBe("0 0 64 64");
    expect(icon.querySelector("clipPath rect")?.getAttribute("rx")).toBe("14");
    expect(icon.querySelector("[clip-path] > g")?.getAttribute("transform")).toBe("scale(2)");
    // Every shape is drawn at 2x, in the tile, and none is an edge: the
    // email's PNG gets its edge from mise run icons.
    for (const shape of icon.querySelectorAll("circle, rect, path")) {
      if (shape.closest("clipPath")) continue;
      expect(shape.closest("g[transform]")?.getAttribute("transform"), shape.outerHTML).toBe(
        "scale(2)",
      );
    }
    expect(icon.querySelector(".edge, [stroke]")).toBeNull();
    expect(tileShapes(icon, faviconFill)).toEqual(tileShapes(drawn(), drawingFillIn(token)));
    expect(
      [...icon.querySelectorAll("stop")].map((s) => s.getAttribute("stop-color")?.toLowerCase()),
    ).toEqual([token("sky-1"), token("sky-2")]);
  });
});
