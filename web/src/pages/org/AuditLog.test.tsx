import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { AuditEntry, AuditObject, Team } from "../../api/client";
import { contoso, fabrikam, handlers, manyTeams, testMeWithOrgs } from "../../test/handlers";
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
  myRole: null,
  canManage: true,
  myMembershipRequest: null,
};

function entry(overrides: Partial<AuditEntry> & Pick<AuditEntry, "id" | "action">): AuditEntry {
  return {
    at: "2026-11-16T09:46:00Z",
    actor: { type: "account", account: { id: blake.id, displayName: blake.displayName } },
    actingRole: "team_owner",
    target: { type: "app_registration", id: "x" },
    organizationId: contoso.id,
    appRegistrationId: null,
    teamId: payments.id,
    entraTenantId: null,
    details: { appRegistration: "Payroll API", team: "Payments", method: "entra_owner" },
    ...overrides,
  };
}

const claimed = entry({ id: "3", action: "app_registration.claimed" });
const failed = entry({
  id: "2",
  action: "rotation_binding.rotation_failed",
  actor: { type: "system", account: null },
  actingRole: "system",
  details: { appRegistration: "Payroll API", keyVaultSecretName: "payroll-api" },
});
const older = entry({ id: "1", action: "app_registration.released", at: "2026-11-02T08:00:00Z" });

function useAudit(pages: Parameters<typeof handlers.orgAudit>[0], onRequest?: (url: URL) => void) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    // The Actor filter searches, and names whoever a link chose: no member
    // is loaded up front, so a request for them all has no handler.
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
        {
          group: "claims",
          actions: ["app_registration.claimed", "app_registration.released"],
        },
        { group: "rotation", actions: ["rotation_binding.rotation_failed"] },
      ],
    }),
    handlers.orgAudit(pages, onRequest),
  );
}

