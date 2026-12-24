import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it, vi } from "vitest";

import type {
  AppRegistration,
  BulkAction,
  BulkActionItem,
  ClientSecret,
  EntraTenant,
  Team,
} from "../../api/client";
import { bulkActionQuery } from "../../api/queries";
import { contoso, handlers, selfRotation, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// Selection and bulk actions on the app registration lists (#400, slice 3
// of docs/design/proposals/bulk-actions.md): the box column, the selection
// bar, the confirm dialog with its phrase, the line above the table, and
// the result page.

const days = (n: number) => new Date(Date.now() + n * 24 * 60 * 60_000).toISOString();

const tenant: EntraTenant = {
  tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  displayName: "Contoso",
  usersMaySignIn: true,
  connection: {
    clientId: "bbbbbbbb-2222-4222-8222-222222222222",
    clientSecretSetAt: "2026-11-01T00:00:00Z",
    clientSecretUnreadable: null,
  },
  writeMode: {
    mode: "tenant_wide",
    grantedPermissions: ["Application.ReadWrite.All"],
    checkedAt: "2026-11-15T12:00:00Z",
  },
  passwordLifetime: { status: "set", maxLifetime: "P365D", days: 365 },
  sync: {
    inProgress: false,
    lastStartedAt: null,
    lastFinishedAt: null,
    lastSucceededAt: "2026-11-15T12:00:00Z",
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
  appRegistrationCount: 3,
  createdAt: "2026-11-01T00:00:00Z",
};

let n = 0;
function secret(endAt: string): ClientSecret {
  n++;
  const i = String(n).padStart(2, "0");
  return {
    id: `5c5c5c5c-0000-4000-8000-0000000000${i}`,
    keyId: `6d6d6d6d-0000-4000-8000-0000000000${i}`,
    displayName: `secret-${i}`,
    hint: `h${i}`,
    startAt: null,
    endAt,
    cleanupAt: null,
    managed: false,
    superseded: false,
    orphaned: false,
    exemption: null,
  };
}

function app(name: string, i: number, over: Partial<AppRegistration> = {}): AppRegistration {
  const id = String(i).padStart(2, "0");
  return {
    id: `c1c1c1c1-0000-4000-8000-0000000000${id}`,
    entraTenantId: tenant.tenantId,
    objectId: `d1d1d1d1-0000-4000-8000-0000000000${id}`,
    appId: `e1e1e1e1-0000-4000-8000-0000000000${id}`,
    displayName: name,
    createdInEntraAt: null,
    ownerObjectIds: [],
    isEntraConnection: false,
    isMailConnection: false,
    isKeyVaultConnection: false,
    selfRotation: null,
    lookoutIsOwner: false,
    writeAccess: true,
    teamId: "7e7e7e7e-0000-4000-8000-000000000001",
    teamName: "Payments",
    claimedAt: "2026-11-10T00:00:00Z",
    managed: true,
    management: "partially_managed",
    unmanagedClientSecrets: 1,
    exemptClientSecrets: 0,
    exemption: null,
    deletedInEntraAt: null,
    lastSyncedAt: "2026-11-15T12:00:00Z",
    refreshedAt: null,
    clientSecretCount: 1,
    rotationBindings: { total: 0, needingAttention: 0, rotating: 0 },
    nextExpiryAt: null,
    clientSecrets: [secret(days(-3))],
    certificates: [],
    ...over,
  };
}

// One that Clean up expired applies to; one no Team claims; one with nothing expired.
const billing = app("billing-api", 1);
const unclaimed = app("hr-portal", 2, {
  teamId: null,
  teamName: null,
  claimedAt: null,
  managed: false,
  management: "unmanaged",
});
const fresh = app("ledger-api", 3, { clientSecrets: [secret(days(30))] });

const bulkId = "b0b0b0b0-0000-4000-8000-000000000001";

function bulk(
  over: Partial<BulkAction> = {},
  counts: Partial<BulkAction["counts"]> = {},
): BulkAction {
  return {
    id: bulkId,
    action: "app_registrations.clean_up_expired",
    status: "prepared",
    preparedBy: "a0a0a0a0-0000-4000-8000-000000000001",
    preparedByName: "Avery Operator",
    preparedAt: new Date().toISOString(),
    expiresAt: new Date(Date.now() + 15 * 60_000).toISOString(),
    selection: { kind: "query", query: { hasExpiredUnmanagedClientSecrets: true }, except: 0 },
    counts: {
      total: 886,
      skipped: 290,
      waiting: 596,
      running: 0,
      done: 0,
      failed: 0,
      notStarted: 0,
      ...counts,
    },
    skipped: [
      {
        reason: "not_claimed",
        asItRan: false,
        message: "Not claimed by a Team. Claim it first.",
        count: 274,
      },
      {
        reason: "no_write_access",
        asItRan: false,
        message: "Lookout can only read Fabrikam (Read-only)",
        count: 16,
      },
    ],
    clientSecretsToDelete: 668,
    clientSecretsDeleted: 0,
    confirmPhrase: "clean up 668 expired client secrets",
    estimatedSeconds: 140,
    ...over,
  };
}

/** The master list, of apps, total in all, as an Organization admin. */
function showList(
  apps: AppRegistration[],
  total = apps.length,
  path = "/o/contoso/app-registrations",
) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [tenant] }),
    handlers.teams({ teams: [] }),
    handlers.appRegistrations({
      appRegistrations: apps,
      nextCursor: total > apps.length ? "25" : null,
      total,
    }),
  );
  return renderApp(path);
}

/** The list's table, once its rows are there. */
async function listTable(): Promise<HTMLElement> {
  const box = await screen.findByRole("checkbox", { name: "Select billing-api" });
  const table = box.closest("table");
  if (!table) throw new Error("the box isn't in a table");
  return table;
}

/** The selection's hidden live region, which says what's selected as it changes. */
function announcement(): HTMLElement {
  const el = document.querySelector<HTMLElement>("[data-selection-announcement]");
  if (!el) throw new Error("no selection announcement");
  return el;
}

/** The selection toolbar. */
const bar = () =>
  screen.getByRole("toolbar", { name: "Actions for the selected app registrations" });

/** The prepare, start and stop requests, with their bodies, answered as given. */
function serveBulk(
  prepared: BulkAction,
  started: BulkAction = { ...prepared, status: "running", startedAt: new Date().toISOString() },
) {
  const asked: { prepare: unknown[]; start: unknown[]; startIds: string[]; stop: number } = {
    prepare: [],
    start: [],
    startIds: [],
    stop: 0,
  };
  server.use(
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions", async ({ request }) => {
      asked.prepare.push(await request.json());
      return HttpResponse.json(prepared, { status: 201 });
    }),
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/start", async ({ request, params }) => {
      asked.start.push(await request.json());
      asked.startIds.push(String(params.id));
      return HttpResponse.json(started, { status: 202 });
    }),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => HttpResponse.json(started)),
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/stop", () => {
      asked.stop++;
      return HttpResponse.json({
        ...started,
        status: "stopped",
        stoppedAt: new Date().toISOString(),
      });
    }),
  );
  return asked;
}

