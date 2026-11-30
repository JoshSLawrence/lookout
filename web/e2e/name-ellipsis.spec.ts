import { expect, test, type Locator, type Page } from "@playwright/test";

import { openGallery } from "./gallery";
import { requireScreenshotBrowser } from "./helpers";

// A Name's title against the ellipsis the browser draws, in the component
// gallery: in Chromium at 1x, and, in projects of their own, in browsers
// started at 2 and at 1.1 (components-2x, components-1.1x); and in WebKit
// and Firefox from the pinned container (engines-webkit, engines-firefox).
// Apart from components.spec.ts, as they're slow, and one test a sample, so
// the two can run side by side.
//
// They're tagged @names. CI's e2e shards leave them out, and its e2e-names
// job runs them, by the tag, only for a pull request that changes what they
// depend on: the paths in mise-tasks/.lib/names.sh. Its nightly run on main
// runs them whatever changed, on a night anything landed on main. If you
// change something else that could move a name's width, run them with
// `mise run test:e2e name-ellipsis.spec.ts`.

test.describe("Name's ellipsis", { tag: "@names" }, () => {
  /** Names of many widths, as a box's computed width is a rounded string. */
  const oneLineTeams = [
    "Payments Platform",
    "Billing",
    "Identity and Access",
    "Data Platform",
    "Commerce Squad",
    "Analytics",
    "Site Reliability",
    "Customer Support Tools",
    "Fabrikam Payroll",
    "Northwind Traders",
    "Edge Services",
    "Mobile Apps EMEA",
  ];

  /**
   * Changes name, in one step with reading how many times it has measured
   * (it says so in development only), and waits until it has measured again,
   * so a check that it has no title can't pass before it has. The change is
   * its box's width in CSS pixels, or its link's text. A width it already
   * has isn't a change, and isn't waited for.
   */
  async function change(name: Locator, to: { width: number } | { text: string }) {
    const before = await name.evaluate((n, c) => {
      const measured = Number(n.dataset.measured ?? "0");
      if ("text" in c) {
        const link = n.querySelector("a");
        if (link) link.textContent = c.text;
        return measured;
      }
      if (n.getBoundingClientRect().width === c.width) return undefined;
      n.style.width = `${String(c.width)}px`;
      n.style.maxWidth = "none";
      return measured;
    }, to);
    if (before === undefined) return;
    await expect
      .poll(async () => Number((await name.getAttribute("data-measured")) ?? "0"))
      .toBeGreaterThan(before);
  }

  /** The width of the text of the link in name, in CSS pixels. */
  function textWidth(name: Locator) {
    return name.getByRole("link").evaluate((a) => {
      const range = document.createRange();
      range.selectNodeContents(a.firstChild ?? a);
      return range.getBoundingClientRect().width;
    });
  }

  /**
   * Whether the browser draws name's link with an ellipsis: whether it looks
   * different with its text cut plain (text-overflow: clip) at the same
   * width, so a glyph's edge cut off at the side isn't taken for one.
   */
  async function drawnWithEllipsis(page: Page, name: Locator) {
    await name.scrollIntoViewIfNeeded();
    const clip = await name.evaluate((n) => {
      const r = n.getBoundingClientRect();
      return { x: r.x, y: r.y, width: r.width, height: r.height };
    });
    const link = name.getByRole("link");
    const asItIs = await page.screenshot({ clip });
    await link.evaluate((a) => {
      a.style.textOverflow = "clip";
    });
    const plain = await page.screenshot({ clip });
    await link.evaluate((a) => {
      a.style.textOverflow = "";
    });
    return !asItIs.equals(plain);
  }

  /**
   * For each of the names, in the one-line sample whose test ID is sample, in
   * a box as wide as its link and then 1 to 4 layout units, 1/64 of a device
   * pixel, short, checks its title against the ellipsis the browser draws.
   * Never an ellipsis with no title, and an ellipsis at 4 units short, so the
   * checks can't pass with none ever drawn.
   *
   * In Chromium, also no title and no ellipsis when it fits, a title from 1
   * unit short, and an ellipsis from 2: Chromium draws no ellipsis at 1 unit
   * over, where Name, for WebKit and Firefox, which draw one for any
   * overflow, already gives a title. That's the only way the two may differ.
   * In WebKit and Firefox, a title exactly when there's an ellipsis.
   */
  async function titlesMatchEllipses(page: Page, sample: string, chromium: boolean) {
    const perPx = 64 * (await page.evaluate(() => window.devicePixelRatio));
    const name = page.getByTestId(sample).locator("[data-name]");
    // Whether the link's padding isn't a whole number of layout units at
    // this density, as 4px at 1.1 is 281.6, so Name allows it a unit a side.
    const offGrid = await name.getByRole("link").evaluate((a, units) => {
      const padding = parseFloat(getComputedStyle(a).paddingLeft) * units;
      return Math.abs(padding - Math.round(padding)) > 1e-3;
    }, perPx);
    for (const team of oneLineTeams) {
      await change(name, { text: team });
      // As wide as the link with its text whole, in whole layout units, up.
      // With a hundredth of a unit of slack: the float error in a width times
      // the units a pixel grows with the width and the density, and with the
      // float devicePixelRatio (1.100000023841858 at 1.1), so a whole number
      // of units can come out a little over, 14632.00122 at 1.75x, and
      // rounding up would make the box a unit too wide. A width that isn't a
      // whole number of units is further from one than that, at the densities
      // the projects run: Chromium's and WebKit's (2x) are whole to a float's
      // error, and Firefox's (1x) 1/60px are fifteenths of a unit.
      await change(name, { width: 1000 });
      const natural = await name.getByRole("link").evaluate((a) => a.getBoundingClientRect().width);
      const whole = Math.ceil(natural * perPx - 0.01);
      for (const short of [0, 1, 2, 3, 4]) {
        // From a wider box each time: a ResizeObserver doesn't report a
        // change of under 1/64px, and one device unit at 2x is 1/128px.
        await change(name, { width: (whole + perPx) / perPx });
        await change(name, { width: (whole - short) / perPx });
        const ellipsis = await drawnWithEllipsis(page, name);
        const title = await name.getAttribute("title");
        const at = `${sample}: ${team}, ${String(short)} layout units short`;
        if (ellipsis) expect(title, `${at}: an ellipsis with no title`).toBe(team);
        if (short === 4) expect(ellipsis, `${at}: no ellipsis`).toBe(true);
        if (chromium) {
          if (short === 0)
            expect({ ellipsis, title }, at).toEqual({ ellipsis: false, title: null });
          // From 1 unit short a title, but where the padding isn't a whole
          // number of layout units: there each side is allowed a unit, and the
          // padding as laid out leaves the text only about 0.2 of a unit past
          // that at 1 unit short, too thin to count on.
          if (short >= 1 && !offGrid) expect(title, at).toBe(team);
          if (short >= 2) expect(ellipsis, `${at}: no ellipsis`).toBe(true);
        } else {
          expect(title, `${at}, ${ellipsis ? "with" : "without"} an ellipsis`).toBe(
            ellipsis ? team : null,
          );
        }
      }
    }
  }

  /** The density this project's browser was started at. */
  const densities: Record<string, number> = { "components-2x": 2, "components-1.1x": 1.1 };

  /** The one-line samples: one without padding, and one with. */
  const samples = [
    ["names-one-line", "with no padding"],
    ["names-one-line-padded", "with padding"],
  ] as const;

  for (const [sample, which] of samples) {
    test(
      `a one-line name ${which} has a title whenever it's drawn with an ellipsis`,
      { tag: "@density" },
      async ({ page }, testInfo) => {
        test.setTimeout(180_000);
        await openGallery(page);
        // At 1x, and in the projects that start the browser at 2 and at 1.1.
        expect(await page.evaluate(() => window.devicePixelRatio)).toBeCloseTo(
          densities[testInfo.project.name] ?? 1,
          5,
        );
        await titlesMatchEllipses(page, sample, true);
      },
    );
  }

  test.describe("in WebKit and Firefox", { tag: "@engines" }, () => {
    // In the pinned container's browsers, which mise run test:e2e starts:
    // without them, say so before a page asks for a browser to install.
    test.beforeAll(({ browserName }, testInfo) => {
      expect(["webkit", "firefox"]).toContain(browserName);
      requireScreenshotBrowser(testInfo);
    });

    for (const [sample, which] of samples) {
      test(`a one-line name ${which} has a title exactly when it's drawn with an ellipsis`, async ({
        page,
      }) => {
        test.setTimeout(240_000);
        await openGallery(page);
        await titlesMatchEllipses(page, sample, false);
      });
    }
  });

  test("a two-line name as wide as its text, or two layout units short, is whole and has no title", async ({
    page,
  }) => {
    await openGallery(page);
    // On one line or wrapped to two, it's whole: a two-line name is cut
    // below, not at the side.
    const perPx = 64 * (await page.evaluate(() => window.devicePixelRatio));
    const twoLines = page
      .getByTestId("names-narrow")
      .locator("[data-name]")
      .filter({ has: page.getByRole("link", { name: "Payments", exact: true }) });
    const whole = Math.round((await textWidth(twoLines)) * perPx);
    // At 1 unit short, Chromium doesn't wrap it yet, and draws it a unit over
    // its box, which can't be seen, and Name gives it a title, as WebKit and
    // Firefox would cut it: harmless, so it isn't checked.
    for (const short of [0, 2]) {
      await change(twoLines, { width: (whole + perPx) / perPx });
      await change(twoLines, { width: (whole - short) / perPx });
      await expect(twoLines, `${String(short)} layout units short`).not.toHaveAttribute("title");
    }
  });
});
