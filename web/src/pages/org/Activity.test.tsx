import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";

import type { AppRegistration, AppRegistrationDetail, AuditEntry, Team } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { builtinDefaults } from "../../rotationPolicy";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const blake = {
  id: "99999999-0000-4000-8000-000000000009",
  displayName: "Blake Member",
  email: "blake@contoso.example",
  username: "blake@contoso.example",
};

const payments: Team = {
  id: "7e7e7e7e-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-01T00:00:00Z",
  memberCount: 2,
  owners: [{ id: blake.id, displayName: blake.displayName }],
  myRole: "member",
  canManage: false,
  myMembershipRequest: null,
};

const app: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "Payroll API",
  createdInEntraAt: null,
  ownerObjectIds: [],
  isEntraConnection: false,
  isMailConnection: false,
  isKeyVaultConnection: false,
  selfRotation: null,
  lookoutIsOwner: false,
  writeAccess: true,
  teamId: payments.id,
  teamName: payments.name,
  claimedAt: "2026-11-10T00:00:00Z",
  managed: true,
  management: "managed",
  unmanagedClientSecrets: 0,
  exemptClientSecrets: 0,
  exemption: null,
  deletedInEntraAt: null,
  lastSyncedAt: "2026-11-15T12:00:00Z",
  refreshedAt: null,
  clientSecretCount: 0,
  rotationBindings: { total: 0, needingAttention: 0, rotating: 0 },
  nextExpiryAt: null,
  clientSecrets: [],
  certificates: [],
};

function detail(over: Partial<AppRegistrationDetail> = {}): AppRegistrationDetail {
  return {
    appRegistration: app,
    note: { body: "", version: 0, updatedAt: null, updatedBy: null },
    clientSecretNotes: [],
    clientSecretCleanups: [],
    canEditNotes: false,
    claimRequests: [],
    bindings: [],
    canManageBindings: false,
    canExempt: false,
    rotationPropagationWaitSeconds: 600,
    canSeeActivity: true,
    ...over,
  };
}

function entry(overrides: Partial<AuditEntry> & Pick<AuditEntry, "id" | "action">): AuditEntry {
  return {
    at: "2026-11-16T09:46:00Z",
    actor: { type: "account", account: { id: blake.id, displayName: blake.displayName } },
    actingRole: "team_owner",
    target: { type: "app_registration", id: app.id },
    organizationId: contoso.id,
    appRegistrationId: app.id,
    teamId: payments.id,
    entraTenantId: app.entraTenantId,
    details: { appRegistration: "Payroll API", team: "Payments", method: "entra_owner" },
    ...overrides,
  };
}

const claimed = entry({ id: "3", action: "app_registration.claimed" });
const released = entry({
  id: "1",
  action: "app_registration.released",
  at: "2026-11-02T08:00:00Z",
  teamId: "7e7e7e7e-0000-4000-8000-000000000002",
  details: { appRegistration: "Payroll API", team: "Billing" },
});

/** What every page here loads for the filters. */
function filterOptions() {
  return [
    // The Actor filter searches; no member is loaded up front.
    handlers.searchMembers({ accounts: [blake] }),
    handlers.member({
      member: {
        account: blake,
        role: "member",
        joinedAt: "2026-11-01T00:00:00Z",
        lastSignInAt: "2026-11-15T00:00:00Z",
      },
      teams: [],
    }),
    handlers.teams({ teams: [payments] }),
    handlers.teamsById([payments]),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.auditActions({
      groups: [
        { group: "claims", actions: ["app_registration.claimed", "app_registration.released"] },
      ],
    }),
  ];
}

/** What the Team page loads besides the Team: its members, rail and tab counts. */
function teamPage(team: Team) {
  return [
    handlers.team(team),
    handlers.teamMembers({ members: [] }),
    handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    // What the Team page counts of them: nothing.
    handlers.emptySummary(),
    handlers.teamDigest({
      cadence: "weekly",
      time: "08:00",
      weekday: "monday",
      timeZone: "Europe/London",
      nextDigestAt: "2026-11-23T08:00:00Z",
      canManage: false,
      canSendToSelf: false,
      recipients: 3,
      members: 3,
      membersReceiving: 3,
      extraAddresses: 0,
      sendsToRecipientsLeft: null,
    }),
  ];
}