describe("the Organization audit log", () => {
  it("has its status line while it loads, empty, so its count is announced", async () => {
    let load: () => void = () => undefined;
    const loaded = new Promise<void>((resolve) => {
      load = resolve;
    });
    useAudit([]);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/audit", async () => {
        await loaded;
        return HttpResponse.json({ entries: [claimed, failed], nextCursor: null, objects: [] });
      }),
    );
    renderApp("/o/contoso/audit");
    const status = await screen.findByRole("status");
    expect(status).toBeEmptyDOMElement();
    load();
    await waitFor(() => {
      expect(status).toHaveTextContent(/^2 entries$/);
    });
    expect(status).toBeInTheDocument();
  });

  it("lists entries newest first, with who acted, formatted dates and outcomes", async () => {
    useAudit([{ entries: [claimed, failed], nextCursor: null }]);
    renderApp("/o/contoso/audit");

    const row = await screen.findByRole("row", { name: /Claimed Payroll API for Payments/ });
    expect(within(row).getByText("Blake Member")).toBeInTheDocument();
    expect(within(row).getByText("Team owner")).toBeInTheDocument();
    const when = within(row).getByText((_, el) => el?.tagName === "TIME");
    expect(when).toHaveAttribute("dateTime", claimed.at);
    expect(when).toHaveTextContent(
      new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" }).format(
        new Date(claimed.at),
      ),
    );

    const failure = screen.getByRole("row", { name: /Rotation of Payroll API/ });
    expect(within(failure).getByText("Lookout")).toBeInTheDocument();
    expect(within(failure).getByText("Failed")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(/^2 entries$/);
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  });

  it("tells someone who isn't an Organization admin so, and asks the API for nothing", async () => {
    const asked: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      ...["audit", "audit/actions", "members"].map((path) =>
        http.get(`*/api/v1/orgs/fabrikam/${path}`, ({ request }) => {
          asked.push(new URL(request.url).pathname);
          return new HttpResponse(null, { status: 403 });
        }),
      ),
    );
    renderApp("/o/fabrikam/audit");
    expect(await screen.findByRole("heading", { level: 1, name: "Audit log" })).toBeInTheDocument();
    expect(
      screen.getByText(
        /^Only Organization admins can see Fabrikam’s audit log\. Ask an Organization admin what changed\./,
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Export" })).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(asked).toEqual([]);
  });

  it("sends the filters in the URL to the API, and pages under them", async () => {
    const asked: URLSearchParams[] = [];
    useAudit(
      [
        { entries: [claimed], nextCursor: "1" },
        { entries: [older], nextCursor: null },
      ],
      (url) => asked.push(url.searchParams),
    );
    renderApp(
      `/o/contoso/audit?group=claims&actor=${blake.id}&teamId=${payments.id}&from=2026-11-01&to=2026-11-15&bogus=1`,
    );

    await screen.findByRole("row", { name: /Claimed Payroll API/ });
    // The list's line; the foot's hidden one comes after it.
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(
      /^1 entry · matching these filters · the newest, with older ones below$/,
    );
    const first = asked[0];
    expect(first?.get("group")).toBe("claims");
    expect(first?.get("actor")).toBe(blake.id);
    expect(first?.get("teamId")).toBe(payments.id);
    // The days are whole, in the browser's time zone; to is exclusive.
    expect(first?.get("from")).toBe(new Date(2026, 10, 1).toISOString());
    expect(first?.get("to")).toBe(new Date(2026, 10, 16).toISOString());
    expect(first?.has("bogus")).toBe(false);

    const filters = screen.getByRole("search", { name: "Filter the audit log" });
    expect(within(filters).getByRole("combobox", { name: "Action" })).toHaveValue("group:claims");
    const chips = within(filters).getByRole("list", { name: "Filters" });
    // The actor is named, though no search has found them.
    expect(await within(chips).findByText("By Blake Member")).toBeInTheDocument();
    expect(await within(chips).findByText("Team: Payments")).toBeInTheDocument();
    // Its date range is set, so More filters starts open, its searches empty.
    expect(within(filters).getByLabelText("From")).toHaveValue("2026-11-01");
    expect(within(filters).getByRole("combobox", { name: "Actor" })).toHaveValue("");

    await userEvent.click(screen.getByRole("button", { name: "Load 25 older" }));
    await screen.findByRole("row", { name: /Released Payroll API/ });
    expect(asked[1]?.get("cursor")).toBe("1");
    expect(asked[1]?.get("group")).toBe("claims");
    expect(asked[1]?.get("teamId")).toBe(payments.id);
    expect(screen.getByRole("status")).toHaveTextContent(/^2 entries · matching these filters$/);
  });

  it("changes the URL as filters change, and removes them one at a time", async () => {
    const asked: URLSearchParams[] = [];
    useAudit([{ entries: [claimed], nextCursor: null }], (url) => asked.push(url.searchParams));
    renderApp("/o/contoso/audit");
    await screen.findByRole("row", { name: /Claimed Payroll API/ });

    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: "Action" }),
      "action:app_registration.claimed",
    );
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).get("action")).toBe(
        "app_registration.claimed",
      );
    });
    await userEvent.click(screen.getByRole("button", { name: "More filters" }));
    await userEvent.type(screen.getByRole("combobox", { name: "Actor" }), "lookout");
    await userEvent.click(await screen.findByRole("option", { name: "Lookout (system)" }));
    await waitFor(() => {
      expect(asked.at(-1)?.get("actor")).toBe("system");
    });
    expect(asked.at(-1)?.get("action")).toBe("app_registration.claimed");
    expect(
      screen.getByRole("button", { name: "Remove filter: By Lookout (system)" }),
    ).toBeVisible();

    await userEvent.click(screen.getByRole("button", { name: "Remove filter: Claimed" }));
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).has("action")).toBe(false);
    });
    expect(new URLSearchParams(window.location.search).get("actor")).toBe("system");
  });

  it("filters by any of more Teams than the API lists at once, found by name", async () => {
    const asked: URLSearchParams[] = [];
    const teams = manyTeams(600).map((t) => ({ ...t, canManage: true }));
    const linked = teams[549];
    const found = teams[576];
    if (!linked || !found) throw new Error("too few Teams");
    useAudit([{ entries: [claimed], nextCursor: null }], (url) => asked.push(url.searchParams));
    server.use(handlers.teams({ teams }), handlers.teamsById(teams));
    // From a link, a Team past the first 500 shows by name.
    renderApp(`/o/contoso/audit?teamId=${linked.id}`);
    const filters = await screen.findByRole("search", { name: "Filter the audit log" });
    const chips = within(filters).getByRole("list", { name: "Filters" });
    expect(await within(chips).findByText("Team: Team 0550")).toBeInTheDocument();

    // Its Team is set, so More filters starts open, to find another.
    const search = within(filters).getByRole("combobox", { name: "Team" });
    await userEvent.type(search, "0577");
    // The list opens in a popover, outside the filters.
    await userEvent.click(await screen.findByRole("option", { name: "Team 0577" }));
    await waitFor(() => {
      expect(asked.at(-1)?.get("teamId")).toBe(found.id);
    });
    expect(new URLSearchParams(window.location.search).get("teamId")).toBe(found.id);
    expect(await within(chips).findByText("Team: Team 0577")).toBeInTheDocument();
    expect(search).toHaveValue("");
  });

  it("finds the actor with a Member search, and loads nobody up front", async () => {
    const asked: URLSearchParams[] = [];
    const searched: (string | null)[] = [];
    useAudit([{ entries: [claimed], nextCursor: null }], (url) => asked.push(url.searchParams));
    server.use(
      handlers.searchMembers({ accounts: [blake] }, (r) => {
        searched.push(new URL(r.url).searchParams.get("q"));
      }),
    );
    renderApp("/o/contoso/audit");
    await screen.findByRole("row", { name: /Claimed Payroll API/ });
    const filters = screen.getByRole("search", { name: "Filter the audit log" });
    await userEvent.click(within(filters).getByRole("button", { name: "More filters" }));
    const actor = within(filters).getByRole("combobox", { name: "Actor" });
    // Nothing is asked until 2 characters are typed.
    expect(searched).toEqual([]);

    await userEvent.type(actor, "blake");
    const option = await within(filters).findByRole("option", { name: /Blake Member/ });
    // Each word is marked where it matched, by the one search's rules.
    expect([...option.querySelectorAll("mark")].map((m) => m.textContent)).toEqual([
      "Blake",
      "blake",
    ]);
    // Lookout isn't offered, as "blake" isn't in its name.
    expect(within(filters).queryByRole("option", { name: "Lookout (system)" })).toBeNull();
    expect(searched).toEqual(["blake"]);

    await userEvent.click(option);
    await waitFor(() => {
      expect(asked.at(-1)?.get("actor")).toBe(blake.id);
    });
    expect(new URLSearchParams(window.location.search).get("actor")).toBe(blake.id);
    expect(actor).toHaveValue("");
    expect(actor).toHaveAttribute("aria-expanded", "false");
    const chips = within(filters).getByRole("list", { name: "Filters" });
    expect(await within(chips).findByText("By Blake Member")).toBeInTheDocument();
  });

  it("opens More filters for an actor from a link, with the Actor search in view", async () => {
    useAudit([{ entries: [claimed], nextCursor: null }]);
    renderApp(`/o/contoso/audit?actor=${blake.id}`);
    const filters = await screen.findByRole("search", { name: "Filter the audit log" });
    expect(within(filters).getByRole("button", { name: "More filters" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(within(filters).getByRole("combobox", { name: "Actor" })).toBeVisible();
  });

  it("names whoever was picked at once, without asking for them", async () => {
    let asked = 0;
    useAudit([{ entries: [claimed], nextCursor: null }]);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/members/:accountId", () => {
        asked++;
        return HttpResponse.json(
          { code: "member_not_found", message: "No such member." },
          { status: 404 },
        );
      }),
    );
    renderApp("/o/contoso/audit");
    const filters = await screen.findByRole("search", { name: "Filter the audit log" });
    await userEvent.click(within(filters).getByRole("button", { name: "More filters" }));
    await userEvent.type(within(filters).getByRole("combobox", { name: "Actor" }), "blake");
    await userEvent.click(await within(filters).findByRole("option", { name: /Blake Member/ }));
    const chips = within(filters).getByRole("list", { name: "Filters" });
    // There at once, with no "…" while a request is out.
    expect(within(chips).getByText("By Blake Member")).toBeInTheDocument();
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).get("actor")).toBe(blake.id);
    });
    expect(within(chips).getByText("By Blake Member")).toBeInTheDocument();
    expect(asked).toBe(0);
  });

  it("says only that a member acted when the actor can't be loaded", async () => {
    useAudit([{ entries: [], nextCursor: null }]);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/members/:accountId", () =>
        HttpResponse.json({ code: "internal", message: "Something went wrong." }, { status: 500 }),
      ),
    );
    renderApp(`/o/contoso/audit?actor=${blake.id}`);
    const chips = await screen.findByRole("list", { name: "Filters" });
    expect(await within(chips).findByText("By a member")).toBeInTheDocument();
  });

  it("says when the actor from a link is no longer a member", async () => {
    useAudit([{ entries: [], nextCursor: null }]);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/members/:accountId", () =>
        HttpResponse.json(
          { code: "member_not_found", message: "No such member." },
          { status: 404 },
        ),
      ),
    );
    renderApp("/o/contoso/audit?actor=7e7e7e7e-0000-4000-8000-0000000000ee");
    const chips = await screen.findByRole("list", { name: "Filters" });
    expect(await within(chips).findByText("By an Account no longer here")).toBeInTheDocument();
  });

  it("names Lookout as the actor from a link, asking for no member", async () => {
    let asked = false;
    useAudit([{ entries: [], nextCursor: null }]);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/members/:accountId", () => {
        asked = true;
        return HttpResponse.json(
          { code: "member_not_found", message: "No such member." },
          { status: 404 },
        );
      }),
    );
    renderApp("/o/contoso/audit?actor=system");
    const chips = await screen.findByRole("list", { name: "Filters" });
    expect(within(chips).getByText("By Lookout (system)")).toBeInTheDocument();
    await screen.findByText("Nothing matches these filters");
    expect(asked).toBe(false);
  });

  it("says when the Team filtered by has been deleted", async () => {
    useAudit([{ entries: [], nextCursor: null }]);
    renderApp("/o/contoso/audit?teamId=7e7e7e7e-0000-4000-8000-0000000000dd");
    const chips = await screen.findByRole("list", { name: "Filters" });
    expect(await within(chips).findByText("Team: a deleted Team")).toBeInTheDocument();
  });

  it("says when nothing matches, and clears the filters", async () => {
    useAudit([{ entries: [], nextCursor: null }]);
    renderApp(`/o/contoso/audit?teamId=${payments.id}`);

    const empty = (await screen.findByText("Nothing matches these filters")).parentElement;
    if (!empty) throw new Error("no empty state");
    await userEvent.click(within(empty).getByRole("button", { name: "Clear filters" }));
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
    expect(await screen.findByText("Nothing has been recorded yet")).toBeInTheDocument();
  });

  it("refuses a To date before the From date", async () => {
    const asked: URLSearchParams[] = [];
    useAudit([{ entries: [claimed], nextCursor: null }], (url) => asked.push(url.searchParams));
    renderApp("/o/contoso/audit?from=2026-11-10&to=2026-11-01");

    const to = await screen.findByLabelText("To");
    expect(to).toHaveAccessibleDescription("Choose a To date on or after the From date.");
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(asked).toEqual([]);
    expect(screen.getByRole("button", { name: "Export" })).toBeDisabled();
  });
});

