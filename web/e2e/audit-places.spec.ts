import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInBothThemes } from "./axe";
import {
  allowUnregisteredVaults,
  createOrganization,
  csrf,
  fakeContoso,
  inviteDana,
  signIn,
  unique,
} from "./helpers";
import { expectStacked } from "./stacked";

// Audit entries link what they name to the place in the portal that shows
// it, where the reader may open it, and the Who column links to the member
// (#294, slice 6). Set up through the API, then read in the audit log and
// two Activities.

interface AppRegistrations {
  appRegistrations: {
    id: string;
    displayName: string;
    clientSecrets: { id: string; keyId: string; displayName: string | null }[];
  }[];
}

/**
 * Signs Avery in to a new Organization with two Teams, Payments, with Dana
 * as a Team member, and Billing, and a synced copy of fake Contoso. Billing
 * claimed HR Portal, bound it with its own rotation threshold, and Locked
 * its own, clearing it, before HR Portal went to Payments. Payments changed
 * its defaults; Avery wrote a Note on a client secret of Payroll API, and
 * asked for Build Pipeline for Payments, and denied it. It returns Dana's
 * page, signed in.
 */
async function setUp(page: Page, browser: Parameters<typeof inviteDana>[1]) {
  const org = unique("E2E Audit places");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await allowUnregisteredVaults(page, org.slug);
  await inviteDana(page, browser, org);
  const api = `/api/v1/orgs/${org.slug}`;
  const headers = await csrf(page);
  const created = async (path: string, data: unknown, status = 201) => {
    const res = await page.request.post(`${api}${path}`, { headers, data });
    expect(res.status(), path).toBe(status);
    return (await res.json()) as { id: string };
  };
  const put = async (path: string, data: unknown) => {
    const res = await page.request.put(`${api}${path}`, { headers, data });
    expect(res.status(), path).toBe(200);
  };

  const payments = (await created("/teams", { name: "Payments" })).id;
  const billing = (await created("/teams", { name: "Billing" })).id;
  const members = (await (await page.request.get(`${api}/members`)).json()) as {
    members: { account: { id: string; displayName: string } }[];
  };
  const dana = members.members.find((m) => m.account.displayName === "Dana Invitee")?.account.id;
  if (dana === undefined) throw new Error("Dana isn't a member");
  await created(`/teams/${payments}/members`, { accountId: dana, role: "member" });

  await created("/entra-tenants", {
    tenantId: randomUUID(),
    displayName: "Contoso",
    ...fakeContoso,
  });
  const list = async () =>
    ((await (await page.request.get(`${api}/app-registrations`)).json()) as AppRegistrations)
      .appRegistrations;
  await expect.poll(async () => (await list()).length, { timeout: 45_000 }).toBe(6);
  const apps = await list();
  const find = (name: string) => {
    const a = apps.find((x) => x.displayName === name);
    if (!a?.clientSecrets[0]) throw new Error(`Fake Contoso has no ${name} with a client secret`);
    return { ...a, secret: a.clientSecrets[0] };
  };
  const hr = find("Contoso HR Portal");
  const payroll = find("Contoso Payroll API");
  const pipeline = find("Contoso Build Pipeline");

  // Billing's Lock clears HR Portal's binding's own rotation threshold.
  await created(`/app-registrations/${hr.id}/claim`, { teamId: billing }, 200);
  await created(`/app-registrations/${hr.id}/bindings`, {
    clientSecretId: hr.secret.id,
    vaultUri: `https://kv-p-${org.suffix}`.slice(0, 32).replace(/-+$/, "") + ".vault.azure.net/",
    keyVaultSecretName: "contoso-hr-portal",
    adoptCurrentValue: true,
    overrides: { rotationThresholdDays: 25 },
  });
  await put(`/teams/${billing}/rotation-defaults`, {
    own: { rotationThresholdDays: 21 },
    locked: {
      lifetimeDays: false,
      rotationThresholdDays: true,
      headsUpOffsetDays: false,
      deletionWarningOffsetDays: false,
      gracePeriodDays: false,
    },
    version: 0,
  });
  await created(`/app-registrations/${hr.id}/release`, {}, 200);
  await created(`/app-registrations/${hr.id}/claim`, { teamId: payments }, 200);

  await put(`/teams/${payments}/rotation-defaults`, {
    own: { rotationThresholdDays: 20 },
    version: 0,
  });
  await put(`/app-registrations/${payroll.id}/client-secrets/${payroll.secret.id}/note`, {
    body: "Rotated by hand each quarter",
    version: 0,
  });

  // Avery asks for Build Pipeline for Payments, whose Team owner she is,
  // and, as an Organization admin, denies it.
  const request = await created(`/app-registrations/${pipeline.id}/claim-requests`, {
    teamId: payments,
    justification: "We deploy with it",
  });
  await created(`/claim-requests/${request.id}/deny`, {}, 200);

  const danaPage = await (await browser.newContext()).newPage();
  await signIn(danaPage, /Dana Invitee/);

  const o = `/o/${org.slug}`;
  return { org, o, payments, billing, hr, payroll, pipeline, dana: danaPage };
}

