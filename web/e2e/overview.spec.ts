import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page, type TestInfo } from "@playwright/test";

import { createOrganization, inviteDana, inviteMallory, signIn, unique } from "./helpers";

// Three people in one Organization: Avery, its Organization admin; Dana,
// who creates a Team and so is its Team owner; and Mallory, a plain member
// on no Team, who asks to join Dana's.

const wcag = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

/**
 * Checks the Overview open in page in both themes, at a desktop and a
 * phone width: no axe violations in the page, and no sideways scrolling.
 * It saves a screenshot of each, named after who, with the test's output.
 */
async function checkOverview(page: Page, who: string, testInfo: TestInfo) {
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 900 });
      // Spinners and skeletons loop for good, so they're left out.
      await page.waitForFunction(() =>
        document
          .getAnimations()
          .every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity),
      );
      const { violations } = await new AxeBuilder({ page })
        .include("main")
        .withTags(wcag)
        .analyze();
      expect(
        violations.map((v) => ({ rule: v.id, targets: v.nodes.map((n) => n.target.join(" ")) })),
        `axe, ${colorScheme} theme, ${String(width)}px`,
      ).toEqual([]);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      await page.screenshot({
        path: testInfo.outputPath(`overview-${who}-${colorScheme}-${String(width)}.png`),
        fullPage: true,
      });
    }
  }
  await page.emulateMedia({ colorScheme: null });
  await page.setViewportSize({ width: 1280, height: 720 });
}

/** The Overview's section headings, in order. */
function sections(page: Page) {
  return page.getByRole("main").getByRole("heading", { level: 2 });
}

/** The Requests card, by the count it shows. */
function requestsCard(page: Page, label: string) {
  return page.getByRole("main").getByRole("link", { name: new RegExp(`^${label}`) });
}

test("the Overview shows each member their Teams, and the Requests they can act on", async ({
  page,
  browser,
}, testInfo) => {
  const org = unique("E2E Overview");
  const team = `Payments ${org.slug.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  const mallory = await inviteMallory(page, browser, org);

  // Mallory is on no Team: Your Teams comes first, and says how to find one.
  await mallory.goto(`/o/${org.slug}`);
  await expect(sections(mallory)).toHaveText(["Your Teams", "Needs attention", "Organization"]);
  await expect(mallory.getByText("You’re not on a Team yet")).toBeVisible();
  await expect(mallory.getByRole("link", { name: "Browse Teams" })).toHaveAttribute(
    "href",
    `/o/${org.slug}/teams?mine=false`,
  );
  await expect(requestsCard(mallory, "Your pending requests")).toContainText(
    "None waiting for a decision",
  );
  await checkOverview(mallory, "member-no-team", testInfo);

  // Dana creates a Team, so she's its Team owner, and Mallory asks to join it.
  const dana = await (await browser.newContext()).newPage();
  await signIn(dana, /Dana Invitee/);
  await dana.goto(`/o/${org.slug}/teams`);
  await dana.getByRole("button", { name: "Create a Team" }).click();
  await dana.getByRole("textbox", { name: "Team name" }).fill(team);
  await dana.getByRole("button", { name: "Create Team" }).click();
  await expect(dana.getByRole("heading", { name: team })).toBeVisible();
  const teamId = /\/teams\/([0-9a-f-]{36})$/.exec(dana.url())?.[1];
  expect(teamId).toBeDefined();
  // Request to join on the Teams page is #104's; until then, through the
  // API with her session.
  const me = (await (await mallory.request.get("/api/v1/me")).json()) as { csrfToken: string };
  const asked = await mallory.request.post(
    `/api/v1/orgs/${org.slug}/teams/${String(teamId)}/membership-requests`,
    { headers: { "X-Lookout-CSRF": me.csrfToken }, data: { message: "I run the payments batch." } },
  );
  expect(asked.status()).toBe(201);

  // Mallory's own request is now her Requests count.
  await mallory.reload();
  const yours = requestsCard(mallory, "Your pending requests");
  await expect(yours).toContainText(/1,\s*Waiting for a decision/);
  await yours.click();
  await expect(mallory).toHaveURL(new RegExp(`/o/${org.slug}/requests\\?tab=yours$`));
  await expect(mallory.getByRole("tab", { name: /^Yours/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );

  // Dana sees her Team first, in numbers, with the request to decide.
  await dana.goto(`/o/${org.slug}`);
  await expect(sections(dana)).toHaveText(["Your Teams", "Needs attention", "Organization"]);
  const row = dana.getByRole("main").getByRole("row", { name: new RegExp(team) });
  await expect(row.getByRole("cell")).toHaveText([team, "Team owner", "0", "0", "0", "0", "1"]);
  await expect(requestsCard(dana, "Requests to decide")).toContainText(
    /1,\s*Waiting for your decision/,
  );
  await checkOverview(dana, "team-owner", testInfo);
  await row.getByRole("link", { name: `1 to decide for ${team}` }).click();
  await expect(dana).toHaveURL(
    new RegExp(`/requests\\?tab=decide&kind=membership&teamId=${String(teamId)}$`),
  );
  await expect(
    dana.getByRole("button", { name: /^Approve Mallory Spoofer’s request/ }),
  ).toBeVisible();

  // Avery, the Organization admin, sees what needs attention in the
  // Organization first: nothing to judge yet, with no Entra tenant.
  await page.goto(`/o/${org.slug}`);
  await expect(sections(page)).toHaveText(["Needs attention", "Organization", "Your Teams"]);
  const expired = page.getByRole("link", { name: /^Expired client secrets\s*:/ });
  await expect(expired).toHaveAccessibleName(
    /^Expired client secrets\s*:\s*0\s*,\s*No client secrets yet$/,
  );
  await expect(expired).toHaveAttribute(
    "href",
    `/o/${org.slug}/app-registrations?hasExpiredUnmanagedClientSecrets=true`,
  );
  await expect(requestsCard(page, "Requests to decide")).toContainText(
    /1,\s*Waiting for your decision/,
  );
  await expect(page.getByText("You’re not on a Team yet")).toBeVisible();
  await checkOverview(page, "admin", testInfo);

  await dana.context().close();
  await mallory.context().close();
});
