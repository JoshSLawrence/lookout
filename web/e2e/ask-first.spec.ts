import { randomUUID } from "node:crypto";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import {
  cellUnder,
  createOrganization,
  createTeam,
  csrf,
  fakeContoso,
  inviteDana,
  orgTab,
  pageReady,
  pickMember,
  signIn,
  unique,
} from "./helpers";

// Actions that used to happen at one press, and now ask first in a dialog
// (#388, D11): turning self-rotation on or off, on the three pages it's on,
// and changing someone's Team role or Organization role, which then says so
// in a toast. Each dialog is checked with axe in both themes, and at a
// phone's width.

const phone = { width: 390, height: 844 };
const desktop = { width: 1280, height: 900 };

/**
 * Opens a Team role change for who on the Team page: from the button
 * beside their name, or, when the members table is under 640px wide, from
 * their row's ⋯. Returns what opened it, where focus goes back to.
 */
async function openTeamRoleChange(page: Page, who: string, label: string) {
  const button = page.getByRole("button", { name: `${label}: ${who}` });
  const menu = page.getByRole("button", { name: `More actions for ${who}` });
  await expect(button.or(menu).first()).toBeVisible();
  if (await button.isVisible()) {
    await button.click();
    return button;
  }
  await menu.click();
  await page.getByRole("menuitem", { name: `${label}…` }).click();
  return menu;
}

/** Records the PUTs whose path ends with suffix, as they're sent. */
function recordPuts(page: Page, suffix: RegExp) {
  const sent: string[] = [];
  page.on("request", (request) => {
    if (request.method() === "PUT" && suffix.test(new URL(request.url()).pathname)) {
      sent.push(request.url());
    }
  });
  return sent;
}

/** Long enough for a request that was sent to have reached the page's listeners. */
const settle = (page: Page) => page.waitForTimeout(300);

/**
 * Refuses the next PUT whose URL matches url with a 409 saying message, a
 * moment after it's sent, so what has focus while it's out can be checked.
 */
async function refuseNextPut(page: Page, url: RegExp, message: string) {
  await page.route(
    url,
    async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      await new Promise((resolve) => setTimeout(resolve, 300));
      await route.fulfill({ status: 409, json: { code: "conflict", message } });
    },
    { times: 1 },
  );
}

/**
 * Presses verb, which the next PUT refuses: it keeps focus while the request
 * is out and after, and the dialog says why.
 */
async function expectFocusKeptOnFailure(page: Page, dialog: Locator, verb: Locator, url: RegExp) {
  const message = "Lookout couldn't do that just now. Try again.";
  await refuseNextPut(page, url, message);
  await verb.click();
  await expect(verb).toBeFocused();
  await expect(dialog.getByRole("alert")).toContainText(message);
  await expect(dialog).toBeVisible();
  await expect(verb).toBeFocused();
}

/** No axe violations in the open dialog, in either theme. */
async function expectAccessible(page: Page) {
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
}

/**
 * At a phone's width, the dialog fits the window, and its buttons can be
 * seen. It opens with an animation, which a loaded machine slows: so each
 * check retries until the dialog settles.
 */
async function expectFitsAPhone(dialog: Locator) {
  await expect(async () => {
    const box = await dialog.boundingBox();
    if (box === null) throw new Error("The dialog isn't on the page.");
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(phone.width);
  }).toPass(pageReady);
  for (const button of await dialog.getByRole("button").all()) {
    await expect(button).toBeInViewport(pageReady);
  }
}

