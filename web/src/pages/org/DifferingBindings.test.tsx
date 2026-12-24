import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";

import type { BulkAction, BulkActionItem, DifferingBinding } from "../../api/client";
import { bindingValues, contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// The Rotation bindings that differ from the current defaults, and updating
// many of them (docs/design/proposals/defaults-grandfathering.md §2).

const path = "/o/contoso/defaults/rotation-bindings";
const payments = { id: "a0a0a0a0-0000-4000-8000-000000000001", name: "Payments" };
const day = 24 * 60 * 60_000;

function binding(
  secret: string,
  i: number,
  schedule: Partial<DifferingBinding["schedule"]>,
  over: Partial<DifferingBinding> = {},
  defaults: Partial<DifferingBinding["defaults"]> = {},
): DifferingBinding {
  const { schedule: own, defaults: now } = bindingValues(schedule, defaults);
  return {
    id: `b1b1b1b1-0000-4000-8000-00000000000${String(i)}`,
    appRegistrationId: `c1c1c1c1-0000-4000-8000-00000000000${String(i)}`,
    appRegistrationName: `App ${secret}`,
    teamId: payments.id,
    teamName: payments.name,
    registeredVault: { id: "d1d1d1d1-0000-4000-8000-000000000001", name: "contoso-prod" },
    vaultUri: "https://contoso-prod.vault.azure.net/",
    keyVaultSecretName: secret,
    schedule: own,
    defaults: now,
    rotatesStraightAway: false,
    currentEndsAt: null,
    ...over,
  };
}

const api = binding(
  "payments-api",
  1,
  { lifetimeDays: 365, rotationThresholdDays: 20 },
  { rotatesStraightAway: true, currentEndsAt: new Date(Date.now() + 25.1 * day).toISOString() },
  { maxLifetimeDays: 200 },
);
const worker = binding(
  "billing-worker",
  2,
  { lifetimeDays: 120 },
  {},
  { lifetimeDays: { days: 90, lockedBy: "organization" } },
);

const bulkId = "b0b0b0b0-0000-4000-8000-000000000009";

function bulk(
  over: Partial<BulkAction> = {},
  counts: Partial<BulkAction["counts"]> = {},
): BulkAction {
  return {
    id: bulkId,
    action: "rotation_bindings.update_to_defaults",
    status: "prepared",
    preparedByName: "Avery Operator",
    preparedAt: new Date().toISOString(),
    expiresAt: new Date(Date.now() + 15 * 60_000).toISOString(),
    selection: { kind: "query", bindingQuery: { differs: "lifetimeDays" }, except: 0 },
    counts: {
      total: 2,
      skipped: 0,
      waiting: 2,
      running: 0,
      done: 0,
      failed: 0,
      notStarted: 0,
      ...counts,
    },
    skipped: [],
    clientSecretsToDelete: 0,
    clientSecretsDeleted: 0,
    confirmPhrase: "update 2 rotation bindings",
    estimatedSeconds: 0,
    rotations: [{ values: ["lifetimeDays", "rotationThresholdDays"], count: 1 }],
    ...over,
  };
}

/** The list, as an Organization admin, with every request for it. */
function show(bindings: DifferingBinding[], search = "") {
  const asked: string[] = [];
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.differingBindings(bindings, (s) => {
      asked.push(s.toString());
    }),
  );
  return { asked, ...renderApp(`${path}${search}`) };
}

/** The Team the filter names, and the crumb leads to. */
const paymentsTeam = () =>
  handlers.team({
    ...payments,
    createdAt: "2026-11-15T12:00:00Z",
    memberCount: 1,
    owners: [],
    myRole: null,
    canManage: true,
    myMembershipRequest: null,
  });

/** Someone in Fabrikam who isn't an Organization admin, and the bindings of the Teams they own. */
function asTeamOwner(bindings: DifferingBinding[] = []) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(fabrikam),
    handlers.differingBindings(bindings),
    paymentsTeam(),
  );
}

/** Prepares and starts prepared, and answers started from then on, with the bodies sent. */
function serveBulk(prepared: BulkAction, started: BulkAction) {
  const sent: { prepare: unknown[]; start: unknown[] } = { prepare: [], start: [] };
  server.use(
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions", async ({ request }) => {
      sent.prepare.push(await request.json());
      return HttpResponse.json(prepared, { status: 201 });
    }),
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/start", async ({ request }) => {
      sent.start.push(await request.json());
      return HttpResponse.json(started, { status: 202 });
    }),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => HttpResponse.json(started)),
    // The person's own, which its line above the list is read from.
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions", () =>
      HttpResponse.json({ bulkActions: sent.start.length > 0 ? [started] : [] }),
    ),
  );
  return sent;
}

const bar = () =>
  screen.getByRole("toolbar", { name: "Actions for the selected Rotation bindings" });