describe("the audit log's links to connections and vaults", () => {
  const tenantId = "aaaaaaaa-1111-4111-8111-111111111111";
  const connectionId = "bbbbbbbb-0000-4000-8000-000000000001";
  const vaultId = "cccccccc-0000-4000-8000-000000000001";
  // A Registered vault and an Entra tenant removed since: the page's
  // objects don't have them.
  const goneVaultId = "cccccccc-0000-4000-8000-000000000002";
  const goneTenantId = "aaaaaaaa-2222-4222-8222-222222222222";
  const admin = { actingRole: "organization_admin", teamId: null } as const;
  const entries: AuditEntry[] = [
    entry({
      ...admin,
      id: "10",
      action: "entra_tenant.registered",
      target: { type: "entra_tenant", id: tenantId },
      entraTenantId: tenantId,
      details: { displayName: "Contoso workforce" },
    }),
    entry({
      ...admin,
      id: "11",
      action: "connection.rotated",
      actor: { type: "system", account: null },
      actingRole: "system",
      target: { type: "entra_tenant", id: tenantId },
      entraTenantId: tenantId,
      details: { connection: "entra", displayName: "Contoso workforce" },
    }),
    entry({
      ...admin,
      id: "12",
      action: "key_vault_connection.updated",
      target: { type: "key_vault_connection", id: connectionId },
      entraTenantId: tenantId,
      details: { changes: { displayName: { from: "Old writer", to: "Vault writer" } } },
    }),
    entry({
      ...admin,
      id: "13",
      action: "connection.rotation_failed",
      actor: { type: "system", account: null },
      actingRole: "system",
      target: { type: "key_vault_connection", id: connectionId },
      entraTenantId: tenantId,
      details: { connection: "key_vault", displayName: "Vault writer" },
    }),
    entry({
      ...admin,
      id: "14",
      action: "key_vault.registered",
      target: { type: "key_vault", id: vaultId },
      entraTenantId: tenantId,
      details: {
        name: "Payments prod",
        vaultUri: "https://contoso-payments.vault.azure.net/",
        connection: "Vault writer",
        connectionKind: "key_vault",
      },
    }),
    entry({
      ...admin,
      id: "15",
      action: "mail_connection.updated",
      target: { type: "mail_connection", id: contoso.id },
      entraTenantId: tenantId,
      details: { senderMailbox: "lookout@contoso.example" },
    }),
    entry({
      ...admin,
      id: "16",
      action: "key_vault.removed",
      target: { type: "key_vault", id: goneVaultId },
      entraTenantId: tenantId,
      details: { name: "Payments prod", vaultUri: "https://contoso-payments.vault.azure.net/" },
    }),
    entry({
      ...admin,
      id: "17",
      action: "entra_tenant.removed",
      target: { type: "entra_tenant", id: goneTenantId },
      entraTenantId: goneTenantId,
      details: { displayName: "Fabrikam workforce" },
    }),
    // Its words for the Entra tenant are its link.
    entry({
      ...admin,
      id: "19",
      action: "entra_tenant.switched_to_list_sync",
      actor: { type: "system", account: null },
      actingRole: "system",
      target: { type: "entra_tenant", id: tenantId },
      entraTenantId: tenantId,
      details: { displayName: "Contoso workforce" },
    }),
    // Changed before it was removed: plain by the same rule.
    entry({
      ...admin,
      id: "18",
      action: "entra_tenant.updated",
      target: { type: "entra_tenant", id: goneTenantId },
      entraTenantId: goneTenantId,
      details: { displayName: "Fabrikam workforce" },
    }),
  ];
  // What the API says the reader may open: what's there now.
  const objects: AuditObject[] = [
    { type: "entra_tenant", id: tenantId },
    { type: "key_vault_connection", id: connectionId },
    { type: "key_vault", id: vaultId },
    { type: "mail_connection", id: contoso.id },
  ];

  /** Each entry's sentence, and the links in it, as text and where each goes. */
  async function sentences() {
    await screen.findByRole("row", { name: /Registered the Entra tenant/ });
    return screen
      .getAllByRole("row")
      .slice(1)
      .map((row) => {
        const what = within(row).getAllByRole("cell")[2];
        return [
          what?.textContent,
          within(row)
            .queryAllByRole("link")
            .map((l) => [l.textContent, l.getAttribute("href")]),
        ];
      });
  }

  it("links each Entra tenant, Key Vault connection, Registered vault and the Mail connection to its page", async () => {
    useAudit([{ entries, nextCursor: null, objects }]);
    renderApp("/o/contoso/audit");
    const tenant = `/o/contoso/entra-tenants/${tenantId}`;
    const connection = `/o/contoso/key-vaults/connections/${connectionId}`;
    expect(await sentences()).toEqual([
      ["Registered the Entra tenant Contoso workforce", [["Contoso workforce", tenant]]],
      [
        "Rotated the client secret of the Entra connection of Contoso workforce",
        [["Contoso workforce", tenant]],
      ],
      // By the name it has now.
      [
        "Renamed the Key Vault connection Old writer to Vault writer",
        [["Vault writer", connection]],
      ],
      [
        // After its Failed Pill.
        "FailedSelf-rotation of the Key Vault connection Vault writer failed",
        [["Vault writer", connection]],
      ],
      [
        "Registered the vault Payments prod (https://contoso-payments.vault.azure.net/), reached with the Key Vault connection Vault writer",
        [["Payments prod", `/o/contoso/key-vaults/${vaultId}`]],
      ],
      // The Email page, where it is.
      [
        "Changed the Mail connection, sending as lookout@contoso.example",
        [["Mail connection", "/o/contoso/email"]],
      ],
      // Gone, so there's nothing to open.
      [
        "Removed the Registered vault Payments prod (https://contoso-payments.vault.azure.net/)",
        [],
      ],
      ["Removed the Entra tenant Fabrikam workforce", []],
      [
        "Switched to list sync: Microsoft Graph refused delta queries for this Entra tenant.",
        [["this Entra tenant", tenant]],
      ],
      ["Changed the Entra tenant Fabrikam workforce", []],
    ]);
    // A screen reader hears each link's kind after its name, unless its
    // words already say it. Either way, its name starts with what it shows.
    const table = screen.getByRole("table");
    for (const [name, count] of [
      ["Contoso workforce, Entra tenant", 2],
      ["Vault writer, Key Vault connection", 2],
      ["Payments prod, Registered vault", 1],
      ["Mail connection", 1],
      ["this Entra tenant", 1],
    ] as const) {
      expect(within(table).getAllByRole("link", { name })).toHaveLength(count);
    }
    for (const link of within(table).getAllByRole("link")) {
      const shown = link.textContent;
      expect((link.getAttribute("aria-label") ?? shown).startsWith(shown)).toBe(true);
    }
  });

  it("links nothing the API doesn't say the reader may open", async () => {
    useAudit([{ entries, nextCursor: null, objects: [] }]);
    renderApp("/o/contoso/audit");
    await screen.findByRole("row", { name: /Registered the Entra tenant Contoso workforce/ });
    expect(within(screen.getByRole("table")).queryAllByRole("link")).toEqual([]);
  });
});