/** What the app registration page loads besides it: the defaults and its Team's vaults. */
function appPage() {
  return [handlers.orgDefaults(builtinDefaults()), handlers.teamKeyVaults([])];
}

describe("a Team's Activity", () => {
  it("shows its Team members the Team's entries, filtered, a page at a time", async () => {
    const asked: URLSearchParams[] = [];
    const searched: URLSearchParams[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      // Ahead of the Team page's, so it answers the search.
      handlers.appRegistrations({ appRegistrations: [app], nextCursor: null, total: 1 }, (r) => {
        searched.push(new URL(r.url).searchParams);
      }),
      ...teamPage(payments),
      ...filterOptions(),
      handlers.teamActivity(
        [
          { entries: [claimed], nextCursor: "1" },
          { entries: [released], nextCursor: null },
        ],
        (url) => asked.push(url.searchParams),
      ),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}`);

    await userEvent.click(await screen.findByRole("tab", { name: "Activity" }));
    expect(screen.getByText(/^What happened to the Payments Team: its members/)).toBeVisible();
    const table = await screen.findByRole("table", { name: "Activity of Payments" });
    expect(within(table).getByRole("row", { name: /Claimed Payroll API/ })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Load 25 older" }));
    await screen.findByRole("row", { name: /Released Payroll API/ });
    expect(asked[1]?.get("cursor")).toBe("1");

    // The Team is fixed, so there's no Team filter. Nor is there an Actor
    // filter for a member who isn't an Organization admin: it lists every
    // member (ADR-0012).
    const filters = screen.getByRole("search", { name: "Filter the Activity of Payments" });
    expect(within(filters).queryByRole("combobox", { name: "Team" })).not.toBeInTheDocument();
    expect(within(filters).queryByRole("combobox", { name: "Actor" })).not.toBeInTheDocument();
    await userEvent.selectOptions(
      within(filters).getByRole("combobox", { name: "Action" }),
      "group:claims",
    );
    await waitFor(() => {
      expect(asked.at(-1)?.get("group")).toBe("claims");
    });
    expect(asked.every((q) => !q.has("teamId"))).toBe(true);

    // The app registration search lists only the Team's.
    await userEvent.click(within(filters).getByRole("button", { name: "More filters" }));
    await userEvent.type(
      within(filters).getByRole("combobox", { name: "App registration" }),
      "Pay",
    );
    await waitFor(() => {
      expect(searched.some((q) => q.get("name") === "Pay")).toBe(true);
    });
    expect(searched.find((q) => q.get("name") === "Pay")?.get("teamId")).toBe(payments.id);
  });

  // Most browsers mark an Enter that confirms IME composition, as for
  // Japanese; Safari sends it with keyCode 229 instead.
  it.each([
    ["isComposing", { isComposing: true }],
    ["keyCode 229", { keyCode: 229 }],
  ])(
    "chooses no app registration on an Enter that confirms IME composition (%s)",
    async (_, init) => {
      server.use(
        handlers.getMe(testMeWithOrgs),
        handlers.getOrganization(fabrikam),
        // Ahead of the Team page's, so it answers the search.
        handlers.appRegistrations({ appRegistrations: [app], nextCursor: null, total: 1 }),
        ...teamPage(payments),
        ...filterOptions(),
        handlers.teamActivity([{ entries: [claimed], nextCursor: null }]),
        // The filter's chip loads the one chosen, to name it.
        handlers.appRegistration(detail()),
      );
      renderApp(`/o/fabrikam/teams/${payments.id}?tab=activity`);
      const filters = await screen.findByRole("search", {
        name: "Filter the Activity of Payments",
      });
      await userEvent.click(within(filters).getByRole("button", { name: "More filters" }));
      const box = within(filters).getByRole("combobox", { name: "App registration" });
      await userEvent.type(box, "Pay");
      const option = await within(filters).findByRole("option", { name: "Payroll API" });
      expect(box).toHaveAttribute("aria-activedescendant", option.id);

      fireEvent.keyDown(box, { key: "Enter", ...init });
      // Choosing empties the box at once; the URL changes only later.
      expect(box).toHaveValue("Pay");

      // A plain Enter still chooses it.
      await userEvent.keyboard("{Enter}");
      await waitFor(() => {
        expect(new URLSearchParams(window.location.search).get("appRegistrationId")).toBe(app.id);
      });
      expect(box).toHaveValue("");
    },
  );

  it("marks the app registration search's match, and offers the closest, unmarked, when none matches", async () => {
    let close = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      // Ahead of the Team page's, so it answers the search.
      http.get("*/api/v1/orgs/:orgSlug/app-registrations", () =>
        HttpResponse.json(
          close
            ? { appRegistrations: [app], nextCursor: null, total: 0, closeMatches: true }
            : { appRegistrations: [app], nextCursor: null, total: 1, closeMatches: false },
        ),
      ),
      ...teamPage(payments),
      ...filterOptions(),
      handlers.teamActivity([{ entries: [claimed], nextCursor: null }]),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}?tab=activity`);
    const filters = await screen.findByRole("search", {
      name: "Filter the Activity of Payments",
    });
    await userEvent.click(within(filters).getByRole("button", { name: "More filters" }));
    const box = within(filters).getByRole("combobox", { name: "App registration" });
    expect(box).toHaveAttribute("placeholder", "Name or application ID");
    await userEvent.type(box, "api pay");
    const option = await within(filters).findByRole("option", { name: "Payroll API" });
    expect([...option.querySelectorAll("mark")].map((m) => m.textContent)).toEqual(["Pay", "API"]);
    expect(within(filters).queryByText(/These are close/)).toBeNull();

    close = true;
    await userEvent.clear(box);
    await userEvent.type(box, "payrolk");
    expect(
      await within(filters).findByText("Nothing matches “payrolk” exactly. These are close."),
    ).toBeInTheDocument();
    const near = within(filters).getByRole("option", { name: "Payroll API" });
    expect(near.querySelector("mark")).toBeNull();
  });

  it("doesn't link an Entra tenant for a Team's members, whose page it isn't", async () => {
    const tenantId = "aaaaaaaa-1111-4111-8111-111111111111";
    const rotated: AuditEntry = {
      ...claimed,
      id: "20",
      action: "connection.rotated",
      target: { type: "entra_tenant", id: tenantId },
      entraTenantId: tenantId,
      details: { connection: "entra", displayName: "Contoso workforce" },
    };
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      ...teamPage(payments),
      ...filterOptions(),
      handlers.teamActivity([{ entries: [rotated], nextCursor: null }]),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}?tab=activity`);
    const table = await screen.findByRole("table", { name: "Activity of Payments" });
    const row = await within(table).findByRole("row", { name: /Contoso workforce/ });
    expect(within(row).queryAllByRole("link")).toEqual([]);
  });

  it("links its Team members to app registrations, Rotation bindings and other Teams, not its own", async () => {
    const bindingId = "b1b1b1b1-0000-4000-8000-000000000001";
    const billing = "7e7e7e7e-0000-4000-8000-000000000002";
    const rotated = entry({
      id: "21",
      action: "rotation_binding.rotated",
      actor: { type: "system", account: null },
      actingRole: "system",
      target: { type: "rotation_binding", id: bindingId },
      details: { appRegistration: "Payroll API", keyVaultSecretName: "payroll-api" },
    });
    const shared = entry({
      id: "22",
      action: "key_vault.shared",
      target: { type: "key_vault", id: "cccccccc-0000-4000-8000-000000000001" },
      appRegistrationId: null,
      details: { name: "Payments prod", team: "Payments" },
    });
    const elsewhere = entry({ ...released, id: "23", teamId: billing });
    const bound = entry({
      id: "24",
      action: "rotation_binding.created",
      target: { type: "rotation_binding", id: bindingId },
      details: {
        appRegistration: "Payroll API",
        keyVaultSecretName: "payroll-api",
        registeredVaultId: "cccccccc-0000-4000-8000-000000000001",
        registeredVault: "Payments prod",
      },
    });
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      ...teamPage(payments),
      ...filterOptions(),
      handlers.teamActivity([
        {
          entries: [rotated, claimed, shared, elsewhere, bound],
          nextCursor: null,
          // The API gives a Team member no Registered vault.
          objects: [
            { type: "app_registration", id: app.id },
            { type: "rotation_binding", id: bindingId },
            { type: "team", id: payments.id },
            { type: "team", id: billing },
          ],
        },
      ]),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}?tab=activity`);
    const table = await screen.findByRole("table", { name: "Activity of Payments" });
    await within(table).findByRole("row", { name: /Rotated/ });
    const appPage = `/o/fabrikam/app-registrations/${app.id}`;
    expect(
      within(table)
        .getAllByRole("row")
        .slice(1)
        .map((row) =>
          within(row)
            .queryAllByRole("link")
            .map((l) => [l.getAttribute("aria-label"), l.getAttribute("href")]),
        ),
    ).toEqual([
      [
        ["Payroll API, app registration", appPage],
        ["payroll-api, Rotation binding", `${appPage}/bindings/${bindingId}`],
      ],
      // Its own Team is plain, on its own page.
      [["Payroll API, app registration", appPage]],
      [],
      [
        ["Payroll API, app registration", appPage],
        ["Billing, Team", `/o/fabrikam/teams/${billing}`],
      ],
      // Its Registered vault is named, but its page is admins'.
      [
        ["Payroll API, app registration", appPage],
        ["payroll-api, Rotation binding", `${appPage}/bindings/${bindingId}`],
      ],
    ]);
    expect(within(table).getByRole("row", { name: /in Payments prod/ })).toBeInTheDocument();
  });

  it("opens first from a link with ?tab=activity, as a Team digest's", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      ...teamPage(payments),
      ...filterOptions(),
      handlers.teamActivity([{ entries: [claimed], nextCursor: null }]),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}?tab=activity`);
    const table = await screen.findByRole("table", { name: "Activity of Payments" });
    // The table shows skeleton rows until its entries load.
    expect(
      await within(table).findByRole("row", { name: /Claimed Payroll API/ }),
    ).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Activity" })).toHaveAttribute("aria-selected", "true");
  });

  it("keeps its filters in the URL: a link opens it filtered, and clearing or leaving the tab drops them", async () => {
    const asked: URLSearchParams[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      ...teamPage(payments),
      ...filterOptions(),
      handlers.teamActivity([{ entries: [claimed], nextCursor: null }], (url) =>
        asked.push(url.searchParams),
      ),
    );
    // As a Team digest's count links: an action, and its exact period.
    renderApp(
      `/o/fabrikam/teams/${payments.id}?tab=activity&action=app_registration.claimed&since=2026-11-16T08:00:00Z&until=2026-11-23T08:00:00Z`,
    );
    await screen.findByRole("table", { name: "Activity of Payments" });
    await waitFor(() => {
      expect(asked.at(-1)?.get("action")).toBe("app_registration.claimed");
    });
    expect(asked.at(-1)?.get("from")).toBe("2026-11-16T08:00:00.000Z");
    expect(asked.at(-1)?.get("to")).toBe("2026-11-23T08:00:00.000Z");
    const filters = screen.getByRole("search", { name: "Filter the Activity of Payments" });
    const chips = within(filters).getByRole("list", { name: "Filters" });
    expect(within(chips).getByText(/^Since /)).toBeInTheDocument();
    expect(within(chips).getByText(/^Until /)).toBeInTheDocument();

    // Changing a filter changes the URL, so a reload keeps it.
    await userEvent.selectOptions(
      within(filters).getByRole("combobox", { name: "Action" }),
      "group:claims",
    );
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).get("group")).toBe("claims");
    });
    expect(new URLSearchParams(window.location.search).get("action")).toBeNull();
    expect(new URLSearchParams(window.location.search).get("since")).toBe(
      "2026-11-16T08:00:00.000Z",
    );

    // Clearing them clears the URL, but for the tab.
    await userEvent.click(within(filters).getByRole("button", { name: "Clear filters" }));
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=activity");
    });

    // Another tab drops them. Members, the first tab, has no parameter.
    await userEvent.selectOptions(
      within(filters).getByRole("combobox", { name: "Action" }),
      "group:claims",
    );
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).get("group")).toBe("claims");
    });
    await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });

  it("opens Members instead for a link to Activity someone can't see", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      ...teamPage({ ...payments, myRole: null }),
      handlers.teamActivity([]),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}?tab=activity`);
    const entries = window.history.length;
    expect(await screen.findByRole("tab", { name: /^Members/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // The link leaves the URL in place of its entry, and opens none.
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
    expect(window.history.length).toBe(entries);
  });

  it("isn't offered to a member who isn't on the Team", async () => {
    let asked = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      ...teamPage({ ...payments, myRole: null }),
      handlers.teamActivity([], () => {
        asked = true;
      }),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}`);
    expect(await screen.findByRole("tab", { name: /^Members/ })).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "Activity" })).not.toBeInTheDocument();
    expect(asked).toBe(false);
  });

  it("is offered to an Organization admin who isn't on the Team", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      ...teamPage({ ...payments, myRole: null, canManage: true }),
      ...filterOptions(),
      handlers.teamActivity([{ entries: [claimed], nextCursor: null }]),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    await userEvent.click(await screen.findByRole("tab", { name: "Activity" }));
    // Organization admins can filter by who did it, found by a Member
    // search under More filters.
    const filters = await screen.findByRole("search", { name: "Filter the Activity of Payments" });
    await userEvent.click(within(filters).getByRole("button", { name: "More filters" }));
    const actor = within(filters).getByRole("combobox", { name: "Actor" });
    await userEvent.type(actor, "bla");
    await userEvent.click(await within(filters).findByRole("option", { name: /Blake Member/ }));
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).get("actor")).toBe(blake.id);
    });
    expect(actor).toHaveValue("");
    const chips = within(filters).getByRole("list", { name: "Filters" });
    expect(await within(chips).findByText("By Blake Member")).toBeInTheDocument();
  });
});

describe("a Team's Activity, opened with an actor in the link", () => {
  it("opens More filters for an Organization admin, and names the actor", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      ...teamPage({ ...payments, myRole: null, canManage: true }),
      ...filterOptions(),
      handlers.teamActivity([{ entries: [claimed], nextCursor: null }]),
    );
    renderApp(`/o/contoso/teams/${payments.id}?tab=activity&actor=${blake.id}`);
    const filters = await screen.findByRole("search", { name: "Filter the Activity of Payments" });
    await waitFor(() => {
      expect(within(filters).getByRole("button", { name: "More filters" })).toHaveAttribute(
        "aria-expanded",
        "true",
      );
    });
    expect(within(filters).getByRole("combobox", { name: "Actor" })).toBeVisible();
    const chips = within(filters).getByRole("list", { name: "Filters" });
    expect(await within(chips).findByText("By Blake Member")).toBeInTheDocument();
  });

  it("says only that a member acted to someone who may not read members", async () => {
    let asked = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      ...teamPage(payments),
      ...filterOptions(),
      http.get("*/api/v1/orgs/:orgSlug/members/:accountId", () => {
        asked = true;
        return HttpResponse.json(
          { code: "organization_admin_required", message: "Only Organization admins." },
          { status: 403 },
        );
      }),
      handlers.teamActivity([{ entries: [claimed], nextCursor: null }]),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}?tab=activity&actor=${blake.id}`);
    const filters = await screen.findByRole("search", { name: "Filter the Activity of Payments" });
    const chips = within(filters).getByRole("list", { name: "Filters" });
    expect(await within(chips).findByText("By a member")).toBeInTheDocument();
    await screen.findByRole("row", { name: /Claimed Payroll API/ });
    expect(within(filters).queryByRole("combobox", { name: "Actor" })).toBeNull();
    expect(asked).toBe(false);
  });
});

