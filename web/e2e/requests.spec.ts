import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Browser, type Page } from "@playwright/test";

import {
  createOrganization,
  inviteDana,
  openAccountPage,
  openInvitations,
  orgTab,
  signIn,
  unique,
} from "./helpers";

// Three people in one Organization: Avery, its Organization admin; Dana,
// who creates a Team and so is its Team owner; and Mallory, a plain member.
// (Mallory, not Blake: other tests rely on Blake belonging to no
// Organization. Invitations match only the UPN, so hers is
// mallory@tailspin.example.)

const wcag = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

/** The axe violations inside selector, in the light and dark themes. */
async function axeViolations(page: Page, selector: string) {
  const out: { theme: string; rule: string; targets: string[] }[] = [];
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    // Spinners and skeletons loop for good, so they're left out.
    await page.waitForFunction(() =>
      document
        .getAnimations()
        .every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity),
    );
    const { violations } = await new AxeBuilder({ page })
      .include(selector)
      .withTags(wcag)
      .analyze();
    out.push(
      ...violations.map((v) => ({
        theme: colorScheme,
        rule: v.id,
        targets: v.nodes.map((n) => n.target.join(" ")),
      })),
    );
  }
  await page.emulateMedia({ colorScheme: null });
  return out;
}

/** Where the toasts that confirm an action appear. */
function notifications(page: Page) {
  return page.getByRole("region", { name: "Notifications" });
}

/**
 * Invites Mallory to the Organization open in page, and has her accept in
 * a browser context of her own, whose page it returns.
 */
async function inviteMallory(page: Page, browser: Browser, org: { name: string; slug: string }) {
  await openInvitations(page);
  await page.getByRole("button", { name: "Invite", exact: true }).click();
  await page.getByRole("textbox", { name: "Email address" }).fill("mallory@tailspin.example");
  await page.getByRole("button", { name: "Send Invitation" }).click();
  await expect(page.getByRole("row", { name: /mallory@tailspin\.example/ })).toContainText(
    "Pending",
  );
  const mallory = await (await browser.newContext()).newPage();
  await signIn(mallory, /Mallory Spoofer/);
  await openAccountPage(mallory);
  await mallory.getByRole("button", { name: `Accept the Invitation to ${org.name}` }).click();
  await expect(mallory).toHaveURL(new RegExp(`/o/${org.slug}$`));
  return mallory;
}