describe("selecting app registrations", () => {
  it("puts the selection bar in the status line's place, with the actions that apply", async () => {
    showList([billing, unclaimed, fresh]);
    const table = await listTable();
    expect(screen.queryByRole("toolbar")).not.toBeInTheDocument();

    // Every row has a box, named for it, whatever can be done to it.
    for (const a of [billing, unclaimed, fresh]) {
      expect(
        within(table).getByRole("checkbox", { name: `Select ${a.displayName}` }),
      ).not.toBeChecked();
    }
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    // Clean up expired applies to none of them: the bar has no action.
    expect(bar()).toHaveTextContent("1 selected");
    expect(within(bar()).queryByRole("button", { name: /Clean up/ })).not.toBeInTheDocument();
    expect(within(table).getByRole("row", { name: /hr-portal/ })).toHaveAttribute(
      "data-selected",
      "true",
    );

    await userEvent.click(within(table).getByRole("checkbox", { name: "Select billing-api" }));
    expect(bar()).toHaveTextContent("2 selected");
    // It applies to one of the two, so it says so.
    expect(
      within(bar()).getByRole("button", { name: "Clean up expired on 1 of 2…" }),
    ).toBeVisible();
    // The heading's box is a dash.
    const heading = within(table).getByRole("checkbox", { name: "Select all 3 shown" });
    expect(heading).toBePartiallyChecked();
    // The status line is covered, and still says the count to a screen reader.
    expect(announcement()).toHaveTextContent(/^2 selected$/);

    await userEvent.click(within(bar()).getByRole("button", { name: "Clear" }));
    expect(screen.queryByRole("toolbar")).not.toBeInTheDocument();
    expect(announcement()).toHaveTextContent(/^Selection cleared$/);
  });

  it("ticks the rows between with Shift and a click", async () => {
    showList([billing, unclaimed, fresh]);
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select billing-api" }));
    const user = userEvent.setup();
    await user.keyboard("{Shift>}");
    await user.click(within(table).getByRole("checkbox", { name: "Select ledger-api" }));
    await user.keyboard("{/Shift}");
    expect(bar()).toHaveTextContent("3 selected");
    expect(within(table).getByRole("checkbox", { name: "Select hr-portal" })).toBeChecked();
  });

  it("clears the selection when the list's query changes, though the rows ticked still match", async () => {
    showList([billing, unclaimed, fresh], 3, "/o/contoso/app-registrations?name=api");
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select billing-api" }));
    expect(bar()).toHaveTextContent("1 selected");
    // The same rows come back without the search: only the query changed.
    await userEvent.click(screen.getByRole("button", { name: "Clear search" }));
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
    expect(await screen.findByRole("checkbox", { name: "Select billing-api" })).not.toBeChecked();
    expect(screen.queryByRole("toolbar")).not.toBeInTheDocument();
  });

  it("selects the rows shown from the heading, then every one that matches", async () => {
    showList(
      [billing, unclaimed, fresh],
      886,
      "/o/contoso/app-registrations?hasExpiredUnmanagedClientSecrets=true",
    );
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 3 shown" }));
    expect(bar()).toHaveTextContent("All 3 shown are selected.");
    await userEvent.click(
      within(bar()).getByRole("button", { name: "Select all 886 that match these filters" }),
    );
    expect(bar()).toHaveTextContent("All 886 that match these filters are selected.");
    // The browser can't know how many it applies to: no count.
    expect(within(bar()).getByRole("button", { name: "Clean up expired…" })).toBeVisible();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select ledger-api" }));
    expect(bar()).toHaveTextContent("885 of 886 that match these filters are selected.");
  });

  it("is one Tab stop, with the arrow keys between its buttons", async () => {
    showList([billing, unclaimed, fresh], 886);
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 3 shown" }));
    const buttons = within(bar()).getAllByRole("button");
    expect(buttons.map((b) => b.tabIndex)).toEqual([0, -1, -1]);
    buttons[0]?.focus();
    await userEvent.keyboard("{ArrowRight}");
    expect(within(bar()).getByRole("button", { name: "Clear" })).toHaveFocus();
    await userEvent.keyboard("{End}");
    expect(within(bar()).getByRole("button", { name: /^Clean up expired/ })).toHaveFocus();
  });
});

