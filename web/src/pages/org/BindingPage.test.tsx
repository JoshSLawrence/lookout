import { focusManager } from "@tanstack/react-query";
import { act, cleanup as cleanupDom, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type {
  AppRegistration,
  AppRegistrationDetail,
  ManagedClientSecret,
  RegisteredVault,
  RotationBinding,
} from "../../api/client";
import { rotationBindingQuery } from "../../api/queries";
import { ROTATION_REFRESH_MS, formatTimeOfDay } from "../../rotation";
import { builtinDefaults } from "../../rotationPolicy";
import { contoso, handlers, organizationSources, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const name = "payroll-reporting-client-secret";
// Its name where its vault isn't in view, as in an accessible name: its
// vault's host first, as it's on an unregistered vault.
const host = "kv-contoso-pay-prod.vault.azure.net";
const label = `${host} / ${name}`;
/**
 * Matches the page's heading by its title, the Key Vault secret's name: the
 * line above it, its vault's, comes first in the heading's name.
 */
const titled = (secret: string) => (heading: string) => heading.endsWith(` ${secret}`);
const inDays = (n: number) => new Date(Date.now() + n * 24 * 60 * 60_000).toISOString();
const emptyNote = { body: "", version: 0, updatedAt: null, updatedBy: null };

const app: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "Contoso Payroll API",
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
  management: "managed",
  unmanagedClientSecrets: 0,
  exemptClientSecrets: 0,
  exemption: null,
  deletedInEntraAt: null,
  lastSyncedAt: "2026-11-15T12:00:00Z",
  refreshedAt: null,
  clientSecretCount: 1,
  rotationBindings: { total: 0, needingAttention: 0, rotating: 0 },
  nextExpiryAt: "2027-01-01T00:00:00Z",
  clientSecrets: [
    {
      id: "5c5c5c5c-0000-4000-8000-000000000009",
      keyId: "6d6d6d6d-0000-4000-8000-000000000009",
      displayName: "set-by-hand",
      hint: "xyz",
      startAt: null,
      endAt: inDays(90),
      cleanupAt: null,
      managed: false,
      superseded: false,
      orphaned: false,
      exemption: null,
    },
  ],
  certificates: [],
};

const currentSecret = {
  keyId: "7f7f7f7f-0000-4000-8000-000000000001",
  clientSecretId: "5c5c5c5c-0000-4000-8000-000000000001",
  displayName: `Lookout: ${name} 2026-10-01`,
  hint: "b7T",
  endAt: inDays(90),
  cleanupAt: null,
  addedAt: "2026-10-01T09:41:00Z",
  supersededAt: null,
  cleanupQueued: false,
  cleanupError: null,
  interruptedRotation: false,
};
const supersededSecret = {
  keyId: "6d6d6d6d-0000-4000-8000-000000000001",
  clientSecretId: "5c5c5c5c-0000-4000-8000-000000000002",
  displayName: "payroll-prod",
  hint: "abc",
  endAt: inDays(8),
  cleanupAt: inDays(8),
  addedAt: "2026-05-16T09:59:00Z",
  supersededAt: "2026-10-01T09:41:00Z",
  cleanupQueued: false,
  cleanupError: null,
  interruptedRotation: false,
};

const healthy: RotationBinding = {
  id: "b1b1b1b1-0000-4000-8000-000000000001",
  appRegistrationId: app.id,
  registeredVault: null,
  vaultUri: "https://kv-contoso-pay-prod.vault.azure.net/",
  keyVaultSecretName: name,
  overrides: {},
  effective: {
    lifetimeDays: 180,
    rotationThresholdDays: 30,
    headsUpOffsetDays: 40,
    deletionWarningOffsetDays: 15,
    gracePeriodDays: 0,
  },
  invalidReason: null,
  sources: organizationSources(),
  extraRecipients: [],
  blockedExtraRecipients: [],
  state: "active",
  failingSince: null,
  brokenAt: null,
  pausedAt: null,
  consecutiveFailures: 0,
  lastError: null,
  lastAttemptAt: null,
  lastRotatedAt: "2026-10-01T09:41:00Z",
  rotationQueued: false,
  rotation: null,
  currentClientSecret: currentSecret,
  awaitingFirstClientSecret: false,
  interruptedClientSecrets: 0,
  pendingClientSecrets: 0,
  keyVaultSecretWritten: true,
  supersededClientSecrets: [supersededSecret],
  note: emptyNote,
  warning: null,
  createdAt: "2026-09-17T09:40:00Z",
  updatedAt: "2026-10-01T09:41:00Z",
};
const queued: RotationBinding = { ...healthy, rotationQueued: true };
const writesAt = "2026-11-24T10:53:00Z";
const waiting: RotationBinding = {
  ...queued,
  rotation: {
    startedAt: "2026-11-24T10:40:59Z",
    createdAt: "2026-11-24T10:41:00Z",
    writesAt,
    writeNow: null,
  },
};
const asked: RotationBinding = {
  ...waiting,
  rotation: {
    startedAt: "2026-11-24T10:40:59Z",
    createdAt: "2026-11-24T10:41:00Z",
    writesAt,
    writeNow: {
      at: "2026-11-24T10:45:00Z",
      by: { id: "a1a1a1a1-0000-4000-8000-000000000001", displayName: "Alex Chen" },
    },
  },
};
const done: RotationBinding = { ...healthy, lastRotatedAt: "2026-11-24T10:53:02Z" };

const vault: RegisteredVault = {
  id: "aaaaaaaa-0000-4000-8000-000000000071",
  version: 0,
  name: "Payments production",
  vaultUri: healthy.vaultUri,
  connection: {
    kind: "entra",
    id: app.entraTenantId,
    entraTenantId: app.entraTenantId,
    displayName: "Contoso workforce",
    clientId: "eeeeeeee-0000-4000-8000-000000000001",
  },
  sharing: { allTeams: true, teams: [] },
  bindingCount: 1,
  failingBindingCount: 0,
  unregisteredBindingCount: 0,
  health: "healthy",
  failingSince: null,
  lastTest: null,
  lastWrittenAt: null,
  createdAt: "2026-09-01T09:00:00Z",
};
const onVault: RotationBinding = {
  ...healthy,
  registeredVault: { id: vault.id, name: vault.name },
};

const path = `/o/contoso/app-registrations/${app.id}/bindings/${healthy.id}`;

/** How often the page has loaded the binding, and its app registration. */
let loads = 0;
let appLoads = 0;
let vaultLoads = 0;

/** What the API says of the binding from now on. */
function now(b: RotationBinding) {
  server.use(
    handlers.rotationBinding(b, () => {
      loads++;
    }),
  );
}

function serve(
  b: RotationBinding,
  over: Partial<AppRegistrationDetail> = {},
  {
    role = "admin",
    vault: ofVault = vault,
  }: { role?: "admin" | "member"; vault?: RegisteredVault } = {},
) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization({ ...contoso, role }),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.teams({ teams: [] }),
    ...handlers.requests(),
    handlers.orgDefaults(builtinDefaults()),
    handlers.teamRotationDefaults(),
    handlers.teamKeyVaults([]),
    handlers.registeredVault({ vault: ofVault, teamBindings: [], teamDefaults: [] }, () => {
      vaultLoads++;
    }),
    handlers.appRegistration(
      {
        appRegistration: app,
        note: emptyNote,
        clientSecretNotes: [],
        canEditNotes: true,
        claimRequests: [],
        bindings: [b],
        canManageBindings: true,
        canExempt: false,
        rotationPropagationWaitSeconds: 720,
        canSeeActivity: true,
        pendingTransfer: null,
        ...over,
      },
      () => {
        appLoads++;
      },
    ),
  );
  now(b);
}

