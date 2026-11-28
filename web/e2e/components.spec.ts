import { expect, test, type Page } from "@playwright/test";

import { defaultPalette, palettes, type Palette } from "../src/palettes";
import { axeViolations } from "./axe";
import { requireScreenshotBrowser } from "./helpers";

// The component gallery, /dev/components, on the Vite dev server (see the
// components project in playwright.config.ts): every UI component in every
// variant, in every colour scheme and both themes.

async function openGallery(page: Page, palette: Palette = palettes[0]) {
  await page.goto("/dev/components");
  await expect(page.getByRole("heading", { name: "Component gallery" })).toBeVisible();
  if (palette.id !== defaultPalette) {
    await page
      .getByRole("group", { name: "Colour scheme" })
      .getByRole("button", { name: palette.name })
      .click();
    await expect(page.locator("html")).toHaveAttribute("data-palette", palette.id);
  }
  await page.evaluate(() => document.fonts.ready);
}

for (const palette of palettes) {
  for (const theme of ["light", "dark"] as const) {
    test.describe(`in ${palette.name}, in the ${theme} theme`, () => {
      test.use({ colorScheme: theme });

      // In the components-visual project, whose browser is in the pinned
      // Playwright container that rendered the baseline.
      test("looks as it did", { tag: "@visual" }, async ({ page }, testInfo) => {
        requireScreenshotBrowser(testInfo);
        await page.setViewportSize({ width: 1280, height: 900 });
        await openGallery(page, palette);
        await expect(page).toHaveScreenshot(`gallery-${palette.id}-${theme}.png`, {
          fullPage: true,
        });
      });

      test("has no accessibility violations", async ({ page }) => {
        await openGallery(page, palette);
        expect(await axeViolations(page)).toEqual([]);

        // Nor with the overlays open.
        await page.getByRole("button", { name: "Claim…" }).click();
        await expect(page.getByRole("dialog", { name: "Claim Payroll API" })).toBeVisible();
        expect(await axeViolations(page)).toEqual([]);
        await page.keyboard.press("Escape");

        await page.getByRole("button", { name: "Account" }).click();
        await expect(page.getByRole("menu")).toBeVisible();
        expect(await axeViolations(page)).toEqual([]);
        await page.keyboard.press("Escape");

        // External links with a description, and a line of text.
        await page.getByRole("button", { name: "Help" }).click();
        await expect(page.getByRole("menu", { name: "Help" })).toBeVisible();
        expect(await axeViolations(page)).toEqual([]);
        await page.keyboard.press("Escape");

        await page.getByRole("button", { name: "Toast: danger" }).click();
        await expect(page.getByRole("region", { name: "Notifications" })).toContainText(
          "A danger toast.",
        );
        expect(await axeViolations(page, { withToasts: true })).toEqual([]);
      });
    });
  }
}

for (const theme of ["light", "dark"] as const) {
  test.describe(`in the ${theme} theme`, () => {
    test.use({ colorScheme: theme });

    // A palette changes colours only, so the layout is checked in one.
    test("fits a phone without scrolling sideways", async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      await openGallery(page);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    });
  });
}

test("a stat card's Pills stay inside it on a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openGallery(page);
  const section = page.locator("section", {
    has: page.getByRole("heading", { name: "Stat cards" }),
  });
  const cards = section.getByRole("listitem").getByRole("link");
  await expect(cards.first()).toBeVisible();
  // What sticks out of its card: anything shown, past its edges.
  const overflow = await cards.evaluateAll((links) =>
    links.flatMap((link) => {
      const card = link.getBoundingClientRect();
      return [...link.querySelectorAll("*")]
        .filter((el) => !el.closest(".sr-only"))
        .map((el) => ({ el, box: el.getBoundingClientRect() }))
        .filter(
          ({ box }) =>
            box.width > 0 && (box.left < card.left - 0.5 || box.right > card.right + 0.5),
        )
        .map(({ el }) => `${link.textContent}: ${el.textContent}`);
    }),
  );
  expect(overflow).toEqual([]);
});