describe("an app registration's Activity", () => {
  it("shows its whole history on the Activity tab, filtered by Team", async () => {
    const asked: URLSearchParams[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.appRegistration(detail()),
      ...appPage(),
      ...filterOptions(),
      handlers.appRegistrationActivity(
        [{ entries: [claimed, released], nextCursor: null }],
        (url) => asked.push(url.searchParams),
      ),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);

    // The last tab, and nothing loaded until it's opened.
    const tabs = await screen.findAllByRole("tab");
    const tab = screen.getByRole("tab", { name: "Activity" });
    expect(tabs.at(-1)).toBe(tab);
    expect(tab).toHaveAttribute("aria-selected", "false");
    const panel = document.getElementById(tab.getAttribute("aria-controls") ?? "");
    expect(panel).not.toBeVisible();
    expect(panel).toBeEmptyDOMElement();
    expect(asked).toHaveLength(0);

    await userEvent.click(tab);
    expect(tab).toHaveAttribute("aria-selected", "true");
    expect(window.location.search).toBe("?tab=activity");
    const activity = screen.getByRole("tabpanel", { name: "Activity" });
    expect(activity).toBe(panel);
    expect(activity).toBeVisible();
    const table = await within(activity).findByRole("table", { name: "Activity of Payroll API" });
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    expect(within(activity).getByRole("status")).toHaveTextContent(/^2 entries$/);

    // The app registration and its Entra tenant are fixed.
    const filters = within(activity).getByRole("search");
    expect(
      within(filters).queryByRole("combobox", { name: "Entra tenant" }),
    ).not.toBeInTheDocument();
    await userEvent.click(within(filters).getByRole("button", { name: "More filters" }));
    expect(
      within(filters).queryByRole("combobox", { name: "App registration" }),
    ).not.toBeInTheDocument();
    await userEvent.type(within(filters).getByRole("combobox", { name: "Team" }), "pay");
    // The list opens in a popover, outside the filters.
    await userEvent.click(await screen.findByRole("option", { name: "Payments" }));
    await waitFor(() => {
      expect(asked.at(-1)?.get("teamId")).toBe(payments.id);
    });
    expect(asked.every((q) => !q.has("appRegistrationId") && !q.has("entraTenantId"))).toBe(true);

    // The filters live in the URL with the tab, and a filter changes the
    // entry it's on. Another tab keeps what it loaded, and Back to the
    // filtered Activity asks for nothing.
    expect(new URLSearchParams(window.location.search).get("teamId")).toBe(payments.id);
    const requests = asked.length;
    await userEvent.click(screen.getByRole("tab", { name: "Details" }));
    expect(panel).not.toBeVisible();
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=details");
    });
    act(() => {
      window.history.back();
    });
    await waitFor(() => {
      expect(tab).toHaveAttribute("aria-selected", "true");
    });
    expect(await within(activity).findByText("Team: Payments")).toBeVisible();
    expect(asked).toHaveLength(requests);
  });

  it("links the Teams that claimed it, but not itself", async () => {
    const billing = "7e7e7e7e-0000-4000-8000-000000000002";
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.appRegistration(detail()),
      ...appPage(),
      ...filterOptions(),
      handlers.appRegistrationActivity([
        {
          entries: [claimed, { ...released, teamId: billing }],
          nextCursor: null,
          objects: [
            { type: "app_registration", id: app.id },
            { type: "team", id: payments.id },
            { type: "team", id: billing },
          ],
        },
      ]),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}?tab=activity`);
    const table = await screen.findByRole("table", { name: "Activity of Payroll API" });
    const row = (name: RegExp) => within(table).findByRole("row", { name });
    const links = async (name: RegExp) =>
      within(await row(name))
        .queryAllByRole("link")
        .map((l) => [l.textContent, l.getAttribute("href")]);
    expect(await links(/Claimed/)).toEqual([["Payments", `/o/fabrikam/teams/${payments.id}`]]);
    expect(await links(/Released/)).toEqual([["Billing", `/o/fabrikam/teams/${billing}`]]);
  });

  it("opens first from a link with ?tab=activity", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.appRegistration(detail()),
      ...appPage(),
      ...filterOptions(),
      handlers.appRegistrationActivity([{ entries: [claimed], nextCursor: null }]),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}?tab=activity`);
    expect(await screen.findByRole("table", { name: "Activity of Payroll API" })).toBeVisible();
    expect(screen.getByRole("tab", { name: "Activity" })).toHaveAttribute("aria-selected", "true");
  });

  it("asks for nothing until the tab is opened", async () => {
    let asked = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.appRegistration(detail()),
      ...appPage(),
      // The Account's Teams, which it might claim for.
      handlers.teams({ teams: [payments] }),
      handlers.entraTenants({ entraTenants: [] }),
      handlers.appRegistrationActivity([], () => {
        asked = true;
      }),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    expect(
      await screen.findByRole("tab", { name: "Activity", selected: false }),
    ).toBeInTheDocument();
    // Give any eager request time to go out.
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(asked).toBe(false);
  });

  it("isn't shown to those who can't see it", async () => {
    let asked = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.appRegistration(detail({ canSeeActivity: false })),
      ...appPage(),
      // The Account's Teams, which it might claim for.
      handlers.teams({ teams: [payments] }),
      handlers.entraTenants({ entraTenants: [] }),
      handlers.appRegistrationActivity([], () => {
        asked = true;
      }),
    );
    // Not even from a link to it, which opens the first tab instead.
    renderApp(`/o/fabrikam/app-registrations/${app.id}?tab=activity`);
    expect(await screen.findByRole("heading", { name: "Payroll API" })).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "Activity" })).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Rotation bindings, 0" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(asked).toBe(false);
  });
});
