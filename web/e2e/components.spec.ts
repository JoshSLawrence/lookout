import { expect, test, type Locator, type Page } from "@playwright/test";

import { defaultPalette, palettes, type Palette } from "../src/palettes";
import { blocksOf, type Theme } from "../src/test/cssTokens";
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
        await expect(page).toHaveScreenshot(`gallery-${palette.id}-${theme}.png`, {
          fullPage: true,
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

        test("with a dialog open", async ({ page }) => {
          await page.getByRole("button", { name: "Claim…" }).click();
          await expect(
            page.getByRole("dialog", { name: "Claim the app registration Payroll API" }),
          ).toBeVisible();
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
        // a hidden copy beside it, is wider than the box it's in. Other names
        // are cut below, at their lines.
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
          return text > inner + 1 / 64;
        };
        return {
          text: name.textContent,
          limit,
          lines: Math.round(name.getBoundingClientRect().height / lineHeight),
          inside: name.getBoundingClientRect().right <= edge,
          cut: limit === 1 ? atSide() : c.scrollHeight > c.clientHeight + 1,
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
    // One line, as the App registration lists' Team.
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

test("a name cut at the side by less than a pixel still has its title", async ({ page }) => {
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
  // Whole, with a pixel to spare: no title.
  await fit(text + 1);
  await expect(name).not.toHaveAttribute("title");
  // Short of its text by half a pixel, then a quarter: cut, with its title.
  for (const short of [0.5, 0.25]) {
    await fit(text - short);
    await expect(name, `short by ${String(short)}px`).toHaveAttribute("title", "Payments Platform");
    await fit(text + 1);
    await expect(name).not.toHaveAttribute("title");
  }
});

test("a one-line name that fits has no title, and one cut by under a pixel has, even with words only a screen reader hears", async ({
  page,
}) => {
  await openGallery(page);
  await page.evaluate(() => document.fonts.ready);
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
    // Short of it by half a pixel, then a quarter: cut, with the seen text
    // as its title. Then whole again: the title goes.
    for (const short of [0.5, 0.25]) {
      await fit(text - short);
      await expect(name, `${id} short by ${String(short)}px`).toHaveAttribute("title", seen);
      await fit(text + 1);
      await expect(name, `${id} whole again`).not.toHaveAttribute("title");
    }
  }
  // The words only a screen reader hears are still in its name. Chromium
  // puts a space before them, as they're placed outside the line.
  await expect(page.getByTestId("names-one-line-sr-only").getByRole("link")).toHaveAccessibleName(
    "Billing , opens the Team’s page",
  );
});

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
    // whole number of units is further from one than that: Chromium's and
    // WebKit's are whole to a float's error, and Firefox's 1/60px are
    // fifteenths of a unit.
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
        if (short === 0) expect({ ellipsis, title }, at).toEqual({ ellipsis: false, title: null });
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

test(
  "a one-line name has a title whenever it's drawn with an ellipsis",
  { tag: "@density" },
  async ({ page }, testInfo) => {
    test.setTimeout(180_000);
    await openGallery(page);
    // At 1x, and in the projects that start the browser at 2 and at 1.1.
    expect(await page.evaluate(() => window.devicePixelRatio)).toBeCloseTo(
      densities[testInfo.project.name] ?? 1,
      5,
    );
    await titlesMatchEllipses(page, "names-one-line", true);
    await titlesMatchEllipses(page, "names-one-line-padded", true);
  },
);

test.describe("in WebKit and Firefox", { tag: "@engines" }, () => {
  // In the pinned container's browsers, which mise run test:e2e starts:
  // without them, say so before a page asks for a browser to install.
  test.beforeAll(({ browserName }, testInfo) => {
    expect(["webkit", "firefox"]).toContain(browserName);
    requireScreenshotBrowser(testInfo);
  });

  test("a one-line name has a title exactly when it's drawn with an ellipsis", async ({ page }) => {
    test.setTimeout(360_000);
    await openGallery(page);
    await titlesMatchEllipses(page, "names-one-line", false);
    await titlesMatchEllipses(page, "names-one-line-padded", false);
  });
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