describe("the list", () => {
  it("shows each value that differs beside what a new binding uses, and why it matters", async () => {
    show([api, worker]);
    const link = await screen.findByRole("link", { name: "payments-api, contoso-prod" });
    expect(link).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations/${api.appRegistrationId}/bindings/${api.id}`,
    );
    const row = link.closest("tr");
    if (!row) throw new Error("the binding isn't in a row");
    const differs = within(row)
      .getAllByRole("listitem")
      .map((li) => li.textContent);
    expect(differs).toEqual([
      "Lifetime 365 days · new bindings use 180Over the longest allowed, 200 days",
      "Rotation 20 days · new bindings use 30Would rotate straight away: it expires in 25 days",
    ]);
    expect(within(row).getByRole("link", { name: "Payments" })).toBeVisible();
    expect(screen.getByRole("main")).toHaveTextContent(
      "Lifetime 120 days · new bindings use 90Locked by the Organization",
    );
    expect(screen.getByRole("main")).toHaveTextContent("2 Rotation bindings · any value differs");
  });

  it("says when one expires only where that's why it rotates", async () => {
    // Someone asked for its rotation, which its Lifetime had stopped.
    show([
      binding(
        "asked-for",
        3,
        { lifetimeDays: 365 },
        {
          rotatesStraightAway: true,
          currentEndsAt: new Date(Date.now() + 100 * day).toISOString(),
        },
      ),
    ]);
    const differs = await screen.findByText(/^Would rotate straight away/);
    expect(differs).toHaveTextContent(/^Would rotate straight away$/);
  });

  it("filters by which value differs, and shows that value alone", async () => {
    const { asked } = show([api]);
    await screen.findByText("Rotation", { selector: "b" });
    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: "Differs in" }),
      "Lifetime over the longest allowed",
    );
    await waitFor(() => {
      expect(asked.at(-1)).toBe("differs=lifetimeOverLongest&limit=25");
    });
    await waitFor(() => {
      expect(screen.queryByText("Rotation", { selector: "b" })).toBeNull();
    });
    expect(await screen.findByText("Over the longest allowed, 200 days")).toBeVisible();
  });

  it("opens filtered to a link's Team, by name, and drops a filter the API wouldn't take", async () => {
    server.use(paymentsTeam());
    const { asked } = show([api], `?teamId=${payments.id}&differs=everything`);
    await screen.findByRole("link", { name: "payments-api, contoso-prod" });
    await waitFor(() => {
      expect(screen.getByRole("combobox", { name: "Team" })).toHaveValue("Payments");
    });
    expect(asked).toEqual([`teamId=${payments.id}&limit=25`]);
  });

  it("says when nothing differs in the value it's filtered to, and offers any value", async () => {
    show([], "?differs=lifetimeDays");
    expect(
      await screen.findByText("No Rotation binding’s Lifetime differs from the current defaults"),
    ).toBeVisible();
    expect(
      screen.getByText("Every Rotation binding has the Lifetime a new one would get."),
    ).toBeVisible();
    expect(screen.getByRole("main")).toHaveTextContent("0 Rotation bindings · Lifetime differs");
    await userEvent.click(screen.getByRole("button", { name: "Show any value" }));
    expect(
      await screen.findByText("No Rotation binding differs from the current defaults"),
    ).toBeVisible();
    expect(screen.getByRole("combobox", { name: "Differs in" })).toHaveFocus();
  });

  it("says whose they are to a Team owner, who sees only their own Teams'", async () => {
    asTeamOwner();
    renderApp("/o/fabrikam/defaults/rotation-bindings?differs=lifetimeDays");
    expect(
      await screen.findByText(
        "No Lifetime of your Teams’ Rotation bindings differs from the current defaults",
      ),
    ).toBeVisible();
    expect(
      screen.getByText(
        "Every Rotation binding of your Teams has the Lifetime a new one would get.",
      ),
    ).toBeVisible();
    await userEvent.click(screen.getByRole("button", { name: "Show any value" }));
    expect(
      await screen.findByText(
        "No Rotation binding of your Teams differs from the current defaults",
      ),
    ).toBeVisible();
  });

  it("tells someone who may edit none, in the API's words", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      http.get("*/api/v1/orgs/:orgSlug/rotation-bindings", () =>
        HttpResponse.json(
          { code: "forbidden", message: "Only Team owners and Organization admins can." },
          { status: 403 },
        ),
      ),
    );
    renderApp("/o/fabrikam/defaults/rotation-bindings");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Only Team owners and Organization admins can.",
    );
  });
});

describe("the Defaults breadcrumb", () => {
  const crumbs = () => screen.getByRole("navigation", { name: "Breadcrumb" });

  it("leads an Organization admin to the Organization's, whichever Team it's filtered to", async () => {
    server.use(paymentsTeam());
    show([api], `?teamId=${payments.id}`);
    await screen.findByRole("link", { name: "payments-api, contoso-prod" });
    expect(within(crumbs()).getByRole("link", { name: "Defaults" })).toHaveAttribute(
      "href",
      "/o/contoso/defaults",
    );
  });

  it("leads a Team owner to the Defaults tab of the Team it's filtered to", async () => {
    asTeamOwner([api]);
    renderApp(`/o/fabrikam/defaults/rotation-bindings?teamId=${payments.id}`);
    await screen.findByRole("link", { name: "payments-api, contoso-prod" });
    expect(within(crumbs()).getByRole("link", { name: "Defaults" })).toHaveAttribute(
      "href",
      `/o/fabrikam/teams/${payments.id}?tab=defaults`,
    );
  });

  it("isn't there for a Team owner with no Team chosen", async () => {
    asTeamOwner([api]);
    renderApp("/o/fabrikam/defaults/rotation-bindings");
    await screen.findByRole("link", { name: "payments-api, contoso-prod" });
    expect(within(crumbs()).queryByText("Defaults")).toBeNull();
    expect(within(crumbs()).getByRole("link", { name: "Fabrikam" })).toBeVisible();
    expect(within(crumbs()).getByText("Rotation bindings that differ")).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  it.each([
    ["the Team its list was filtered to", payments.id],
    ["none, with no Team chosen", undefined],
  ])("on a result page, leads a Team owner to %s", async (_, teamId) => {
    const bindingQuery = teamId === undefined ? {} : { teamId };
    const done = bulk({
      status: "finished",
      selection: { kind: "query", bindingQuery, except: 0 },
    });
    asTeamOwner();
    serveBulk(done, done);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", () =>
        HttpResponse.json({ items: [] }),
      ),
    );
    renderApp(`/o/fabrikam/defaults/rotation-bindings/bulk-actions/${bulkId}`);
    await screen.findByRole("heading", { name: /^Update Rotation bindings to current defaults/ });
    expect(
      within(crumbs()).getByRole("link", { name: "Rotation bindings that differ" }),
    ).toHaveAttribute("href", "/o/fabrikam/defaults/rotation-bindings");
    const defaults = within(crumbs()).queryByRole("link", { name: "Defaults" });
    if (teamId === undefined) expect(defaults).toBeNull();
    else {
      expect(defaults).toHaveAttribute("href", `/o/fabrikam/teams/${teamId}?tab=defaults`);
    }
  });
});

describe("updating many", () => {
  async function openDialog(search: string, prepared = bulk()) {
    show([api, worker], search);
    const sent = serveBulk(prepared, {
      ...prepared,
      status: "finished",
      startedAt: new Date().toISOString(),
      endedAt: new Date().toISOString(),
      counts: { ...prepared.counts, waiting: 0, done: 2 },
      values: ["lifetimeDays"],
    });
    await userEvent.click(await screen.findByRole("checkbox", { name: "Select all 2 shown" }));
    await userEvent.click(
      within(bar()).getByRole("button", { name: "Update to current defaults…" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Update 2 Rotation bindings to current defaults",
    });
    const box = (name: string) => within(dialog).getByRole("checkbox", { name });
    return { sent, dialog, box };
  }

  it("starts with the value the list is filtered to, and updates that one alone", async () => {
    const { sent, dialog, box } = await openDialog("?differs=lifetimeDays");
    expect(sent.prepare).toEqual([
      { action: "rotation_bindings.update_to_defaults", selection: { ids: [api.id, worker.id] } },
    ]);
    expect(box("Lifetime")).toBeChecked();
    for (const other of ["Heads-up email", "Rotation", "Deletion warning email", "Grace period"]) {
      expect(box(other)).not.toBeChecked();
    }
    expect(dialog).toHaveTextContent(
      "Each takes its own Team’s current default for the values ticked. Nothing unticked changes.",
    );
    const effects = within(dialog).getByRole("status");
    expect(effects).toHaveTextContent(
      "A new Lifetime starts with each binding’s next client secret. No client secret that exists changes.",
    );
    expect(effects).toHaveTextContent(
      "A binding whose values wouldn’t fit together is left as it is, and its result says why.",
    );
    expect(effects).not.toHaveTextContent("straight away");

    await userEvent.type(
      within(dialog).getByRole("textbox", { name: "Type update 2 rotation bindings to confirm" }),
      "Update 2 rotation bindings",
    );
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Update 2 Rotation bindings" }),
    );
    expect(
      await screen.findByText("Updated 2 Rotation bindings to current defaults.", {
        selector: "b",
      }),
    ).toBeVisible();
    expect(sent.start).toEqual([
      { confirm: "Update 2 rotation bindings", values: ["lifetimeDays"] },
    ]);
    expect(screen.getByRole("link", { name: "See each result" })).toHaveAttribute(
      "href",
      `${path}/bulk-actions/${bulkId}`,
    );
  });

  it("says how many rotate straight away for the values ticked, and needs one", async () => {
    const { sent, dialog, box } = await openDialog("?differs=lifetimeDays");
    const effects = within(dialog).getByRole("status");
    await userEvent.click(box("Rotation"));
    expect(effects).toHaveTextContent(
      "1 rotates straight away: its current client secret is already inside the new date. The superseded one keeps working until it expires.",
    );
    await userEvent.click(box("Grace period"));
    expect(effects).toHaveTextContent(
      "Where the Grace period gets shorter, a superseded client secret is deleted sooner.",
    );
    expect(effects).not.toHaveTextContent("straight away");

    for (const name of ["Lifetime", "Rotation", "Grace period"]) await userEvent.click(box(name));
    expect(effects).toHaveTextContent(/^Tick at least one value\.$/);
    const verb = within(dialog).getByRole("button", { name: "Update 2 Rotation bindings" });
    expect(verb).toHaveAttribute("aria-disabled", "true");
    expect(verb).toHaveAccessibleDescription("Tick at least one value.");
    await userEvent.type(within(dialog).getByRole("textbox"), "update 2 rotation bindings{Enter}");
    expect(sent.start).toEqual([]);
  });

  it("starts with all five from any value", async () => {
    const { dialog } = await openDialog("");
    for (const box of within(dialog).getAllByRole("checkbox")) expect(box).toBeChecked();
    expect(within(dialog).getAllByRole("checkbox")).toHaveLength(5);
  });
});

describe("the result page", () => {
  it("links each binding, says why one was left, and tries the failed again with the same values", async () => {
    const done = bulk(
      {
        status: "finished",
        startedAt: "2026-12-24T14:05:00Z",
        endedAt: "2026-12-24T14:06:00Z",
        values: ["lifetimeDays"],
        // Not from a list filtered to the Lifetime: it was chosen in the dialog.
        selection: { kind: "query", bindingQuery: { q: "contoso" }, except: 0 },
      },
      { total: 3, waiting: 0, done: 1, skipped: 1, failed: 1 },
    );
    const items: BulkActionItem[] = [
      {
        position: 1,
        objectId: api.id,
        appRegistrationId: api.appRegistrationId,
        name: "contoso-prod.vault.azure.net / payments-api",
        state: "done",
        message: "Updated Lifetime from 365 to 180 days.",
        deletedKeyIds: [],
        attempts: 1,
      },
      {
        position: 2,
        objectId: worker.id,
        name: "contoso-prod.vault.azure.net / billing-worker",
        state: "skipped",
        reason: "already_deleted",
        message: "Already deleted.",
        deletedKeyIds: [],
        attempts: 1,
      },
      {
        position: 3,
        objectId: "b1b1b1b1-0000-4000-8000-000000000003",
        appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000003",
        name: "contoso-prod.vault.azure.net / etl",
        state: "failed",
        message: "Lookout couldn’t.",
        deletedKeyIds: [],
        attempts: 3,
      },
    ];
    const sent = serveBulk(bulk({}, { total: 1, waiting: 1 }), done);
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", ({ request }) => {
        const outcome = new URL(request.url).searchParams.get("outcome");
        return HttpResponse.json({
          items: items.filter((i) => outcome === null || i.state === outcome),
        });
      }),
    );
    renderApp(`${path}/bulk-actions/${bulkId}`);
    expect(
      await screen.findByRole("link", { name: "contoso-prod.vault.azure.net / payments-api" }),
    ).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations/${api.appRegistrationId}/bindings/${api.id}`,
    );
    expect(screen.getByText("Updated Lifetime from 365 to 180 days.")).toBeVisible();
    // Deleted since, so it has no page.
    expect(
      screen.queryByRole("link", { name: "contoso-prod.vault.azure.net / billing-worker" }),
    ).toBeNull();
    const main = screen.getByRole("main");
    expect(
      within(main).getByRole("link", { name: "Rotation bindings that differ" }),
    ).toHaveAttribute("href", `${path}?q=contoso`);
    expect(main).toHaveTextContent("Rotation bindings that differ · any value differs · “contoso”");

    await userEvent.click(within(main).getByRole("button", { name: "Try the 1 failed again" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Update 1 Rotation binding to current defaults",
    });
    expect(sent.prepare).toEqual([
      {
        action: "rotation_bindings.update_to_defaults",
        selection: { ids: ["b1b1b1b1-0000-4000-8000-000000000003"] },
      },
    ]);
    const ticked = within(dialog)
      .getAllByRole<HTMLInputElement>("checkbox")
      .map((c) => c.checked);
    expect(ticked).toEqual([true, false, false, false, false]);
  });
});
