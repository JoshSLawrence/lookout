import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";

// The one way the end-to-end tests run axe on a page of Lookout's. Each
// spec says which part of the page and which rules it checks. (The email
// samples, which aren't pages of the app, have their own in emails.spec.ts.)

/** The WCAG 2.1 A and AA rules. */
export const wcag = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

/** The themes, in the order axeInEachTheme checks them. */
export const themes = ["light", "dark"] as const;

export interface AxeOptions {
  /** Checks only what's inside this selector. */
  include?: string;
  /** Leaves out what's inside this selector. */
  exclude?: string;
  /** Runs only these rules, rather than the wcag ones. */
  rules?: string[];
  /** Checks any toasts showing too, rather than waiting until they're gone. */
  withToasts?: boolean;
}

/** An axe violation: its rule, and the selector of each element that breaks it. */
export interface AxeViolation {
  rule: string;
  targets: string[];
}

// A CSS selector rather than a role: an open dialog hides the rest of the
// page, the toasts included, from assistive technology.
const toasts = 'section[aria-label="Notifications"][aria-live="polite"] > *';

/**
 * Waits until what's on the page stays as it is while axe looks at it.
 * A toast goes by itself after 6 seconds, fading out, and if that began
 * during a check, its text and what it lay over would have too little
 * contrast. So this dismisses any toasts and waits until they've gone, and
 * then until the animations have finished: mid-animation, a fading-in
 * dialog's text has too little contrast too. The spinners and skeletons
 * loop for good, so they're left out.
 */
async function settle(page: Page, withToasts: boolean) {
  if (!withToasts) {
    // Clicked by script, which moves neither the pointer nor the focus. One
    // that's leaving already may go before it's clicked. Only each one's
    // Dismiss: an action, such as Refresh list, would change the page.
    await page.locator(`${toasts} button[aria-label^="Dismiss:"]`).evaluateAll((buttons) => {
      for (const button of buttons) (button as HTMLElement).click();
    });
    await expect(page.locator(toasts), "toasts still showing").toHaveCount(0);
  }
  await page.waitForFunction(() =>
    document
      .getAnimations()
      .every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity),
  );
}

async function analyze(page: Page, options: AxeOptions) {
  await settle(page, options.withToasts ?? false);
  let axe = new AxeBuilder({ page });
  if (options.include !== undefined) axe = axe.include(options.include);
  if (options.exclude !== undefined) axe = axe.exclude(options.exclude);
  axe = options.rules ? axe.withRules(options.rules) : axe.withTags(wcag);
  const { violations } = await axe.analyze();
  return violations;
}

/** The page's axe violations, once it has settled. */
export async function axeViolations(page: Page, options: AxeOptions = {}): Promise<AxeViolation[]> {
  const violations = await analyze(page, options);
  return violations.map((v) => ({ rule: v.id, targets: v.nodes.map((n) => n.target.join(" ")) }));
}

/**
 * The page's axe violations in the light theme and in the dark one, for each
 * of checks in turn. It leaves the page in the browser's own theme.
 */
export async function axeInEachTheme(page: Page, ...checks: AxeOptions[]) {
  const out: (AxeViolation & { theme: string })[] = [];
  for (const theme of themes) {
    await page.emulateMedia({ colorScheme: theme });
    for (const check of checks) {
      for (const violation of await axeViolations(page, check)) out.push({ theme, ...violation });
    }
  }
  await page.emulateMedia({ colorScheme: null });
  return out;
}

/**
 * The page's serious and critical axe violations of the WCAG 2.1 A and AA
 * rules, once it has settled.
 */
export async function seriousAxeViolations(page: Page): Promise<AxeViolation[]> {
  const violations = await analyze(page, {});
  return violations
    .filter((v) => v.impact === "serious" || v.impact === "critical")
    .map((v) => ({ rule: v.id, targets: v.nodes.map((n) => n.target.join(" ")) }));
}

/**
 * The page's serious and critical axe violations in the light theme and in
 * the dark one, so a long flow needn't run once for each. It leaves the page
 * in the light theme.
 */
export async function axeInBothThemes(page: Page) {
  const out: (AxeViolation & { theme: string })[] = [];
  for (const theme of ["dark", "light"] as const) {
    await page.emulateMedia({ colorScheme: theme });
    for (const violation of await seriousAxeViolations(page)) out.push({ theme, ...violation });
  }
  return out;
}