async function show(...args: Parameters<typeof serve>) {
  serve(...args);
  renderApp(path);
  await screen.findByRole("heading", { level: 1, name: titled(name) });
  return screen.getByRole("main");
}

/** Lets one poll's time pass, for the page to load what the API says now. */
async function poll() {
  const before = loads;
  await act(() => vi.advanceTimersByTimeAsync(ROTATION_REFRESH_MS));
  await waitFor(() => {
    expect(loads).toBeGreaterThan(before);
  });
}

/** What the page says beside a term. */
function said(term: string) {
  return within(screen.getByRole("main")).queryByText(term, { selector: "dt" })?.nextElementSibling;
}

const force = () => screen.queryByRole("button", { name: `Force rotation of ${label}` });
const rotating = () => screen.queryByRole("button", { name: `Rotating ${label}` });
const writeNow = () => screen.queryByRole("button", { name: `Write now to ${label}` });
const repair = () => screen.queryByRole("button", { name: `Repair ${label}` });
const edit = (named = label) => screen.queryByRole("button", { name: `Edit ${named}` });
const cleanup = () => screen.queryByRole("button", { name: /^Clean up/ });
const rows = () =>
  within(screen.getByRole("table", { name: `Client secrets of ${label}` }))
    .getAllByRole("row")
    .slice(1);
/** The table's row of the client secret at index i, current first. */
function row(i: number): HTMLElement {
  const r = rows()[i];
  if (!r) throw new Error(`no client secret row ${String(i)}`);
  return r;
}

beforeEach(() => {
  loads = 0;
  appLoads = 0;
  vaultLoads = 0;
  // Only what polls: the rest of the page keeps real time.
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
});
afterEach(() => {
  vi.useRealTimers();
  focusManager.setFocused(undefined);
});

/** Its app registration, which says when its current client secret was created. */
function createdAt(startAt: string): Partial<AppRegistrationDetail> {
  const [unmanaged] = app.clientSecrets;
  if (!unmanaged) throw new Error("incomplete fixtures");
  const current = {
    ...unmanaged,
    id: currentSecret.clientSecretId,
    startAt,
    endAt: currentSecret.endAt,
  };
  return { appRegistration: { ...app, clientSecrets: [unmanaged, current] } };
}