describe("the audit log's links to members, Teams, app registrations, bindings and their vaults", () => {
  const sam = { accountId: "99999999-0000-4000-8000-000000000001", displayName: "Sam Lee" };
  const robin = { accountId: "99999999-0000-4000-8000-000000000002", displayName: "Robin Diaz" };
  const appId = "c1c1c1c1-0000-4000-8000-000000000001";
  const bindingId = "b1b1b1b1-0000-4000-8000-000000000001";
  const vaultId = "cccccccc-0000-4000-8000-000000000001";
  const admin = { actingRole: "organization_admin", appRegistrationId: null } as const;
  const entries: AuditEntry[] = [
    entry({
      ...admin,
      id: "30",
      action: "team.member_added",
      target: { type: "account", id: sam.accountId },
      details: { team: "Payments", ...sam, role: "owner", replacing: robin },
    }),
    entry({
      ...admin,
      id: "31",
      action: "team.ownership_transferred",
      target: { type: "team", id: payments.id },
      details: { team: "Payments", from: robin, to: sam },
    }),
    entry({
      ...admin,
      id: "32",
      action: "app_registration.claimed",
      target: { type: "app_registration", id: appId },
      appRegistrationId: appId,
      details: { appRegistration: "Payroll API", team: "Payments", method: "organization_admin" },
    }),
    entry({
      ...admin,
      id: "34",
      action: "rotation_binding.created",
      target: { type: "rotation_binding", id: bindingId },
      appRegistrationId: appId,
      details: {
        appRegistration: "Payroll API",
        keyVaultSecretName: "payroll-api",
        registeredVaultId: vaultId,
        registeredVault: "Payments prod",
      },
    }),
    // Robin has left the Organization since.
    entry({
      ...admin,
      id: "33",
      action: "member.removed",
      teamId: null,
      target: { type: "account", id: robin.accountId },
      details: { displayName: "Robin Diaz" },
    }),
  ];
  const objects: AuditObject[] = [
    { type: "account", id: sam.accountId },
    { type: "team", id: payments.id },
    { type: "app_registration", id: appId },
    { type: "rotation_binding", id: bindingId },
    { type: "key_vault", id: vaultId },
  ];

  it("links each that the API says the reader may open, three at most in a sentence", async () => {
    useAudit([
      {
        entries,
        nextCursor: null,
        objects: [...objects, { type: "account", id: robin.accountId }],
      },
    ]);
    renderApp("/o/contoso/audit");
    await screen.findByRole("row", { name: /Transferred Team ownership/ });
    const links = screen
      .getAllByRole("row")
      .slice(1)
      .map((row) =>
        within(row)
          .queryAllByRole("link")
          .map((l) => [l.getAttribute("aria-label"), l.getAttribute("href")]),
      );
    const samPage = `/o/contoso/members/${sam.accountId}`;
    const robinPage = `/o/contoso/members/${robin.accountId}`;
    const team = `/o/contoso/teams/${payments.id}`;
    expect(links).toEqual([
      [
        ["Sam Lee, member", samPage],
        ["Payments, Team", team],
        ["Robin Diaz, member", robinPage],
      ],
      [
        ["Payments, Team", team],
        ["Robin Diaz, member", robinPage],
        ["Sam Lee, member", samPage],
      ],
      [
        ["Payroll API, app registration", `/o/contoso/app-registrations/${appId}`],
        ["Payments, Team", team],
      ],
      // A binding's vault, where it's created (#294, D3).
      [
        ["Payroll API, app registration", `/o/contoso/app-registrations/${appId}`],
        [
          "payroll-api, Rotation binding",
          `/o/contoso/app-registrations/${appId}/bindings/${bindingId}`,
        ],
        ["Payments prod, Registered vault", `/o/contoso/key-vaults/${vaultId}`],
      ],
      [["Robin Diaz, member", robinPage]],
    ]);
  });

  it("names a member who's gone plain", async () => {
    useAudit([{ entries, nextCursor: null, objects }]);
    renderApp("/o/contoso/audit");
    const row = await screen.findByRole("row", {
      name: /Removed Robin Diaz from the Organization/,
    });
    expect(within(row).queryAllByRole("link")).toEqual([]);
    const added = screen.getByRole("row", { name: /Added Sam Lee/ });
    expect(
      within(added)
        .getAllByRole("link")
        .map((l) => l.textContent),
    ).toEqual(["Sam Lee", "Payments"]);
  });
});