describe("the confirm dialog", () => {
  it("prepares all that match, counts what's skipped, and asks for the phrase", async () => {
    const asked = serveBulk(bulk());
    showList(
      [billing, unclaimed, fresh],
      886,
      "/o/contoso/app-registrations?hasExpiredUnmanagedClientSecrets=true",
    );
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 3 shown" }));
    await userEvent.click(
      within(bar()).getByRole("button", { name: "Select all 886 that match these filters" }),
    );
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select ledger-api" }));
    await userEvent.click(within(bar()).getByRole("button", { name: "Clean up expired…" }));

    const dialog = await screen.findByRole("dialog", { name: "Clean up expired client secrets" });
    const phrase = await within(dialog).findByRole("textbox", {
      name: /Type clean up 668 expired client secrets to confirm/,
    });
    expect(asked.prepare).toEqual([
      {
        action: "app_registrations.clean_up_expired",
        selection: { query: { hasExpiredUnmanagedClientSecrets: true }, except: [fresh.id] },
      },
    ]);
    expect(dialog).toHaveTextContent(
      "Lookout deletes 668 expired client secrets from 596 app registrations in Entra. None of them can sign in any more, so nothing that works today stops working. This can’t be undone. About 2 minutes. You can leave this page while it runs.",
    );
    expect(dialog).toHaveTextContent("290 of the 886 selected are skipped");
    expect(
      within(dialog).getByRole("button", { name: /^274 app registrations: Not claimed by a Team/ }),
    ).toBeVisible();
    expect(dialog).toHaveTextContent("Lookout can only read Fabrikam (Read-only)");
    // The phrase is the first field, and the verb waits for it.
    expect(phrase).toHaveFocus();
    const verb = within(dialog).getByRole("button", { name: "Delete 668 client secrets" });
    expect(verb).toHaveAttribute("aria-disabled", "true");
    await userEvent.keyboard("{Enter}");
    await userEvent.click(verb);
    expect(asked.start).toEqual([]);

    await userEvent.type(phrase, "Clean up 668 Expired client secrets");
    expect(verb).not.toHaveAttribute("aria-disabled");
    await userEvent.keyboard("{Enter}");
    await waitFor(() => {
      expect(asked.start).toEqual([{ confirm: "Clean up 668 Expired client secrets" }]);
    });
    // It starts the bulk action it prepared, and no other.
    expect(asked.startIds).toEqual([bulkId]);
    expect(dialog).not.toBeInTheDocument();
    // The bar has gone, so focus goes to the table's heading (§11.1).
    await waitFor(() => {
      expect(screen.getByRole("checkbox", { name: "Select all 3 shown" })).toHaveFocus();
    });
    // The selection is cleared, and the line counts the rows done.
    expect(screen.queryByRole("toolbar")).not.toBeInTheDocument();
    expect(await screen.findByText("Cleaning up expired client secrets.")).toBeVisible();
    expect(screen.getAllByText(/0 of 596 app registrations done\./)[0]).toBeVisible();
  });

  it("opens the names behind a count", async () => {
    serveBulk(bulk());
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", ({ request }) => {
        const q = new URL(request.url).searchParams;
        expect(q.get("outcome")).toBe("skipped");
        expect(q.get("reason")).toBe("not_claimed");
        const item: BulkActionItem = {
          position: 2,
          objectId: unclaimed.id,
          name: "hr-portal",
          state: "skipped",
          reason: "not_claimed",
          message: "Not claimed by a Team. Claim it first.",
          deletedKeyIds: [],
          attempts: 0,
        };
        return HttpResponse.json({ items: [item] });
      }),
    );
    showList([billing, unclaimed, fresh], 886);
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 3 shown" }));
    await userEvent.click(
      within(bar()).getByRole("button", { name: "Select all 886 app registrations" }),
    );
    await userEvent.click(within(bar()).getByRole("button", { name: "Clean up expired…" }));
    const dialog = await screen.findByRole("dialog", { name: "Clean up expired client secrets" });
    await userEvent.click(
      await within(dialog).findByRole("button", { name: /^274 app registrations/ }),
    );
    const names = await screen.findByRole("dialog", { name: /The 274 app registrations skipped/ });
    expect(await within(names).findByText("hr-portal")).toBeVisible();
    expect(names).toHaveTextContent("and 273 more");
  });

  it("has no verb when nothing can be done", async () => {
    serveBulk(
      bulk(
        {
          confirmPhrase: undefined,
          clientSecretsToDelete: 0,
          skipped: [
            {
              reason: "not_claimed",
              asItRan: false,
              message: "Not claimed by a Team. Claim it first.",
              count: 1,
            },
            {
              reason: "nothing_expired",
              asItRan: false,
              message: "No expired client secrets.",
              count: 1,
            },
          ],
        },
        { total: 2, skipped: 2, waiting: 0 },
      ),
    );
    showList([billing, unclaimed, fresh]);
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select billing-api" }));
    await userEvent.click(within(bar()).getByRole("button", { name: /^Clean up expired/ }));
    const dialog = await screen.findByRole("dialog", {
      name: "None of the 2 selected can be cleaned up",
    });
    expect(dialog).toHaveTextContent("2 of the 2 selected are skipped");
    expect(within(dialog).queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Close" })).toBeVisible();
  });

  it("asks for nothing typed when it acts on one row", async () => {
    const asked = serveBulk(
      bulk(
        { confirmPhrase: undefined, clientSecretsToDelete: 1, skipped: [], estimatedSeconds: 1 },
        { total: 1, skipped: 0, waiting: 1 },
      ),
    );
    showList([billing, unclaimed, fresh]);
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select billing-api" }));
    await userEvent.click(within(bar()).getByRole("button", { name: "Clean up expired…" }));
    const dialog = await screen.findByRole("dialog", { name: "Clean up expired client secrets" });
    const verb = await within(dialog).findByRole("button", { name: "Delete 1 client secret" });
    expect(within(dialog).queryByRole("textbox")).not.toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      "Lookout deletes 1 expired client secret from 1 app registration in Entra. It can’t sign in any more, so nothing that works today stops working. This can’t be undone.",
    );
    // A run of under a minute says nothing of how long.
    expect(dialog).not.toHaveTextContent("You can leave this page");
    expect(asked.prepare).toEqual([
      { action: "app_registrations.clean_up_expired", selection: { ids: [billing.id] } },
    ]);
    await userEvent.click(verb);
    await waitFor(() => {
      expect(asked.start).toEqual([{}]);
    });
  });

  it("shows the server's refusal inside it", async () => {
    serveBulk(bulk());
    server.use(
      http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/start", () =>
        HttpResponse.json(
          {
            code: "bulk_action_expired",
            message:
              "This was prepared more than 15 minutes ago, and the list may have changed. Close this and choose the action again.",
          },
          { status: 409 },
        ),
      ),
    );
    showList([billing, unclaimed, fresh], 886);
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 3 shown" }));
    await userEvent.click(
      within(bar()).getByRole("button", { name: "Select all 886 app registrations" }),
    );
    await userEvent.click(within(bar()).getByRole("button", { name: "Clean up expired…" }));
    const dialog = await screen.findByRole("dialog", { name: "Clean up expired client secrets" });
    await userEvent.type(
      await within(dialog).findByRole("textbox"),
      "clean up 668 expired client secrets{Enter}",
    );
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "This was prepared more than 15 minutes ago",
    );
  });
});

describe("the line above the table", () => {
  it("counts a running one, and stops it", async () => {
    const running = bulk(
      { status: "running", startedAt: new Date().toISOString() },
      { waiting: 184, done: 412 },
    );
    const asked = serveBulk(running, running);
    server.use(handlers.myBulkActions([running]));
    showList([billing]);
    expect(await screen.findByText("Cleaning up expired client secrets.")).toBeVisible();
    // Its alert is there, empty, before any ending: one that fails is read out.
    expect(screen.getByRole("alert")).toBeEmptyDOMElement();
    // The line, and the same true count in its hidden status line.
    expect(screen.getAllByText(/412 of 596 app registrations done\./)[0]).toBeVisible();
    expect(
      screen
        .getAllByRole("status")
        .some((el) => /412 of 596 app registrations done\./.test(el.textContent)),
    ).toBe(true);
    expect(screen.getByRole("link", { name: "See each result" })).toHaveAttribute(
      "href",
      `/o/contoso/bulk-actions/${bulkId}`,
    );
    await userEvent.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => {
      expect(asked.stop).toBe(1);
    });
    expect(await screen.findByText("Stopped.")).toBeVisible();
    // The line, and its words in the hidden status line.
    expect(screen.getAllByText(/^412 of 596 were done, and stay done\.$/)[0]).toBeVisible();
  });

  it("says how it ended, as an alert when some failed, until it's dismissed", async () => {
    const ended = bulk(
      {
        status: "finished",
        startedAt: new Date().toISOString(),
        endedAt: new Date().toISOString(),
        clientSecretsDeleted: 665,
      },
      { waiting: 0, done: 593, failed: 3 },
    );
    serveBulk(ended, ended);
    server.use(handlers.myBulkActions([ended]));
    showList([billing]);
    expect(
      await screen.findByText("Cleaned up 665 expired client secrets on 593 app registrations."),
    ).toBeVisible();
    expect(screen.getByRole("alert")).toHaveTextContent("3 failed.");
    expect(screen.getByRole("link", { name: "See the 3 that failed" })).toHaveAttribute(
      "href",
      `/o/contoso/bulk-actions/${bulkId}?outcome=failed`,
    );
    await userEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByText(/Cleaned up 665/)).not.toBeInTheDocument();
  });
});