describe("a healthy binding's page", () => {
  it("shows its rotation, client secrets, details and Note, and what can be done", async () => {
    const main = await show({
      ...healthy,
      extraRecipients: ["oncall@contoso.example", "vendor@fabrikam.example"],
      blockedExtraRecipients: ["vendor@fabrikam.example"],
      note: { ...emptyNote, body: "Read by the payroll job", version: 1 },
    });
    expect(within(main).getByText("Active")).toBeInTheDocument();
    // Its vault is above its title, so the line under it doesn't repeat it.
    expect(within(main).getByText(/^Rotation binding on/)).toHaveTextContent(
      /^Rotation binding on Contoso Payroll API$/,
    );
    for (const link of within(main).getAllByRole("link", { name: "Contoso Payroll API" })) {
      expect(link).toHaveAttribute("href", `/o/contoso/app-registrations/${app.id}`);
    }

    // No rotation is in progress, so there's no status.
    expect(said("Status")).toBeUndefined();
    expect(said("Next rotation")?.querySelector("time")).toHaveAttribute(
      "datetime",
      new Date(new Date(currentSecret.endAt).getTime() - 30 * 24 * 60 * 60_000).toISOString(),
    );
    expect(said("Next rotation")).toHaveTextContent(
      "30 days before expiry, to a client secret valid for 180 days.",
    );
    expect(said("Last rotated")?.querySelector("time")).toHaveAttribute(
      "datetime",
      healthy.lastRotatedAt,
    );
    // The Blocked address gets nothing.
    expect(said("Notifications")).toHaveTextContent(
      /^Heads-up 40 days, Deletion warning 15 days before expiry, to the Payments Team and 1 extra address\.$/,
    );

    const [current, superseded] = rows();
    expect(current).toHaveTextContent(`Lookout: ${name} 2026-10-01b7T…`);
    expect(current).toHaveTextContent(`Key ID ${currentSecret.keyId}`);
    expect(current).toHaveTextContent(/CurrentExpires in 90 days/);
    expect(within(current as HTMLElement).queryByRole("button")).toBeNull();
    expect(superseded).toHaveTextContent(/payroll-prodabc…/);
    expect(superseded).toHaveTextContent(/SupersededCleanup in 8 days/);
    expect(superseded).toHaveTextContent(
      /Works until .*; restart apps reading the vault at startup\./,
    );

    // The header names the vault and the Key Vault secret, so the rail
    // starts with the vault's URI.
    const rail = within(screen.getByRole("complementary", { name: `About ${label}` }));
    expect(rail.getAllByRole("term").map((t) => t.textContent)[0]).toBe("Vault URI");
    expect(said("Vault URI")).toHaveTextContent(
      /^https:\/\/kv-contoso-pay-prod\.vault\.azure\.net\/$/,
    );
    expect(said("Key Vault secret")).toBeUndefined();
    expect(said("Vault")).toBeUndefined();
    expect(said("App registration")).toHaveTextContent(/^Contoso Payroll API$/);
    expect(
      within(said("Team") as HTMLElement).getByRole("link", { name: "Payments" }),
    ).toHaveAttribute("href", `/o/contoso/teams/${app.teamId ?? ""}`);
    expect(said("Extra addresses")).toHaveTextContent("Blocked: domain not allowed");
    expect(said("Created")?.querySelector("time")).toHaveAttribute("datetime", healthy.createdAt);
    expect(rail.getByText("Read by the payroll job")).toBeInTheDocument();

    expect(force()).toBeEnabled();
    expect(edit()).toBeEnabled();
    expect(writeNow()).toBeNull();
    expect(repair()).toBeNull();
  });

  it("shows its current client secret's life as a line, with its own dates", async () => {
    const day = 24 * 60 * 60_000;
    const end = new Date(currentSecret.endAt).getTime();
    // Made by hand for longer than the Lifetime in force.
    const startAt = new Date(end - 365 * day).toISOString();
    if (!healthy.effective) throw new Error("incomplete fixtures");
    await show(
      { ...healthy, effective: { ...healthy.effective, gracePeriodDays: 3 } },
      createdAt(startAt),
    );
    const names = [...document.querySelectorAll("[data-point-name]")];
    expect(names.map((n) => n.querySelector("time")?.dateTime)).toEqual([
      startAt,
      ...[40, 30, 15].map((n) => new Date(end - n * day).toISOString()),
      currentSecret.endAt,
      new Date(end + 3 * day).toISOString(),
    ]);
    expect(names.map((n) => n.firstChild?.textContent)).toEqual([
      "Created",
      "Heads-up",
      "Rotates",
      "Deletion warning",
      "Expires",
      "Deleted",
    ]);
    expect(names.every((n) => n.closest("[aria-hidden]") === null)).toBe(true);
    expect(screen.queryByRole("slider")).toBeNull();
    expect(screen.getByText("The current client secret of Contoso Payroll API.")).toBeVisible();
  });

  it("has no line while it's paused, as it neither rotates nor deletes", async () => {
    await show(
      { ...healthy, state: "paused", pausedAt: "2026-11-20T09:00:00Z" },
      createdAt(inDays(-90)),
    );
    expect(said("Next rotation")).toHaveTextContent(/^Not scheduled while paused/);
    expect(document.querySelector("[data-point]")).toBeNull();
    expect(screen.queryByText(/^The current client secret of/)).toBeNull();
    expect(screen.queryByText(/Applications have/)).toBeNull();
  });

  it("has no line while nothing says when its client secret was created", async () => {
    await show(healthy);
    expect(said("Next rotation")).toHaveTextContent(/30 days before expiry/);
    expect(document.querySelector("[data-point]")).toBeNull();
    expect(screen.queryByText(/^The current client secret of/)).toBeNull();
  });

  it("leads back to its app registration from the breadcrumb", async () => {
    await show(healthy);
    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(
      within(crumbs)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["Contoso", "/App registrations", "/Contoso Payroll API", `/${name}`]);
    expect(within(crumbs).getByRole("link", { name: "App registrations" })).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations",
    );
    expect(within(crumbs).getByRole("link", { name: "Contoso Payroll API" })).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations/${app.id}`,
    );
    expect(within(crumbs).getByText(name)).toHaveAttribute("aria-current", "page");
  });

  it("opens from its row on the app registration's page", async () => {
    serve(healthy);
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    const table = await screen.findByRole("table", {
      name: "Rotation bindings of Contoso Payroll API",
    });
    await userEvent.click(within(table).getByRole("link", { name: `${name}, ${host}` }));
    expect(
      await screen.findByRole("heading", { level: 1, name: titled(name) }),
    ).toBeInTheDocument();
    expect(window.location.pathname).toBe(path);
  });

  it("edits its Note", async () => {
    const saved: unknown[] = [];
    await show(healthy);
    server.use(
      handlers.setBindingNote({ ...emptyNote, body: "Ask Payroll", version: 1 }, (r) => {
        void r
          .clone()
          .json()
          .then((body: unknown) => saved.push(body));
      }),
    );
    await userEvent.click(
      screen.getByRole("button", { name: `Add a Note on the Rotation binding ${label}` }),
    );
    await userEvent.type(screen.getByLabelText("Markdown"), "Ask Payroll");
    now({ ...healthy, note: { ...emptyNote, body: "Ask Payroll", version: 1 } });
    await userEvent.click(screen.getByRole("button", { name: "Save Note" }));
    expect(await screen.findByText("Ask Payroll", { selector: "p" })).toBeInTheDocument();
    expect(saved).toEqual([{ body: "Ask Payroll", version: 0 }]);
  });

  it("forces a rotation, and says so", async () => {
    const forced: string[] = [];
    const main = await show(healthy);
    server.use(
      handlers.forceRotation(queued, (_, p) => {
        forced.push(p.bindingId ?? "");
        now(queued);
      }),
    );
    await userEvent.click(force() as HTMLElement);
    await userEvent.click(
      within(screen.getByRole("dialog", { name: `Force a rotation ${label}` })).getByRole(
        "button",
        { name: "Force rotation" },
      ),
    );
    expect(await within(main).findByRole("status")).toHaveTextContent(
      "Rotation queued. Lookout creates the client secret, waits about 12 minutes for Entra to accept it everywhere, then writes it to Key Vault.",
    );
    expect(forced).toEqual([healthy.id]);
    expect(await within(main).findByText("Rotation queued")).toBeInTheDocument();
  });

  it("cleans up a superseded client secret, and says so", async () => {
    const main = await show(healthy);
    server.use(handlers.forceCleanup(healthy));
    await userEvent.click(cleanup() as HTMLElement);
    await userEvent.type(screen.getByLabelText("App registration name"), app.displayName);
    await userEvent.click(screen.getByRole("button", { name: "Delete from Entra" }));
    expect(await within(main).findByRole("status")).toHaveTextContent(
      /^Cleanup queued\. Lookout deletes payroll-prod from Entra within a minute/,
    );
  });

  it("says when a cleanup is queued, and why one failed", async () => {
    await show({
      ...healthy,
      supersededClientSecrets: [
        { ...supersededSecret, cleanupQueued: true, cleanupError: "Graph said no." },
      ],
    });
    const superseded = rows()[1];
    expect(superseded).toHaveTextContent("Cleanup queued");
    expect(superseded).toHaveTextContent("Last cleanup failed: Graph said no.");
    expect(superseded).not.toHaveTextContent("Works until");
  });

  it("opens its settings to edit", async () => {
    await show(healthy);
    await userEvent.click(edit() as HTMLElement);
    const form = await screen.findByRole("form", { name: `Edit ${label}` });
    expect(within(form).getByLabelText("Key Vault secret name")).toHaveValue(name);
  });
});

describe("a client secret an interrupted rotation left", () => {
  const sentence = "Left by an interrupted rotation: Lookout found no sign it reached Key Vault.";
  // Tracked as superseded by the rotation that succeeded after it, so newest
  // of the superseded ones, beside the one that rotation really replaced.
  const left = {
    ...supersededSecret,
    keyId: "6d6d6d6d-0000-4000-8000-000000000002",
    clientSecretId: "5c5c5c5c-0000-4000-8000-000000000003",
    displayName: `Lookout: ${name} 2026-09-30 · 1`,
    hint: "m3P",
    endAt: inDays(89),
    cleanupAt: inDays(89),
    addedAt: "2026-10-01T09:41:00Z",
    supersededAt: "2026-10-01T09:41:00Z",
    interruptedRotation: true,
  };
  const withLeft = (over: Partial<ManagedClientSecret> = {}): RotationBinding => ({
    ...healthy,
    supersededClientSecrets: [{ ...left, ...over }, supersededSecret],
  });

  it("says so, and asks for no restart, while the one the rotation replaced still does", async () => {
    await show(withLeft());
    const [current, marked, replaced] = [row(0), row(1), row(2)];
    expect(marked).toHaveTextContent(sentence);
    expect(within(marked).getByText("Superseded")).toBeInTheDocument();
    expect(within(marked).getByText("Interrupted rotation")).toBeInTheDocument();
    expect(marked).not.toHaveTextContent("Works until");
    expect(marked).not.toHaveTextContent("restart apps");
    expect(
      within(marked).getByRole("button", { name: `Clean up ${left.displayName}` }),
    ).toBeEnabled();
    expect(replaced).toHaveTextContent(
      /Works until .*; restart apps reading the vault at startup\./,
    );
    for (const row of [current, replaced]) {
      expect(row).not.toHaveTextContent(sentence);
      expect(within(row).queryByText("Interrupted rotation")).not.toBeInTheDocument();
    }
  });

  it("still says so once it has expired, its cleanup is queued, or Lookout's mirror lacks it", async () => {
    for (const over of [
      { endAt: inDays(-1) },
      { cleanupQueued: true },
      { clientSecretId: null, displayName: null, hint: null },
    ]) {
      await show(withLeft(over));
      const marked = row(1);
      expect(marked).toHaveTextContent(sentence);
      expect(within(marked).getByText("Interrupted rotation")).toBeInTheDocument();
      expect(marked).not.toHaveTextContent("Works until");
      cleanupDom();
    }
  });

  it("says why its last cleanup failed under the line", async () => {
    await show(withLeft({ cleanupError: "Graph said no." }));
    const marked = row(1);
    expect(marked).toHaveTextContent(`${sentence}Last cleanup failed: Graph said no.`);
  });

  it("says so in the Clean up dialog, and that what signs in with it stops working, never that it's safe", async () => {
    await show(withLeft());
    const description = `It’s deleted from ${app.displayName} in Entra now, before it expires. Anything still signing in with it stops working at once. This can’t be undone.`;
    await userEvent.click(screen.getByRole("button", { name: `Clean up ${left.displayName}` }));
    const dialog = screen.getByRole("dialog", {
      name: `Delete the superseded client secret ${left.displayName}?`,
    });
    expect(dialog).toHaveTextContent(description);
    expect(within(dialog).getByText(sentence)).toBeInTheDocument();
    expect(dialog).not.toHaveTextContent(/safe/i);
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));

    await userEvent.click(
      screen.getByRole("button", { name: `Clean up ${supersededSecret.displayName}` }),
    );
    const other = screen.getByRole("dialog", {
      name: `Delete the superseded client secret ${supersededSecret.displayName}?`,
    });
    expect(other).toHaveTextContent(description);
    expect(other).not.toHaveTextContent(sentence);
  });
});

describe("a rotating binding's page", () => {
  it("says what it's doing, and offers Write now as the primary", async () => {
    const main = await show(waiting);
    expect(within(main).getByText("Rotating", { selector: "span" })).toBeInTheDocument();
    expect(said("Status")).toHaveTextContent(
      `Writes it to Key Vault at about ${formatTimeOfDay(writesAt)}, once Entra has had time to accept it everywhere.`,
    );
    expect(said("Status")).toHaveTextContent("This page updates itself.");
    expect(said("Next rotation")).toHaveTextContent(/^—/);
    expect(writeNow()).toHaveAttribute("data-variant", "primary");
    expect(rotating()).toHaveAttribute("aria-disabled", "true");
    expect(force()).toBeNull();
    // Its vault still holds the one it replaces.
    expect(rows()[1]).not.toHaveTextContent("restart apps");
  });

  it("writes now, and leaves focus on the rotation button", async () => {
    const sent: string[] = [];
    const main = await show(waiting);
    server.use(
      handlers.writeRotationNow(asked, (_, p) => {
        sent.push(p.bindingId ?? "");
        now(asked);
      }),
    );
    await userEvent.click(writeNow() as HTMLElement);
    const dialog = screen.getByRole("dialog", {
      name: "Write the new client secret to Key Vault now?",
    });
    expect(sent).toEqual([]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Write now" }));
    expect(await within(main).findByRole("status")).toHaveTextContent(
      /^Writing now\. Lookout writes it to Key Vault within a few seconds\.$/,
    );
    expect(sent).toEqual([waiting.id]);
    expect(said("Status")).toHaveTextContent(/as Alex Chen asked at/);
    expect(writeNow()).toBeNull();
    await waitFor(() => {
      expect(rotating()).toHaveFocus();
    });

    // What it said is over once the rotation is.
    now(done);
    await poll();
    await waitFor(() => {
      expect(within(main).queryByRole("status")).toBeNull();
    });
  });

  it("keeps Write now while it has focus, once there's nothing to hurry", async () => {
    await show(waiting);
    const button = writeNow() as HTMLElement;
    button.focus();
    now(done);
    await poll();
    await waitFor(() => {
      expect(force()).toBeInTheDocument();
    });
    expect(button).toHaveFocus();
    expect(button).toHaveAttribute("aria-disabled", "true");
    act(() => {
      button.blur();
    });
    expect(writeNow()).toBeNull();
  });

  it("follows a rotation to its end, reloading only the binding, and then stops", async () => {
    const main = await show(queued);
    const announced = () => main.querySelector("[aria-live=polite]")?.textContent;
    expect(announced()).toBe("");
    now(waiting);
    await poll();
    await waitFor(() => {
      expect(announced()).toBe(
        `${label}: Created the new client secret. Writes it to Key Vault at about ${formatTimeOfDay(writesAt)}.`,
      );
    });
    expect(appLoads).toBe(1);
    now(done);
    await poll();
    await waitFor(() => {
      expect(announced()).toBe(`${label}: Rotated.`);
    });
    expect(said("Status")).toBeUndefined();
    // It loads once more, with what else shows the rotation, and no more.
    await waitFor(() => {
      expect(appLoads).toBe(2);
      expect(loads).toBe(4);
    });
    await act(() => vi.advanceTimersByTimeAsync(10 * ROTATION_REFRESH_MS));
    expect(loads).toBe(4);
  });

  it("doesn't reload while nothing rotates", async () => {
    await show(healthy);
    await act(() => vi.advanceTimersByTimeAsync(10 * ROTATION_REFRESH_MS));
    expect(loads).toBe(1);
  });

  it("doesn't reload while the tab is hidden", async () => {
    await show(waiting);
    act(() => {
      focusManager.setFocused(false);
    });
    await act(() => vi.advanceTimersByTimeAsync(10 * ROTATION_REFRESH_MS));
    expect(loads).toBe(1);
  });

  it("keeps the page, and an open dialog, when a reload fails, and says so", async () => {
    await show(waiting);
    await userEvent.click(writeNow() as HTMLElement);
    // One the app doesn't retry either, so it's the same failure there.
    server.use(handlers.rotationBindingError(400, "bad_request", "It couldn’t be reloaded."));
    await act(() => vi.advanceTimersByTimeAsync(ROTATION_REFRESH_MS));
    expect(await screen.findByText("It couldn’t be reloaded.")).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();

    // It's over once a reload works.
    now(waiting);
    await poll();
    await waitFor(() => {
      expect(screen.queryByText("It couldn’t be reloaded.")).toBeNull();
    });
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("gives way when a reload says it's gone", async () => {
    await show(waiting);
    server.use(handlers.rotationBindingError(404, "binding_not_found", "There’s no such one."));
    await act(() => vi.advanceTimersByTimeAsync(ROTATION_REFRESH_MS));
    expect(
      await screen.findByRole("heading", { name: "Rotation binding not found" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 1, name: titled(name) })).toBeNull();
    // It's gone for good, so there's nothing to reload.
    now(waiting);
    const before = loads;
    await act(() => vi.advanceTimersByTimeAsync(10 * ROTATION_REFRESH_MS));
    expect(loads).toBe(before);
  });

  it("starts afresh on another binding's page", async () => {
    serve(healthy);
    const { queryClient } = renderApp(path);
    await screen.findByRole("heading", { level: 1, name: titled(name) });
    server.use(handlers.forceRotation(queued));
    await userEvent.click(force() as HTMLElement);
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", { name: "Force rotation" }),
    );
    expect(await screen.findByRole("status")).toHaveTextContent("Rotation queued.");

    // Another, loaded before, which last rotated at another time.
    const other = {
      ...done,
      id: "b1b1b1b1-0000-4000-8000-000000000002",
      keyVaultSecretName: "payroll-export-client-secret",
    };
    queryClient.setQueryData(rotationBindingQuery("contoso", app.id, other.id).queryKey, other);
    now(other);
    act(() => {
      window.history.pushState(null, "", path.replace(healthy.id, other.id));
    });
    await screen.findByRole("heading", { level: 1, name: titled(other.keyVaultSecretName) });
    expect(screen.queryByRole("status")).toBeNull();
    expect(screen.getByRole("main").querySelector("[aria-live=polite]")).toBeEmptyDOMElement();
  });
});

describe("a binding's page, when it needs attention", () => {
  it("says why it's failing", async () => {
    const main = await show({
      ...healthy,
      state: "failing",
      consecutiveFailures: 5,
      failingSince: "2026-11-22T02:00:00Z",
      lastError: "Key Vault returned 403 Forbidden.",
    });
    expect(within(main).getByText("Failing")).toBeInTheDocument();
    expect(main).toHaveTextContent(/Rotation is failing \(5 in a row, since .*\): Key Vault/);
    expect(force()).toBeInTheDocument();
    // It was so when the page loaded, so it isn't read out.
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("says in its header that its last rotation failed, before it's failing", async () => {
    const main = await show({
      ...queued,
      consecutiveFailures: 2,
      lastError: "Key Vault returned 403 Forbidden.",
    });
    expect(within(main).getByText("Active")).toBeInTheDocument();
    expect(within(main).getByText("Last rotation failed", { selector: "span" })).toHaveClass(
      "bg-warning-soft",
    );
    expect(main).toHaveTextContent("Last rotation failed: Key Vault returned 403 Forbidden.");
    now(healthy);
    await poll();
    await waitFor(() => {
      expect(within(main).queryByText(/Last rotation failed/)).toBeNull();
    });
  });

  it("shows what Graph said, word for word, as plain text", async () => {
    const said =
      "Microsoft Graph didn't create the client secret. Lookout tries again. " +
      "Graph said: 400 Request_BadRequest: The limit is <b>2</b> client secrets.";
    const main = await show({ ...queued, consecutiveFailures: 1, lastError: said });
    expect(main).toHaveTextContent(`Last rotation failed: ${said}`);
    expect(main.querySelector("b")).toBeNull();
  });

  const broken: RotationBinding = {
    ...healthy,
    state: "broken",
    brokenAt: "2026-11-23T08:15:00Z",
    // Lookout's mirror no longer has it: that's what Broken means.
    currentClientSecret: { ...currentSecret, clientSecretId: null, displayName: null, hint: null },
  };

  it("says its current client secret is gone from Entra, not that it's yet to expire", async () => {
    const main = await show(broken);
    const row = rows()[0];
    expect(row).toHaveTextContent(
      `Its current client secretKey ID ${currentSecret.keyId}Gone from Entra—`,
    );
    expect(main).not.toHaveTextContent("latest sync");
    expect(row).not.toHaveTextContent(/Expires/);
    expect(row?.querySelector("time")).toBeNull();
    expect(within(row as HTMLElement).queryByText("Current")).toBeNull();
  });

  it("still says so once its app registration is deleted in Entra too", async () => {
    const main = await show(
      { ...broken, state: "paused", pausedAt: "2026-11-24T08:15:00Z" },
      { appRegistration: { ...app, deletedInEntraAt: "2026-11-24T08:14:00Z" } },
    );
    expect(within(main).getByText("Paused")).toBeInTheDocument();
    expect(rows()[0]).toHaveTextContent(
      `Its current client secretKey ID ${currentSecret.keyId}Gone from Entra—`,
    );
    expect(within(rows()[0] as HTMLElement).queryByText("Current")).toBeNull();
  });

  it("says of a client secret Lookout lacks only that it's not in the latest sync", async () => {
    // A current one that a rotation just created, and a superseded one that
    // may have been deleted in Entra: the API says no more of either.
    const lacking = { clientSecretId: null, displayName: null, hint: null };
    await show({
      ...broken,
      state: "active",
      brokenAt: null,
      supersededClientSecrets: [{ ...supersededSecret, ...lacking }],
    });
    const [current, superseded] = rows();
    const title = "A client secret not in Lookout’s latest sync from Entra";
    expect(current).toHaveTextContent(title);
    expect(current).toHaveTextContent(/CurrentExpires in 90 days/);
    expect(superseded).toHaveTextContent(title);
    expect(superseded).not.toHaveTextContent("Works until");
  });

  it("doesn't say so of one that only has no name", async () => {
    await show({ ...healthy, currentClientSecret: { ...currentSecret, displayName: null } });
    expect(rows()[0]).toHaveTextContent(/^Unnamed client secret/);
  });

  it("has one primary action at a time: Write now, while there's one", async () => {
    await show({ ...broken, rotationQueued: true });
    expect(repair()).toHaveAttribute("data-variant", "primary");
    now({ ...broken, rotationQueued: true, rotation: waiting.rotation });
    await poll();
    await waitFor(() => {
      expect(writeNow()).toHaveAttribute("data-variant", "primary");
    });
    expect(repair()).toHaveAttribute("data-variant", "secondary");
    const primaries = () =>
      within(screen.getByRole("main"))
        .getAllByRole("button")
        .filter((b) => b.dataset.variant === "primary");
    expect(primaries()).toEqual([writeNow()]);

    // One that lingers with focus, with nothing left to hurry, isn't.
    writeNow()?.focus();
    now({ ...broken, rotationQueued: true, rotation: asked.rotation });
    await poll();
    await waitFor(() => {
      expect(repair()).toHaveAttribute("data-variant", "primary");
    });
    expect(writeNow()).toHaveFocus();
    expect(primaries()).toEqual([repair()]);
  });

  it("says it's broken, and repairs it by adopting another client secret", async () => {
    const sent: unknown[] = [];
    const main = await show(broken);
    expect(main).toHaveTextContent("its current client secret no longer exists in Entra");
    expect(said("Next rotation")).toHaveTextContent(/^Not scheduled while Broken/);
    expect(repair()).toHaveAttribute("data-variant", "primary");
    server.use(
      handlers.repairRotationBinding(healthy, (r) => {
        void r
          .clone()
          .json()
          .then((b: unknown) => sent.push(b));
        now(healthy);
      }),
    );
    await userEvent.click(repair() as HTMLElement);
    const form = screen.getByRole("form", { name: `Repair ${label}` });
    await userEvent.click(within(form).getByRole("button", { name: "Adopt as current" }));
    expect(await within(main).findByRole("status")).toHaveTextContent(`Repaired ${label}.`);
    expect(sent).toEqual([{ clientSecretId: app.clientSecrets[0]?.id }]);
    expect(repair()).toBeNull();
  });

  it("says when it has no client secret at all", async () => {
    await show({ ...broken, currentClientSecret: null, supersededClientSecrets: [] });
    expect(screen.getByText("No current client secret")).toBeInTheDocument();
    expect(screen.getByText("Repair the binding to give it one.")).toBeInTheDocument();
  });

  it("says it's paused, once, and offers nothing to change", async () => {
    const main = await show(
      { ...healthy, state: "paused", pausedAt: "2026-11-16T11:01:00Z" },
      { appRegistration: { ...app, deletedInEntraAt: "2026-11-16T11:00:00Z" } },
    );
    expect(within(main).getByText("Paused")).toBeInTheDocument();
    expect(main).toHaveTextContent("Restore it in Entra within 30 days");
    expect(main).not.toHaveTextContent("It was deleted in Entra, so Lookout can’t create");
    expect(said("Next rotation")).toHaveTextContent(/^Not scheduled while paused/);
    for (const button of [force(), writeNow(), repair(), edit(), cleanup()]) {
      expect(button).toBeNull();
    }
  });

  it("says why Lookout can't rotate it, and offers nothing to change", async () => {
    const main = await show(healthy, { appRegistration: { ...app, writeAccess: false } });
    expect(main).toHaveTextContent("This Entra tenant’s connection can’t create client secrets");
    expect(force()).toBeNull();
    expect(edit()).toBeNull();
  });

  it("says why its values no longer resolve, and that its vault isn't verified", async () => {
    const main = await show({
      ...healthy,
      effective: null,
      invalidReason: "The Lifetime is over the Entra tenant’s limit.",
      warning: "Lookout hasn't written to this Key Vault secret yet.",
    });
    expect(main).toHaveTextContent("The Lifetime is over the Entra tenant’s limit.");
    expect(main).toHaveTextContent("Lookout hasn't written to this Key Vault secret yet.");
    expect(said("Next rotation")).toHaveTextContent(/^Can’t rotate until its values are fixed$/);
    expect(said("Notifications")).toBeUndefined();
  });
});

describe("the vault on a binding's page", () => {
  const failing: RegisteredVault = {
    ...vault,
    health: "failing",
    failingSince: "2026-11-22T21:40:00Z",
  };

  /** The page's heading, and the line above its title, which names the vault. */
  const heading = () => screen.getByRole("heading", { level: 1 });
  const vaultLine = () => heading().firstElementChild as HTMLElement;

  it("names its vault above its title, in its heading, and links a Registered vault for Organization admins", async () => {
    const main = await show(onVault);
    expect(heading()).toHaveAccessibleName(`Key Vault ${vault.name} ${name}`);
    // The vault first, then the title.
    expect(vaultLine()).toHaveTextContent(/^Key Vault Payments production$/);
    expect(within(vaultLine()).getByRole("link", { name: vault.name })).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/${vault.id}`,
    );
    expect(heading().lastChild?.textContent).toBe(name);
    expect(within(main).getByText(/^Rotation binding on/)).not.toHaveTextContent(/writing to/);
  });

  it("shows an Organization admin that its Registered vault is healthy, beside its URI", async () => {
    const main = await show(onVault);
    const row = said("Vault URI") as HTMLElement;
    expect(await within(row).findByText("Healthy")).toBeInTheDocument();
    expect(row).toHaveTextContent(`${vault.vaultUri} Healthy`);
    expect(within(main).queryByText("Vault failing")).toBeNull();
  });

  it("warns an Organization admin that it's failing", async () => {
    const main = await show(onVault, {}, { vault: failing });
    expect(await within(main).findByText("Vault failing")).toBeInTheDocument();
    expect(main).toHaveTextContent(
      /Lookout’s checks of Payments production have been failing since .*\. Rotations into this vault fail until one passes\./,
    );
    expect(within(said("Vault URI") as HTMLElement).getByText("Failing")).toBeInTheDocument();
    // The binding itself is as it was.
    expect(within(main).getByText("Active")).toBeInTheDocument();
  });

  it("tells a Team owner its name, and nothing of its health", async () => {
    const main = await show(onVault, {}, { role: "member", vault: failing });
    expect(heading()).toHaveAccessibleName(`Key Vault ${vault.name} ${name}`);
    expect(within(main).queryByRole("link", { name: vault.name })).toBeNull();
    expect(said("Vault URI")).toHaveTextContent(
      /^https:\/\/kv-contoso-pay-prod\.vault\.azure\.net\/$/,
    );
    expect(main).not.toHaveTextContent(/failing|healthy/i);
    expect(vaultLoads).toBe(0);
    // On a Registered vault, it names it by that vault.
    expect(edit(`${vault.name} / ${name}`)).toBeInTheDocument();
  });

  it("names an unregistered vault by its host, and says it's one, where the Team has Registered ones", async () => {
    serve(healthy);
    server.use(
      handlers.teamKeyVaults([
        { id: vault.id, name: vault.name, vaultUri: vault.vaultUri, allTeams: true },
      ]),
    );
    renderApp(path);
    await screen.findByRole("heading", { level: 1, name: titled(name) });
    await waitFor(() => {
      expect(heading()).toHaveAccessibleName(
        `Key Vault kv-contoso-pay-prod.vault.azure.net Unregistered vault ${name}`,
      );
    });
    expect(within(vaultLine()).getByText("kv-contoso-pay-prod.vault.azure.net")).toHaveClass(
      "font-mono",
    );
    expect(vaultLoads).toBe(0);
  });

  it("names an unregistered vault by its host alone, where the Team has no Registered vault", async () => {
    await show(healthy);
    expect(heading()).toHaveAccessibleName(`Key Vault kv-contoso-pay-prod.vault.azure.net ${name}`);
    expect(screen.queryByText("Unregistered vault")).toBeNull();
  });
});

