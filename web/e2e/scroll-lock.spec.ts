import { expect, test, type Locator, type Page } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

// While a dialog or the phone's drawer is open, the page behind it doesn't
// scroll, and keeps its width. Radix marks the body with data-scroll-locked;
// the style its scroll-lock library injects to lock it is blocked by the
// CSP, so web/src/index.css does it, with the scrollbar's width from
// web/src/scrollLock.ts. This runs against the web container's nginx, so
// with the real CSP (web/nginx/security-headers.conf).
//
// Playwright hides headless Chromium's scrollbars. Shown, they take room
// (15px, on Linux and macOS alike), so hiding one would move the page:
// that's what the width checks are for.
test.use({ launchOptions: { ignoreDefaultArgs: ["--hide-scrollbars"] } });

/** Makes the page much taller than the window, so it can scroll. */
async function makeTall(page: Page) {
  await page.evaluate(() => {
    const spacer = document.createElement("div");
    spacer.style.height = "3000px";
    document.body.append(spacer);
  });
}

/** Where the window is scrolled to, once what's pending has been drawn. */
function scrollY(page: Page) {
  return page.evaluate(
    () =>
      new Promise<number>((resolve) => {
        requestAnimationFrame(() => {
          requestAnimationFrame(() => {
            resolve(window.scrollY);
          });
        });
      }),
  );
}

function bodyOverflow(page: Page) {
  return page.evaluate(() => getComputedStyle(document.body).overflow);
}

/**
 * The width the page lays out in: the window's less any scrollbar, or the
 * room kept for one. The root's clientWidth leaves out only a scrollbar
 * that's there, not the room kept for one, so it's the body's.
 */
function pageWidth(page: Page) {
  return page.evaluate(() => document.body.getBoundingClientRect().width);
}

/** The keys that scroll the page. */
const scrollKeys = ["PageDown", "Space", "ArrowDown", "End"];

/** With nothing open, the keys scroll the page; it's then put back at the top. */
async function expectKeysScroll(page: Page) {
  // With nothing focused, a key scrolls what was last clicked: the page's
  // heading, so the page, not the sidebar where a link was clicked.
  await page.getByRole("main").getByRole("heading", { level: 1 }).click();
  await page.evaluate(() => {
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
  });
  await page.keyboard.press("PageDown");
  // A key's scroll is animated: it's done once it stops moving.
  await expect.poll(() => scrollY(page)).toBeGreaterThan(0);
  let last = -1;
  await expect
    .poll(async () => {
      const y = await scrollY(page);
      const settled = y === last;
      last = y;
      return settled;
    })
    .toBe(true);
  await page.evaluate(() => {
    window.scrollTo(0, 0);
  });
  expect(await scrollY(page)).toBe(0);
}

/**
 * With layer open, the body is locked, the page keeps width, and none of
 * the keys scroll it, pressed with focus on layer itself, from where they
 * would reach the page.
 */
async function expectLocked(page: Page, layer: Locator, width: number) {
  await expect(layer).toBeVisible();
  await expect(page.locator("body")).toHaveAttribute("data-scroll-locked");
  expect(await bodyOverflow(page)).toBe("hidden");
  expect(await pageWidth(page)).toBe(width);
  await layer.focus();
  for (const key of scrollKeys) {
    await page.keyboard.press(key);
    expect(await scrollY(page), `${key} scrolled the page behind`).toBe(0);
  }
}

/**
 * Once layer has closed, the page is where it was, as a key's scroll, which
 * is animated, would have moved it by now; and it scrolls again.
 */
async function expectUnlocked(page: Page, layer: Locator, width: number) {
  await expect(layer).toBeHidden();
  expect(await scrollY(page), "the page behind moved while it was locked").toBe(0);
  await expect(page.locator("body")).not.toHaveAttribute("data-scroll-locked");
  expect(await bodyOverflow(page)).toBe("visible");
  expect(await pageWidth(page)).toBe(width);
  await expectKeysScroll(page);
}

test("the page behind a dialog doesn't scroll, and keeps its width", async ({ page }) => {
  const org = unique("E2E Scroll lock");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await orgTab(page, "Teams").click();
  const create = page.getByRole("button", { name: "Create a Team" });
  await expect(create).toBeVisible();
  await makeTall(page);
  await expectKeysScroll(page);
  const width = await pageWidth(page);

  await create.click();
  const dialog = page.getByRole("dialog", { name: "Create a Team" });
  await expectLocked(page, dialog, width);

  await page.keyboard.press("Escape");
  await expectUnlocked(page, dialog, width);
});

test("on a phone, the page behind the drawer doesn't scroll, and keeps its width", async ({
  page,
}) => {
  const org = unique("E2E Scroll lock drawer");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await page.setViewportSize({ width: 390, height: 844 });
  const button = page.getByRole("button", { name: "Open navigation" });
  await expect(button).toBeVisible();
  await makeTall(page);
  await expectKeysScroll(page);
  const width = await pageWidth(page);

  await button.click();
  const drawer = page.getByRole("dialog", { name: "Navigation" });
  await expectLocked(page, drawer, width);

  await page.keyboard.press("Escape");
  await expectUnlocked(page, drawer, width);
});
