import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it, vi } from "vitest";

import type { AppRegistration, AppRegistrationDetail, EntraTenant, Team } from "../../api/client";
import { CSRF_HEADER } from "../../api/client";
import {
  contoso,
  handlers,
  manyTeams,
  testMeWithOrgs,
  selfRotation,
  summary,
} from "../../test/handlers";
import { builtinDefaults } from "../../rotationPolicy";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const day = 24 * 60 * 60 * 1000;
const inDays = (n: number) => new Date(Date.now() + n * day).toISOString();

const tenant: EntraTenant = {
  tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  displayName: "Contoso production",
  usersMaySignIn: false,
  connection: {
    clientId: "bbbbbbbb-2222-4222-8222-222222222222",
    clientSecretSetAt: "2026-11-10T09:00:00Z",
    clientSecretUnreadable: null,
  },
  writeMode: {
    mode: "owned_only",
    grantedPermissions: ["Application.Read.All", "Application.ReadWrite.OwnedBy"],
    checkedAt: "2026-11-15T12:00:00Z",
  },
  passwordLifetime: { status: "not_set", maxLifetime: null, days: null },
  sync: {
    inProgress: false,
    lastStartedAt: null,
    lastFinishedAt: null,
    lastSucceededAt: null,
    lastFullSyncAt: null,
    lastError: null,
    lastErrorAt: null,
    failingSince: null,
    lagSeconds: null,
    mode: "delta",
    intervalSeconds: 60,
    modeChangedAt: null,
  },
  selfRotation: selfRotation(),
  appRegistrationCount: 2,
  createdAt: "2026-11-10T09:00:00Z",
};

const payroll: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: tenant.tenantId,
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "Payroll API",
  createdInEntraAt: "2026-01-01T00:00:00Z",
  ownerObjectIds: ["f1f1f1f1-0000-4000-8000-000000000001"],
  isEntraConnection: false,
  lookoutIsOwner: false,
  writeAccess: false,
  teamId: null,
  teamName: null,
  claimedAt: null,
  managed: false,
  management: "unmanaged",
  unmanagedClientSecrets: 0,
  exemptClientSecrets: 0,
  exemption: null,
  isMailConnection: false,
  isKeyVaultConnection: false,
  selfRotation: null,
  deletedInEntraAt: "2026-11-14T00:00:00Z",
  lastSyncedAt: "2026-11-15T12:00:00Z",
  refreshedAt: null,
  clientSecretCount: 2,
  rotationBindings: { total: 0, needingAttention: 0, rotating: 0 },
  nextExpiryAt: inDays(20),
  clientSecrets: [
    {
      id: "a1a1a1a1-0000-4000-8000-000000000001",
      keyId: "a2a2a2a2-0000-4000-8000-000000000001",
      displayName: "payroll-prod",
      hint: "Abc",
      startAt: "2026-01-01T00:00:00Z",
      endAt: inDays(20),
      managed: false,
      superseded: false,
      orphaned: false,
      exemption: null,
    },
    {
      id: "a1a1a1a1-0000-4000-8000-000000000002",
      keyId: "a2a2a2a2-0000-4000-8000-000000000002",
      displayName: "payroll-old",
      hint: "Xyz",
      startAt: "2025-01-01T00:00:00Z",
      endAt: inDays(-3),
      managed: false,
      superseded: false,
      orphaned: false,
      exemption: null,
    },
  ],
  certificates: [
    {
      id: "b1b1b1b1-0000-4000-8000-000000000001",
      keyId: "b2b2b2b2-0000-4000-8000-000000000001",
      displayName: "CN=payroll",
      endAt: inDays(300),
    },
  ],
};

const connection: AppRegistration = {
  ...payroll,
  id: "c1c1c1c1-0000-4000-8000-000000000002",
  displayName: "Lookout Entra connection",
  isEntraConnection: true,
  lookoutIsOwner: true,
  writeAccess: true,
  deletedInEntraAt: null,
  clientSecretCount: 0,
  nextExpiryAt: null,
  clientSecrets: [],
  certificates: [],
};

const emptyNote = { body: "", version: 0, updatedAt: null, updatedBy: null };

function detail(over: Partial<AppRegistrationDetail> = {}): AppRegistrationDetail {
  return {
    appRegistration: payroll,
    note: emptyNote,
    clientSecretNotes: [],
    clientSecretCleanups: [],
    canEditNotes: true,
    claimRequests: [],
    bindings: [],
    canManageBindings: false,
    canExempt: false,
    rotationPropagationWaitSeconds: 600,
    canSeeActivity: false,
    ...over,
  };
}

function useOrg() {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [tenant] }),
    handlers.teams({ teams: [] }),
    // The Rotation bindings tab asks for them.
    handlers.orgDefaults(builtinDefaults()),
  );
}

/** Has the list measure its width, which it does with a ResizeObserver, as width. */
function stubWidth(width: number) {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(private readonly callback: ResizeObserverCallback) {}
      observe() {
        this.callback(
          [{ contentRect: { width } } as ResizeObserverEntry],
          this as unknown as ResizeObserver,
        );
      }
      disconnect() {
        // Nothing to stop.
      }
    },
  );
}

/** Payroll API as a Team claims it, with these Rotation bindings. */
function claimedWith(rotationBindings: AppRegistration["rotationBindings"]): AppRegistration {
  return {
    ...payroll,
    teamId: "0a0a0a0a-0000-4000-8000-000000000001",
    teamName: "Payments",
    claimedAt: "2026-11-01T00:00:00Z",
    managed: true,
    management: "managed",
    unmanagedClientSecrets: 0,
    exemptClientSecrets: 0,
    exemption: null,
    deletedInEntraAt: null,
    rotationBindings,
  };
}