describe("deleting a binding", () => {
  const remove = () => screen.queryByRole("button", { name: "Delete Rotation binding…" });
  const dialog = () => screen.getByRole("dialog");
  const term = (t: string) =>
    within(dialog()).queryByText(t, { selector: "dt" })?.nextElementSibling ?? null;
  const confirm = () => within(dialog()).getByRole("button", { name: "Delete Rotation binding" });
  async function open(...args: Parameters<typeof show>) {
    await show(...args);
    const button = remove();
    if (!button) throw new Error("no Delete Rotation binding…");
    await userEvent.click(button);
    return dialog();
  }

  it("is the last action in the header, a red ghost", async () => {
    await show(healthy);
    const button = remove();
    expect(button).toHaveTextContent("Delete Rotation binding…");
    const actions = button?.parentElement;
    expect(actions?.lastElementChild).toBe(button);
    expect([...(actions?.querySelectorAll("button") ?? [])].at(-2)).toBe(edit());
    expect(button?.className).toContain("text-danger");
  });

  it("says what stays, and what goes, then deletes it and goes to its app registration", async () => {
    const d = await open({
      ...healthy,
      extraRecipients: ["oncall@contoso.example", "payroll@contoso.example"],
      note: { ...emptyNote, body: "Read by the payroll job", version: 1 },
    });
    expect(within(d).getByRole("heading")).toHaveTextContent(
      `Delete the Rotation binding ${label}`,
    );
    expect(d).toHaveTextContent(
      "Lookout stops rotating Contoso Payroll API’s client secret into this Key Vault secret. Nothing changes in Entra or Key Vault.",
    );
    expect(term("Current client secret")).toHaveTextContent(
      `It stays in Entra and becomes unmanaged. Nothing replaces it before it expires.Lookout: ${name} 2026-10-01 · expires`,
    );
    expect(term("1 superseded client secret")).toHaveTextContent(
      /^It stays in Entra and becomes unmanaged\. Lookout no longer deletes it when it expires, on .*\.To have Lookout delete it first, cancel and use Clean up\.$/,
    );
    expect(term("Key Vault secret")).toHaveTextContent(
      /^Keeps its value\. Whatever reads it works until .*\.$/,
    );
    expect(term("In Lookout")).toHaveTextContent(
      "The binding’s settings, its Note and its 2 extra addresses are deleted. Its history stays in Activity.",
    );
    expect(d).toHaveTextContent("tick “This vault already holds its value”");
    expect(within(d).queryByRole("status")).toBeNull();

    let deleted = 0;
    server.use(
      handlers.deleteRotationBinding({ leftInEntra: 2, exempt: false }, (_, p) => {
        expect(p.bindingId).toBe(healthy.id);
        deleted++;
      }),
      handlers.appRegistration({
        appRegistration: { ...app, management: "partially_managed", unmanagedClientSecrets: 2 },
        note: emptyNote,
        clientSecretNotes: [],
        canEditNotes: true,
        claimRequests: [],
        bindings: [],
        canManageBindings: true,
        canExempt: false,
        rotationPropagationWaitSeconds: 720,
        canSeeActivity: true,
        pendingTransfer: null,
      }),
    );
    await userEvent.click(confirm());
    await waitFor(() => {
      expect(window.location.pathname).toBe(`/o/contoso/app-registrations/${app.id}`);
    });
    expect(deleted).toBe(1);
    // Its Rotation bindings tab, the first, which has no ?tab=.
    expect(window.location.search).toBe("");
    expect(await screen.findByText(`Deleted the Rotation binding ${label}.`)).toBeInTheDocument();
    expect(screen.getByText("Its 2 client secrets stay in Entra, unmanaged.")).toBeInTheDocument();
    expect(
      await screen.findByRole("heading", { level: 1, name: "Contoso Payroll API" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: `${name}, ${host}` })).toBeNull();
  });

  it("says a binding with no client secret yet leaves nothing", async () => {
    const d = await open({
      ...healthy,
      currentClientSecret: null,
      supersededClientSecrets: [],
      awaitingFirstClientSecret: true,
      lastRotatedAt: null,
    });
    expect(d).toHaveTextContent(
      "Lookout stops trying to create Contoso Payroll API’s client secret for this Key Vault secret.",
    );
    expect(term("Current client secret")).toHaveTextContent(
      "None. Lookout hasn’t recorded one for this binding.",
    );
    expect(term("Key Vault secret")).toHaveTextContent(
      "Keeps whatever it holds. Lookout has no record of writing to it.",
    );
    expect(term("In Lookout")).toHaveTextContent("The binding’s settings are deleted.");
    expect(within(d).queryByText(/superseded/)).toBeNull();
    expect(d).not.toHaveTextContent("To rotate it again later");
    server.use(handlers.deleteRotationBinding());
    await userEvent.click(confirm());
    expect(await screen.findByText("It left nothing in Entra.")).toBeInTheDocument();
  });

  it("doesn't say Lookout never wrote the vault when its first rotation was interrupted", async () => {
    await open({
      ...healthy,
      currentClientSecret: null,
      supersededClientSecrets: [],
      awaitingFirstClientSecret: true,
      interruptedClientSecrets: 1,
      lastRotatedAt: null,
    });
    expect(term("Current client secret")).toHaveTextContent(
      "None. Its first rotation was interrupted before Lookout recorded one.",
    );
    expect(term("Key Vault secret")).toHaveTextContent(
      "Keeps whatever it holds. Lookout has no record of writing to it.",
    );
    expect(term("1 client secret from an interrupted rotation")).toHaveTextContent(
      "The rotation may have written its value to a Key Vault secret.",
    );
  });

  it("says what the server left in its toast, not what the page last loaded", async () => {
    await open(healthy);
    server.use(handlers.deleteRotationBinding({ leftInEntra: 1, exempt: true }));
    await userEvent.click(confirm());
    expect(
      await screen.findByText("Its client secret stays in Entra, exempt."),
    ).toBeInTheDocument();
  });

  it("counts a current client secret a sync missed as in Entra until the binding is Broken", async () => {
    const d = await open(
      {
        ...healthy,
        currentClientSecret: { ...currentSecret, clientSecretId: null },
        supersededClientSecrets: [],
      },
      {
        appRegistration: {
          ...app,
          exemption: {
            reason: "A pipeline",
            expiryWarnings: true,
            setBy: null,
            setAt: "2026-11-01T00:00:00Z",
          },
        },
      },
    );
    expect(term("Current client secret")).toHaveTextContent(/^It stays in Entra\./);
    expect(d).toHaveTextContent(
      "Contoso Payroll API is exempt, so this client secret will be Exempt, not Unmanaged.",
    );
  });

  it("says a Paused binding's client secrets come back exempt under its app registration's exemption", async () => {
    const d = await open(
      { ...healthy, state: "paused", pausedAt: "2026-11-16T11:01:00Z" },
      {
        appRegistration: {
          ...app,
          deletedInEntraAt: "2026-11-16T11:00:00Z",
          exemption: {
            reason: "A pipeline",
            expiryWarnings: true,
            setBy: null,
            setAt: "2026-11-01T00:00:00Z",
          },
        },
      },
    );
    expect(d).toHaveTextContent("If it’s restored, its client secrets come back exempt.");
  });

  it("says Lookout has no record of writing a Key Vault secret it moved to and hasn't written", async () => {
    const d = await open({ ...healthy, keyVaultSecretWritten: false });
    expect(term("Key Vault secret")).toHaveTextContent(
      "Keeps whatever it holds. Lookout has no record of writing to it.",
    );
    expect(d).not.toHaveTextContent("To rotate it again later");
  });

  it("says Lookout has no record of writing a repaired binding's adopted client secret", async () => {
    // Repaired by adopting set-by-hand, which Lookout never wrote, though
    // it wrote the one that's gone.
    const d = await open({
      ...healthy,
      keyVaultSecretWritten: false,
      currentClientSecret: { ...currentSecret, displayName: "set-by-hand" },
    });
    expect(term("Key Vault secret")).toHaveTextContent(
      "Keeps whatever it holds. Lookout has no record of writing to it.",
    );
    expect(term("Key Vault secret")).not.toHaveTextContent("works until");
    expect(d).not.toHaveTextContent("To rotate it again later");
  });

  it("can't say whose value a Key Vault secret holds after an interrupted rotation", async () => {
    // One still in Entra, which has a row of its own, and one a sync proved
    // gone, which doesn't: either may have been written.
    for (const interrupted of [1, 0]) {
      const d = await open({
        ...healthy,
        pendingClientSecrets: 1,
        interruptedClientSecrets: interrupted,
      });
      expect(term("Key Vault secret")).toHaveTextContent(
        "Keeps whatever it holds. A rotation was interrupted, so Lookout can’t say which client secret’s value that is, or whether it still works.",
      );
      expect(term("Key Vault secret")).not.toHaveTextContent("works until");
      expect(d).not.toHaveTextContent("To rotate it again later");
      expect(Boolean(term("1 client secret from an interrupted rotation"))).toBe(interrupted === 1);
      await userEvent.click(within(d).getByRole("button", { name: "Cancel" }));
      cleanupDom();
    }
  });

  it("says a Paused binding's Key Vault secret works only if its app registration is restored", async () => {
    const d = await open(
      { ...healthy, state: "paused", pausedAt: "2026-11-16T11:01:00Z" },
      { appRegistration: { ...app, deletedInEntraAt: "2026-11-16T11:00:00Z" } },
    );
    expect(term("Key Vault secret")).toHaveTextContent(
      "Keeps its value, which works only if Contoso Payroll API is restored in Entra.",
    );
    expect(d).not.toHaveTextContent("To rotate it again later");
  });

  it("names several client secrets an interrupted rotation left", async () => {
    await open({ ...healthy, interruptedClientSecrets: 2, pendingClientSecrets: 2 });
    expect(term("2 client secrets from an interrupted rotation")).toHaveTextContent(
      "They stay in Entra and become unmanaged. A rotation may have written one of their values to a Key Vault secret.",
    );
  });

  it("says a Broken binding's current client secret is gone already", async () => {
    await open({
      ...healthy,
      state: "broken",
      brokenAt: "2026-11-23T08:15:00Z",
      currentClientSecret: {
        ...currentSecret,
        clientSecretId: null,
        displayName: null,
        hint: null,
      },
    });
    expect(term("Current client secret")).toHaveTextContent("Already gone from Entra.");
    expect(term("Key Vault secret")).toHaveTextContent("Keeps its value, which no longer works.");
    // Its client secret can't be chosen for a new binding: it's gone.
    expect(dialog()).not.toHaveTextContent("To rotate it again later");
  });

  it("is there when nothing else is: paused, or where Lookout can't write", async () => {
    const d = await open(
      { ...healthy, state: "paused", pausedAt: "2026-11-16T11:01:00Z" },
      { appRegistration: { ...app, deletedInEntraAt: "2026-11-16T11:00:00Z" } },
    );
    expect(d).toHaveTextContent(
      "Contoso Payroll API was deleted in Entra. If it’s restored, its client secrets come back unmanaged.",
    );
    expect(confirm()).toBeEnabled();
    await userEvent.click(within(d).getByRole("button", { name: "Cancel" }));
    cleanupDom();
    await show(healthy, { appRegistration: { ...app, writeAccess: false } });
    expect(force()).toBeNull();
    expect(edit()).toBeNull();
    expect(remove()).toBeInTheDocument();
  });

  it("names what an interrupted rotation left", async () => {
    await open({ ...healthy, interruptedClientSecrets: 1 });
    expect(term("1 client secret from an interrupted rotation")).toHaveTextContent(
      "It stays in Entra and becomes unmanaged. The rotation may have written its value to a Key Vault secret.",
    );
  });

  it("says an exempt app registration's exemption covers what's left, and warns when it says nothing", async () => {
    const exemption = {
      reason: "A pipeline rotates them",
      expiryWarnings: true,
      setBy: null,
      setAt: "2026-11-01T00:00:00Z",
    };
    const d = await open(healthy, { appRegistration: { ...app, exemption } });
    expect(d).toHaveTextContent(
      "Contoso Payroll API is exempt, so these client secrets will be Exempt, not Unmanaged.",
    );
    expect(d).not.toHaveTextContent("expiry warnings off");
    expect(term("Current client secret")).toHaveTextContent(
      /^It stays in Entra\. Nothing replaces it/,
    );
    await userEvent.click(within(d).getByRole("button", { name: "Cancel" }));
    cleanupDom();
    const off = await open(healthy, {
      appRegistration: { ...app, exemption: { ...exemption, expiryWarnings: false } },
    });
    expect(off).toHaveTextContent(
      "Its exemption turns expiry warnings off, so Lookout won’t say when they’re about to expire.",
    );
  });

  it("can't while a rotation waits to write, and says until when", async () => {
    const d = await open(waiting);
    expect(within(d).getByRole("status")).toHaveTextContent(
      `Lookout is rotating this binding’s client secret, so it can’t be deleted yet. It writes the new one to Key Vault at about ${formatTimeOfDay(writesAt)}. Delete the binding after that.`,
    );
    expect(term("Current client secret")).toBeNull();
    expect(confirm()).toBeDisabled();
  });

  it("shows why the API refused, and stays", async () => {
    const d = await open(healthy);
    const message =
      "Lookout is rotating this Rotation binding's client secret, or cleaning up its superseded ones, right now, so nothing was deleted. Try again once it's done.";
    server.use(handlers.deleteRotationBindingError(409, "rotation_in_progress", message));
    await userEvent.click(confirm());
    expect(await within(d).findByText(message)).toBeInTheDocument();
    expect(window.location.pathname).toBe(path);
  });
});

