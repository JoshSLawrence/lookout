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

/**
 * Makes the page much taller than the window, so it can scroll, with room
 * above its content and below, so its header can be in view partway down.
 */
async function makeTall(page: Page) {
  await page.evaluate(() => {
    const spacer = () => {
      const div = document.createElement("div");
      div.style.height = "3000px";
      return div;
    };
    document.querySelector("main")?.prepend(spacer());
    document.body.append(spacer());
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
 * Where the page is laid out: the width it has, the window's less any
 * scrollbar, as the body's; and the right edge of the toasts' region, which
 * is fixed to the window's.
 */
function layout(page: Page) {
  return page.evaluate(() => ({
    width: document.body.getBoundingClientRect().width,
    toastsRight: document
      .querySelector('section[aria-label="Notifications"]')
      ?.getBoundingClientRect().right,
  }));
}
type Layout = Awaited<ReturnType<typeof layout>>;

/** The keys that scroll the page. */
const scrollKeys = ["PageDown", "Space", "ArrowDown", "End"];

/** With nothing open, the keys scroll the page; it's then put back at y. */
async function expectKeysScroll(page: Page, y: number) {
  // With nothing focused, a key scrolls what was last clicked: the page's
  // heading, so the page, not the sidebar where a link was clicked.
  await page.getByRole("main").getByRole("heading", { level: 1 }).click();
  await page.evaluate(() => {
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
  });
  const from = await scrollY(page);
  await page.keyboard.press("PageDown");
  // A key's scroll is animated: it's done once it stops moving.
  await expect.poll(() => scrollY(page)).toBeGreaterThan(from);
  let last = -1;
  await expect
    .poll(async () => {
      const y = await scrollY(page);
      const settled = y === last;
      last = y;
      return settled;
    })
    .toBe(true);
  await page.evaluate((to) => {
    window.scrollTo(0, to);
  }, y);
  expect(await scrollY(page)).toBe(y);
}

/**
 * With layer open, the body is locked, the page is laid out as it was,
 * and none of the keys scroll it, pressed with focus on layer itself, from
 * where they would reach the page.
 */
async function expectLocked(page: Page, layer: Locator, y: number, before: Layout) {
  await expect(layer).toBeVisible();
  await expect(page.locator("body")).toHaveAttribute("data-scroll-locked");
  expect(await bodyOverflow(page)).toBe("hidden");
  expect(await scrollY(page), "the lock moved the page").toBe(y);
  expect(await layout(page)).toEqual(before);
  await layer.focus();
  for (const key of scrollKeys) {
    await page.keyboard.press(key);
    expect(await scrollY(page), `${key} scrolled the page behind`).toBe(y);
  }
}

/**
 * Once layer has closed, the page is where it was, as a key's scroll, which
 * is animated, would have moved it by now; and it scrolls again. Focus goes
 * back to layer's trigger, which is in view, so that doesn't move it.
 */
async function expectUnlocked(page: Page, layer: Locator, y: number, before: Layout) {
  await expect(layer).toBeHidden();
  expect(await scrollY(page), "the page behind moved while it was locked").toBe(y);
  await expect(page.locator("body")).not.toHaveAttribute("data-scroll-locked");
  expect(await bodyOverflow(page)).toBe("visible");
  expect(await layout(page)).toEqual(before);
  await expectKeysScroll(page, y);
}

test("the page behind a dialog doesn't scroll, and keeps its layout", async ({ page }) => {
  const org = unique("E2E Scroll lock");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await orgTab(page, "Teams").click();
  const create = page.getByRole("button", { name: "Create a Team" });
  await expect(create).toBeVisible();
  await makeTall(page);
  // Partway down, so a lock that moved the page, such as to the top, would
  // show; with the trigger in view, as it is when it's pressed.
  await create.scrollIntoViewIfNeeded();
  const y = await scrollY(page);
  expect(y).toBeGreaterThan(0);
  await expectKeysScroll(page, y);
  const before = await layout(page);
  expect(before.toastsRight).toBeDefined();

  await create.click();
  const dialog = page.getByRole("dialog", { name: "Create a Team" });
  await expectLocked(page, dialog, y, before);

  await page.keyboard.press("Escape");
  await expectUnlocked(page, dialog, y, before);
});

test("on a phone, the page behind the drawer doesn't scroll, and keeps its layout", async ({
  page,
}) => {
  const org = unique("E2E Scroll lock drawer");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await page.setViewportSize({ width: 390, height: 844 });
  const button = page.getByRole("button", { name: "Open navigation" });
  await expect(button).toBeVisible();
  await makeTall(page);
  // Partway down, so a lock that moved the page, such as to the top, would
  // show. The button is in the sticky header, so in view.
  const y = 600;
  await expectKeysScroll(page, y);
  const before = await layout(page);
  expect(before.toastsRight).toBeDefined();

  await button.click();
  const drawer = page.getByRole("dialog", { name: "Navigation" });
  await expectLocked(page, drawer, y, before);

  await page.keyboard.press("Escape");
  await expectUnlocked(page, drawer, y, before);
});