test("self-rotation asks first, on the Mail connection, an Entra tenant and a Key Vault connection", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const org = unique("E2E Ask first");
  const api = `/api/v1/orgs/${org.slug}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const headers = await csrf(page);

  const tenantName = `Contoso ${org.suffix}`;
  const tenantId = randomUUID();
  const tenant = await page.request.post(`${api}/entra-tenants`, {
    headers,
    data: { tenantId, displayName: tenantName, ...fakeContoso },
  });
  expect(tenant.status()).toBe(201);
  const kv = await page.request.post(`${api}/key-vault-connections`, {
    headers,
    data: {
      displayName: "Vault writer",
      tenantId: randomUUID(),
      clientId: randomUUID(),
      clientSecret: "a-fake-secret",
    },
  });
  expect(kv.status()).toBe(201);
  const kvId = ((await kv.json()) as { id: string }).id;
  const mail = await page.request.put(`${api}/mail-connection`, {
    headers,
    data: {
      tenantId,
      clientId: randomUUID(),
      senderMailbox: `lookout-${org.suffix}@contoso.example`,
      clientSecret: "fake-mode-ignores-this-value",
    },
  });
  expect(mail.ok()).toBe(true);

  const sent = recordPuts(page, /\/self-rotation$/);
  const places = [
    { page: "the Mail connection", path: `/o/${org.slug}/email`, label: "the Mail connection" },
    {
      page: "an Entra tenant",
      path: `/o/${org.slug}/entra-tenants/${tenantId}`,
      label: `the Entra connection of ${tenantName}`,
    },
    {
      page: "a Key Vault connection",
      path: `/o/${org.slug}/key-vaults/connections/${kvId}`,
      label: "the Key Vault connection Vault writer",
    },
  ];

  for (const place of places) {
    await test.step(`on ${place.page}, turning it off and on asks first`, async () => {
      await page.setViewportSize(desktop);
      await page.goto(place.path);
      const off = page.getByRole("button", {
        name: `Turn off self-rotation of ${place.label}`,
      });
      const on = page.getByRole("button", { name: `Turn on self-rotation of ${place.label}` });

      // Off: the way out keeps it on, and sends nothing.
      await off.click();
      const turnOff = page.getByRole("dialog", { name: "Turn off self-rotation?" });
      await expect(turnOff).toContainText(
        "email Organization admins Expiry warnings before it expires instead",
      );
      await expectAccessible(page);
      await turnOff.getByRole("button", { name: "Keep self-rotation on" }).click();
      await expect(turnOff).toBeHidden();
      await expect(off).toBeFocused();
      await settle(page);
      expect(sent).toEqual([]);

      // A refusal leaves focus on the verb, and the dialog open to say why.
      await off.click();
      await expectFocusKeptOnFailure(
        page,
        turnOff,
        turnOff.getByRole("button", { name: "Turn off self-rotation" }),
        /\/self-rotation$/,
      );
      await turnOff.getByRole("button", { name: "Keep self-rotation on" }).click();
      await expect(turnOff).toBeHidden();
      await settle(page);
      expect(sent).toHaveLength(1);
      sent.length = 0;

      // At a phone's width too.
      await page.setViewportSize(phone);
      await off.click();
      await expectFitsAPhone(turnOff);
      await turnOff.getByRole("button", { name: "Turn off self-rotation" }).click();
      await expect(turnOff).toBeHidden();
      await expect(on).toBeFocused();
      await settle(page);
      expect(sent).toHaveLength(1);

      // On, which asks the same way.
      await on.click();
      const turnOn = page.getByRole("dialog", { name: "Turn on self-rotation?" });
      await expect(turnOn).toContainText(
        `Lookout itself will replace the client secret of ${place.label} before it expires`,
      );
      await expectFitsAPhone(turnOn);
      await page.setViewportSize(desktop);
      await expectAccessible(page);
      await turnOn.getByRole("button", { name: "Turn on self-rotation" }).click();
      await expect(turnOn).toBeHidden();
      await expect(off).toBeFocused();
      await settle(page);
      expect(sent).toHaveLength(2);
      sent.length = 0;
    });
  }

  await test.step("a connection's problem shows in the dialog", async () => {
    const problem = "Add the Entra connection as an owner of this app registration.";
    const path = `${api}/key-vault-connections/${kvId}`;
    // What Lookout says once it finds it can't rotate it, which takes hours.
    await page.route(`**${path}`, async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const response = await route.fetch();
      const body = (await response.json()) as { selfRotation: Record<string, unknown> };
      body.selfRotation = { ...body.selfRotation, status: "blocked", problem };
      await route.fulfill({ response, json: body });
    });
    await page.goto(`/o/${org.slug}/key-vaults/connections/${kvId}`);
    await page
      .getByRole("button", {
        name: "Turn off self-rotation of the Key Vault connection Vault writer",
      })
      .click();
    const dialog = page.getByRole("dialog", { name: "Turn off self-rotation?" });
    await expect(dialog.getByText(problem)).toBeVisible();
    await expectAccessible(page);
    await dialog.getByRole("button", { name: "Keep self-rotation on" }).click();
    await expect(dialog).toBeHidden();
    await page.unroute(`**${path}`);
    await settle(page);
    expect(sent).toEqual([]);
  });
});

test("a Team role change and an Organization role change ask first, and say they're done", async ({
  page,
  browser,
}) => {
  test.setTimeout(150_000);
  const org = unique("E2E Ask first roles");
  const team = `Payments ${org.suffix}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  const teamPath = await createTeam(page, team);
  await page.getByRole("button", { name: "Add a member" }).click();
  await pickMember(page, "Organization member", "dana", "Dana Invitee");
  await page.getByRole("button", { name: "Add to Team" }).click();
  // Her Team role: its own column, or the line under her name when the
  // table is under 640px wide.
  const role = page.getByRole("row", { name: /Dana Invitee/ }).getByText(/^Team (owner|member)$/);
  await expect(role).toHaveText("Team member");
  const toasts = page.getByRole("region", { name: "Notifications" });

  await test.step("making Dana a Team owner asks first, then says it's done", async () => {
    const sent = recordPuts(page, /\/teams\/[^/]+\/members\/[^/]+\/role$/);
    await page.setViewportSize(desktop);
    const promote = await openTeamRoleChange(page, "Dana Invitee", "Make Team owner");
    const dialog = page.getByRole("dialog", {
      name: `Make Dana Invitee a Team owner of ${team}?`,
    });
    await expect(dialog).toContainText("claim and release app registrations");
    await expectAccessible(page);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toBeHidden();
    await expect(promote).toBeFocused();
    await settle(page);
    expect(sent).toEqual([]);
    await expect(role).toHaveText("Team member");

    await openTeamRoleChange(page, "Dana Invitee", "Make Team owner");
    await expectFocusKeptOnFailure(
      page,
      dialog,
      dialog.getByRole("button", { name: "Make Dana Invitee a Team owner" }),
      /\/teams\/[^/]+\/members\/[^/]+\/role$/,
    );
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toBeHidden();
    await settle(page);
    expect(sent).toHaveLength(1);
    sent.length = 0;

    // On a phone, from her row's ⋯.
    await page.setViewportSize(phone);
    await openTeamRoleChange(page, "Dana Invitee", "Make Team owner");
    await expectFitsAPhone(dialog);
    await dialog.getByRole("button", { name: "Make Dana Invitee a Team owner" }).click();
    await expect(dialog).toBeHidden();
    await expect(toasts).toContainText(`Made Dana Invitee a Team owner of the ${team} Team.`);
    await expect(role).toHaveText("Team owner");
    await settle(page);
    expect(sent).toHaveLength(1);
  });

  await test.step("making her a Team member again asks first, then says it's done", async () => {
    const sent = recordPuts(page, /\/teams\/[^/]+\/members\/[^/]+\/role$/);
    await openTeamRoleChange(page, "Dana Invitee", "Make Team member");
    const dialog = page.getByRole("dialog", {
      name: `Make Dana Invitee a Team member of ${team}?`,
    });
    await expectFitsAPhone(dialog);
    await page.setViewportSize(desktop);
    await expectAccessible(page);
    await dialog.getByRole("button", { name: "Make Dana Invitee a Team member" }).click();
    await expect(dialog).toBeHidden();
    await expect(toasts).toContainText(`Made Dana Invitee a Team member of the ${team} Team.`);
    await expect(role).toHaveText("Team member");
    await settle(page);
    expect(sent).toHaveLength(1);
  });

  await test.step("a refusal that leaves it asking who takes over moves focus to the search", async () => {
    // The page says Dana and Avery are both Team owners; in another tab,
    // Dana becomes a Team member, so Avery is the last one.
    const teamId = teamPath.split("/").at(-1) ?? "";
    const api = `/api/v1/orgs/${org.slug}/teams/${teamId}/members`;
    const members = (await (await page.request.get(api)).json()) as {
      members: { account: { id: string; displayName: string } }[];
    };
    const danaId = members.members.find((m) => m.account.displayName === "Dana Invitee")?.account
      .id;
    const setDana = async (role: "owner" | "member") => {
      const res = await page.request.put(`${api}/${danaId ?? ""}/role`, {
        headers: await csrf(page),
        data: { role },
      });
      expect(res.ok()).toBe(true);
    };
    await setDana("owner");
    await page.reload();
    await expect(role).toHaveText("Team owner");
    await setDana("member");

    await openTeamRoleChange(page, "Avery Operator", "Make Team member");
    const dialog = page.getByRole("dialog", { name: `Make yourself a Team member of ${team}?` });
    await expect(dialog.getByRole("combobox")).toHaveCount(0);
    const verb = dialog.getByRole("button", { name: "Make yourself a Team member" });
    await verb.click();
    await expect(dialog.getByRole("alert")).toContainText(
      "Every Team keeps at least one Team owner.",
    );
    // The Team was reloaded, so it asks who takes over, and the verb, which
    // had focus, is disabled until someone is picked.
    const search = dialog.getByRole("combobox", { name: "Replacement Team owner" });
    await expect(search).toBeFocused();
    await expect(verb).toBeDisabled();
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toBeHidden();
    await expect(role).toHaveText("Team member");
  });

  await test.step("making Dana an Organization admin asks first, then says it's done", async () => {
    const sent = recordPuts(page, /\/orgs\/[^/]+\/members\/[^/]+\/role$/);
    await orgTab(page, "Members").click();
    const orgRole = cellUnder(page.getByRole("row", { name: /Dana Invitee/ }), "Role");
    await expect(orgRole).toHaveText("Member");
    const promote = page.getByRole("button", { name: "Make Organization admin: Dana Invitee" });
    await promote.click();
    const dialog = page.getByRole("dialog", { name: "Make Dana Invitee an Organization admin?" });
    await expect(dialog).toContainText("act as a Team owner of any of its Teams");
    await expectAccessible(page);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(promote).toBeFocused();
    await settle(page);
    expect(sent).toEqual([]);

    await promote.click();
    await expectFocusKeptOnFailure(
      page,
      dialog,
      dialog.getByRole("button", { name: "Make Dana Invitee an Organization admin" }),
      /\/orgs\/[^/]+\/members\/[^/]+\/role$/,
    );
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toBeHidden();
    await settle(page);
    expect(sent).toHaveLength(1);
    sent.length = 0;

    // On a phone, the row keeps only its ⋯, which has the role change too,
    // and the role goes under the name.
    await page.setViewportSize(phone);
    const more = page.getByRole("button", { name: "More actions for Dana Invitee" });
    await more.click();
    await page.getByRole("menuitem", { name: "Make Organization admin…" }).click();
    await expectFitsAPhone(dialog);
    await dialog.getByRole("button", { name: "Make Dana Invitee an Organization admin" }).click();
    await expect(dialog).toBeHidden();
    await expect(toasts).toContainText("Made Dana Invitee an Organization admin.");
    await expect(page.getByRole("row", { name: /Dana Invitee/ })).toContainText(
      "Organization admin · Last sign-in",
    );
    await settle(page);
    expect(sent).toHaveLength(1);
  });

  await test.step("making her a member again asks first, then says it's done", async () => {
    const sent = recordPuts(page, /\/orgs\/[^/]+\/members\/[^/]+\/role$/);
    await page.getByRole("button", { name: "More actions for Dana Invitee" }).click();
    await page.getByRole("menuitem", { name: "Make member…" }).click();
    const dialog = page.getByRole("dialog", { name: "Make Dana Invitee a member?" });
    await expectFitsAPhone(dialog);
    await page.setViewportSize(desktop);
    await expectAccessible(page);
    await dialog.getByRole("button", { name: "Make Dana Invitee a member" }).click();
    await expect(dialog).toBeHidden();
    await expect(toasts).toContainText("Dana Invitee is no longer an Organization admin.");
    await expect(cellUnder(page.getByRole("row", { name: /Dana Invitee/ }), "Role")).toHaveText(
      "Member",
    );
    await settle(page);
    expect(sent).toHaveLength(1);
  });
});