describe("a binding's page, for someone who can't manage it", () => {
  it("shows everything the app registration does, and offers nothing to change", async () => {
    const main = await show(
      waiting,
      { canManageBindings: false, canEditNotes: false, canSeeActivity: false },
      { role: "member" },
    );
    expect(said("Status")).toHaveTextContent(/Writes it to Key Vault at about/);
    expect(rows()).toHaveLength(2);
    expect(within(main).queryByRole("button")).toBeNull();
  });
});

describe("a binding's page that can't be shown", () => {
  it("says it's loading", async () => {
    serve(healthy);
    server.use(handlers.rotationBindingPending());
    renderApp(path);
    expect(await screen.findByText("Loading the Rotation binding…")).toBeInTheDocument();
  });

  it("says when there's no such binding", async () => {
    serve(healthy);
    server.use(
      handlers.rotationBindingError(404, "binding_not_found", "This app registration has none."),
    );
    renderApp(path);
    expect(
      await screen.findByRole("heading", { name: "Rotation binding not found" }),
    ).toBeInTheDocument();
    expect(screen.getByText("This app registration has none.")).toBeInTheDocument();
    // The breadcrumb still leads back.
    expect(
      within(screen.getByRole("navigation", { name: "Breadcrumb" })).getByRole("link", {
        name: "App registrations",
      }),
    ).toBeInTheDocument();
  });

  it.each([
    ["the binding", () => handlers.rotationBindingError(400, "bad_request", "Not an ID.")],
    ["its app registration", () => handlers.appRegistrationError(400, "bad_request", "Not an ID.")],
  ])("says when %s can't be loaded", async (_, fails) => {
    serve(healthy);
    server.use(fails());
    renderApp(path);
    expect(
      await screen.findByRole("heading", { name: "Couldn’t load the Rotation binding" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Not an ID.")).toBeInTheDocument();
  });
});