describe("exporting the Organization audit log", () => {
  /** Catches the file the page hands the browser to save. */
  function catchSaves() {
    const saved: { name: string; blob: Blob }[] = [];
    const blobs = new Map<string, Blob>();
    vi.spyOn(URL, "createObjectURL").mockImplementation((blob) => {
      const url = `blob:test/${String(blobs.size)}`;
      blobs.set(url, blob as Blob);
      return url;
    });
    vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => undefined);
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      const blob = blobs.get(this.href);
      if (blob) saved.push({ name: this.download, blob });
    });
    return saved;
  }

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("downloads what the filters keep, in the format chosen", async () => {
    const saved = catchSaves();
    const asked: URLSearchParams[] = [];
    useAudit([{ entries: [claimed], nextCursor: null }]);
    server.use(
      handlers.orgAuditExport((url) => {
        asked.push(url.searchParams);
        return new HttpResponse("id,action\r\n3,app_registration.claimed\r\n", {
          headers: {
            "Content-Type": "text/csv; charset=utf-8",
            "Content-Disposition":
              'attachment; filename="lookout-audit-contoso-20261117T093000Z.csv"',
          },
        });
      }),
    );
    renderApp(`/o/contoso/audit?group=claims&teamId=${payments.id}`);
    await screen.findByRole("row", { name: /Claimed Payroll API/ });

    await userEvent.click(screen.getByRole("button", { name: "Export" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Download CSV" }));

    await waitFor(() => {
      expect(saved).toHaveLength(1);
    });
    expect(saved[0]?.name).toBe("lookout-audit-contoso-20261117T093000Z.csv");
    expect(await saved[0]?.blob.text()).toBe("id,action\r\n3,app_registration.claimed\r\n");
    expect(asked[0]?.get("format")).toBe("csv");
    expect(asked[0]?.get("group")).toBe("claims");
    expect(asked[0]?.get("teamId")).toBe(payments.id);
  });

  it("keeps focus on Export while a format chosen with the keyboard downloads", async () => {
    const saved = catchSaves();
    let respond: () => void = () => undefined;
    const answered = new Promise<void>((resolve) => {
      respond = resolve;
    });
    useAudit([{ entries: [claimed], nextCursor: null }]);
    server.use(
      handlers.orgAuditExport(async () => {
        await answered;
        return HttpResponse.json([claimed], {
          headers: { "Content-Disposition": 'attachment; filename="audit.json"' },
        });
      }),
    );
    renderApp("/o/contoso/audit");
    await screen.findByRole("row", { name: /Claimed Payroll API/ });

    const exportButton = screen.getByRole("button", { name: "Export" });
    exportButton.focus();
    await userEvent.keyboard("{Enter}");
    await screen.findByRole("menuitem", { name: "Download CSV" });
    await userEvent.keyboard("{ArrowDown}");
    await waitFor(() => {
      expect(screen.getByRole("menuitem", { name: "Download JSON" })).toHaveFocus();
    });
    await userEvent.keyboard("{Enter}");

    // While it downloads, Export is busy but keeps focus.
    await waitFor(() => {
      expect(exportButton).toHaveAttribute("aria-busy", "true");
    });
    expect(exportButton).toHaveFocus();
    expect(exportButton).not.toBeDisabled();
    expect(exportButton).toHaveAttribute("aria-disabled", "true");

    respond();
    await waitFor(() => {
      expect(saved).toHaveLength(1);
    });
    await waitFor(() => {
      expect(exportButton).not.toHaveAttribute("aria-busy");
    });
    expect(exportButton).toHaveFocus();
    expect(saved[0]?.name).toBe("audit.json");
  });

  it("says how to narrow a download that's over the cap", async () => {
    catchSaves();
    useAudit([{ entries: [claimed], nextCursor: null }]);
    const message =
      "These filters keep more than 10,000 audit entries, the most one download holds. Narrow the date range, or add filters, and download again.";
    server.use(
      handlers.orgAuditExport(() =>
        HttpResponse.json({ code: "audit_export_too_large", message }, { status: 400 }),
      ),
    );
    renderApp("/o/contoso/audit");
    await screen.findByRole("row", { name: /Claimed Payroll API/ });

    await userEvent.click(screen.getByRole("button", { name: "Export" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Download JSON" }));

    expect(await screen.findByText(message)).toBeInTheDocument();

    // Changing the filters clears it.
    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: "Action" }),
      "action:app_registration.claimed",
    );
    await waitFor(() => {
      expect(screen.queryByText(message)).not.toBeInTheDocument();
    });
  });
});
