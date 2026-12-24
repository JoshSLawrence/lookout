import { expect, test, type Locator, type Page } from "@playwright/test";

import { defaultPalette, palettes, type Palette } from "../src/palettes";
import { blocksOf, type Theme } from "../src/test/cssTokens";
import { axeViolations } from "./axe";
import { pageReady, requireScreenshotBrowser } from "./helpers";

// The component gallery, /dev/components, on the Vite dev server (see the
// components project in playwright.config.ts): every UI component in every
// variant, in every colour scheme and both themes.

/** Opens the gallery in palette, and waits for its fonts. */
async function openGallery(page: Page, palette: Palette = palettes[0]) {
  await page.goto("/dev/components");
  // Vite compiles the gallery on its first load, which can take longer than
  // the default 5 seconds.
  await expect(page.getByRole("heading", { name: "Component gallery" })).toBeVisible(pageReady);
  if (palette.id !== defaultPalette) {
    await page
      .getByRole("group", { name: "Colour scheme" })
      .getByRole("button", { name: palette.name })
      .click();
    await expect(page.locator("html")).toHaveAttribute("data-palette", palette.id);
  }
  await page.evaluate(() => document.fonts.ready);
}

/** Opens the list of the gallery's choose-one Combobox, and returns its input. */
async function openTeams(page: Page) {
  const teams = page.getByRole("combobox", { name: "Choose one" });
  await teams.focus();
  await page.keyboard.press("ArrowDown");
  await expect(page.getByRole("listbox", { name: "Choose one" })).toBeVisible();
  return teams;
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
        // Regenerating takes two identical shots of the whole page, longer
        // than the default 5 seconds.
        await expect(page).toHaveScreenshot(`gallery-${palette.id}-${theme}.png`, {
          fullPage: true,
          timeout: 20_000,
        });
      });

      // Saving settings' question on leaving, which is only ever open.
      test("asks on leaving as it did", { tag: "@visual" }, async ({ page }, testInfo) => {
        requireScreenshotBrowser(testInfo);
        await page.setViewportSize({ width: 1280, height: 900 });
        await openGallery(page, palette);
        await page.getByRole("button", { name: "Leave without saving?…" }).click();
        const dialog = page.getByRole("dialog", { name: "Leave without saving?" });
        await expect(dialog).toBeVisible();
        // Once it has opened. The gallery's spinners and skeletons loop for good.
        await page.waitForFunction(() =>
          document
            .getAnimations()
            .every(
              (a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity,
            ),
        );
        await expect(dialog).toHaveScreenshot(`leave-${palette.id}-${theme}.png`);
      });

      // The question after a save it didn't start failed under it, saying why.
      test(
        "asks on leaving after a save failed as it did",
        { tag: "@visual" },
        async ({ page }, testInfo) => {
          requireScreenshotBrowser(testInfo);
          await page.setViewportSize({ width: 1280, height: 900 });
          await openGallery(page, palette);
          await page
            .getByRole("button", { name: "Leave without saving, after a save failed?…" })
            .click();
          const dialog = page.getByRole("dialog", { name: "Leave without saving?" });
          await expect(dialog.getByRole("status")).toContainText("didn’t save");
          await page.waitForFunction(() =>
            document
              .getAnimations()
              .every(
                (a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity,
              ),
          );
          await expect(dialog).toHaveScreenshot(`leave-failed-${palette.id}-${theme}.png`);
        },
      );

      // The question while a save it didn't start runs: only Keep editing.
      test(
        "asks on leaving while a save runs as it did",
        { tag: "@visual" },
        async ({ page }, testInfo) => {
          requireScreenshotBrowser(testInfo);
          await page.setViewportSize({ width: 1280, height: 900 });
          await openGallery(page, palette);
          await page
            .getByRole("button", { name: "Leave without saving, while a save runs?…" })
            .click();
          const dialog = page.getByRole("dialog", { name: "Leave without saving?" });
          await expect(dialog.getByRole("status")).toHaveText("Saving your change…");
          await expect(dialog.getByRole("button", { name: "Discard changes" })).toBeDisabled();
          await expect(dialog.getByRole("button", { name: "Save and leave" })).toBeDisabled();
          await expect(dialog.getByRole("button", { name: "Keep editing" })).toBeFocused();
          await page.waitForFunction(() =>
            document
              .getAnimations()
              .every(
                (a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity,
              ),
          );
          await expect(dialog).toHaveScreenshot(`leave-busy-${palette.id}-${theme}.png`);
        },
      );

      // The whole gallery, with each overlay open in a test of its own:
      // axe over the whole gallery takes seconds on a slow runner, so one
      // test of every state could run out of time (#354).
      test.describe("has no accessibility violations", () => {
        test.beforeEach(async ({ page }) => {
          await openGallery(page, palette);
        });

        test("with nothing open", async ({ page }) => {
          expect(await axeViolations(page)).toEqual([]);
        });

        // Each overlay open, in the default scheme only, in both themes: a
        // scheme changes only colours, and contrast.test.ts checks each
        // scheme on every pair of tokens the overlays draw (#433).
        if (palette.id !== defaultPalette) return;

        test("with a dialog open", async ({ page }) => {
          await page.getByRole("button", { name: "Claim…" }).click();
          await expect(
            page.getByRole("dialog", { name: "Claim the app registration Payroll API" }),
          ).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a count's list open in a dialog", async ({ page }) => {
          await page.getByRole("button", { name: "12 Teams" }).click();
          const dialog = page.getByRole("dialog", { name: "Teams that set their own Lifetime" });
          await expect(dialog.getByRole("status")).toHaveText("12 Teams · 2 Locked");
          expect(await axeViolations(page)).toEqual([]);
          await dialog.getByRole("searchbox", { name: "Search Teams" }).fill("commerce");
          await expect(dialog.getByRole("status")).toHaveText("2 of 12 Teams · “commerce”");
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a Combobox's list open", async ({ page }) => {
          await openTeams(page);
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a Combobox saying nothing matches", async ({ page }) => {
          const teams = await openTeams(page);
          await teams.fill("zebra");
          await expect(page.getByText("No Teams match “zebra”.").first()).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with the question on leaving open", async ({ page }) => {
          await page.getByRole("button", { name: "Leave without saving?…" }).click();
          await expect(page.getByRole("dialog", { name: "Leave without saving?" })).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with the question on leaving open, while a save runs", async ({ page }) => {
          await page
            .getByRole("button", { name: "Leave without saving, while a save runs?…" })
            .click();
          await expect(
            page.getByRole("dialog", { name: "Leave without saving?" }).getByRole("status"),
          ).toHaveText("Saving your change…");
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with the question on leaving open, after a save failed", async ({ page }) => {
          await page
            .getByRole("button", { name: "Leave without saving, after a save failed?…" })
            .click();
          await expect(
            page.getByRole("dialog", { name: "Leave without saving?" }).getByRole("status"),
          ).toContainText("didn’t save");
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with the working form's save bar showing", async ({ page }) => {
          const form = page.getByRole("form", { name: "Sample settings" });
          await form.getByRole("textbox", { name: "Team name" }).fill("Payments platform");
          await expect(form.getByRole("region", { name: "Unsaved changes" })).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a menu open", async ({ page }) => {
          await page.getByRole("button", { name: "Account" }).click();
          await expect(page.getByRole("menu")).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        // External links with a description, and a line of text.
        test("with the Help menu open", async ({ page }) => {
          await page.getByRole("button", { name: "Help" }).click();
          await expect(page.getByRole("menu", { name: "Help" })).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a toast showing", async ({ page }) => {
          await page.getByRole("button", { name: "Toast: danger" }).click();
          await expect(page.getByRole("region", { name: "Notifications" })).toContainText(
            "A danger toast.",
          );
          expect(await axeViolations(page, { withToasts: true })).toEqual([]);
        });

        // An info toast with an action, which stays until it's dismissed.
        test("with the notice that a list has changed showing", async ({ page }) => {
          await page.getByRole("button", { name: "Toast: a list has changed" }).click();
          const notice = page.getByRole("region", { name: "Notifications" });
          await expect(notice).toContainText("This list has changed since it loaded.");
          await expect(notice.getByRole("button", { name: "Refresh list" })).toBeVisible();
          expect(await axeViolations(page, { withToasts: true })).toEqual([]);
        });
      });
    });
  }
}

/** A token's value, as #rrggbb, the way getComputedStyle reports it. */
function rgb(hex: string) {
  const match = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/.exec(hex);
  if (!match) throw new Error(`${hex} isn't a #rrggbb colour`);
  return `rgb(${match
    .slice(1)
    .map((h) => parseInt(h, 16))
    .join(", ")})`;
}

/** What a sample is, the element, its property, and the token it should be. */
type Sample = [what: string, locator: Locator, property: string, token: string];

// Each block of tokens a colour scheme has, in each way the browser comes to
// use it: the browser's preference, or a choice stored as the Account menu's
// theme switch stores it, which wins over the preference.
const tokenBlocks: {
  block: Theme;
  name: string;
  colorScheme: "light" | "dark";
  stored?: string;
}[] = [
  { block: "light", name: "light", colorScheme: "light" },
  { block: "light", name: "light, as chosen", colorScheme: "dark", stored: "light" },
  { block: "darkPreferred", name: "dark, as the browser prefers", colorScheme: "dark" },
  { block: "darkChosen", name: "dark, as chosen", colorScheme: "light", stored: "dark" },
];

// The screenshots' tolerance lets a small change to every colour through,
// so this checks colours exactly: key components' computed colours are the
// values of the tokens they're built from, as index.css and palettes/
// define them, in every colour scheme and every block. A component wired to
// another token, or a block that doesn't apply, fails here.
for (const palette of palettes) {
  for (const { block, name, colorScheme, stored } of tokenBlocks) {
    test(`in ${palette.name}, ${name}, the components take their colours from its tokens`, async ({
      page,
    }) => {
      const tokens = blocksOf(palette.id, defaultPalette)[block];
      const token = (t: string) => {
        const value = tokens[t];
        if (value === undefined)
          throw new Error(`${palette.name} has no ${t} in its ${block} block`);
        return rgb(value);
      };
      await page.emulateMedia({ colorScheme });
      if (stored !== undefined) {
        await page.addInitScript((theme) => {
          localStorage.setItem("lookout-theme", theme);
        }, stored);
      }
      await openGallery(page, palette);

      const section = (heading: string) =>
        page.locator("section", { has: page.getByRole("heading", { name: heading, exact: true }) });
      const buttons = section("Buttons");
      const button = (variant: string, label: string) =>
        buttons.locator(`button[data-variant="${variant}"]`, { hasText: new RegExp(`^${label}$`) });
      const pills = section("Pills");
      const samples: Sample[] = [
        ["the page", page.locator("body"), "background-color", "--bg"],
        ["the page's text", page.locator("body"), "color", "--fg"],
        ["a section's description", buttons.locator("p").first(), "color", "--fg-2"],
        ["a primary button", button("primary", "Save md"), "background-color", "--accent"],
        ["a primary button's border", button("primary", "Save md"), "border-top-color", "--accent"],
        ["a primary button's label", button("primary", "Save md"), "color", "--accent-fg"],
        ["a secondary button", button("secondary", "Save md"), "background-color", "--surface"],
        [
          "a secondary button's border",
          button("secondary", "Save md"),
          "border-top-color",
          "--border-strong",
        ],
        ["a secondary button's label", button("secondary", "Save md"), "color", "--fg"],
        ["a ghost button's label", button("ghost", "Save md"), "color", "--fg-2"],
        ["a danger button's label", button("danger", "Save md"), "color", "--danger"],
        [
          "a danger-solid button",
          button("danger-solid", "Delete md"),
          "background-color",
          "--danger",
        ],
        [
          "a danger-solid button's label",
          button("danger-solid", "Delete md"),
          "color",
          "--danger-fg",
        ],
        [
          "a text link",
          section("Links").getByRole("link", { name: "Notifications page" }),
          "color",
          "--link",
        ],
        ...["neutral", "accent", "danger", "warning", "success", "info"].flatMap(
          (tone): Sample[] => {
            const pill = pills.getByText(tone, { exact: true }).first();
            return [
              [`a ${tone} Pill`, pill, "background-color", `--${tone}-soft`],
              [`a ${tone} Pill's text`, pill, "color", `--${tone}-soft-fg`],
            ];
          },
        ),
        ["an outline Pill's text", pills.getByText("outline", { exact: true }), "color", "--fg-2"],
        [
          "a success-outline Pill's text",
          pills.getByText("success-outline", { exact: true }),
          "color",
          "--success-soft-fg",
        ],
      ];
      for (const [what, locator, property, t] of samples) {
        await expect(locator, `${what}: ${property} should be ${t}`).toHaveCSS(property, token(t));
      }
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

// A numeric column's heading wraps to two lines rather than widening the
// table, and a Table's container clips what's placed absolutely inside it,
// such as words only a screen reader hears, so it can't widen the page
// (direction.md §3, Tables; ui-review-at-scale.md §5.5).
test("a numeric column's heading wraps to two lines, and words only a screen reader hears don't widen the page", async ({
  page,
}) => {
  /** Each heading of the table labelled label: its text and how many lines its text takes. */
  const lines = (label: string) =>
    page.getByRole("table", { name: label, exact: true }).evaluate((table) =>
      [...table.querySelectorAll("th")].map((th) => {
        // The row is as tall as its tallest heading, so count the text's lines.
        const text = document.createRange();
        text.selectNodeContents(th);
        const tops = new Set([...text.getClientRects()].map((r) => Math.round(r.top)));
        return `${th.textContent}: ${String(tops.size)}`;
      }),
    );
  /** How far the table labelled label scrolls sideways inside its container. */
  const scrolls = (label: string) =>
    page.getByRole("table", { name: label, exact: true }).evaluate((table) => {
      const box = table.parentElement;
      return box ? box.scrollWidth - box.clientWidth : 0;
    });

  await page.setViewportSize({ width: 1280, height: 900 });
  await openGallery(page);
  const wrapped = [
    "Team: 1",
    "App registrations: 2",
    "Expiring in 30 days, unmanaged: 2",
    "Unmanaged client secrets: 2",
    "To decide: 1",
  ];
  expect(await lines("Example Teams")).toEqual(wrapped);
  expect(await scrolls("Example Teams")).toBe(0);

  // On a phone the 360px one scrolls inside its box, and the page doesn't,
  // though a share's sr-only words are at the far end of its rows.
  await page.setViewportSize({ width: 390, height: 844 });
  await openGallery(page);
  expect(await lines("Example Teams, 360px wide")).toEqual(wrapped);
  expect(await scrolls("Example Teams, 360px wide")).toBeGreaterThan(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
});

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

test("a name wraps to two lines and is then cut, with its title only when it's cut", async ({
  page,
}) => {
  await openGallery(page);
  const measure = (box: string) =>
    page.getByTestId(box).evaluate((list) => {
      const edge = list.getBoundingClientRect().right;
      return [...list.querySelectorAll<HTMLElement>("[data-name]")].map((name) => {
        const lineHeight = parseFloat(getComputedStyle(name).lineHeight);
        const limit = Number(name.dataset.lines);
        // What's cut: the one element in it, such as a link, or the name.
        const c = (name.firstElementChild ?? name) as HTMLElement;
        // One line is cut at the side: when the text on one line, measured in
        // a hidden copy beside it, is wider than the box it's in; and how far
        // from fitting it is, either way. Other names are cut below, at their
        // lines.
        const atSide = () => {
          const copy = c.cloneNode(true) as HTMLElement;
          copy.style.cssText =
            "position:absolute;visibility:hidden;display:inline-block;width:max-content;max-width:none;white-space:nowrap;overflow:visible";
          c.parentElement?.append(copy);
          const text = copy.getBoundingClientRect().width;
          copy.remove();
          const s = getComputedStyle(c);
          const inner =
            c.getBoundingClientRect().width -
            parseFloat(s.paddingLeft) -
            parseFloat(s.paddingRight) -
            parseFloat(s.borderLeftWidth) -
            parseFloat(s.borderRightWidth);
          return { cut: text > inner, by: Math.abs(text - inner) };
        };
        const side = limit === 1 ? atSide() : undefined;
        return {
          text: name.textContent,
          limit,
          lines: Math.round(name.getBoundingClientRect().height / lineHeight),
          inside: name.getBoundingClientRect().right <= edge,
          cut: side ? side.cut : c.scrollHeight > c.clientHeight + 1,
          by: side?.by,
          title: name.getAttribute("title"),
        };
      });
    });

  for (const box of ["names-narrow", "names-wide"]) {
    const names = await measure(box);
    expect(names.length, box).toBe(7);
    for (const name of names) {
      expect(name.lines, `${box}: ${name.text}`).toBeLessThanOrEqual(name.limit);
      // A string with no spaces breaks, rather than widening its box.
      expect(name.inside, `${box}: ${name.text}`).toBe(true);
      // A one-line name is at least a pixel from fitting, either way: Name's
      // title is sure only from a pixel over.
      if (name.by !== undefined) expect(name.by, `${box}: ${name.text}`).toBeGreaterThanOrEqual(1);
      expect(name.title, `${box}: ${name.text}`).toBe(name.cut ? name.text : null);
    }
    // One line, whole; and the 123-character Key Vault secret name, cut at
    // two lines and at one.
    expect(names[0]).toMatchObject({ limit: 2, lines: 1, cut: false, title: null });
    expect(names.slice(4, 6)).toMatchObject([
      { limit: 2, lines: 2, cut: true },
      { limit: 1, lines: 1, cut: true },
    ]);
  }
  // The narrow box has a name of two lines, whole, and one of more, cut; and
  // the Key Vault secret name cut at three.
  const narrow = await measure("names-narrow");
  expect(narrow.slice(1, 3)).toMatchObject([
    { lines: 2, cut: false },
    { lines: 2, cut: true },
  ]);
  expect(narrow[6]).toMatchObject({ limit: 3, lines: 3, cut: true });

  // In a table short of room, with a min-w-* and anywhere, a name with no
  // spaces breaks inside its cell: the table doesn't scroll sideways.
  const table = page.getByTestId("names-table").getByRole("table");
  const fits = await table.evaluate((t) => {
    const box = t.parentElement;
    return box ? box.scrollWidth <= box.clientWidth : false;
  });
  expect(fits).toBe(true);
  await expect(table.locator("[data-name]")).toHaveAttribute("title", /^ContosoPayroll/);

  // In a page title it's whole: more than two lines, and no title.
  const whole = page.getByTestId("names-whole").locator("[data-name]");
  await expect(whole).not.toHaveAttribute("title");
  const [height, lineHeight, wider] = await whole.evaluate((name) => [
    name.getBoundingClientRect().height,
    parseFloat(getComputedStyle(name).lineHeight),
    name.scrollWidth > name.clientWidth ? 1 : 0,
  ]);
  expect(height / lineHeight).toBeGreaterThan(2);
  expect(wider).toBe(0);
});

test("a linked name's focus ring isn't clipped, and focusing it scrolls nothing inside the page", async ({
  page,
}) => {
  await openGallery(page);
  const names = page.getByTestId("names-narrow");
  for (const [link, cut] of [
    [names.getByRole("link", { name: "Payments" }), false],
    [names.getByRole("link", { name: /^Enterprise Site Reliability/ }), true],
    // One line, cut.
    [page.getByTestId("names-one-line").getByRole("link"), true],
  ] as const) {
    // From the keyboard, so the ring is :focus-visible's.
    await link.focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    await expect(link).toBeFocused();
    const ring = await link.evaluate((a) => {
      const style = getComputedStyle(a);
      const out = parseFloat(style.outlineWidth) + parseFloat(style.outlineOffset);
      const box = a.getBoundingClientRect();
      const edges = {
        left: box.left - out,
        top: box.top - out,
        right: box.right + out,
        bottom: box.bottom + out,
      };
      const clippedBy: string[] = [];
      const scrolled: string[] = a.scrollTop || a.scrollLeft ? ["the link"] : [];
      // Every box between the link and the page that could clip or scroll.
      for (let el = a.parentElement; el && el !== document.body; el = el.parentElement) {
        const what = `${el.tagName.toLowerCase()}.${el.className}`;
        if (el.scrollTop || el.scrollLeft) scrolled.push(what);
        const s = getComputedStyle(el);
        if (s.overflowX === "visible" && s.overflowY === "visible") continue;
        const r = el.getBoundingClientRect();
        const left = r.left + el.clientLeft;
        const top = r.top + el.clientTop;
        if (
          edges.left < left - 0.5 ||
          edges.top < top - 0.5 ||
          edges.right > left + el.clientWidth + 0.5 ||
          edges.bottom > top + el.clientHeight + 0.5
        ) {
          clippedBy.push(what);
        }
      }
      const text = document.createRange();
      text.selectNodeContents(a);
      return {
        style: style.outlineStyle,
        width: style.outlineWidth,
        clippedBy,
        scrolled,
        link: box.width,
        text: text.getBoundingClientRect().width,
        column: a.parentElement?.clientWidth ?? 0,
      };
    });
    expect(ring).toMatchObject({ style: "solid", width: "2px", clippedBy: [], scrolled: [] });
    // The link is as wide as its text, so the ring and what can be clicked
    // end where the name does: narrower than its column when the name is
    // short, and as wide as the column, no wider, when it's cut.
    if (cut) {
      expect(Math.abs(ring.link - ring.column)).toBeLessThanOrEqual(1);
    } else {
      expect(Math.abs(ring.link - ring.text)).toBeLessThanOrEqual(1);
      expect(ring.link).toBeLessThan(ring.column - 1);
    }
  }
});

test("a one-line name cut at the side has its title, and loses it when it fits again", async ({
  page,
}) => {
  await openGallery(page);
  const name = page.getByTestId("names-one-line").locator("[data-name]");
  const text = await name.getByRole("link").evaluate((a) => {
    const range = document.createRange();
    range.selectNodeContents(a);
    return range.getBoundingClientRect().width;
  });
  const fit = (width: number) =>
    name.evaluate((n, w) => {
      n.style.width = `${String(w)}px`;
      n.style.maxWidth = "none";
    }, width);
  // Whole, with a pixel to spare: no title. Short of its text by 2px: cut,
  // with its title. Whole again: the title goes.
  await fit(text + 1);
  await expect(name).not.toHaveAttribute("title");
  await fit(text - 2);
  await expect(name, "short by 2px").toHaveAttribute("title", "Payments Platform");
  await fit(text + 1);
  await expect(name, "whole again").not.toHaveAttribute("title");
});

test("a one-line name that fits has no title, and one that's cut has, even with words only a screen reader hears", async ({
  page,
}) => {
  await openGallery(page);
  for (const [id, seen] of [
    ["names-one-line-fits", "Payments"],
    ["names-one-line-sr-only", "Billing"],
  ] as const) {
    const name = page.getByTestId(id).locator("[data-name]");
    // Whole, as it's shown: no title.
    await expect(name, id).not.toHaveAttribute("title");
    // The seen text's own width, without the words only a screen reader
    // hears, which follow it outside the line.
    const text = await name.getByRole("link").evaluate((a) => {
      const range = document.createRange();
      range.selectNodeContents(a.firstChild ?? a);
      return range.getBoundingClientRect().width;
    });
    const fit = (width: number) =>
      name.evaluate((n, w) => {
        n.style.width = `${String(w)}px`;
        n.style.maxWidth = "none";
      }, width);
    // Short of it by 2px: cut, with the seen text as its title. Then whole
    // again: the title goes.
    await fit(text - 2);
    await expect(name, `${id} short by 2px`).toHaveAttribute("title", seen);
    await fit(text + 1);
    await expect(name, `${id} whole again`).not.toHaveAttribute("title");
  }
  // The words only a screen reader hears are still in its name. Chromium
  // puts a space before them, as they're placed outside the line.
  await expect(page.getByTestId("names-one-line-sr-only").getByRole("link")).toHaveAccessibleName(
    "Billing , opens the Team’s page",
  );
});

test("a breadcrumb keeps a crumb you can click to 26 characters, and cuts the open page first", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await openGallery(page);
  /** Each crumb in the bar: its text, whether it's cut, its tooltip, and where it ends. */
  const crumbs = (bar: string) =>
    page.getByTestId(bar).evaluate((box) => {
      // The bar's inner edge, where the trail can end.
      const style = getComputedStyle(box);
      const inner =
        box.getBoundingClientRect().right -
        parseFloat(style.borderRightWidth) -
        parseFloat(style.paddingRight);
      return [...box.querySelectorAll<HTMLElement>("[data-name]")].map((name) => {
        const c = name.firstElementChild as HTMLElement;
        const text = c.firstChild as Text;
        const first = document.createRange();
        first.setStart(text, 0);
        first.setEnd(text, Math.min(26, text.length));
        const { width, right } = c.getBoundingClientRect();
        return {
          text: c.textContent,
          cut: c.scrollWidth > c.clientWidth,
          title: name.getAttribute("title"),
          width,
          // How wide its first 26 characters are.
          first26: first.getBoundingClientRect().width,
          // How far short of the bar's inner edge its li ends.
          short: inner - (name.closest("li")?.getBoundingClientRect().right ?? 0),
          inBar: right <= inner + 0.5,
        };
      });
    });

  // As wide as the top bar at 1280px.
  type Crumb = Awaited<ReturnType<typeof crumbs>>[number];
  const wide = await crumbs("breadcrumb-1");
  expect(wide).toHaveLength(4);
  const [org, apps, app, open] = wide as [Crumb, Crumb, Crumb, Crumb];
  for (const c of [org, apps]) {
    expect(c, `${c.text} is whole`).toMatchObject({ cut: false, title: null });
  }
  expect(app, "a long crumb you can click is cut").toMatchObject({ cut: true, title: app.text });
  expect(app.width, "after 26 characters").toBeGreaterThanOrEqual(app.first26);
  expect(open, "the open page is cut").toMatchObject({ cut: true, title: open.text });
  expect(Math.abs(open.short), "the open page takes what's left").toBeLessThan(1);

  // In a narrow bar, the open page has given way first, to a few
  // characters, and then the crumbs you can click.
  const narrow = await crumbs("breadcrumb-2");
  expect(narrow).toHaveLength(4);
  const [, , parent, last] = narrow as [Crumb, Crumb, Crumb, Crumb];
  expect(last.cut).toBe(true);
  expect(last.width, "the open page keeps a few characters").toBeGreaterThan(10);
  expect(last.width, "the open page gave way first").toBeLessThan(60);
  expect(parent.cut, "then the crumbs you can click").toBe(true);
  expect(narrow.every((c) => c.inBar)).toBe(true);

  // Short names are whole, with no tooltip.
  for (const c of await crumbs("breadcrumb-3")) {
    expect(c, `${c.text} is whole`).toMatchObject({ cut: false, title: null });
  }
});

// A title with a line above it, as a Rotation binding's, has its Pills
// after its last line, as a word would: about 10px after it where the line
// has room for them, else at the start of the next line, where the gap
// before them collapses (direction.md §3, Page header).
test("a title's Pills follow its last line, and start the next one at its edge", async ({
  page,
}) => {
  await openGallery(page);
  const heading = page.getByRole("heading", {
    level: 1,
    name: /^Key Vault Northwind .* test-secret$/,
  });
  await expect(heading).toBeVisible();
  /** Where the Pills fall with the heading's box w pixels wider than the title. */
  const place = (w: number) =>
    heading.evaluate((h, extra) => {
      const box = h.parentElement as HTMLElement;
      const range = document.createRange();
      range.selectNodeContents(h.lastChild as Text);
      const lines = [...range.getClientRects()];
      const last = lines[lines.length - 1] as DOMRect;
      box.style.width = `${String(last.right - box.getBoundingClientRect().left + extra)}px`;
      const pills = h.nextElementSibling?.nextElementSibling as HTMLElement;
      const first = (pills.firstElementChild as HTMLElement).getBoundingClientRect();
      const now = [...range.getClientRects()].at(-1) as DOMRect;
      return {
        sameLine: first.top < now.bottom && first.bottom > now.top,
        gap: first.left - now.right,
        fromLeft: first.left - box.getBoundingClientRect().left,
        pillsWidth: pills.getBoundingClientRect().width,
      };
    }, w);

  // No room after the title: the Pills start the next line, at its edge.
  const wrapped = await place(4);
  expect(wrapped.sameLine, "the Pills wrap").toBe(false);
  expect(Math.abs(wrapped.fromLeft), "the wrapped Pills' indent").toBeLessThanOrEqual(0.5);
  // Room for them: about 10px after the title's last line.
  const beside = await place(16 + wrapped.pillsWidth);
  expect(beside.sameLine, "the Pills follow the title").toBe(true);
  expect(beside.gap).toBeGreaterThanOrEqual(6);
  expect(beside.gap).toBeLessThanOrEqual(14);
});

test("the rotation schedule's names don't cover each other at twice the text size", async ({
  page,
}) => {
  await openGallery(page);
  await page.evaluate(() => {
    document.documentElement.style.fontSize = "200%";
  });
  // Each name and its days, by the line it's under, that share any space.
  const covered = () =>
    page.locator("[data-point-name] > span").evaluateAll((spans) => {
      const boxes = spans.map((el) => {
        const words = document.createRange();
        words.selectNodeContents(el);
        return {
          line: el.parentElement?.parentElement,
          text: el.textContent,
          ...words.getBoundingClientRect().toJSON(),
        } as { line: Element | null; text: string } & DOMRect;
      });
      return boxes.flatMap((a, i) =>
        boxes
          .slice(i + 1)
          .filter(
            (b) =>
              a.line === b.line &&
              Math.min(a.right, b.right) - Math.max(a.left, b.left) > 1 &&
              // The glyphs' own box is a little taller than their line.
              Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 4,
          )
          .map((b) => `${a.text} / ${b.text}`),
      );
    });
  await expect(page.locator("[data-point-name]").first()).toHaveCSS("font-size", "24px");
  await expect.poll(covered).toEqual([]);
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

// A binding's name on one cut line keeps 12 characters of its vault, or its
// whole text where that's narrower, so the slash follows the vault's text by
// a space, cut or not: 13 narrow letters are narrower than 13ch, and a box
// of 13ch would leave a gap before the slash (ui-review-at-scale.md §5.8).
test("a binding's name on one line has the slash a space after its vault, cut or not", async ({
  page,
}) => {
  await openGallery(page);
  const links = page.getByTestId("binding-names-one-line").getByRole("link");
  await expect(links).toHaveCount(5);
  const measured = await links.evaluateAll((all) =>
    all.map((a) => {
      const [vault, separator] = [...(a.firstElementChild?.children ?? [])];
      if (!vault || !separator?.firstChild) throw new Error("no vault or slash");
      const text = document.createRange();
      text.selectNodeContents(vault);
      const slash = document.createRange();
      const at = separator.textContent.indexOf("/");
      slash.setStart(separator.firstChild, at);
      slash.setEnd(separator.firstChild, at + 1);
      const box = vault.getBoundingClientRect();
      // Cut, the vault's text runs past its box, which ends in an ellipsis.
      const end = Math.min(box.right, text.getBoundingClientRect().right);
      return {
        vault: vault.textContent,
        cut: vault.scrollWidth > vault.clientWidth,
        gap: slash.getBoundingClientRect().left - end,
      };
    }),
  );
  expect(measured.map((m) => [m.vault, m.cut])).toEqual([
    ["contoso-prod", false],
    ["Northwind subsidiary Key Vault for the EMEA data platform migration", true],
    ["kv-payroll-scratch.vault.azure.net", true],
    ["kv-ui-lit-dev", false],
    // 12 wide letters are never cut, though the box is short of room.
    ["WMWMWMWMWMWM", false],
  ]);
  for (const m of measured) {
    // One space of 12px text, and no more.
    expect(m.gap, m.vault).toBeGreaterThan(1);
    expect(m.gap, m.vault).toBeLessThan(6);
  }
});