test("audit entries open the places that show what they name, and who wrote them", async ({
  page,
  browser,
}) => {
  test.setTimeout(120_000);
  const p = await setUp(page, browser);
  const audit = `${p.o}/audit`;
  const row = (text: RegExp) => page.getByRole("row").filter({ hasText: text });
  const secretName = p.payroll.secret.displayName ?? p.payroll.secret.keyId;

  await test.step("an Organization admin's audit log links them, with no violations in either theme", async () => {
    await page.goto(audit);
    await expect(row(/Edited the Note on the client secret/)).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);
  });

  await test.step("a client secret opens its app registration's Client secrets tab", async () => {
    await row(/Edited the Note on the client secret/)
      .getByRole("link", { name: `${secretName}, client secret` })
      .click();
    await expect(page).toHaveURL(
      new RegExp(`/app-registrations/${p.payroll.id}\\?tab=client-secrets`),
    );
    await expect(page.getByRole("tab", { name: /^Client secrets/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // Its row is marked, and the link's instruction leaves the URL.
    await expect(page.locator('tr[aria-current="true"]')).toContainText(p.payroll.secret.keyId);
    await expect(page).toHaveURL(
      new RegExp(`/app-registrations/${p.payroll.id}\\?tab=client-secrets$`),
    );
    // It opened an entry of its own: Back is the audit log.
    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`${audit}$`));
  });

  await test.step("a Team's defaults open its Defaults tab", async () => {
    await row(/Changed the Payments Team’s defaults/)
      .getByRole("link", { name: "defaults, Payments" })
      .click();
    await expect(page).toHaveURL(new RegExp(`/teams/${p.payments}\\?tab=defaults$`));
    await expect(page.getByRole("tab", { name: "Defaults" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await page.goBack();
  });

  await test.step("a decided claim request opens the Decided tab, filtered to its kind and Team", async () => {
    await row(/Denied Payments’s claim request for Contoso Build Pipeline/)
      .getByRole("link", { name: "claim request, Payments, Contoso Build Pipeline" })
      .click();
    await expect(page).toHaveURL(
      new RegExp(`/requests\\?tab=decided&kind=claim&teamId=${p.payments}$`),
    );
    await expect(page.getByRole("row").filter({ hasText: "Contoso Build Pipeline" })).toBeVisible();
    await page.goBack();
  });

  await test.step("Who opens the member's page", async () => {
    await row(/Changed the Payments Team’s defaults/)
      .getByRole("link", { name: "Avery Operator, member" })
      .click();
    await expect(page.getByRole("heading", { level: 1, name: "Avery Operator" })).toBeVisible();
    await page.goBack();
  });

  await test.step("a row with three links and Who fits a phone", async () => {
    const locked = row(
      /Locking the Billing Team’s defaults cleared overrides on Contoso HR Portal/,
    );
    for (const width of [320, 390]) {
      await page.setViewportSize({ width, height: 720 });
      await expect(locked.getByRole("link")).toHaveText([
        "Avery Operator",
        "Billing",
        "defaults",
        "Contoso HR Portal",
      ]);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      await expectStacked(
        page,
        page.getByRole("table", { name: "Audit log" }),
        locked,
        "Audit log",
      );
    }
    await page.setViewportSize({ width: 1280, height: 720 });
  });

  const dana = p.dana;
  await test.step("a Team member's Activity links their own Team's defaults", async () => {
    await dana.goto(`${p.o}/teams/${p.payments}?tab=activity`);
    const changed = dana
      .getByRole("table", { name: "Activity of Payments" })
      .getByRole("row")
      .filter({ hasText: /Changed the Payments Team’s defaults/ });
    // The Team is this page's own; its Defaults are another tab of it. Who
    // is plain: a member's page is Organization admins'.
    await expect(changed.getByRole("link")).toHaveText(["defaults"]);
    expect(await axeInBothThemes(dana)).toEqual([]);
    await changed.getByRole("link", { name: "defaults, Payments" }).click();
    await expect(dana.getByRole("tab", { name: "Defaults" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // Back is the Activity, as it was.
    await dana.goBack();
    await expect(dana.getByRole("tab", { name: "Activity" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  await test.step("and not another Team's, which aren't its to see", async () => {
    await dana.goto(`${p.o}/app-registrations/${p.hr.id}?tab=activity`);
    const locked = dana
      .getByRole("tabpanel", { name: "Activity" })
      .getByRole("row")
      .filter({ hasText: /Locking the Billing Team’s defaults cleared overrides/ });
    await expect(locked).toBeVisible();
    // Billing's page is any member's; its Defaults are its Team members'.
    await expect(locked.getByRole("link")).toHaveText(["Billing"]);
  });
  await dana.context().close();
});
