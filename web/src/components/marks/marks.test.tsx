import { readFileSync } from "node:fs";
import { join } from "node:path";

import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { defaultPalette, palettes } from "../../palettes";
import { blocksOf } from "../../test/cssTokens";
import { marks } from ".";

// Each colour scheme's mark is drawn twice: in the page, by its drawing
// here, coloured by the --mark-* tokens, and in the browser's tab, by its
// favicon, with the scheme's light values written in. The two must agree,
// shape for shape.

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

/** The nearest fill on the element or an ancestor, as the favicon writes it. */
function faviconFill(el: Element) {
  const fill = el.closest("[fill]")?.getAttribute("fill") ?? "";
  return fill.startsWith("url(") ? "the sky" : fill.toLowerCase();
}

describe.each(palettes)("$name's mark", ({ id, favicon }) => {
  const light = blocksOf(id, defaultPalette).light;
  const dark = blocksOf(id, defaultPalette).darkPreferred;
  const token = (name: string) => light[`--mark-${name}`] ?? `no --mark-${name}`;

  /** The drawing's fill: a fill-mark-* class on it or an ancestor, as its light value. */
  function drawingFill(el: Element) {
    const fill = el.getAttribute("fill");
    if (fill?.startsWith("url(")) return "the sky";
    const classed = el.closest("[class*='fill-mark-']");
    const name = /fill-mark-([\w-]+)/.exec(classed?.getAttribute("class") ?? "")?.[1];
    return name ? token(name) : (fill ?? "");
  }

  const Drawing = marks[id];
  // Rendered by each test, as the page is emptied after each.
  const drawn = () =>
    render(
      <svg>
        <Drawing id="mark" />
      </svg>,
    ).container;
  const icon = new DOMParser().parseFromString(
    readFileSync(join(import.meta.dirname, "../../../public", favicon), "utf8"),
    "image/svg+xml",
  ).documentElement;

  it("has a drawing", () => {
    expect(Drawing).toBeTypeOf("function");
    expect(drawn().querySelectorAll("path, rect, circle").length).toBeGreaterThan(3);
  });

  it("has a favicon of the same shapes, in its light colours", () => {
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