describe("the master list", () => {
  it("sends the filters in the URL to the API, and shows each app registration's badges", async () => {
    const asked: URLSearchParams[] = [];
    useOrg();
    server.use(
      handlers.appRegistrations(
        { appRegistrations: [connection, payroll], nextCursor: null, total: 2 },
        (r) => asked.push(new URL(r.url).searchParams),
      ),
    );
    renderApp(
      "/o/contoso/app-registrations?expiringWithinDays=30&claimed=false&name=pay&sort=bogus",
    );

    // The search's count is of the whole list it searches, here as filtered.
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(
        /^2 of 2 app registrations · matching these filters · “pay”$/,
      );
    });
    expect(screen.getByRole("heading", { level: 1, name: "App registrations" })).toBeVisible();
    expect(asked.map((q) => Object.fromEntries(q))).toEqual(
      expect.arrayContaining([
        {
          expiringWithinDays: "30",
          claimed: "false",
          name: "pay",
          // The table's rows at a time, 25 unless this browser chose another.
          limit: "25",
        },
        // The whole list a search is of: the filters, without the search.
        { expiringWithinDays: "30", claimed: "false", limit: "1" },
      ]),
    );
    const payrollRow = screen.getByRole("row", { name: /Payroll API/ });
    expect(within(payrollRow).getByText("Deleted in Entra")).toBeInTheDocument();
    expect(within(payrollRow).getByText("Unclaimed")).toBeInTheDocument();
    expect(within(payrollRow).getByText("Contoso production")).toBeInTheDocument();
    expect(
      within(payrollRow).getByRole("button", { name: "No: deleted in Entra" }),
    ).toBeInTheDocument();
    const connRow = screen.getByRole("row", { name: /Lookout Entra connection/ });
    expect(within(connRow).getByText("Lookout connection")).toBeInTheDocument();
    expect(within(connRow).queryByText("Unmanaged")).toBeNull();
    expect(
      within(connRow).getByRole("button", { name: "Yes, as an Entra owner" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: "Search app registrations" })).toHaveValue("pay");
    expect(screen.getByRole("combobox", { name: "Team" })).toHaveValue("unclaimed");
  });

  it("filters by management, and reads the yes-or-no Managed filter of older links", async () => {
    const asked: URLSearchParams[] = [];
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
    );
    const { unmount } = renderApp("/o/contoso/app-registrations?managed=true");
    const chip = await screen.findByRole("combobox", { name: "Management" });
    // Partially managed is managed too, so that's what managed=true keeps.
    expect(chip).toHaveDisplayValue("Managed, Partially managed or Exempt");
    expect(
      screen.getByRole("button", { name: "Remove filter: Managed, Partially managed or Exempt" }),
    ).toBeInTheDocument();
    expect(
      within(chip)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual([
      "Any management",
      "Managed",
      "Partially managed",
      "Exempt",
      "Unmanaged",
      "Managed, Partially managed or Exempt",
    ]);

    await userEvent.selectOptions(chip, "partially_managed");
    await waitFor(() => {
      expect(asked.at(-1)?.getAll("management")).toEqual(["partially_managed"]);
    });
    expect(asked.at(-1)?.has("managed")).toBe(false);
    expect(
      screen.getByRole("button", { name: "Remove filter: Partially managed" }),
    ).toBeInTheDocument();
    // The odd one out is gone once it isn't what's chosen.
    expect(within(chip).getAllByRole("option")).toHaveLength(5);

    await userEvent.selectOptions(chip, "any");
    await waitFor(() => {
      expect(asked.at(-1)?.has("management")).toBe(false);
    });
    unmount();

    // The Overview's Unmanaged app registrations card links to managed=false.
    renderApp("/o/contoso/app-registrations?managed=false");
    expect(await screen.findByRole("combobox", { name: "Management" })).toHaveValue("unmanaged");
    unmount();
  });

  it("asks for any of the statuses in a link", async () => {
    const asked: URLSearchParams[] = [];
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
    );
    renderApp(
      `/o/contoso/app-registrations?management=${encodeURIComponent(JSON.stringify(["unmanaged", "partially_managed"]))}`,
    );
    const chip = await screen.findByRole("combobox", { name: "Management" });
    expect(chip).toHaveDisplayValue("Partially managed or Unmanaged");
    await waitFor(() => {
      expect(asked.at(-1)?.getAll("management")).toEqual(["partially_managed", "unmanaged"]);
    });
  });

  it("says how many client secrets make a row Partially managed, linking to them", async () => {
    useOrg();
    const claimed = {
      ...payroll,
      deletedInEntraAt: null,
      teamId: "0a0a0a0a-0000-4000-8000-000000000001",
      teamName: "Payments",
      claimedAt: "2026-11-10T00:00:00Z",
      managed: true,
    };
    server.use(
      handlers.appRegistrations({
        appRegistrations: [
          {
            ...claimed,
            management: "partially_managed",
            unmanagedClientSecrets: 2,
            rotationBindings: { total: 1, needingAttention: 0, rotating: 1 },
          },
          {
            ...claimed,
            id: "c1c1c1c1-0000-4000-8000-000000000301",
            displayName: "Ledger Export",
            management: "partially_managed",
            unmanagedClientSecrets: 1,
          },
          {
            ...claimed,
            id: "c1c1c1c1-0000-4000-8000-000000000302",
            displayName: "Invoice Worker",
            management: "managed",
            unmanagedClientSecrets: 0,
            exemptClientSecrets: 0,
            exemption: null,
          },
        ],
        nextCursor: null,
        total: 3,
      }),
    );
    renderApp("/o/contoso/app-registrations");
    const row = await screen.findByRole("row", { name: /Payroll API/ });
    const hint = within(row).getByText(/rotating/).parentElement as HTMLElement;
    // As short as the header's Pill, and named in full.
    expect(hint).toHaveTextContent(/^1 Rotation binding · 1 rotating · 2 unmanaged$/);
    const link = within(row).getByRole("link", {
      name: "2 unmanaged client secrets of Payroll API",
    });
    expect(link).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations/${payroll.id}?tab=client-secrets`,
    );

    const ledger = screen.getByRole("row", { name: /Ledger Export/ });
    expect(within(ledger).getByText(/^No Rotation bindings/).parentElement).toHaveTextContent(
      /^No Rotation bindings · 1 unmanaged$/,
    );
    expect(
      within(ledger).getByRole("link", { name: "1 unmanaged client secret of Ledger Export" }),
    ).toHaveTextContent(/^1 unmanaged$/);
    // A Managed row says nothing of them.
    const invoice = screen.getByRole("row", { name: /Invoice Worker/ });
    expect(within(invoice).queryByText(/unmanaged/)).toBeNull();
  });

  it("says how many client secrets of a claimed row are exempt, as plain text, and its status", async () => {
    useOrg();
    const claimed = {
      ...payroll,
      deletedInEntraAt: null,
      teamId: "0a0a0a0a-0000-4000-8000-000000000001",
      teamName: "Payments",
      claimedAt: "2026-11-10T00:00:00Z",
      managed: true,
    };
    server.use(
      handlers.appRegistrations({
        appRegistrations: [
          {
            ...claimed,
            management: "partially_managed",
            unmanagedClientSecrets: 2,
            exemptClientSecrets: 1,
            rotationBindings: { total: 1, needingAttention: 0, rotating: 0 },
          },
          {
            ...claimed,
            id: "c1c1c1c1-0000-4000-8000-000000000303",
            displayName: "Vendor SSO Bridge",
            management: "exempt",
            unmanagedClientSecrets: 0,
            exemptClientSecrets: 2,
          },
        ],
        nextCursor: null,
        total: 2,
      }),
    );
    renderApp("/o/contoso/app-registrations");
    const row = await screen.findByRole("row", { name: /Payroll API/ });
    const hint = within(row)
      .getByText(/1 Rotation binding/)
      .closest("span.text-xs");
    // Short, to keep the row to one line, and heard in full.
    expect(hint).toHaveTextContent(/^1 Rotation binding · 2 unmanaged · 1 exempt client secret$/);
    expect(within(hint as HTMLElement).getByText("client secret")).toHaveClass("sr-only");
    expect(within(row).queryByRole("link", { name: /exempt/ })).toBeNull();

    const vendor = screen.getByRole("row", { name: /Vendor SSO Bridge/ });
    expect(within(vendor).getByText("Exempt")).toBeVisible();
    expect(
      within(vendor)
        .getByText(/^No Rotation bindings/)
        .closest("span.text-xs"),
    ).toHaveTextContent(/^No Rotation bindings · 2 exempt client secrets$/);
  });

  it("searches, marks the match and narrows the rows on screen while the server answers", async () => {
    let answer: () => void = () => undefined;
    const answered = new Promise<void>((resolve) => {
      answer = resolve;
    });
    const asked: URLSearchParams[] = [];
    useOrg();
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/app-registrations", async ({ request }) => {
        const q = new URL(request.url).searchParams;
        asked.push(q);
        const name = q.get("name");
        if (name !== null) await answered;
        const found = name === null ? [connection, payroll] : [payroll];
        return HttpResponse.json({
          appRegistrations: found,
          nextCursor: null,
          total: found.length,
        });
      }),
    );
    renderApp("/o/contoso/app-registrations");
    await screen.findByRole("link", { name: "Lookout Entra connection" });
    const sort = screen.getByRole("combobox", { name: "Sort" });
    expect(within(sort).queryByRole("option", { name: "Best match first" })).toBeNull();

    await userEvent.type(
      screen.getByRole("searchbox", { name: "Search app registrations" }),
      "payroll",
    );
    expect(screen.getByRole("status")).toHaveTextContent(/^Searching 2 app registrations…$/);
    expect(screen.queryByRole("link", { name: "Lookout Entra connection" })).toBeNull();
    expect(
      within(screen.getByRole("link", { name: "Payroll API" })).getByText("Payroll").tagName,
    ).toBe("MARK");

    answer();
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(
        /^1 of 2 app registrations · “payroll”$/,
      );
    });
    // Best match first, as no sort was chosen; the API ranks.
    expect(sort).toHaveValue("best");
    expect(asked.find((q) => q.get("name") === "payroll")?.has("sort")).toBe(false);

    // A sort chosen wins over the ranking, and Best match first goes back to it.
    await userEvent.selectOptions(sort, "name:asc");
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).get("sort")).toBe("name");
    });
    await waitFor(() => {
      expect(asked.at(-1)?.get("sort")).toBe("name");
    });
    expect(sort).toHaveValue("name:asc");
    await userEvent.selectOptions(sort, "best");
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).has("sort")).toBe(false);
    });
    expect(new URLSearchParams(window.location.search).get("name")).toBe("payroll");
  });

  it("lists the closest, unmarked, when nothing matches the search, and says so", async () => {
    useOrg();
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/app-registrations", ({ request }) =>
        HttpResponse.json(
          new URL(request.url).searchParams.get("name") === "payrolk"
            ? { appRegistrations: [payroll], nextCursor: null, total: 0, closeMatches: true }
            : { appRegistrations: [connection, payroll], nextCursor: null, total: 2 },
        ),
      ),
    );
    renderApp("/o/contoso/app-registrations?name=payrolk");
    expect(
      await screen.findByText("Nothing matches “payrolk” exactly. These are close."),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(
        /^0 of 2 app registrations · “payrolk” · showing the closest$/,
      );
    });
    expect(screen.getByRole("link", { name: "Payroll API" }).querySelector("mark")).toBeNull();
  });

  it("says when nothing matches the search, and Clear search empties it", async () => {
    useOrg();
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/app-registrations", ({ request }) =>
        HttpResponse.json(
          new URL(request.url).searchParams.get("name") === "qzx"
            ? { appRegistrations: [], nextCursor: null, total: 0, closeMatches: false }
            : { appRegistrations: [connection, payroll], nextCursor: null, total: 2 },
        ),
      ),
    );
    renderApp("/o/contoso/app-registrations?name=qzx");
    expect(await screen.findByText("No app registration matches “qzx”")).toBeInTheDocument();
    expect(
      screen.getByText("The search looks at names and application (client) IDs."),
    ).toBeInTheDocument();
    // The empty state's button, beside the box's ✕ of the same name.
    const clear = screen
      .getAllByRole("button", { name: "Clear search" })
      .find((b) => b.textContent === "Clear search");
    if (!clear) throw new Error("no Clear search button in the empty state");
    await userEvent.click(clear);
    await screen.findByRole("link", { name: "Payroll API" });
    expect(new URLSearchParams(window.location.search).has("name")).toBe(false);
    expect(screen.getByRole("searchbox", { name: "Search app registrations" })).toHaveFocus();
  });

  it("puts a changed filter in the URL and asks the API for it", async () => {
    const asked: URLSearchParams[] = [];
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
    );
    renderApp("/o/contoso/app-registrations");
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(/^1 app registration$/);
    });

    await userEvent.click(screen.getByRole("button", { name: "More filters" }));
    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: "Expired client secrets" }),
      "yes",
    );
    await waitFor(() => {
      expect(window.location.search).toContain("hasExpiredClientSecrets=true");
    });
    await waitFor(() => {
      expect(asked.at(-1)?.get("hasExpiredClientSecrets")).toBe("true");
    });

    await userEvent.type(
      screen.getByRole("searchbox", { name: "Search app registrations" }),
      "Payroll",
    );
    await waitFor(() => {
      expect(asked.at(-1)?.get("name")).toBe("Payroll");
    });
    expect(new URLSearchParams(window.location.search).get("name")).toBe("Payroll");
  });

  it("filters by any of more Teams than the API lists at once, by name", async () => {
    const asked: URLSearchParams[] = [];
    const teams = manyTeams(600).map((t) => ({ ...t, canManage: true }));
    const linked = teams[549];
    const found = teams[576];
    if (!linked || !found) throw new Error("too few Teams");
    useOrg();
    server.use(
      handlers.teams({ teams }),
      handlers.teamsById(teams),
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
    );
    // From a link, a Team past the first 500 shows by name.
    renderApp(`/o/contoso/app-registrations?teamId=${linked.id}`);
    const chips = await screen.findByRole("list", { name: "Active filters" });
    expect(await within(chips).findByText("Team 0550")).toBeInTheDocument();
    const team = screen.getByRole("combobox", { name: "Team" });
    expect(team).toHaveValue(linked.id);
    expect(within(team).getByRole("option", { selected: true })).toHaveTextContent("Team 0550");

    // Another is found by name, under More filters.
    await userEvent.click(screen.getByRole("button", { name: "More filters" }));
    await userEvent.type(screen.getByRole("combobox", { name: "Claimed by" }), "0577");
    await userEvent.click(await screen.findByRole("option", { name: "Team 0577" }));
    await waitFor(() => {
      expect(asked.at(-1)?.get("teamId")).toBe(found.id);
    });
    expect(await within(chips).findByText("Team 0577")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Claimed by" })).toHaveValue("");
  });

  it("tones each expiry pill by how soon it is", async () => {
    useOrg();
    const expiring = (n: number): AppRegistration => ({
      ...payroll,
      id: `c1c1c1c1-0000-4000-8000-0000000001${String(n).padStart(2, "0")}`,
      displayName: `Expires ${String(n)}`,
      deletedInEntraAt: null,
      nextExpiryAt: inDays(n),
    });
    server.use(
      handlers.appRegistrations({
        appRegistrations: [expiring(6), expiring(29), expiring(31)],
        nextCursor: null,
        total: 3,
      }),
    );
    renderApp("/o/contoso/app-registrations");
    const pill = async (n: number) =>
      within(
        await screen.findByRole("row", { name: new RegExp(`Expires ${String(n)}`) }),
      ).getByText(`Expires in ${String(n)} days`);
    expect(await pill(6)).toHaveClass("bg-danger-soft");
    expect(await pill(29)).toHaveClass("bg-warning-soft");
    expect(await pill(31)).toHaveClass("bg-neutral-soft");
  });

  it("shows a row's most severe pill, and +N for the rest", async () => {
    useOrg();
    const app = (n: number, over: Partial<AppRegistration>): AppRegistration => ({
      ...payroll,
      id: `c1c1c1c1-0000-4000-8000-0000000002${String(n).padStart(2, "0")}`,
      displayName: `App ${String(n)}`,
      deletedInEntraAt: null,
      ...over,
    });
    const conn = {
      isEntraConnection: true,
      writeAccess: true,
      lookoutIsOwner: true,
      managed: true,
      management: "managed",
    } as const;
    server.use(
      handlers.appRegistrations({
        appRegistrations: [
          app(1, {
            managed: true,
            management: "managed",
            deletedInEntraAt: "2026-11-14T00:00:00Z",
          }),
          app(2, { ...conn, selfRotation: selfRotation({ status: "rotation_failing" }) }),
          app(3, { ...conn, selfRotation: selfRotation({ status: "blocked" }) }),
          app(4, { managed: false, management: "unmanaged" }),
          app(5, { ...conn, selfRotation: selfRotation({ status: "scheduled" }) }),
          app(6, {
            ...conn,
            managed: false,
            management: "unmanaged",
            selfRotation: selfRotation({ status: "disabled" }),
          }),
          app(7, { managed: true, management: "managed" }),
          app(8, { managed: true, management: "partially_managed", unmanagedClientSecrets: 2 }),
          app(9, {
            managed: true,
            management: "partially_managed",
            unmanagedClientSecrets: 1,
            deletedInEntraAt: "2026-11-14T00:00:00Z",
          }),
        ],
        nextCursor: null,
        total: 9,
      }),
    );
    renderApp("/o/contoso/app-registrations");
    // Each row: the pill it shows, read in full and seen in short, and
    // what +N says it hides.
    const expected: [string, string, string, string | null][] = [
      ["App 1", "Deleted in Entra", "Deleted in Entra", "1 more: Managed"],
      [
        "App 2",
        "Self-rotation: Failing",
        "Self-rotation failing",
        "2 more: Lookout connection, Managed",
      ],
      [
        "App 3",
        "Self-rotation: Can’t rotate",
        "Can’t self-rotate",
        "2 more: Lookout connection, Managed",
      ],
      ["App 4", "Unmanaged", "Unmanaged", null],
      ["App 5", "Lookout connection", "Connection", "2 more: Self-rotation: On, Managed"],
      ["App 6", "Lookout connection", "Connection", "2 more: Self-rotation: Off, Unmanaged"],
      ["App 7", "Managed", "Managed", null],
      // Partially managed ranks where Unmanaged does, and its row's Pill is
      // the two words, read with how many.
      ["App 8", "Partially managed: 2 unmanaged client secrets", "Partially managed", null],
      [
        "App 9",
        "Deleted in Entra",
        "Deleted in Entra",
        "1 more: Partially managed: 1 unmanaged client secret",
      ],
    ];
    for (const [name, shown, short, more] of expected) {
      const link = await screen.findByRole("link", { name });
      const cell = link.closest("td") as HTMLElement;
      // One pill shows, on the line under the name, never on its line; the
      // rest are only in +N's name, not in the tree.
      const pill = cell.querySelector(".rounded-pill:not(button)");
      expect(link.closest("[data-name]")).not.toContainElement(pill as HTMLElement);
      expect(pill?.closest("[data-name]")).toBeNull();
      expect(pill).toHaveTextContent(shown === short ? shown : `${short}${shown}`);
      if (shown !== short) {
        // The short form is what's seen; the full label is what's read.
        expect(within(cell).getByText(short)).toHaveAttribute("aria-hidden", "true");
        expect(within(cell).getByText(short)).toHaveAttribute("title", shown);
        expect(within(cell).getByText(shown)).toHaveClass("sr-only");
      }
      const plus = within(cell).queryByRole("button", { name: /more:/ });
      if (more === null) {
        expect(plus).toBeNull();
      } else {
        expect(plus).toHaveAccessibleName(more);
        expect(plus).toHaveTextContent(`+${more.slice(0, 1)}`);
      }
      expect(cell.querySelectorAll(".rounded-pill:not(button)")).toHaveLength(1);
    }
  });

  it("lists the pills behind +N when it's clicked or tapped", async () => {
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }),
    );
    renderApp("/o/contoso/app-registrations");
    const plus = await screen.findByRole("button", { name: "1 more: Unmanaged" });
    await userEvent.click(plus);
    const more = screen.getByRole("dialog", { name: "More about Payroll API" });
    expect(within(more).getByText("Unmanaged")).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    expect(more).not.toBeInTheDocument();
    expect(plus).toHaveFocus();
  });

  it.each([
    [1000, ["Name", "Team", "Client secrets", "Next expiry", "Write access"], []],
    [700, ["Name", "Next expiry", "Write access"], ["Team", "Client secrets"]],
    // On a phone the Team is under the name.
    [358, ["Name"], ["Client secrets", "Write access"]],
  ])(
    "at %dpx, shows the columns that fit, and the rest when a row is expanded",
    async (width, shown, moved) => {
      stubWidth(width);
      try {
        useOrg();
        server.use(
          handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }),
        );
        renderApp("/o/contoso/app-registrations");
        const row = await screen.findByRole("row", { name: /Payroll API/ });
        const [box, ...rest] = screen.getAllByRole("columnheader");
        // The first is the box column's: the heading's box, and no text (bulk-actions.md §5).
        expect(box).toHaveTextContent(/^$/);
        expect(
          within(box as HTMLElement).getByRole("checkbox", { name: "Select all 1 shown" }),
        ).toBeInTheDocument();
        const headings = rest
          .map((h) => h.textContent)
          .filter((t) => t !== "Expand" && t !== "Actions");
        expect(headings).toEqual(shown);
        // The next expiry always shows: in its column, or under the name.
        expect(within(row).getByText("Expires in 20 days")).toBeInTheDocument();
        // The Entra tenant has no column: it's under the name, at any width.
        const name = within(row).getByRole("link", { name: "Payroll API" });
        expect(name.closest("td")).toHaveTextContent("Contoso production");
        // On a phone, with the Team after it, or Unclaimed (§6.5): each a
        // Name of its own, so a long tenant can't hide the Team. The tenant
        // is one line, and the "·" after it is drawn, not text.
        if (width < 640) {
          const tenantName = within(row).getByText("Contoso production");
          const names = [...(tenantName.closest("div")?.querySelectorAll("[data-name]") ?? [])];
          expect(names.map((n) => [n.textContent, n.getAttribute("data-lines")])).toEqual([
            ["Contoso production", "1"],
            ["Unclaimed", "2"],
          ]);
          expect(tenantName).toHaveAttribute("data-after", "\u00a0·");
        }
        await userEvent.click(
          within(row).getByRole("button", { name: "Show the client secrets of Payroll API" }),
        );
        const details = row.nextElementSibling as HTMLElement;
        const terms = [...details.querySelectorAll("dt")].map((dt) => dt.textContent);
        expect(terms).toEqual(moved);
      } finally {
        vi.unstubAllGlobals();
      }
    },
  );

  it.each([
    [
      "several, one rotating",
      { total: 6, needingAttention: 3, rotating: 1 },
      "6 Rotation bindings · 1 rotating",
      "3 need attention",
    ],
    [
      "one that needs attention",
      { total: 1, needingAttention: 1, rotating: 0 },
      "1 Rotation binding",
      "1 needs attention",
    ],
    [
      "none of concern",
      { total: 2, needingAttention: 0, rotating: 0 },
      "2 Rotation bindings",
      null,
    ],
    ["none", { total: 0, needingAttention: 0, rotating: 0 }, "No Rotation bindings", null],
  ])(
    "says under its name which Rotation bindings an app registration has: %s",
    async (_, counts, line, attention) => {
      useOrg();
      const app = claimedWith(counts);
      server.use(
        handlers.appRegistrations({ appRegistrations: [app], nextCursor: null, total: 1 }),
      );
      renderApp("/o/contoso/app-registrations");
      const row = await screen.findByRole("row", { name: /Payroll API/ });
      // On the line under the name, in its cell, after its Pills and its
      // Entra tenant, and last.
      const cell = within(row).getByRole("link", { name: "Payroll API" }).closest("td");
      const under = cell?.lastElementChild as HTMLElement;
      expect(under).toHaveTextContent(
        new RegExp(`^Managed${attention ?? ""}Contoso production${line}$`),
      );
      const hint = within(under)
        .getByText(new RegExp(`^${line.split(" · ")[0] ?? ""}`))
        .closest("span.text-xs");
      expect(hint).toHaveTextContent(new RegExp(`^${line}$`));
      expect(under.lastElementChild).toBe(hint);
      // The Entra tenant, one line, with a "·" drawn after it, as its
      // Rotation bindings follow.
      const tenantName = within(under).getByText("Contoso production");
      expect(tenantName.closest("[data-name]")).toHaveAttribute("data-lines", "1");
      expect(tenantName).toHaveAttribute("data-after", "\u00a0·");
      // The name and the count, and nothing else, open the app registration's
      // page, on its Rotation bindings.
      const page = `/o/contoso/app-registrations/${app.id}`;
      const links = within(row)
        .getAllByRole("link")
        .filter((a) => a.getAttribute("href") === page)
        .map((a) => a.getAttribute("aria-label") ?? a.textContent);
      const count = `${line.split(" · ")[0] ?? ""} of Payroll API`;
      expect(links).toEqual([
        "Payroll API",
        ...(counts.total > 0 ? [attention ? `${count}, ${attention}` : count] : []),
      ]);
      const pills = within(row).queryAllByText(/attention/);
      expect(pills.map((p) => p.textContent)).toEqual(attention ? [attention] : []);
    },
  );

  it("says nothing of Rotation bindings where no Team claims it and there's none", async () => {
    useOrg();
    server.use(
      handlers.appRegistrations({
        // A connection's is managed by its self-rotation.
        appRegistrations: [payroll, { ...connection, managed: true, management: "managed" }],
        nextCursor: null,
        total: 2,
      }),
    );
    renderApp("/o/contoso/app-registrations");
    for (const name of [/Payroll API/, /Lookout Entra connection/]) {
      const row = await screen.findByRole("row", { name });
      expect(within(row).queryByText(/Rotation binding/)).toBeNull();
      // So nothing follows the Entra tenant: no "·" after it.
      expect(within(row).getByText("Contoso production")).not.toHaveAttribute("data-after");
    }
  });

  it("still says which Rotation bindings an unclaimed one has", async () => {
    useOrg();
    server.use(
      handlers.appRegistrations({
        appRegistrations: [
          { ...payroll, rotationBindings: { total: 1, needingAttention: 1, rotating: 0 } },
        ],
        nextCursor: null,
        total: 1,
      }),
    );
    renderApp("/o/contoso/app-registrations");
    const row = await screen.findByRole("row", { name: /Payroll API/ });
    expect(
      within(row).getByRole("link", {
        name: "1 Rotation binding of Payroll API, 1 needs attention",
      }),
    ).toBeInTheDocument();
    expect(within(row).getByText("1 needs attention")).toBeInTheDocument();
  });

  it.each([1216, 1000, 700, 358])(
    "at %dpx, shows once how many need attention, after the management Pill, under the name",
    async (width) => {
      stubWidth(width);
      try {
        useOrg();
        const app = claimedWith({ total: 6, needingAttention: 3, rotating: 1 });
        server.use(
          handlers.appRegistrations({ appRegistrations: [app], nextCursor: null, total: 1 }),
        );
        renderApp("/o/contoso/app-registrations");
        const row = await screen.findByRole("row", { name: /Payroll API/ });
        const pill = within(row).getByText("3 need attention");
        expect(pill.previousElementSibling).toHaveTextContent(/^Managed$/);
        expect(pill.closest("[data-name]")).toBeNull();
      } finally {
        vi.unstubAllGlobals();
      }
    },
  );

  it("says a connection's app registration can't be claimed", async () => {
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [connection], nextCursor: null, total: 1 }),
    );
    renderApp("/o/contoso/app-registrations");
    const row = await screen.findByRole("row", { name: /Lookout Entra connection/ });
    expect(within(row).getByText("Can’t be claimed")).toBeInTheDocument();
  });

  it("shows write access as a pill only when Lookout can't rotate", async () => {
    useOrg();
    server.use(
      handlers.appRegistrations({
        appRegistrations: [connection, payroll],
        nextCursor: null,
        total: 2,
      }),
    );
    renderApp("/o/contoso/app-registrations");
    const payrollRow = await screen.findByRole("row", { name: /Payroll API/ });
    // A short No, as a pill, that says why when pressed or tapped.
    const no = within(payrollRow).getByRole("button", { name: "No: deleted in Entra" });
    expect(no).toHaveTextContent(/^No$/);
    expect(no).toHaveClass("bg-warning-soft");
    await userEvent.click(no);
    const why = screen.getByRole("dialog", { name: "Write access of Payroll API" });
    expect(why).toHaveTextContent("No: deleted in Entra");
    await userEvent.keyboard("{Escape}");
    expect(no).toHaveFocus();
    // A plain Yes, likewise, when there's more to it.
    const connRow = screen.getByRole("row", { name: /Lookout Entra connection/ });
    const yes = within(connRow).getByRole("button", { name: "Yes, as an Entra owner" });
    expect(yes).toHaveTextContent(/^Yes$/);
    expect(yes).not.toHaveClass("rounded-pill");
  });

  it("puts Claim and Request side by side in one action group", async () => {
    useOrg();
    server.use(
      handlers.teams({
        teams: [
          {
            id: "7e7e7e7e-0000-4000-8000-000000000001",
            name: "Payments",
            createdAt: "2026-11-01T00:00:00Z",
            memberCount: 1,
            owners: [{ id: testMeWithOrgs.account.id, displayName: "Avery Operator" }],
            myRole: "owner",
            canManage: true,
            myMembershipRequest: null,
          },
        ],
      }),
      handlers.appRegistrations({
        appRegistrations: [{ ...payroll, deletedInEntraAt: null }],
        nextCursor: null,
        total: 1,
      }),
    );
    renderApp("/o/contoso/app-registrations");
    const claim = await screen.findByRole("button", { name: "Claim Payroll API" });
    const request = screen.getByRole("button", { name: "Request Payroll API" });
    expect(claim.parentElement).toBe(request.parentElement);
    expect(claim.parentElement).toHaveClass("whitespace-nowrap");

    await userEvent.click(claim);
    const dialog = screen.getByRole("dialog", { name: "Claim the app registration Payroll API" });
    // The first Team is chosen, its name in the input, with no list open.
    const team = within(dialog).getByRole("combobox", { name: "Team" });
    await waitFor(() => {
      expect(team).toHaveValue("Payments");
    });
    expect(team).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(dialog).not.toBeInTheDocument();
    expect(claim).toHaveFocus();
  });

  it("shows the filters set as chips, each removable, and clears them all", async () => {
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }),
    );
    renderApp("/o/contoso/app-registrations?claimed=false&expiringWithinDays=30&sort=nextExpiry");
    const chips = await screen.findByRole("list", { name: "Active filters" });
    expect(
      within(chips)
        .getAllByRole("listitem")
        .map((c) => c.textContent),
    ).toEqual(["Unclaimed", "Expiring within 30 days"]);
    expect(screen.getByRole("combobox", { name: "Expiring within" })).toHaveValue("30");

    await userEvent.click(screen.getByRole("button", { name: "Remove filter: Unclaimed" }));
    await waitFor(() => {
      expect(window.location.search).not.toContain("claimed");
    });
    expect(window.location.search).toContain("expiringWithinDays=30");

    await userEvent.click(screen.getByRole("button", { name: "Clear filters" }));
    await waitFor(() => {
      expect(window.location.search).toBe("?sort=nextExpiry");
    });
    expect(screen.queryByRole("list", { name: "Active filters" })).toBeNull();
  });

  it("opens More filters by itself when a link sets one of them", async () => {
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }),
    );
    renderApp("/o/contoso/app-registrations?hasExpiredClientSecrets=true");
    expect(await screen.findByRole("button", { name: "More filters" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(screen.getByRole("combobox", { name: "Expired client secrets" })).toHaveValue("yes");
  });

  it("filters for orphaned client secrets from More filters", async () => {
    useOrg();
    const queries: string[] = [];
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }, (r) =>
        queries.push(new URL(r.url).search),
      ),
    );
    const { unmount } = renderApp("/o/contoso/app-registrations");
    await userEvent.click(await screen.findByRole("button", { name: "More filters" }));
    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: "Orphaned client secrets" }),
      "yes",
    );
    await waitFor(() => {
      expect(window.location.search).toContain("hasOrphanedClientSecrets=true");
    });
    await waitFor(() => {
      expect(queries.at(-1)).toContain("hasOrphanedClientSecrets=true");
    });
    const chips = screen.getByRole("list", { name: "Active filters" });
    expect(within(chips).getByRole("listitem")).toHaveTextContent("Has orphaned client secrets");
    unmount();

    // A link that sets it opens More filters by itself.
    renderApp("/o/contoso/app-registrations?hasOrphanedClientSecrets=false");
    expect(await screen.findByRole("button", { name: "More filters" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(screen.getByRole("combobox", { name: "Orphaned client secrets" })).toHaveValue("no");
  });

  it("shows the Overview's filters from a link as chips, each removable", async () => {
    const asked: URLSearchParams[] = [];
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
    );
    renderApp(
      "/o/contoso/app-registrations?hasExpiredUnmanagedClientSecrets=true&unmanagedExpiringWithinDays=30&bindingState=attention&sort=nextExpiry",
    );
    const chips = await screen.findByRole("list", { name: "Active filters" });
    expect(
      within(chips)
        .getAllByRole("listitem")
        .map((c) => c.textContent),
    ).toEqual([
      "Has expired unmanaged client secrets",
      "Unmanaged expiring within 30 days",
      "Bindings needing attention",
    ]);
    expect(Object.fromEntries(asked[0] ?? [])).toMatchObject({
      hasExpiredUnmanagedClientSecrets: "true",
      unmanagedExpiringWithinDays: "30",
      bindingState: "attention",
    });
    // More filters opens by itself, showing them.
    expect(screen.getByRole("button", { name: "More filters" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(screen.getByRole("combobox", { name: "Expired unmanaged client secrets" })).toHaveValue(
      "yes",
    );
    expect(screen.getByRole("spinbutton", { name: "Unmanaged expiring within, days" })).toHaveValue(
      30,
    );
    expect(screen.getByRole("combobox", { name: "Rotation bindings" })).toHaveValue("attention");

    await userEvent.click(
      screen.getByRole("button", { name: "Remove filter: Bindings needing attention" }),
    );
    await waitFor(() => {
      expect(window.location.search).not.toContain("bindingState");
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Remove filter: Unmanaged expiring within 30 days" }),
    );
    await waitFor(() => {
      expect(window.location.search).not.toContain("unmanagedExpiringWithinDays");
    });
    expect(window.location.search).toContain("hasExpiredUnmanagedClientSecrets=true");
    await waitFor(() => {
      expect(Object.fromEntries(asked.at(-1) ?? [])).not.toHaveProperty("bindingState");
    });
  });

  it("names each Rotation binding state, and filters by one from More filters", async () => {
    const asked: URLSearchParams[] = [];
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
    );
    renderApp("/o/contoso/app-registrations?hasExpiredUnmanagedClientSecrets=false");
    const chips = await screen.findByRole("list", { name: "Active filters" });
    expect(within(chips).getByRole("listitem")).toHaveTextContent(
      "No expired unmanaged client secrets",
    );
    for (const [state, chip] of [
      ["broken", "Broken bindings"],
      ["failing", "Failing bindings"],
      ["paused", "Paused bindings"],
    ] as const) {
      await userEvent.selectOptions(
        screen.getByRole("combobox", { name: "Rotation bindings" }),
        state,
      );
      await waitFor(() => {
        expect(asked.at(-1)?.get("bindingState")).toBe(state);
      });
      expect(
        within(screen.getByRole("list", { name: "Active filters" })).getByText(chip),
      ).toBeVisible();
    }
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Rotation bindings" }), "");
    await waitFor(() => {
      expect(window.location.search).not.toContain("bindingState");
    });
  });

  it("filters for orphaned client secrets needing attention, apart from all orphaned ones", async () => {
    const asked: URLSearchParams[] = [];
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
    );
    renderApp("/o/contoso/app-registrations?hasOrphanedAttentionClientSecrets=true");
    const chips = await screen.findByRole("list", { name: "Active filters" });
    expect(within(chips).getByRole("listitem")).toHaveTextContent(
      "Has orphaned client secrets needing attention",
    );
    expect(asked[0]?.get("hasOrphanedAttentionClientSecrets")).toBe("true");
    expect(
      screen.getByRole("combobox", { name: "Orphaned client secrets needing attention" }),
    ).toHaveValue("yes");
    expect(screen.getByRole("combobox", { name: "Orphaned client secrets" })).toHaveValue("any");

    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: "Orphaned client secrets needing attention" }),
      "no",
    );
    await waitFor(() => {
      expect(asked.at(-1)?.get("hasOrphanedAttentionClientSecrets")).toBe("false");
    });
    await userEvent.click(
      screen.getByRole("button", {
        name: "Remove filter: No orphaned client secrets needing attention",
      }),
    );
    await waitFor(() => {
      expect(window.location.search).not.toContain("hasOrphanedAttentionClientSecrets");
    });
  });

  it("filters by what Lookout rotates itself, from a Team page's counts", async () => {
    const asked: URLSearchParams[] = [];
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }, (r) =>
        asked.push(new URL(r.url).searchParams),
      ),
    );
    renderApp("/o/contoso/app-registrations?hasSupersededClientSecrets=true&rotatingWithinDays=30");
    const chips = await screen.findByRole("list", { name: "Active filters" });
    expect(
      within(chips)
        .getAllByRole("listitem")
        .map((c) => c.textContent),
    ).toEqual(["Has superseded client secrets still working", "Rotating within 30 days"]);
    expect(asked[0]?.get("hasSupersededClientSecrets")).toBe("true");
    expect(asked[0]?.get("rotatingWithinDays")).toBe("30");
    expect(
      screen.getByRole("combobox", { name: "Superseded client secrets still working" }),
    ).toHaveValue("yes");
    expect(screen.getByRole("spinbutton", { name: "Rotating within, days" })).toHaveValue(30);
    await userEvent.click(
      screen.getByRole("button", { name: "Remove filter: Rotating within 30 days" }),
    );
    await waitFor(() => {
      expect(asked.at(-1)?.has("rotatingWithinDays")).toBe(false);
    });
  });

  it("says when there are none yet, and when none match the filters", async () => {
    useOrg();
    server.use(handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }));
    const { unmount } = renderApp("/o/contoso/app-registrations");
    expect(await screen.findByText("No app registrations yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to Entra tenants" })).toHaveAttribute(
      "href",
      "/o/contoso/entra-tenants",
    );
    unmount();

    renderApp("/o/contoso/app-registrations?managed=true");
    expect(await screen.findByText("Nothing matches these filters")).toBeInTheDocument();
    const clear = screen.getAllByRole("button", { name: "Clear filters" });
    await userEvent.click(clear[clear.length - 1] as HTMLElement);
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });

  it("expands a row to show its client secrets and certificates", async () => {
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [payroll], nextCursor: null, total: 1 }),
    );
    renderApp("/o/contoso/app-registrations");
    await userEvent.click(
      await screen.findByRole("button", { name: "Show the client secrets of Payroll API" }),
    );
    expect(screen.getByRole("cell", { name: "payroll-prod" })).toBeInTheDocument();
    expect(screen.getByText(/Expired 3 days ago/)).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "CN=payroll" })).toBeInTheDocument();
    expect(screen.queryByText("Orphaned")).toBeNull();
  });

  it("marks an orphaned client secret in an expanded row", async () => {
    useOrg();
    const [prod, old] = payroll.clientSecrets;
    if (!prod || !old) throw new Error("payroll needs two client secrets");
    server.use(
      handlers.appRegistrations({
        appRegistrations: [
          { ...payroll, clientSecrets: [prod, { ...old, orphaned: true, exemption: null }] },
        ],
        nextCursor: null,
        total: 1,
      }),
    );
    renderApp("/o/contoso/app-registrations");
    await userEvent.click(
      await screen.findByRole("button", { name: "Show the client secrets of Payroll API" }),
    );
    const row = screen.getByRole("cell", { name: "payroll-old" }).closest("tr");
    if (!row) throw new Error("no row for payroll-old");
    expect(within(row).getByText("Orphaned")).toHaveAttribute(
      "title",
      expect.stringMatching(/^Orphaned client secret: /),
    );
  });
});

// The Team's page is the Team, so its rows don't name it
// (ui-review-at-scale.md §5.1): no Team column, and on a phone only the
// Entra tenant under the name.
describe("a Team's app registrations", () => {
  const payments: Team = {
    id: "0a0a0a0a-0000-4000-8000-000000000001",
    name: "Payments",
    createdAt: "2026-11-15T12:00:00Z",
    memberCount: 1,
    owners: [{ id: testMeWithOrgs.account.id, displayName: "Avery Operator" }],
    myRole: "owner",
    canManage: true,
    myMembershipRequest: null,
  };

  it.each([
    ["wide", 0],
    // As the Team's tab is at 1280px, beside the page's rail: no Team
    // column, so a master list's row would show the Team when expanded.
    ["at 700px", 700],
    ["on a phone", 358],
  ])("don't name the Team on each row, %s", async (_, width) => {
    if (width > 0) stubWidth(width);
    try {
      useOrg();
      server.use(
        handlers.team(payments),
        handlers.teamMembers({ members: [] }),
        handlers.appRegistrationSummary(summary()),
        handlers.teamDigest({
          cadence: "weekly",
          time: "08:00",
          weekday: "monday",
          timeZone: "Europe/London",
          nextDigestAt: "2026-11-23T08:00:00Z",
          canManage: true,
          canSendToSelf: true,
          recipients: 1,
          members: 1,
          membersReceiving: 1,
          extraAddresses: 0,
          sendsToRecipientsLeft: 1,
        }),
        handlers.appRegistrations({
          appRegistrations: [claimedWith({ total: 0, needingAttention: 0, rotating: 0 })],
          nextCursor: null,
          total: 1,
        }),
      );
      renderApp(`/o/contoso/teams/${payments.id}?tab=app-registrations`);
      const panel = await screen.findByRole("tabpanel", { name: /^App registrations/ });
      const row = await within(panel).findByRole("row", { name: /Payroll API/ });
      expect(
        within(panel)
          .getAllByRole("columnheader")
          .map((h) => h.textContent),
      ).not.toContain("Team");
      expect(within(row).queryByRole("link", { name: "Payments" })).toBeNull();
      // The Entra tenant is under the name; on a phone, alone.
      const tenantName = within(row).getByText("Contoso production");
      expect(within(row).getByRole("link", { name: "Payroll API" }).closest("td")).toContainElement(
        tenantName,
      );
      if (width > 0) {
        expect(tenantName.closest("[data-name]")).toHaveTextContent(/^Contoso production$/);
      }
      // On a phone it's alone on its line, with no "·" after it; wider,
      // its Rotation bindings follow it after one.
      if (width > 0 && width < 640) {
        expect(tenantName).not.toHaveAttribute("data-after");
      } else {
        expect(tenantName).toHaveAttribute("data-after", "\u00a0·");
      }
      // Expanded, it doesn't name the Team either.
      await userEvent.click(
        within(row).getByRole("button", { name: "Show the client secrets of Payroll API" }),
      );
      const details = row.nextElementSibling as HTMLElement;
      expect([...details.querySelectorAll("dt")].map((dt) => dt.textContent)).not.toContain("Team");
      expect(within(details).queryByRole("link", { name: "Payments" })).toBeNull();
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("an app registration", () => {
  it("says when a superseded client secret is cleaned up, rather than warning it expires", async () => {
    useOrg();
    const [prod, old] = payroll.clientSecrets;
    if (!prod || !old) throw new Error("payroll needs two client secrets");
    server.use(
      handlers.appRegistration(
        detail({
          appRegistration: {
            ...payroll,
            clientSecrets: [
              { ...prod, managed: true },
              { ...old, managed: true, superseded: true, endAt: inDays(12) },
            ],
          },
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=client-secrets`);
    const list = await screen.findByRole("tabpanel", { name: /^Client secrets, / });
    const cleanup = within(list).getByText("Cleanup in 12 days");
    expect(cleanup).not.toHaveClass("bg-danger-soft");
    expect(cleanup).not.toHaveClass("bg-warning-soft");
    expect(within(list).getByText("Superseded")).toBeInTheDocument();
    // The current one, 20 days off, is still a warning.
    expect(within(list).getByText("Expires in 20 days")).toHaveClass("bg-warning-soft");
  });

  it("marks an orphaned client secret Orphaned, with the full label as its tooltip and accessible name", async () => {
    useOrg();
    const [prod, old] = payroll.clientSecrets;
    if (!prod || !old) throw new Error("payroll needs two client secrets");
    server.use(
      handlers.appRegistration(
        detail({
          appRegistration: {
            ...payroll,
            clientSecrets: [
              prod,
              {
                ...old,
                displayName: "Lookout: payroll 2026-11-01",
                orphaned: true,
                exemption: null,
              },
            ],
          },
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=client-secrets`);
    const list = await screen.findByRole("tabpanel", { name: /^Client secrets, / });
    const rows = within(list).getAllByRole("row");
    const orphan = rows.find((r) => r.textContent.includes("Lookout: payroll 2026-11-01"));
    const other = rows.find((r) => r.textContent.includes("payroll-prod"));
    if (!orphan || !other) throw new Error("missing a client secret row");
    const word = within(orphan).getByText("Orphaned");
    expect(word).toHaveAttribute("title", expect.stringMatching(/^Orphaned client secret: /));
    expect(word.closest("span.shrink-0")).not.toBeNull();
    expect(within(orphan).getByText(/^Orphaned client secret: Lookout created it/)).toHaveClass(
      "sr-only",
    );
    expect(within(other).queryByText("Orphaned")).toBeNull();
  });

  it("says whether Lookout is an Entra owner only when the Entra tenant is Owned-only", async () => {
    useOrg();
    server.use(handlers.appRegistration(detail()));
    const { unmount } = renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=details`);
    expect(await screen.findByText(/Lookout’s Entra connection isn’t one of them/)).toBeVisible();
    unmount();

    server.use(
      handlers.entraTenants({
        entraTenants: [
          {
            ...tenant,
            writeMode: {
              ...tenant.writeMode,
              mode: "tenant_wide",
              grantedPermissions: ["Application.ReadWrite.All"],
            },
          },
        ],
      }),
    );
    renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=details`);
    expect(await screen.findByText("f1f1f1f1-0000-4000-8000-000000000001")).toBeVisible();
    expect(screen.queryByText(/Lookout’s Entra connection is/)).toBeNull();
  });

  it("says what each list would hold when there's nothing in it", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({
          appRegistration: {
            ...payroll,
            clientSecrets: [],
            certificates: [],
            ownerObjectIds: [],
            deletedInEntraAt: null,
          },
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${payroll.id}`);
    for (const [tab, title, text] of [
      ["Client secrets, 0", "No client secrets", /Once it has one in Entra/],
      [
        "Certificates, 0",
        "No certificates",
        /shows when a certificate expires but never changes it/,
      ],
    ] as const) {
      await userEvent.click(await screen.findByRole("tab", { name: tab }));
      const panel = screen.getByRole("tabpanel", { name: tab });
      expect(within(panel).getByText(title)).toBeVisible();
      expect(within(panel).getByText(text)).toBeVisible();
      // An empty list reports nothing.
      expect(within(panel).queryByRole("status")).toBeNull();
    }
    // Its Entra owners are a row of its details.
    await userEvent.click(screen.getByRole("tab", { name: "Details" }));
    const owners = screen.getByText("Entra owners", { selector: "dt" }).nextElementSibling;
    expect(owners).toHaveTextContent(
      /^NoneAdd one in the Entra admin center.* can claim it directly\./,
    );
    expect(owners).toBeVisible();
  });

  it.each<[string, Partial<AppRegistration>]>([
    ["claimed", { teamId: "7a7a7a7a-0000-4000-8000-000000000001", teamName: "Payments" }],
    ["deleted in Entra", { deletedInEntraAt: "2026-11-15T12:00:00Z" }],
    ["one of Lookout's connections", { isEntraConnection: true }],
  ])("doesn't offer to claim through an Entra owner one that's %s", async (_, over) => {
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({
          appRegistration: { ...payroll, ownerObjectIds: [], deletedInEntraAt: null, ...over },
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=details`);
    const term = await screen.findByText("Entra owners", { selector: "dt" });
    expect(term.nextElementSibling).toHaveTextContent(/^NoneEntra listed none/);
    expect(screen.getByText("Entra listed none when Lookout last synced it.")).toBeVisible();
    expect(screen.queryByText(/can claim it directly/)).toBeNull();
  });

  it("renders Notes as Markdown, without any HTML", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({
          note: {
            body: 'Ask **Payroll**.\n\n<script>window.pwned = true</script><img src="x" onerror="window.pwned = true">\n\n[docs](javascript:alert(1))',
            version: 3,
            updatedAt: "2026-11-15T12:00:00Z",
            updatedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
          },
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=details`);
    const note = await screen.findByRole("region", { name: "Note on Payroll API" });
    expect(within(note).getByText("Payroll").tagName).toBe("STRONG");
    expect(note.querySelector("script, img")).toBeNull();
    expect(within(note).getByText("docs").getAttribute("href") ?? "").not.toContain("javascript");
    expect(within(note).getByText(/by Avery Operator/)).toBeInTheDocument();
    expect((window as { pwned?: boolean }).pwned).toBeUndefined();
  });

  it("saves a Note with the version it started from, and explains a conflict", async () => {
    const sent: { body: unknown; csrf: string | null }[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(detail({ note: { ...emptyNote, body: "Old text", version: 2 } })),
      handlers.setAppRegistrationNote((body, r) => {
        sent.push({ body, csrf: r.headers.get(CSRF_HEADER) });
      }, true),
    );
    renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=details`);
    await userEvent.click(
      await screen.findByRole("button", { name: "Edit the Note on Payroll API" }),
    );
    const form = screen.getByRole("form", { name: "Edit the Note on Payroll API" });
    const box = within(form).getByRole("textbox");
    await userEvent.clear(box);
    await userEvent.type(box, "New text");
    await userEvent.click(within(form).getByRole("button", { name: "Save Note" }));

    expect(await within(form).findByRole("alert")).toHaveTextContent("Someone saved this Note");
    expect(sent).toEqual([
      { body: { body: "New text", version: 2 }, csrf: testMeWithOrgs.csrfToken },
    ]);
    expect(within(form).getByRole("button", { name: "Save Note" })).toBeDisabled();
    expect(box).toHaveValue("New text");
  });

  it("opens a client secret's Note in a row of its own, and gives focus back on Cancel", async () => {
    useOrg();
    server.use(handlers.appRegistration(detail()));
    renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=client-secrets`);
    const add = await screen.findByRole("button", {
      name: "Add a Note on the client secret payroll-prod",
    });
    expect(add).toHaveTextContent("Add a Note");
    await userEvent.click(add);
    const form = screen.getByRole("form", {
      name: "Edit the Note on the client secret payroll-prod",
    });
    const row = form.closest("tr");
    // The editor spans the table, under the client secret's own row.
    expect(row?.cells).toHaveLength(1);
    expect(row?.previousElementSibling).toHaveTextContent("payroll-prod");
    expect(within(form).getByRole("textbox")).toHaveFocus();
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    expect(form).not.toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Add a Note on the client secret payroll-prod" }),
    ).toHaveFocus();
  });

  it("drops Markdown images from Notes, so reading one loads nothing", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({
          note: {
            body: "See ![the runbook](https://tracker.example/pixel.png) and ![](https://tracker.example/x.gif).",
            version: 1,
            updatedAt: "2026-11-15T12:00:00Z",
            updatedBy: null,
          },
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=details`);
    const note = await screen.findByRole("region", { name: "Note on Payroll API" });
    expect(within(note).getByText(/See/)).toBeInTheDocument();
    expect(note.querySelector("img")).toBeNull();
    expect(note.innerHTML).not.toContain("tracker.example");
  });

  it("offers no Note editing to those who can't edit", async () => {
    useOrg();
    server.use(handlers.appRegistration(detail({ canEditNotes: false })));
    renderApp(`/o/contoso/app-registrations/${payroll.id}?tab=details`);
    expect(await screen.findByRole("heading", { name: "Payroll API" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Edit the Note|Add a Note/ })).toBeNull();
    expect(screen.getByText("f1f1f1f1-0000-4000-8000-000000000001")).toBeVisible();
    // Nor of its client secrets'.
    await userEvent.click(screen.getByRole("tab", { name: "Client secrets, 2" }));
    expect(screen.getByRole("table", { name: "Client secrets of Payroll API" })).toBeVisible();
    expect(screen.queryByRole("button", { name: /Edit the Note|Add a Note/ })).toBeNull();
  });

  it("says when to refresh again", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(detail()),
      handlers.refreshAppRegistrationLimited("Try again in 7 seconds."),
    );
    renderApp(`/o/contoso/app-registrations/${payroll.id}`);
    await userEvent.click(
      await screen.findByRole("button", { name: "More actions for Payroll API" }),
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Refresh from Entra" }));
    expect(await screen.findByText("Try again in 7 seconds.")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
