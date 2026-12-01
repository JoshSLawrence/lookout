import { expect, test, type Page } from "@playwright/test";

import {
  createOrganization,
  openAccountPage,
  openInvitations,
  orgTab,
  signIn,
  unique,
} from "./helpers";

// The fake Fabrikam tenant itself, not a copy: a direct claim compares the
// Account's home Entra tenant with the app registration's, and Dana's home
// tenant is fake Fabrikam, where she's an Entra owner of Fabrikam Website
// and not of Fabrikam Orders. An Entra tenant belongs to one Organization
// at a time, so this test frees it first, from any earlier run's
// Organization, and removes it again at the end. (Dana, not Blake: other
// tests rely on Blake belonging to no Organization.)
const fakeFabrikam = {
  tenantId: "2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f",
  clientId: "6c1d2e3f-4051-4b62-9c73-d8e9f0a1b2c3",
  clientSecret: "fake-fabrikam-connection-secret",
};

// Both tests register fake Fabrikam itself, which only one Organization
// can have at a time: they run one after the other.
test.describe.configure({ mode: "default" });

interface Me {
  csrfToken: string;
  organizations: { slug: string; role: string }[];
}

/**
 * Removes the fake Fabrikam tenant from every Organization of Avery's that
 * has it, through the API with page's session.
 */
async function freeFakeFabrikam(page: Page) {
  const me = (await (await page.request.get("/api/v1/me")).json()) as Me;
  for (const org of me.organizations.filter((o) => o.role === "admin")) {
    const res = await page.request.get(
      `/api/v1/orgs/${org.slug}/entra-tenants/${fakeFabrikam.tenantId}`,
    );
    if (!res.ok()) continue;
    const { displayName } = (await res.json()) as { displayName: string };
    const removed = await page.request.delete(
      `/api/v1/orgs/${org.slug}/entra-tenants/${fakeFabrikam.tenantId}?confirm=${encodeURIComponent(displayName)}`,
      { headers: { "X-Lookout-CSRF": me.csrfToken } },
    );
    expect(removed.status()).toBe(204);
  }
}

/** The row of the master list for the app registration called name. */
function appRow(page: Page, name: string) {
  return page.getByRole("row", { name: new RegExp(name) });
}

/** Where the toasts that confirm an action appear. */
function notifications(page: Page) {
  return page.getByRole("region", { name: "Notifications" });
}