/** What each card of the gallery's row with a wrapping label shows. */
const wrappingRow = [
  {
    label: "A long label, which wraps onto a second line in a narrow card",
    count: "312",
    pills: "Many · 31%",
    detail: "of 1,012 client secrets, on 97 app registrations",
  },
  {
    label: "Short",
    count: "10",
    pills: "Some · <1%",
    detail: "of 1,012 client secrets, on 8 app registrations",
  },
  // No share: the bar's place is still there, empty.
  { label: "No share", count: "4", pills: "Some", detail: "on 3 app registrations" },
  { label: "Plain", count: "412", detail: "In 3 Entra tenants" },
];

test("a row of stat cards lines up, part by part, when a label wraps", async ({ page }) => {
  await openGallery(page);
  const row = page
    .getByRole("list")
    .filter({ has: page.getByRole("link", { name: /^A long label/ }) });

  for (const width of [1280, 800, 390]) {
    await page.setViewportSize({ width, height: 900 });
    const cards = await row.getByRole("listitem").evaluateAll(
      (items, shows) =>
        items.map((item, i) => {
          // Each part found by what it shows, not by where it sits in the
          // card, so the test reads any version of it.
          const shown = [...item.querySelectorAll("*")].filter((el) => !el.closest(".sr-only"));
          const ownText = (el: Element) =>
            [...el.childNodes]
              .filter((node) => node.nodeType === Node.TEXT_NODE)
              .map((node) => node.textContent ?? "")
              .join("")
              .trim();
          const showing = (text: string | undefined) =>
            text === undefined ? undefined : shown.find((el) => ownText(el) === text);
          const want = shows[i];
          const parts = {
            label: showing(want?.label),
            count: showing(want?.count),
            // The Severity's icon, by its shape; the arrow is another icon.
            icon: shown.find((el) =>
              ["lucide-circle-check", "lucide-triangle-alert", "lucide-octagon-alert"].some(
                (shape) => el.classList.contains(shape),
              ),
            ),
            // The bar, or its empty place: 4px tall, hidden, with nothing to read.
            bar: shown.find(
              (el) =>
                !(el instanceof SVGElement) &&
                el.getAttribute("aria-hidden") === "true" &&
                el.textContent === "" &&
                Math.abs(el.getBoundingClientRect().height - 4) < 0.5,
            ),
            pills: showing(want?.pills),
            detail: showing(want?.detail),
          };
          return {
            name: want?.label ?? "",
            labelHeight: parts.label?.getBoundingClientRect().height ?? 0,
            // Cards side by side share a top.
            row: Math.round(item.getBoundingClientRect().top),
            tops: Object.fromEntries(
              Object.entries(parts).flatMap(([part, el]) =>
                el ? [[part, el.getBoundingClientRect().top]] : [],
              ),
            ),
          };
        }),
      wrappingRow,
    );

    // Every part is there, so none goes unchecked: the three toned cards
    // have them all, and the plain one has no icon, bar or Pill.
    const all = ["label", "count", "icon", "bar", "pills", "detail"];
    expect(cards.map((card) => Object.keys(card.tops))).toEqual([
      all,
      all,
      all,
      ["label", "count", "detail"],
    ]);
    // Four across from 1180px, and two rows of two below.
    const rows = [...new Set(cards.map((card) => card.row))];
    expect(rows).toHaveLength(width >= 1180 ? 1 : 2);
    // The long label does wrap, beside a short one.
    const [long, short] = cards;
    expect(long?.row).toBe(short?.row);
    expect(long?.labelHeight).toBeGreaterThan(short?.labelHeight ?? Infinity);

    // Where a part starts lower or higher than the same part beside it.
    const uneven = rows.flatMap((rowTop) => {
      const side = cards.filter((card) => card.row === rowTop);
      return all.flatMap((part) => {
        const tops = side.flatMap((card) => {
          const t = card.tops[part];
          return t === undefined ? [] : [{ card: card.name, top: t }];
        });
        const ys = tops.map((t) => t.top);
        return Math.max(...ys) - Math.min(...ys) >= 1
          ? [`${String(width)}px: ${part} ${JSON.stringify(tops)}`]
          : [];
      });
    });
    expect(uneven).toEqual([]);
  }
});