test("a member asks to join a Team, and its Team owner approves it in Requests", async ({
  page,
  browser,
}) => {
  const org = unique("E2E Requests");
  const team = `Payments ${org.slug.slice(-6)}`;
  const request = `Mallory Spoofer’s request to join ${team}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  const mallory = await inviteMallory(page, browser, org);

  // Dana creates a Team, so she's its Team owner.
  const dana = await (await browser.newContext()).newPage();
  await signIn(dana, /Dana Invitee/);
  await dana.goto(`/o/${org.slug}/teams`);
  await dana.getByRole("button", { name: "Create a Team" }).click();
  await dana.getByRole("textbox", { name: "Team name" }).fill(team);
  await dana.getByRole("button", { name: "Create Team" }).click();
  await expect(dana.getByRole("heading", { name: team })).toBeVisible();
  const teamId = /\/teams\/([0-9a-f-]{36})$/.exec(dana.url())?.[1];
  expect(teamId).toBeDefined();

  // Mallory asks to join it. (Request to join on the Teams page is #104's;
  // until then, through the API with her session.)
  const me = (await (await mallory.request.get("/api/v1/me")).json()) as { csrfToken: string };
  const asked = await mallory.request.post(
    `/api/v1/orgs/${org.slug}/teams/${String(teamId)}/membership-requests`,
    {
      headers: { "X-Lookout-CSRF": me.csrfToken },
      data: { message: "I run the payments batch." },
    },
  );
  expect(asked.status()).toBe(201);

  // Mallory, a plain member, has nothing to decide, and her request is
  // under Yours, where she may cancel it.
  await mallory.goto(`/o/${org.slug}/requests`);
  await expect(mallory.getByText("Nothing to decide")).toBeVisible();
  await expect(orgTab(mallory, "Requests")).toHaveAccessibleName("Requests");
  await expect(mallory.getByRole("button", { name: /^(Approve|Deny) / })).toHaveCount(0);
  await mallory.getByRole("tab", { name: /^Yours/ }).click();
  const yours = mallory.getByRole("table", { name: "Your requests" });
  // Only what she submitted: a header row and her request.
  await expect(yours.getByRole("row")).toHaveCount(2);
  await expect(yours.getByRole("row", { name: new RegExp(team) })).toContainText("Request pending");
  await expect(yours.getByRole("button", { name: `Cancel ${request}` })).toBeVisible();
  // Her Teams have no other pending requests, so there's no section for them.
  await expect(mallory.getByRole("heading", { name: "Your Teams’ pending requests" })).toHaveCount(
    0,
  );
  expect(await axeViolations(mallory, "main")).toEqual([]);

  // Avery, an Organization admin, may decide it too.
  await page.goto(`/o/${org.slug}/requests`);
  await expect(orgTab(page, "Requests, 1 to decide")).toBeVisible();
  await expect(page.getByRole("button", { name: `Approve ${request}` })).toBeVisible();
  await page.getByRole("button", { name: `Show the message of ${request}` }).click();
  await expect(page.getByText("I run the payments batch.")).toBeVisible();
  expect(await axeViolations(page, "main")).toEqual([]);

  // On a phone, what a request asks stays in view beside its actions,
  // rather than under them, and the page doesn't scroll sideways.
  await page.setViewportSize({ width: 390, height: 844 });
  const row = page
    .getByRole("table", { name: "Requests to decide" })
    .getByRole("row", { name: /Mallory Spoofer/ });
  const approveButton = row.getByRole("button", { name: `Approve ${request}` });
  const summary = [
    row.getByText("Mallory Spoofer", { exact: true }),
    row.getByText("Membership request", { exact: true }),
    row.getByRole("link", { name: team }),
  ];
  await expect(approveButton).toBeInViewport({ ratio: 1 });
  const button = await approveButton.boundingBox();
  for (const part of summary) {
    await expect(part).toBeInViewport({ ratio: 1 });
    const box = await part.boundingBox();
    expect(box).not.toBeNull();
    expect(button).not.toBeNull();
    if (box && button) {
      // They don't overlap: the summary sits wholly above or beside the button.
      const apart =
        box.y + box.height <= button.y ||
        button.y + button.height <= box.y ||
        box.x + box.width <= button.x ||
        button.x + button.width <= box.x;
      expect(apart).toBe(true);
    }
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  expect(await axeViolations(page, "main")).toEqual([]);
  await page.setViewportSize({ width: 1280, height: 720 });

  // Dana, the Team owner, is told on the Team page, and approves it from
  // Requests.
  await dana.reload();
  await expect(orgTab(dana, "Requests, 1 to decide")).toBeVisible();
  await expect(dana.getByText("1 person is asking to join.")).toBeVisible();
  await dana.getByRole("link", { name: "Review them in Requests" }).click();
  await expect(dana).toHaveURL(/\/requests\?tab=decide&kind=membership&teamId=/);
  await expect(dana.getByRole("status").filter({ hasText: "request" })).toHaveText(
    `1 request · Membership requests · ${team}`,
  );
  await dana.getByRole("button", { name: `Approve ${request}` }).click();
  const approve = dana.getByRole("dialog", { name: `Approve ${request}?` });
  await expect(approve).toContainText("I run the payments batch.");
  await approve.getByRole("textbox", { name: "Reason (optional)" }).fill("Welcome aboard.");
  expect(await axeViolations(dana, '[role="dialog"]')).toEqual([]);
  await approve.getByRole("button", { name: "Approve" }).click();
  await expect(notifications(dana)).toContainText(`Approved: Mallory Spoofer joined ${team}.`);
  await expect(approve).toBeHidden();
  // Still filtered to her Team's Membership requests, where none is left.
  await expect(
    dana.getByRole("tabpanel", { name: /To decide/ }).getByText("No requests match these filters"),
  ).toBeVisible();
  await expect(orgTab(dana, "Requests")).toHaveAccessibleName("Requests");

  // Mallory is on the Team now, and her request is decided.
  await mallory.goto(`/o/${org.slug}/teams`);
  await expect(mallory.getByRole("row", { name: new RegExp(team) })).toContainText("Team member");
  await mallory.goto(`/o/${org.slug}/requests?tab=decided`);
  const decided = mallory.getByRole("table", { name: "Decided requests" });
  await expect(decided.getByRole("row", { name: new RegExp(team) })).toContainText(
    /Approved.*by Dana Invitee.*Welcome aboard\./,
  );

  await dana.context().close();
  await mallory.context().close();
});