test("claim as an Entra owner, request and approve a claim, and release", async ({
  page,
  browser,
}) => {
  test.setTimeout(90_000);
  const org = unique("E2E Claims");
  const team = `Payments ${org.slug.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await freeFakeFabrikam(page);
  await createOrganization(page, org);

  try {
    // Avery registers fake Fabrikam, which the worker syncs.
    await orgTab(page, "Entra tenants").click();
    await page.getByRole("button", { name: "Register an Entra tenant" }).click();
    const form = page.getByRole("form", { name: "Register an Entra tenant" });
    await form.getByLabel("Tenant ID").fill(fakeFabrikam.tenantId);
    await form.getByLabel("Display name").fill(`Fabrikam ${org.slug}`);
    await form.getByLabel("Client ID").fill(fakeFabrikam.clientId);
    await form.getByLabel("Client secret").fill(fakeFabrikam.clientSecret);
    await form.getByRole("button", { name: "Register" }).click();
    await orgTab(page, "App registrations").click();
    await expect(async () => {
      await page.reload();
      await expect(page.getByRole("status")).toHaveText("3 app registrations", {
        timeout: 2_000,
      });
    }).toPass({ timeout: 45_000 });

    // She invites Dana, who joins and creates a Team, so she's its Team
    // owner.
    await openInvitations(page);
    await page.getByRole("button", { name: "Invite", exact: true }).click();
    await page.getByRole("textbox", { name: "Email address" }).fill("dana@fabrikam.example");
    await page.getByRole("button", { name: "Send Invitation" }).click();
    await expect(page.getByRole("row", { name: /dana@fabrikam\.example/ })).toContainText(
      "Pending",
    );
    const danaContext = await browser.newContext();
    const dana = await danaContext.newPage();
    await signIn(dana, /Dana Invitee/);
    await openAccountPage(dana);
    await dana.getByRole("button", { name: `Accept the Invitation to ${org.name}` }).click();
    await expect(dana).toHaveURL(new RegExp(`/o/${org.slug}$`));
    await orgTab(dana, "Teams").click();
    await dana.getByRole("button", { name: "Create a Team" }).click();
    await dana.getByRole("textbox", { name: "Team name" }).fill(team);
    await dana.getByRole("button", { name: "Create Team" }).click();
    await expect(dana.getByRole("heading", { name: team })).toBeVisible();

    // Dana is an Entra owner of Website, so she claims it directly.
    await orgTab(dana, "App registrations").click();
    const website = appRow(dana, "Fabrikam Website");
    await website.getByRole("button", { name: "Claim Fabrikam Website" }).click();
    const claimWebsite = dana.getByRole("dialog", {
      name: "Claim the app registration Fabrikam Website",
    });
    // She types her Team's name rather than choosing it from the list, so
    // the verb is disabled until it's chosen. One click on it claims
    // (#352): the click moves focus out of the input, whose blur chooses
    // the Team, enabling the verb before the click lands.
    const teamInput = claimWebsite.getByRole("combobox", { name: "Team" });
    await teamInput.clear();
    await teamInput.fill(team);
    await expect(claimWebsite.getByRole("option", { name: team })).toBeVisible();
    // Escape closes the list, which would cover the verb, and keeps the text.
    await teamInput.press("Escape");
    await expect(claimWebsite.getByRole("listbox")).toBeHidden();
    const claim = claimWebsite.getByRole("button", { name: "Claim for this Team" });
    await expect(claim).toBeDisabled();
    // A person's click, which doesn't wait for the button to be enabled.
    await claim.click({ force: true });
    await expect(notifications(dana)).toContainText(
      `Claimed Fabrikam Website for the ${team} Team directly, as one of its Entra owners.`,
    );
    await expect(claimWebsite).toBeHidden();
    await expect(website.getByRole("link", { name: team })).toBeVisible();

    // She isn't one of Orders', so she requests it instead.
    const orders = appRow(dana, "Fabrikam Orders");
    await orders.getByRole("button", { name: "Claim Fabrikam Orders" }).click();
    const claimOrders = dana.getByRole("dialog", {
      name: "Claim the app registration Fabrikam Orders",
    });
    await claimOrders.getByRole("button", { name: "Claim for this Team" }).click();
    await expect(
      claimOrders.getByText(/one of this app registration's Entra owners/),
    ).toBeVisible();
    await claimOrders.getByRole("button", { name: "Request it instead" }).click();
    const requestOrders = dana.getByRole("dialog", {
      name: "Request the app registration Fabrikam Orders",
    });
    await requestOrders
      .getByRole("textbox", { name: "Justification" })
      .fill("Payments runs the order export.");
    await requestOrders.getByRole("button", { name: "Send request" }).click();
    await expect(notifications(dana)).toContainText(
      `Requested Fabrikam Orders for the ${team} Team.`,
    );
    await expect(requestOrders).toBeHidden();

    // Avery sees it waiting, and approves it.
    await page.reload();
    await expect(orgTab(page, "Requests, 1 to decide")).toBeVisible();
    await orgTab(page, "Requests").click();
    await page
      .getByRole("button", { name: `Approve the ${team} Team’s request for Fabrikam Orders` })
      .click();
    const approve = page.getByRole("dialog", {
      name: `Approve the ${team} Team’s request for Fabrikam Orders?`,
    });
    await expect(approve).toContainText("Payments runs the order export.");
    await approve.getByRole("textbox", { name: "Reason (optional)" }).fill("Payments owns it.");
    await approve.getByRole("button", { name: "Approve" }).click();
    await expect(notifications(page)).toContainText(
      `Approved: the ${team} Team claims Fabrikam Orders.`,
    );
    await expect(page.getByText("Nothing to decide")).toBeVisible();
    await page.getByRole("tab", { name: /^Decided/ }).click();
    await expect(page.getByRole("row", { name: /Fabrikam Orders/ })).toContainText("Approved");

    // Dana's Team now claims both.
    await dana.getByRole("link", { name: team }).first().click();
    await dana.getByRole("tab", { name: "App registrations" }).click();
    await expect(dana.getByRole("status")).toHaveText("2 app registrations");
    await expect(dana.getByRole("link", { name: "Open in the master list" })).toHaveAttribute(
      "href",
      new RegExp(`/o/${org.slug}/app-registrations\\?teamId=[0-9a-f-]{36}$`),
    );
    await expect(appRow(dana, "Fabrikam Orders")).toBeVisible();

    // She releases Website, after confirming.
    await dana.getByRole("link", { name: "Fabrikam Website", exact: true }).click();
    await dana.getByRole("button", { name: "Release Fabrikam Website" }).click();
    const release = dana.getByRole("dialog", {
      name: "Release the app registration Fabrikam Website",
    });
    await expect(release).toContainText("It has no Rotation bindings, so releasing deletes none.");
    await release.getByRole("button", { name: "Release" }).click();
    await expect(notifications(dana)).toContainText(
      `Released Fabrikam Website from the ${team} Team.`,
    );
    await expect(dana.getByRole("main").locator("header")).toContainText(" · Unclaimed");
    await danaContext.close();

    // Every step is audited.
    await orgTab(page, "Audit log").click();
    for (const entry of [
      /Claimed Fabrikam Website for .*, as one of its Entra owners/,
      /Requested Fabrikam Orders for/,
      /Approved .*’s claim request for Fabrikam Orders/,
      /Released Fabrikam Website from/,
    ]) {
      await expect(page.getByRole("row").filter({ hasText: entry })).toBeVisible();
    }
  } finally {
    await freeFakeFabrikam(page);
  }
});

// A Team owner's bulk Claim (bulk-actions.md slice 4): checked against the
// Entra owners Lookout's last sync mirrored, with no call to Entra. Dana is
// an Entra owner of Fabrikam Website and not of Fabrikam Orders, so Website
// is claimed, Orders skipped with the reason, and the result line's
// "Request it…" requests it in bulk (slice 5).
test("a Team owner claims in bulk the rows the last sync has them owning, and requests the rest", async ({
  page,
  browser,
}) => {
  test.setTimeout(90_000);
  const org = unique("E2E Bulk Claims");
  const team = `Payments ${org.slug.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await freeFakeFabrikam(page);
  await createOrganization(page, org);

  try {
    await orgTab(page, "Entra tenants").click();
    await page.getByRole("button", { name: "Register an Entra tenant" }).click();
    const form = page.getByRole("form", { name: "Register an Entra tenant" });
    await form.getByLabel("Tenant ID").fill(fakeFabrikam.tenantId);
    await form.getByLabel("Display name").fill(`Fabrikam ${org.slug}`);
    await form.getByLabel("Client ID").fill(fakeFabrikam.clientId);
    await form.getByLabel("Client secret").fill(fakeFabrikam.clientSecret);
    await form.getByRole("button", { name: "Register" }).click();
    await orgTab(page, "App registrations").click();
    await expect(async () => {
      await page.reload();
      await expect(page.getByRole("status")).toHaveText("3 app registrations", {
        timeout: 2_000,
      });
    }).toPass({ timeout: 45_000 });

    await openInvitations(page);
    await page.getByRole("button", { name: "Invite", exact: true }).click();
    await page.getByRole("textbox", { name: "Email address" }).fill("dana@fabrikam.example");
    await page.getByRole("button", { name: "Send Invitation" }).click();
    await expect(page.getByRole("row", { name: /dana@fabrikam\.example/ })).toContainText(
      "Pending",
    );
    const danaContext = await browser.newContext();
    const dana = await danaContext.newPage();
    await signIn(dana, /Dana Invitee/);
    await openAccountPage(dana);
    await dana.getByRole("button", { name: `Accept the Invitation to ${org.name}` }).click();
    await expect(dana).toHaveURL(new RegExp(`/o/${org.slug}$`));
    await orgTab(dana, "Teams").click();
    await dana.getByRole("button", { name: "Create a Team" }).click();
    await dana.getByRole("textbox", { name: "Team name" }).fill(team);
    await dana.getByRole("button", { name: "Create Team" }).click();
    await expect(dana.getByRole("heading", { name: team })).toBeVisible();

    // She ticks every row, and claims.
    await orgTab(dana, "App registrations").click();
    await dana.getByRole("checkbox", { name: "Select all 3 shown" }).check();
    const bar = dana.getByRole("toolbar", { name: "Actions for the selected app registrations" });
    await bar.getByRole("button", { name: "Claim 2 of 3…" }).click();
    const claim = dana.getByRole("dialog", { name: "Claim 1 app registration" });
    await expect(claim).toContainText(
      /Lookout’s last sync, .* ago, has you as an Entra owner of this one, so it’s claimed for the Team directly\. You can request the others afterwards\./,
    );
    await expect(claim).toContainText("2 of the 3 selected are skipped");
    await expect(claim).toContainText(
      "You aren't one of its Entra owners, as of the last sync. Request it instead.",
    );
    // She chooses the Team; one row asks for nothing typed, as one Claim.
    const teamInput = claim.getByRole("combobox", { name: "Team" });
    await expect(teamInput).toHaveValue("");
    await teamInput.fill(team);
    await claim.getByRole("option", { name: team }).click();
    await expect(claim.getByRole("textbox", { name: /to confirm/ })).toHaveCount(0);
    await claim.getByRole("button", { name: `Claim 1 app registration for ${team}` }).click();
    await expect(claim).toBeHidden();

    await expect(
      dana.locator("b", { hasText: `Claimed 1 app registration for the ${team} Team.` }),
    ).toBeVisible({ timeout: 30_000 });
    await expect(dana.getByRole("main")).toContainText(
      "1 was skipped: you aren’t one of its Entra owners.",
    );
    await expect(appRow(dana, "Fabrikam Website").getByRole("link", { name: team })).toBeVisible();

    // Request it… requests the row skipped for ownership in bulk, for the
    // Claim's Team: one row, so nothing is typed, as for one Request.
    await dana.getByRole("button", { name: "Request it…" }).click();
    const request = dana.getByRole("dialog", { name: "Request 1 app registration" });
    await expect(request).toContainText(
      "Organization admins get an email about it once it’s done, and decide it.",
    );
    await expect(request.getByRole("combobox", { name: "Team" })).toHaveValue(team);
    await expect(request.getByRole("textbox", { name: /to confirm/ })).toHaveCount(0);
    await request
      .getByRole("textbox", { name: "Justification" })
      .fill("Payments runs the order export.");
    await request.getByRole("button", { name: "Request 1 app registration" }).click();
    await expect(request).toBeHidden();
    await expect(
      dana.locator("b", { hasText: `Requested 1 app registration for the ${team} Team.` }),
    ).toBeVisible({ timeout: 30_000 });
    await danaContext.close();

    // The claim's entry says the mirror was the check.
    await orgTab(page, "Audit log").click();
    await expect(
      page
        .getByRole("row")
        .filter({ hasText: /Claimed Fabrikam Website for .*, as one of its Entra owners/ }),
    ).toBeVisible();
    await expect(
      page
        .getByRole("row")
        .filter({ hasText: /Started claiming 1 app registration for the .* Team, skipping 2/ }),
    ).toBeVisible();
    await expect(
      page
        .getByRole("row")
        .filter({ hasText: /Started requesting 1 app registration for the .* Team/ }),
    ).toBeVisible();
  } finally {
    await freeFakeFabrikam(page);
  }
});