test("a loading button keeps its width", async ({ page }) => {
  await openGallery(page);
  const claim = page.getByTestId("loading-demo");
  const before = await claim.boundingBox();

  await page.getByRole("button", { name: "Start loading" }).click();
  await expect(claim).toHaveAttribute("aria-busy", "true");
  await expect(claim).toHaveAccessibleName("Claiming…");
  const during = await claim.boundingBox();

  expect(during?.width).toBe(before?.width);
  expect(during?.height).toBe(before?.height);
});

test("an icon-only button is a square with no side padding, at every size", async ({ page }) => {
  await openGallery(page);
  const buttons = page.getByTestId("icon-button");
  await expect(buttons).toHaveCount(3);
  for (const button of await buttons.all()) {
    await expect(button).toHaveCSS("padding-left", "0px");
    await expect(button).toHaveCSS("padding-right", "0px");
    const box = await button.boundingBox();
    expect(box?.width).toBe(box?.height);
  }
});

test("a stacked action group is one column of buttons as wide as each other, primary first", async ({
  page,
}) => {
  await openGallery(page);
  const group = page.getByTestId("stacked-action-group");
  const [claim, request] = [
    await group.getByRole("button", { name: "Claim" }).boundingBox(),
    await group.getByRole("button", { name: "Request" }).boundingBox(),
  ];
  if (!claim || !request) throw new Error("the stacked action group isn't rendered");
  // One over the other, Claim on top, at one width and one left edge.
  expect(request.y).toBeGreaterThanOrEqual(claim.y + claim.height);
  expect(claim.x).toBe(request.x);
  expect(claim.width).toBe(request.width);
});

test("a link in running text is underlined", async ({ page }) => {
  await openGallery(page);
  const link = page.getByRole("link", { name: "Members page" });
  await expect(link).toHaveCSS("text-decoration-line", "underline");
  expect(await axeViolations(page, { rules: ["link-in-text-block"] })).toEqual([]);
});

test("a data link is underlined at rest, and turns --link on hover", async ({ page }) => {
  await openGallery(page);
  const links = page.locator("section", {
    has: page.getByRole("heading", { name: "Links", exact: true }),
  });
  const name = links.getByRole("link", { name: "Payroll API" });
  const colour = (token: string) =>
    page.evaluate((t) => {
      const probe = document.createElement("span");
      probe.style.color = `var(${t})`;
      document.body.append(probe);
      const { color } = getComputedStyle(probe);
      probe.remove();
      return color;
    }, token);

  await expect(name).toHaveCSS("text-decoration-line", "underline");
  await expect(name).toHaveCSS("text-decoration-color", await colour("--fg-3"));
  await expect(name).toHaveCSS("color", await colour("--fg"));

  await name.hover();
  await expect(name).toHaveCSS("color", await colour("--link"));
  await expect(name).toHaveCSS("text-decoration-color", await colour("--link"));
  await expect(name).toHaveCSS("text-decoration-thickness", "2px");

  // A Pill link's underline is the Pill's, in the Pill's own colour.
  const pill = links.getByRole("link", { name: /14, 19%, many/ }).locator(":scope > *");
  await expect(pill).toHaveCSS("text-decoration-line", "underline");
  await expect(pill).toHaveCSS("text-decoration-color", await colour("--danger-soft-fg"));
  // A popover's trigger is dotted, so it isn't taken for a link.
  await expect(links.getByRole("button", { name: "Yes: through" })).toHaveCSS(
    "text-decoration-style",
    "dotted",
  );
});

test("a vault picker's list starts with the vault chosen in view, and the page doesn't move", async ({
  page,
}) => {
  await openGallery(page);
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
  const list = page
    .getByRole("group", { name: "Many, starting with one further down" })
    .getByRole("radiogroup", { name: "Key Vault" });
  const shown = async (name: string) => {
    const view = await list.boundingBox();
    const radio = await list.getByRole("radio", { name, exact: true }).boundingBox();
    if (!view || !radio) throw new Error(`${name} isn't laid out`);
    return radio.y >= view.y && radio.y + radio.height <= view.y + view.height;
  };
  await expect(list.getByRole("radio", { name: "Vault 9" })).toBeChecked();
  expect(await shown("Vault 9")).toBe(true);
  expect(await shown("Vault 1")).toBe(false);
});