describe("the result page", () => {
  it("says what it did, row by row, filtered by outcome", async () => {
    const ended = bulk(
      {
        status: "finished",
        startedAt: "2026-11-29T14:05:00Z",
        endedAt: "2026-11-29T14:07:00Z",
        clientSecretsDeleted: 665,
      },
      { waiting: 0, done: 593, failed: 3 },
    );
    const outcomes: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [tenant] }),
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => HttpResponse.json(ended)),
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", ({ request }) => {
        const outcome = new URL(request.url).searchParams.get("outcome") ?? "all";
        outcomes.push(outcome);
        const items: BulkActionItem[] = [
          {
            position: 1,
            objectId: billing.id,
            name: "billing-api",
            state: "done",
            message: "Deleted 2 client secrets.",
            deletedKeyIds: [],
            attempts: 1,
          },
          {
            position: 2,
            objectId: unclaimed.id,
            name: "hr-portal",
            state: "failed",
            message: "Microsoft Graph was too busy to answer.",
            deletedKeyIds: [],
            attempts: 3,
          },
        ];
        return HttpResponse.json({ items: outcome === "failed" ? items.slice(1) : items });
      }),
    );
    renderApp(`/o/contoso/bulk-actions/${bulkId}`);
    expect(
      await screen.findByRole("heading", { level: 1, name: "Clean up expired client secrets" }),
    ).toBeVisible();
    expect(screen.getByText("Finished")).toBeVisible();
    expect(screen.getByText(/Started by Avery Operator/)).toHaveTextContent(
      /from App registrations · /,
    );
    const table = (await screen.findByRole("link", { name: "billing-api" })).closest("table");
    if (!table) throw new Error("the row isn't in a table");
    expect(within(table).getByRole("row", { name: /billing-api/ })).toHaveTextContent(
      "DoneDeleted 2 client secrets.",
    );
    expect(within(table).getByRole("link", { name: "billing-api" })).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations/${billing.id}`,
    );
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(
      "886 app registrations · 593 done · 290 skipped · 3 failed",
    );
    expect(screen.getByRole("button", { name: "Try the 3 failed again" })).toBeVisible();

    await userEvent.click(screen.getByRole("button", { name: "Failed, 3" }));
    await waitFor(() => {
      expect(
        within(screen.getByRole("table", { name: "Each row of the bulk action" })).queryByText(
          "billing-api",
        ),
      ).not.toBeInTheDocument();
    });
    expect(outcomes).toContain("failed");
    expect(window.location.search).toBe("?outcome=failed");
  });
});

/** A row of a bulk action, of app registration a. */
function item(
  a: AppRegistration,
  position: number,
  state: BulkActionItem["state"],
): BulkActionItem {
  return {
    position,
    objectId: a.id,
    name: a.displayName,
    state,
    message:
      state === "failed" ? "Microsoft Graph was too busy to answer." : "Deleted 1 client secret.",
    deletedKeyIds: [],
    attempts: 1,
  };
}

/** The signed-in shell of the result page, with GET of the bulk action answered by answer. */
function showResult(
  id: string,
  answer: (id: string) => BulkAction,
  items: (q: URLSearchParams) => { items: BulkActionItem[]; nextCursor?: string },
) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [tenant] }),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", ({ params }) =>
      HttpResponse.json(answer(String(params.id))),
    ),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", ({ request }) =>
      HttpResponse.json(items(new URL(request.url).searchParams)),
    ),
  );
  return renderApp(`/o/contoso/bulk-actions/${id}`);
}

describe("the result page's Entra tenants", () => {
  it("tells apart two rows of one name by their Entra tenant, and says none once it's gone", async () => {
    const ended = bulk(
      { status: "finished", startedAt: "2026-11-29T14:05:00Z", endedAt: "2026-11-29T14:07:00Z" },
      { waiting: 0, done: 3 },
    );
    const fabrikam = app("billing-api", 2);
    const gone = app("billing-api", 3);
    showResult(
      bulkId,
      () => ended,
      () => ({
        items: [
          { ...item(billing, 1, "done"), entraTenantName: "Contoso" },
          { ...item(fabrikam, 2, "done"), entraTenantName: "Fabrikam" },
          // Its tenant has since been removed.
          item(gone, 3, "done"),
        ],
      }),
    );
    const table = (await screen.findAllByRole("link", { name: "billing-api" }))[0]?.closest(
      "table",
    );
    if (!table) throw new Error("the rows aren't in a table");
    const rows = within(table).getAllByRole("row", { name: /billing-api/ });
    expect(rows.map((r) => within(r).getAllByRole("cell")[0]?.textContent)).toEqual([
      "billing-apiContoso",
      "billing-apiFabrikam",
      "billing-api",
    ]);
    // In 12px, one line, cut, as the master list has it.
    expect(within(table).getByText("Fabrikam")).toHaveClass("truncate", "text-xs", "text-fg-3");
  });
});

describe("the result page, from one bulk action to another", () => {
  it("keeps nothing of the last one, such as Stop's refusal", async () => {
    const otherId = "b0b0b0b0-0000-4000-8000-000000000004";
    const running = bulk(
      { status: "running", startedAt: new Date().toISOString() },
      { waiting: 184, done: 412 },
    );
    const other = bulk(
      {
        id: otherId,
        status: "finished",
        startedAt: "2026-11-29T14:05:00Z",
        endedAt: "2026-11-29T14:07:00Z",
      },
      { waiting: 0, done: 596 },
    );
    server.use(
      http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/stop", () =>
        HttpResponse.json(
          { code: "conflict", message: "Lookout couldn't stop it. Reload, and try again." },
          { status: 409 },
        ),
      ),
    );
    const { queryClient } = showResult(
      bulkId,
      (id) => (id === otherId ? other : running),
      () => ({ items: [item(billing, 1, "done")] }),
    );
    await userEvent.click(await screen.findByRole("button", { name: "Stop" }));
    expect(
      await screen.findByText("Lookout couldn't stop it. Reload, and try again."),
    ).toBeVisible();
    // The other one is cached, as Try again leaves the one it starts, so
    // its page draws at once, with no loading between to start afresh.
    queryClient.setQueryData(bulkActionQuery("contoso", otherId).queryKey, other);
    window.history.pushState(null, "", `/o/contoso/bulk-actions/${otherId}`);
    window.dispatchEvent(new PopStateEvent("popstate"));
    expect(await screen.findByText("Finished")).toBeVisible();
    expect(
      screen.queryByText("Lookout couldn't stop it. Reload, and try again."),
    ).not.toBeInTheDocument();
  });
});

describe("the result page, when a reload fails", () => {
  it("keeps what it shows, saying why, and gives way once it's gone", async () => {
    const ended = bulk(
      { status: "finished", startedAt: "2026-11-29T14:05:00Z", endedAt: "2026-11-29T14:07:00Z" },
      { waiting: 0, done: 596 },
    );
    const { queryClient } = showResult(
      bulkId,
      () => ended,
      () => ({ items: [item(billing, 1, "done")] }),
    );
    expect(await screen.findByText("Finished")).toBeVisible();
    const reload = () =>
      act(() =>
        queryClient.refetchQueries({ queryKey: bulkActionQuery("contoso", bulkId).queryKey }),
      );

    server.use(
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () =>
        HttpResponse.json(
          { code: "internal", message: "It couldn’t be reloaded." },
          { status: 500 },
        ),
      ),
    );
    await reload();
    expect(await screen.findByText("It couldn’t be reloaded.")).toBeVisible();
    expect(screen.getByText("Finished")).toBeVisible();

    server.use(
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () =>
        HttpResponse.json(
          { code: "not_found", message: "There’s no such bulk action." },
          { status: 404 },
        ),
      ),
    );
    await reload();
    expect(await screen.findByText("There’s no such bulk action.")).toBeVisible();
    expect(screen.queryByText("Finished")).not.toBeInTheDocument();
  });
});

describe("trying the failed ones again", () => {
  it("prepares the failed rows alone, from every page of them, and opens the new one", async () => {
    const extra = app("ledger-worker", 4);
    const ended = bulk(
      { status: "finished", startedAt: "2026-11-29T14:05:00Z", endedAt: "2026-11-29T14:07:00Z" },
      { total: 5, skipped: 0, waiting: 0, done: 2, failed: 3 },
    );
    const againId = "b0b0b0b0-0000-4000-8000-000000000002";
    const again = bulk(
      {
        id: againId,
        confirmPhrase: "clean up 3 expired client secrets",
        clientSecretsToDelete: 3,
        skipped: [],
      },
      { total: 3, skipped: 0, waiting: 3 },
    );
    const asked: { prepare: unknown[]; startIds: string[] } = { prepare: [], startIds: [] };
    server.use(
      http.post("*/api/v1/orgs/:orgSlug/bulk-actions", async ({ request }) => {
        asked.prepare.push(await request.json());
        return HttpResponse.json(again, { status: 201 });
      }),
      http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/start", ({ params }) => {
        asked.startIds.push(String(params.id));
        return HttpResponse.json(
          { ...again, status: "running", startedAt: new Date().toISOString() },
          { status: 202 },
        );
      }),
    );
    // The failed rows come two pages long; every row comes in one.
    const f1 = item(unclaimed, 2, "failed");
    const f2 = item(fresh, 3, "failed");
    const f3 = item(extra, 5, "failed");
    const all = [item(billing, 1, "done"), f1, f2, item(app("ledger-api-2", 6), 4, "done"), f3];
    showResult(
      bulkId,
      (id) =>
        id === againId
          ? { ...again, status: "running", startedAt: new Date().toISOString() }
          : ended,
      (q) => {
        if (q.get("outcome") !== "failed") return { items: all };
        return q.get("cursor") === "3" ? { items: [f3] } : { items: [f1, f2], nextCursor: "3" };
      },
    );
    await userEvent.click(await screen.findByRole("button", { name: "Try the 3 failed again" }));
    const dialog = await screen.findByRole("dialog", { name: "Clean up expired client secrets" });
    expect(asked.prepare).toEqual([
      {
        action: "app_registrations.clean_up_expired",
        selection: { ids: [unclaimed.id, fresh.id, extra.id] },
      },
    ]);
    await userEvent.type(
      await within(dialog).findByRole("textbox"),
      "clean up 3 expired client secrets{Enter}",
    );
    await waitFor(() => {
      expect(window.location.pathname).toBe(`/o/contoso/bulk-actions/${againId}`);
    });
    expect(asked.startIds).toEqual([againId]);
    // The new one's page, with none of the old one's state.
    expect(await screen.findByText("Running")).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Try the/ })).not.toBeInTheDocument();
  });
});

describe("reading a bulk action as it runs", () => {
  // Its own ID: an earlier test dismissed bulkId's line, which this page remembers.
  const pollId = "b0b0b0b0-0000-4000-8000-000000000003";

  it("reads the line's bulk action while it runs, and stops once it has ended or the page is left", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const running = bulk(
        { id: pollId, status: "running", startedAt: new Date().toISOString() },
        { waiting: 184, done: 412 },
      );
      let current = running;
      let gets = 0;
      server.use(
        handlers.myBulkActions([running]),
        http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => {
          gets++;
          return HttpResponse.json(current);
        }),
      );
      showList([billing]);
      expect(await screen.findByText("Cleaning up expired client secrets.")).toBeVisible();
      const before = gets;
      await vi.advanceTimersByTimeAsync(2_100);
      expect(gets).toBeGreaterThan(before);
      current = bulk(
        {
          id: pollId,
          status: "finished",
          startedAt: running.startedAt,
          endedAt: new Date().toISOString(),
          clientSecretsDeleted: 668,
        },
        { waiting: 0, done: 596 },
      );
      await vi.advanceTimersByTimeAsync(2_100);
      // The line's words, and the same in its hidden status line.
      const words = "Cleaned up 668 expired client secrets on 596 app registrations.";
      expect((await screen.findAllByText(words))[0]).toBeVisible();
      const ended = gets;
      await vi.advanceTimersByTimeAsync(30_000);
      expect(gets).toBe(ended);
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops reading the line's bulk action once the page is left", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const running = bulk(
        { id: pollId, status: "running", startedAt: new Date().toISOString() },
        { waiting: 184, done: 412 },
      );
      let gets = 0;
      server.use(
        handlers.myBulkActions([running]),
        http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => {
          gets++;
          return HttpResponse.json(running);
        }),
      );
      const { unmount } = showList([billing]);
      expect(await screen.findByText("Cleaning up expired client secrets.")).toBeVisible();
      await vi.advanceTimersByTimeAsync(2_100);
      unmount();
      const left = gets;
      await vi.advanceTimersByTimeAsync(30_000);
      expect(gets).toBe(left);
    } finally {
      vi.useRealTimers();
    }
  });

  it("reads the result page's bulk action while it runs, and not once it has ended or is left", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const running = bulk(
        { id: pollId, status: "running", startedAt: new Date().toISOString() },
        { waiting: 184, done: 412 },
      );
      let current = running;
      let gets = 0;
      const { unmount } = showResult(
        pollId,
        () => {
          gets++;
          return current;
        },
        () => ({ items: [item(billing, 1, "done")] }),
      );
      expect(await screen.findByText("Running")).toBeVisible();
      const before = gets;
      await vi.advanceTimersByTimeAsync(2_100);
      expect(gets).toBeGreaterThan(before);
      current = bulk(
        {
          id: pollId,
          status: "finished",
          startedAt: running.startedAt,
          endedAt: new Date().toISOString(),
        },
        { waiting: 0, done: 596 },
      );
      await vi.advanceTimersByTimeAsync(2_100);
      expect(await screen.findByText("Finished")).toBeVisible();
      const ended = gets;
      await vi.advanceTimersByTimeAsync(30_000);
      expect(gets).toBe(ended);
      unmount();
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops reading the result page's bulk action once the page is left while it runs", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const running = bulk(
        { id: pollId, status: "running", startedAt: new Date().toISOString() },
        { waiting: 184, done: 412 },
      );
      let gets = 0;
      const { unmount } = showResult(
        pollId,
        () => {
          gets++;
          return running;
        },
        () => ({ items: [item(billing, 1, "done")] }),
      );
      expect(await screen.findByText("Running")).toBeVisible();
      // It's still being read when it's left.
      const before = gets;
      await vi.advanceTimersByTimeAsync(2_100);
      expect(gets).toBeGreaterThan(before);
      unmount();
      const left = gets;
      await vi.advanceTimersByTimeAsync(30_000);
      expect(gets).toBe(left);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("the result page's empty rows", () => {
  it("says none was done once it has ended, and none done yet while it runs", async () => {
    const id = "b0b0b0b0-0000-4000-8000-000000000005";
    const ended = bulk(
      {
        id,
        status: "finished",
        startedAt: "2026-11-29T14:05:00Z",
        endedAt: "2026-11-29T14:07:00Z",
      },
      { total: 2, skipped: 2, waiting: 0, done: 0 },
    );
    showResult(
      id,
      () => ended,
      () => ({ items: [] }),
    );
    await userEvent.click(await screen.findByRole("button", { name: "Done, 0" }));
    expect(await screen.findByText("None of its rows was done.")).toBeVisible();
  });

  it("says none is done yet while it runs", async () => {
    const id = "b0b0b0b0-0000-4000-8000-000000000006";
    const running = bulk(
      { id, status: "running", startedAt: new Date().toISOString() },
      { total: 2, skipped: 0, waiting: 2, done: 0 },
    );
    showResult(
      id,
      () => running,
      () => ({ items: [] }),
    );
    await userEvent.click(await screen.findByRole("button", { name: "Done, 0" }));
    expect(await screen.findByText("None of its rows is done yet.")).toBeVisible();
  });
});

// Claim, in bulk (slice 4 of bulk-actions.md): the bar's Claim…, its dialog
// with the Team and the phrase, and the line's Request those 3… and Open
// the Team's app registrations.

const paymentsTeam: Team = {
  id: "7e7e7e7e-0000-4000-8000-000000000001",
  name: "Payments",
  memberCount: 2,
  myRole: "owner",
  canManage: true,
  owners: [],
  createdAt: "2026-11-10T09:00:00Z",
  myMembershipRequest: null,
};

/** A Team owner's bulk Claim: 9 of 15 to claim, by Lookout's last sync 6 minutes ago. */
function claimBulk(
  over: Partial<BulkAction> = {},
  counts: Partial<BulkAction["counts"]> = {},
): BulkAction {
  return bulk(
    {
      // Its own ID: the line of the cleanup above was dismissed, in this browser.
      id: "b0b0b0b0-0000-4000-8000-0000000000c1",
      action: "app_registrations.claim",
      selection: { kind: "ids", ids: 15 },
      skipped: [
        {
          reason: "not_entra_owner",
          asItRan: false,
          message: "You aren't one of its Entra owners, as of the last sync. Request it instead.",
          count: 3,
        },
        {
          reason: "already_claimed",
          asItRan: false,
          message: "Already claimed by Billing.",
          count: 2,
        },
        {
          reason: "connection_app_registration",
          asItRan: false,
          message: "A connection's app registration can't be claimed.",
          count: 1,
        },
      ],
      clientSecretsToDelete: 0,
      confirmPhrase: "claim 9 app registrations",
      estimatedSeconds: 0,
      ownersReadAt: new Date(Date.now() - 6 * 60_000 - 5_000).toISOString(),
      ...over,
    },
    { total: 15, skipped: 6, waiting: 9, ...counts },
  );
}

describe("claiming in bulk", () => {
  it("offers Claim for the rows a Team may claim, with how many", async () => {
    showList([billing, unclaimed, fresh]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select billing-api" }));
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    // Claim first, then Request, then Clean up expired, which deletes, last.
    expect(await within(bar()).findByRole("button", { name: "Claim 1 of 2…" })).toBeVisible();
    const names = within(bar())
      .getAllByRole("button")
      .map((b) => b.textContent);
    expect(names.slice(-3)).toEqual([
      "Claim 1 of 2…",
      "Request 1 of 2…",
      "Clean up expired on 1 of 2…",
    ]);
  });

  it("asks for the Team and the phrase, and starts it for the Team", async () => {
    const prepared = claimBulk();
    const asked = serveBulk(prepared, {
      ...prepared,
      status: "running",
      startedAt: new Date().toISOString(),
      teamId: paymentsTeam.id,
      teamName: "Payments",
    });
    showList([billing, unclaimed, fresh]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    await userEvent.click(await within(bar()).findByRole("button", { name: "Claim…" }));

    const dialog = await screen.findByRole("dialog", { name: "Claim 9 app registrations" });
    expect(asked.prepare).toEqual([
      { action: "app_registrations.claim", selection: { ids: [unclaimed.id] } },
    ]);
    expect(dialog).toHaveTextContent(
      "Lookout’s last sync, 6 minutes ago, has you as an Entra owner of these 9, so they’re claimed for the Team directly. You can request the others afterwards.",
    );
    expect(dialog).toHaveTextContent("6 of the 15 selected are skipped");
    expect(dialog).toHaveTextContent(
      "You aren't one of its Entra owners, as of the last sync. Request it instead.",
    );
    // No estimate: a Claim doesn't call Entra.
    expect(dialog).not.toHaveTextContent("About");
    // The Team is the first field, with focus and none chosen: the phrase
    // names it, so there's none to type yet.
    const team = within(dialog).getByRole("combobox", { name: "Team" });
    await waitFor(() => {
      expect(team).toHaveFocus();
    });
    expect(team).toHaveValue("");
    expect(dialog).toHaveTextContent("Choose the Team first: the phrase to type names it.");
    expect(within(dialog).queryByRole("textbox", { name: /to confirm/ })).not.toBeInTheDocument();
    const before = within(dialog).getByRole("button", { name: "Claim 9 app registrations" });
    expect(before).toHaveAttribute("aria-disabled", "true");
    expect(before).toHaveAccessibleDescription(
      "Choose the Team first: the phrase to type names it.",
    );

    // Chosen, the phrase and the verb name it.
    await userEvent.type(team, "Pay");
    await userEvent.click(await within(dialog).findByRole("option", { name: "Payments" }));
    const phrase = within(dialog).getByRole("textbox", {
      name: "Type claim 9 app registrations for Payments to confirm",
    });
    const verb = within(dialog).getByRole("button", {
      name: "Claim 9 app registrations for Payments",
    });
    expect(verb).toHaveAttribute("aria-disabled", "true");
    // The phrase without the Team isn't it.
    await userEvent.type(phrase, "claim 9 app registrations");
    expect(verb).toHaveAttribute("aria-disabled", "true");
    await userEvent.type(phrase, " for payments{Enter}");
    await waitFor(() => {
      expect(asked.start).toEqual([
        { confirm: "claim 9 app registrations for payments", teamId: paymentsTeam.id },
      ]);
    });
    expect(await screen.findByText("Claiming for the Payments Team.")).toBeVisible();
  });

  it("says an Organization admin's claim denies other Teams' pending requests", async () => {
    serveBulk(
      claimBulk({ ownersReadAt: undefined, skipped: [] }, { total: 2, skipped: 0, waiting: 2 }),
    );
    showList([billing, unclaimed, fresh]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    await userEvent.click(await within(bar()).findByRole("button", { name: "Claim…" }));
    const dialog = await screen.findByRole("dialog", { name: "Claim 2 app registrations" });
    expect(dialog).toHaveTextContent(
      "They’re claimed for the Team directly. Pending claim requests for them from other Teams are denied.",
    );
  });

  it("says none can be claimed, and why, with no verb", async () => {
    serveBulk(
      claimBulk(
        {
          confirmPhrase: undefined,
          skipped: [
            {
              reason: "owners_out_of_date",
              asItRan: false,
              message:
                "Lookout's copy of its Entra owners is out of date. Try again after the next sync.",
              count: 15,
            },
          ],
        },
        { skipped: 15, waiting: 0 },
      ),
    );
    showList([billing, unclaimed, fresh]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    await userEvent.click(await within(bar()).findByRole("button", { name: "Claim…" }));
    const dialog = await screen.findByRole("dialog", {
      name: "None of the 15 selected can be claimed",
    });
    expect(dialog).toHaveTextContent("Try again after the next sync.");
    expect(within(dialog).queryByRole("combobox", { name: "Team" })).not.toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Close" })).toBeVisible();
  });

  it("ends with Request those 3… and Open the Team's app registrations, and requests them in bulk", async () => {
    const ended = claimBulk(
      {
        status: "finished",
        startedAt: new Date().toISOString(),
        endedAt: new Date().toISOString(),
        teamId: paymentsTeam.id,
        teamName: "Payments",
        confirmPhrase: undefined,
      },
      { waiting: 0, done: 9 },
    );
    serveBulk(ended, ended);
    const notOwners = ["ledger-a", "ledger-b", "ledger-c"].map((name, i) => ({
      position: i + 1,
      objectId: `c2c2c2c2-0000-4000-8000-00000000000${String(i)}`,
      name,
      state: "skipped" as const,
      reason: "not_entra_owner",
      message: "You aren't one of its Entra owners, as of the last sync. Request it instead.",
      deletedKeyIds: [],
      attempts: 0,
    }));
    const prepared = requestBulk(
      { skipped: [], confirmPhrase: "request 3 app registrations" },
      { total: 3, skipped: 0, waiting: 3 },
    );
    const running = {
      ...prepared,
      status: "running" as const,
      startedAt: new Date().toISOString(),
      teamId: paymentsTeam.id,
      teamName: "Payments",
      confirmPhrase: undefined,
    };
    const itemsAsked: string[] = [];
    const asked = serveRequest(prepared, running, ended);
    server.use(
      handlers.myBulkActions([ended]),
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", ({ request }) => {
        itemsAsked.push(new URL(request.url).search);
        return HttpResponse.json({ items: notOwners });
      }),
    );
    showList([billing]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    expect(
      await screen.findByText("Claimed 9 app registrations for the Payments Team."),
    ).toBeVisible();
    expect(
      screen.getAllByText(/3 were skipped: you aren’t one of their Entra owners\./)[0],
    ).toBeVisible();
    expect(screen.getByRole("link", { name: "Open the Team’s app registrations" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${paymentsTeam.id}?tab=app-registrations`,
    );

    await userEvent.click(screen.getByRole("button", { name: "Request those 3…" }));
    const dialog = await screen.findByRole("dialog", { name: "Request 3 app registrations" });
    expect(itemsAsked[0]).toContain("reason=not_entra_owner");
    expect(itemsAsked[0]).toContain("outcome=skipped");
    // One bulk Request of those rows, by ID: one email, counted once.
    expect(asked.prepare).toEqual([
      { action: "app_registrations.request", selection: { ids: notOwners.map((r) => r.objectId) } },
    ]);
    expect(dialog).toHaveTextContent(
      "Organization admins get one email about them once it’s done, and decide each one.",
    );
    expect(dialog).not.toHaveTextContent("10 an hour");
    // The Team the Claim was for; focus on the justification.
    expect(within(dialog).getByRole("combobox", { name: "Team" })).toHaveValue("Payments");
    const why = within(dialog).getByRole("textbox", { name: "Justification" });
    await waitFor(() => {
      expect(why).toHaveFocus();
    });
    await userEvent.type(why, "Payments runs the ledgers.");
    await userEvent.type(
      within(dialog).getByRole("textbox", { name: "Type request 3 app registrations to confirm" }),
      "request 3 app registrations",
    );
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Request 3 app registrations" }),
    );
    await waitFor(() => {
      expect(asked.start).toEqual([
        {
          confirm: "request 3 app registrations",
          teamId: paymentsTeam.id,
          justification: "Payments runs the ledgers.",
        },
      ]);
    });
    expect(await screen.findByText("Requesting for the Payments Team.")).toBeVisible();
    expect(dialog).not.toBeInTheDocument();
  });

  it("says none was claimed, and still offers to request them", async () => {
    const ended = claimBulk(
      {
        status: "finished",
        startedAt: new Date().toISOString(),
        endedAt: new Date().toISOString(),
        teamId: paymentsTeam.id,
        teamName: "Payments",
      },
      { waiting: 0, done: 0 },
    );
    serveBulk(ended, ended);
    server.use(handlers.myBulkActions([ended]));
    showList([billing]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    expect(await screen.findByText("Nothing was claimed.")).toBeVisible();
    expect(
      screen.queryByRole("link", { name: "Open the Team’s app registrations" }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Request those 3…" })).toBeVisible();
  });
});

// Request, in bulk (slice 5 of bulk-actions.md): the bar's Request…, its
// dialog with the Team, the justification and the phrase, and its line.

/** A bulk Request: 6 of 7 to request, the connection's skipped. */
function requestBulk(
  over: Partial<BulkAction> = {},
  counts: Partial<BulkAction["counts"]> = {},
): BulkAction {
  return bulk(
    {
      id: "b0b0b0b0-0000-4000-8000-0000000000d1",
      action: "app_registrations.request",
      selection: { kind: "ids", ids: 7 },
      skipped: [
        {
          reason: "connection_app_registration",
          asItRan: false,
          message: "A connection's app registration can't be claimed.",
          count: 1,
        },
      ],
      clientSecretsToDelete: 0,
      confirmPhrase: "request 6 app registrations",
      estimatedSeconds: 0,
      ...over,
    },
    { total: 7, skipped: 1, waiting: 6, ...counts },
  );
}

/**
 * The prepare and start of a bulk Request, answered as given, beside other,
 * a bulk action already there, which GET answers for its own ID.
 */
function serveRequest(prepared: BulkAction, started: BulkAction, other?: BulkAction) {
  const asked: { prepare: unknown[]; start: unknown[] } = { prepare: [], start: [] };
  let start: (() => Response) | undefined;
  server.use(
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions", async ({ request }) => {
      asked.prepare.push(await request.json());
      return HttpResponse.json(prepared, { status: 201 });
    }),
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/start", async ({ request }) => {
      asked.start.push(await request.json());
      return start?.() ?? HttpResponse.json(started, { status: 202 });
    }),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", ({ params }) =>
      HttpResponse.json(other && params.id === other.id ? other : started),
    ),
  );
  return Object.assign(asked, {
    /** Answers start with res from now on. */
    answerStart: (res: () => Response) => {
      start = res;
    },
  });
}

describe("requesting in bulk", () => {
  it("offers Request after Claim, with how many, and before the one that deletes", async () => {
    showList([billing, unclaimed, fresh]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select billing-api" }));
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    expect(await within(bar()).findByRole("button", { name: "Request 1 of 2…" })).toBeVisible();
  });

  it("isn't offered to someone who manages no Team", async () => {
    showList([billing, unclaimed, fresh]);
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    await waitFor(() => {
      expect(within(bar()).queryByRole("button", { name: /^Request/ })).not.toBeInTheDocument();
    });
  });

  it("asks for the Team, a justification and the phrase, and starts it", async () => {
    const prepared = requestBulk();
    const asked = serveRequest(prepared, {
      ...prepared,
      status: "running",
      startedAt: new Date().toISOString(),
      teamId: paymentsTeam.id,
      teamName: "Payments",
      confirmPhrase: undefined,
    });
    showList([billing, unclaimed, fresh]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    await userEvent.click(await within(bar()).findByRole("button", { name: "Request…" }));

    const dialog = await screen.findByRole("dialog", { name: "Request 6 app registrations" });
    expect(asked.prepare).toEqual([
      { action: "app_registrations.request", selection: { ids: [unclaimed.id] } },
    ]);
    expect(dialog).toHaveTextContent(
      "Organization admins get one email about them once it’s done, and decide each one.",
    );
    expect(dialog).toHaveTextContent("1 of the 7 selected is skipped");
    expect(dialog).not.toHaveTextContent("About");
    // The Team first, with focus and none chosen; then the justification.
    const team = within(dialog).getByRole("combobox", { name: "Team" });
    await waitFor(() => {
      expect(team).toHaveFocus();
    });
    expect(team).toHaveValue("");
    const why = within(dialog).getByRole("textbox", { name: "Justification" });
    expect(why).toHaveAccessibleDescription("One reason for all of them.");
    // The phrase doesn't name the Team.
    const phrase = within(dialog).getByRole("textbox", {
      name: "Type request 6 app registrations to confirm",
    });
    const verb = within(dialog).getByRole("button", { name: "Request 6 app registrations" });
    expect(verb).toHaveAttribute("aria-disabled", "true");
    expect(verb).toHaveAccessibleDescription("Choose the Team, and say why it should have them.");

    await userEvent.type(phrase, "request 6 app registrations");
    expect(verb).toHaveAttribute("aria-disabled", "true");
    await userEvent.type(team, "Pay");
    await userEvent.click(await within(dialog).findByRole("option", { name: "Payments" }));
    expect(verb).toHaveAccessibleDescription("Say why the Team should have them.");
    await userEvent.type(why, "  Payments runs them.");
    expect(verb).not.toHaveAttribute("aria-disabled");
    await userEvent.click(verb);
    await waitFor(() => {
      expect(asked.start).toEqual([
        {
          confirm: "request 6 app registrations",
          teamId: paymentsTeam.id,
          justification: "  Payments runs them.",
        },
      ]);
    });
    expect(await screen.findByText("Requesting for the Payments Team.")).toBeVisible();
  });

  it("says the hour's limit in the dialog, and starts nothing", async () => {
    const prepared = requestBulk(
      { confirmPhrase: undefined },
      { total: 1, skipped: 0, waiting: 1 },
    );
    const asked = serveRequest(prepared, prepared);
    asked.answerStart(() =>
      HttpResponse.json(
        {
          code: "claim_requests_rate_limited",
          message:
            "You've submitted 10 requests, claim requests and Membership requests together, in this Organization in the last hour, and each sends email. Try again in 42 minutes, or ask an Organization admin or Team owner directly.",
        },
        { status: 429, headers: { "Retry-After": "2520" } },
      ),
    );
    showList([billing, unclaimed, fresh]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    await userEvent.click(await within(bar()).findByRole("button", { name: "Request…" }));
    const dialog = await screen.findByRole("dialog", { name: "Request 1 app registration" });
    expect(dialog).toHaveTextContent(
      "Organization admins get an email about it once it’s done, and decide it.",
    );
    // One row: no phrase, and no "for all of them".
    expect(within(dialog).queryByRole("textbox", { name: /to confirm/ })).not.toBeInTheDocument();
    const why = within(dialog).getByRole("textbox", { name: "Justification" });
    expect(why).not.toHaveAccessibleDescription();
    await userEvent.type(within(dialog).getByRole("combobox", { name: "Team" }), "Pay");
    await userEvent.click(await within(dialog).findByRole("option", { name: "Payments" }));
    await userEvent.type(why, "Ours.");
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Request 1 app registration" }),
    );
    expect(await within(dialog).findByText(/Try again in 42 minutes/)).toBeVisible();
    expect(asked.start).toHaveLength(1);
  });

  it("says none can be requested, and why, with no verb", async () => {
    serveRequest(
      requestBulk(
        {
          confirmPhrase: undefined,
          skipped: [
            {
              reason: "already_claimed",
              asItRan: false,
              message: "Already claimed by Billing.",
              count: 2,
            },
          ],
        },
        { total: 2, skipped: 2, waiting: 0 },
      ),
      requestBulk(),
    );
    showList([billing, unclaimed, fresh]);
    server.use(handlers.teams({ teams: [paymentsTeam] }));
    const table = await listTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select hr-portal" }));
    await userEvent.click(await within(bar()).findByRole("button", { name: "Request…" }));
    const dialog = await screen.findByRole("dialog", {
      name: "None of the 2 selected can be requested",
    });
    expect(dialog).toHaveTextContent("Already claimed by Billing.");
    expect(within(dialog).queryByRole("combobox", { name: "Team" })).not.toBeInTheDocument();
    expect(
      within(dialog).queryByRole("textbox", { name: "Justification" }),
    ).not.toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Close" })).toBeVisible();
  });
});
