import { focusManager } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { AppRegistration, AppRegistrationDetail, RotationBinding } from "../../api/client";
import { ROTATION_REFRESH_MS, formatTimeOfDay } from "../../rotation";
import { builtinDefaults } from "../../rotationPolicy";
import { contoso, handlers, organizationSources, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const name = "payments-api-secret";
// Its name where its vault isn't in view, as in an accessible name or what
// a screen reader hears: its vault's host first, as it's unregistered.
const label = `contoso-payments.vault.azure.net / ${name}`;
const app: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "Payments API",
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
  clientSecrets: [],
  certificates: [],
};
const emptyNote = { body: "", version: 0, updatedAt: null, updatedBy: null };
const inDays = (n: number) => new Date(Date.now() + n * 24 * 60 * 60_000).toISOString();
const idle: RotationBinding = {
  id: "b1b1b1b1-0000-4000-8000-000000000001",
  appRegistrationId: app.id,
  registeredVault: null,
  vaultUri: "https://contoso-payments.vault.azure.net/",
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
  lastRotatedAt: "2026-05-26T09:04:00Z",
  rotationQueued: false,
  rotation: null,
  currentClientSecret: {
    keyId: "7f7f7f7f-0000-4000-8000-000000000001",
    clientSecretId: null,
    displayName: "Lookout: payments-api-secret 2026-05-26",
    hint: "b2f",
    endAt: inDays(8),
    cleanupAt: null,
    addedAt: "2026-05-26T09:04:00Z",
    supersededAt: null,
    cleanupQueued: false,
    cleanupError: null,
    interruptedRotation: false,
  },
  awaitingFirstClientSecret: false,
  interruptedClientSecrets: 0,
  pendingClientSecrets: 0,
  keyVaultSecretWritten: true,
  supersededClientSecrets: [
    {
      keyId: "6d6d6d6d-0000-4000-8000-000000000001",
      clientSecretId: "5c5c5c5c-0000-4000-8000-000000000001",
      displayName: "payments-prod",
      hint: "abc",
      endAt: inDays(8),
      cleanupAt: inDays(8),
      addedAt: "2026-05-16T09:59:00Z",
      supersededAt: "2026-05-26T09:04:00Z",
      cleanupQueued: false,
      cleanupError: null,
      interruptedRotation: false,
    },
  ],
  note: emptyNote,
  warning: null,
  createdAt: "2026-05-16T09:59:00Z",
  updatedAt: "2026-05-26T09:04:00Z",
};
const queued: RotationBinding = { ...idle, rotationQueued: true };
const createdAt = "2026-11-24T14:02:00Z";
const writesAt = "2026-11-24T14:12:00Z";
const askedAt = "2026-11-24T14:05:00Z";
const rotation = { startedAt: "2026-11-24T14:01:59Z", createdAt, writesAt, writeNow: null };
const waiting: RotationBinding = { ...queued, rotation };
const asked: RotationBinding = {
  ...waiting,
  rotation: {
    ...rotation,
    writeNow: {
      at: askedAt,
      by: { id: "a1a1a1a1-0000-4000-8000-000000000001", displayName: "Alex Chen" },
    },
  },
};
const done: RotationBinding = { ...idle, lastRotatedAt: "2026-11-24T14:12:02Z" };

/** How often the page has loaded the app registration, or the binding. */
let loads = 0;

/** What the API says of the app registration, and its binding, from now on. */
function now(b: RotationBinding, over: Partial<AppRegistrationDetail> = {}) {
  server.use(
    handlers.rotationBinding(b, () => {
      loads++;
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
        rotationPropagationWaitSeconds: 600,
        canSeeActivity: false,
        pendingTransfer: null,
        ...over,
      },
      () => {
        loads++;
      },
    ),
  );
}

function serve(b: RotationBinding, over: Partial<AppRegistrationDetail> = {}) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.teams({ teams: [] }),
    ...handlers.requests(),
    handlers.orgDefaults(builtinDefaults()),
    handlers.teamRotationDefaults(),
    handlers.teamKeyVaults([]),
  );
  now(b, over);
}

/** Shows the app registration's page, and returns the binding's row. */
async function show(b: RotationBinding, over: Partial<AppRegistrationDetail> = {}) {
  serve(b, over);
  renderApp(`/o/contoso/app-registrations/${app.id}`);
  // Its link is named by the Key Vault secret's name, then its vault.
  const row = (
    await screen.findByRole("link", { name: (accessible) => accessible.startsWith(`${name}, `) })
  ).closest("tr");
  if (!row) throw new Error("no row for the binding");
  return row;
}

/** Shows the binding's own page, and returns its main column and rail. */
async function showPage(b: RotationBinding, over: Partial<AppRegistrationDetail> = {}) {
  serve(b, over);
  renderApp(`/o/contoso/app-registrations/${app.id}/bindings/${b.id}`);
  // Its title is the Key Vault secret's name, under the line naming its vault.
  await screen.findByRole("heading", { level: 1, name: (h) => h.endsWith(` ${name}`) });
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

/** What the binding's page says beside a term. */
function said(card: HTMLElement, term: string) {
  return within(card).getByText(term, { selector: "dt" }).nextElementSibling;
}

const force = (main: HTMLElement) =>
  within(main).queryByRole("button", { name: `Force rotation of ${label}` });
const rotating = (main: HTMLElement) =>
  within(main).queryByRole("button", { name: `Rotating ${label}` });
const writeNow = (el: HTMLElement) =>
  within(el).queryByRole("button", { name: `Write now to ${label}` });
/** The button of a row's menu. It may be behind a dialog. */
const more = (row: HTMLElement) =>
  within(row).queryByRole("button", { name: `More actions for ${label}`, hidden: true });
const announced = () =>
  screen.getByRole("main", { hidden: true }).querySelector("[aria-live=polite]")?.textContent;
/** What the app registration's page says an action did. */
const actionDone = () =>
  screen
    .queryAllByRole("status")
    .map((s) => s.textContent)
    .find((text) => text.startsWith(`${label}: `));

/** Chooses from the row's menu. */
async function choose(row: HTMLElement, item: string) {
  await userEvent.click(more(row) as HTMLElement);
  await userEvent.click(screen.getByRole("menuitem", { name: item }));
}

beforeEach(() => {
  loads = 0;
  // Only what polls: the rest of the page keeps real time.
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
});
afterEach(() => {
  vi.useRealTimers();
  focusManager.setFocused(undefined);
});

describe("a binding's rotation in progress, on its page", () => {
  it("says when it writes to Key Vault, and that it's rotating", async () => {
    const main = await showPage(waiting);
    expect(within(main).getByText("Rotating", { selector: "span" })).toBeInTheDocument();
    expect(within(main).queryByText("Rotation queued")).not.toBeInTheDocument();
    const row = said(main, "Status");
    expect(row).toHaveTextContent(
      `Writes it to Key Vault at about ${formatTimeOfDay(writesAt)}, once Entra has had time to accept it everywhere.`,
    );
    expect(row).toHaveTextContent(/^Created the new client secret at /);
    expect(row?.querySelector("time")).toHaveAttribute("datetime", createdAt);
    expect(said(main, "Next rotation")).toHaveTextContent(/^—/);
    expect(said(main, "Last rotated")?.querySelector("time")).toBeInTheDocument();
    expect(force(main)).not.toBeInTheDocument();
    // Focusable, so focus isn't lost as it starts, and does nothing.
    expect(rotating(main)).toHaveAttribute("aria-disabled", "true");
    expect(rotating(main)).toBeEnabled();
    await userEvent.click(rotating(main) as HTMLElement);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(writeNow(main)).toBeInTheDocument();
  });

  it.each([
    [
      "it hasn't created the client secret yet",
      { ...queued, rotation: { ...rotation, createdAt: null, writesAt: null } },
      /^Started at .*\. Creating the new client secret\.This page updates itself\.$/,
    ],
    [
      "someone asked to write now",
      asked,
      new RegExp(
        `^Created the new client secret at .*\\. Writing it to Key Vault now, as Alex Chen asked at ${formatTimeOfDay(askedAt)}\\.This page updates itself\\.$`,
      ),
    ],
    [
      "someone whose Account is gone asked to write now",
      {
        ...waiting,
        rotation: { ...rotation, writesAt: null, writeNow: { at: askedAt, by: null } },
      },
      /Writing it to Key Vault now, as someone asked at /,
    ],
    [
      "the wait is over",
      { ...waiting, rotation: { ...rotation, writesAt: null } },
      /^Created the new client secret at .*\. Writing it to Key Vault now\.This page updates itself\.$/,
    ],
    [
      "the current client secret expires too soon",
      {
        ...waiting,
        rotation: { ...rotation, createdAt: new Date().toISOString(), writesAt: null },
        currentClientSecret: idle.currentClientSecret && {
          ...idle.currentClientSecret,
          endAt: new Date(Date.now() + 5 * 60_000).toISOString(),
        },
      },
      /^Writing the new client secret to Key Vault now: the current one expires in 5 min, so waiting would be worse\.This page updates itself\.$/,
    ],
    [
      "the binding is broken",
      { ...waiting, state: "broken" as const, rotation: { ...rotation, writesAt: null } },
      /the current one is gone from Entra, so waiting would be worse\.This page updates itself\.$/,
    ],
  ])("says so when %s", async (_, b, text) => {
    const main = await showPage(b);
    expect(said(main, "Status")).toHaveTextContent(text);
    expect(writeNow(main)).not.toBeInTheDocument();
  });

  it("offers nothing to those who can't manage the binding", async () => {
    const main = await showPage(waiting, { canManageBindings: false });
    expect(said(main, "Status")).toHaveTextContent(/Writes it to Key Vault at about/);
    expect(writeNow(main)).not.toBeInTheDocument();
    expect(rotating(main)).not.toBeInTheDocument();
  });
});

describe("a binding's rotation in progress, on its row", () => {
  it("says when it writes to Key Vault, and that it's rotating", async () => {
    const row = await show(waiting);
    expect(within(row).getByText("Rotating", { selector: "span" })).toBeInTheDocument();
    expect(within(row).queryByText("Rotation queued")).not.toBeInTheDocument();
    expect(row).toHaveTextContent(`Writes to Key Vault at about ${formatTimeOfDay(writesAt)}`);
    expect(writeNow(row)).toBeInTheDocument();
    // Its menu says so too, and offers no other.
    await userEvent.click(more(row) as HTMLElement);
    const items = screen.getAllByRole("menuitem");
    expect(items.map((i) => i.textContent)).toEqual(["Open", "Rotating…", "Edit…"]);
    expect(items[1]).toHaveAttribute("aria-disabled", "true");
  });

  it.each([
    [
      "it hasn't created the client secret yet",
      { ...queued, rotation: { ...rotation, createdAt: null, writesAt: null } },
      "Creating the new client secret",
    ],
    ["someone asked to write now", asked, "Writing to Key Vault now"],
    [
      "the wait is over",
      { ...waiting, rotation: { ...rotation, writesAt: null } },
      "Writing to Key Vault now",
    ],
    [
      "the binding is broken",
      { ...waiting, state: "broken" as const, rotation: { ...rotation, writesAt: null } },
      "Writing to Key Vault now",
    ],
  ])("says so, with no Write now, when %s", async (_, b, text) => {
    const row = await show(b);
    expect(row).toHaveTextContent(text);
    expect(writeNow(row)).not.toBeInTheDocument();
  });

  it("offers nothing to those who can't manage the binding", async () => {
    const row = await show(waiting, { canManageBindings: false });
    expect(row).toHaveTextContent(/Writes to Key Vault at about/);
    expect(writeNow(row)).not.toBeInTheDocument();
    expect(more(row)).not.toBeInTheDocument();
  });
});

describe("the self-updating table", () => {
  it("follows a rotation to its end, and then stops reloading", async () => {
    const row = await show(queued);
    expect(within(row).getByText("Rotation queued")).toBeInTheDocument();
    // Nothing has changed yet, so nothing's announced.
    expect(announced()).toBe("");

    now(waiting);
    await poll();
    await within(row).findByText("Rotating", { selector: "span" });
    expect(announced()).toBe(
      `${label}: Created the new client secret. Writes it to Key Vault at about ${formatTimeOfDay(writesAt)}.`,
    );

    // Nothing new is nothing to announce again.
    const before = announced();
    await poll();
    expect(announced()).toBe(before);

    now(asked);
    await poll();
    await waitFor(() => {
      expect(announced()).toBe(`${label}: Writing the new client secret to Key Vault now.`);
    });

    now(done);
    await poll();
    await waitFor(() => {
      expect(announced()).toBe(`${label}: Rotated.`);
    });
    expect(row).not.toHaveTextContent(/Rotating|Key Vault/);
    await userEvent.click(more(row) as HTMLElement);
    expect(screen.getByRole("menuitem", { name: "Force rotation…" })).not.toHaveAttribute(
      "aria-disabled",
    );

    // It loads once more, for the rest of the page, and no more.
    await waitFor(() => {
      expect(loads).toBe(6);
    });
    await act(() => vi.advanceTimersByTimeAsync(10 * ROTATION_REFRESH_MS));
    expect(loads).toBe(6);
  });

  it("says when the rotation failed", async () => {
    await show(waiting);
    now({ ...queued, consecutiveFailures: 1, lastError: "Lookout couldn't write it." });
    await poll();
    await waitFor(() => {
      expect(announced()).toBe(`${label}: Rotation failed. Lookout couldn't write it.`);
    });
  });

  it("says what Graph said when the rotation failed", async () => {
    const said =
      "Microsoft Graph didn't create the client secret. Lookout tries again. Graph said: 400 Request_BadRequest: Too many.";
    await show(waiting);
    now({ ...queued, consecutiveFailures: 1, lastError: said });
    await poll();
    await waitFor(() => {
      expect(announced()).toBe(`${label}: Rotation failed. ${said}`);
    });
  });

  it.each([
    ["nothing rotates", idle],
    [
      "the queued rotation can't run, as the binding is paused",
      { ...queued, state: "paused" as const },
    ],
  ])("doesn't reload while %s", async (_, b) => {
    await show(b);
    await act(() => vi.advanceTimersByTimeAsync(10 * ROTATION_REFRESH_MS));
    expect(loads).toBe(1);
  });

  it("doesn't reload while the tab is hidden, and does once it's back", async () => {
    await show(waiting);
    act(() => {
      focusManager.setFocused(false);
    });
    await act(() => vi.advanceTimersByTimeAsync(10 * ROTATION_REFRESH_MS));
    expect(loads).toBe(1);
    act(() => {
      focusManager.setFocused(true);
    });
    await poll();
  });

  it("keeps the page, and an open dialog, when a reload fails, and says so", async () => {
    const row = await show(waiting);
    await userEvent.click(writeNow(row) as HTMLElement);
    // Not one that's retried first, which takes seconds.
    server.use(handlers.appRegistrationError(400, "bad_request", "It couldn’t be reloaded."));
    await act(() => vi.advanceTimersByTimeAsync(ROTATION_REFRESH_MS));
    expect(await screen.findByText("It couldn’t be reloaded.")).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(row).toBeInTheDocument();

    // It's over once a reload works.
    now(waiting);
    await poll();
    await waitFor(() => {
      expect(screen.queryByText("It couldn’t be reloaded.")).not.toBeInTheDocument();
    });
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("gives way when a reload says the app registration is gone", async () => {
    const row = await show(waiting);
    server.use(
      handlers.appRegistrationError(404, "app_registration_not_found", "There’s no such one."),
    );
    await act(() => vi.advanceTimersByTimeAsync(ROTATION_REFRESH_MS));
    expect(
      await screen.findByRole("heading", { name: "App registration not found" }),
    ).toBeInTheDocument();
    expect(row).not.toBeInTheDocument();
  });

  it("says a cleanup waits for the rotation in progress, on the binding's page", async () => {
    const main = await showPage(waiting);
    server.use(handlers.forceCleanup(waiting));
    await userEvent.click(within(main).getByRole("button", { name: "Clean up payments-prod" }));
    await userEvent.type(screen.getByLabelText("App registration name"), "Payments API");
    await userEvent.click(screen.getByRole("button", { name: "Delete from Entra" }));
    expect(await within(main).findByRole("status")).toHaveTextContent(
      /^Cleanup queued\. Lookout deletes payments-prod from Entra once the rotation in progress is done; reload to see it\.$/,
    );
  });

  it("keeps what's typed in another dialog of the page as a rotation starts and ends", async () => {
    const main = await showPage(queued);
    await userEvent.click(within(main).getByRole("button", { name: "Clean up payments-prod" }));
    const typed = screen.getByLabelText("App registration name");
    await userEvent.type(typed, "Payments A");
    for (const next of [waiting, asked, done]) {
      now(next);
      await poll();
      await waitFor(() => {
        expect(main.querySelector("dl")?.textContent.includes("Status")).toBe(next !== done);
      });
      expect(typed).toBeInTheDocument();
      expect(typed).toHaveValue("Payments A");
      expect(typed).toHaveFocus();
    }
  });

  it("keeps what's typed in a row's dialog as a rotation starts and ends", async () => {
    const row = await show(queued);
    await choose(row, "Edit…");
    const typed = await screen.findByLabelText("Extra addresses");
    await userEvent.type(typed, "oncall@contoso.ex");
    for (const next of [waiting, asked, done]) {
      now(next);
      await poll();
      await waitFor(() => {
        expect(row.textContent.includes("Rotating")).toBe(next !== done);
      });
      expect(typed).toBeInTheDocument();
      expect(typed).toHaveValue("oncall@contoso.ex");
      expect(typed).toHaveFocus();
    }
    // It gives focus back to the menu it opened from.
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(more(row)).toHaveFocus();
    });
  });

  it("keeps a row's menu open, and its focus, as a rotation starts and ends", async () => {
    const row = await show({ ...queued, state: "broken" });
    await userEvent.click(more(row) as HTMLElement);
    const items = () => screen.getAllByRole("menuitem").map((i) => i.textContent);
    expect(items()).toEqual(["Open", "Repair…", "Force rotation…", "Edit…"]);
    await userEvent.keyboard("{ArrowDown}{ArrowDown}");
    const repair = screen.getByRole("menuitem", { name: "Repair…" });
    await waitFor(() => {
      expect(repair).toHaveFocus();
    });
    now(waiting);
    await poll();
    await waitFor(() => {
      expect(writeNow(row)).toBeInTheDocument();
    });
    expect(items()).toEqual(["Open", "Repair…", "Rotating…", "Edit…"]);
    // There's nothing to repair now.
    expect(repair).toHaveAttribute("aria-disabled", "true");
    expect(repair).toHaveFocus();
    now(done);
    await poll();
    await waitFor(() => {
      expect(writeNow(row)).not.toBeInTheDocument();
    });
    expect(repair).toHaveFocus();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => {
      expect(more(row)).toHaveFocus();
    });
  });

  it("keeps the Repair dialog open once a reload says the binding isn't broken", async () => {
    const row = await show({ ...queued, state: "broken" });
    await choose(row, "Repair…");
    const dialog = screen.getByRole("dialog", { name: `Repair the Rotation binding ${label}` });
    now(waiting);
    await poll();
    await waitFor(() => {
      expect(row).toHaveTextContent(/Active/);
    });
    expect(dialog).toBeInTheDocument();
  });

  it("keeps focus on the rotation button as a rotation starts and ends, on the binding's page", async () => {
    const main = await showPage(queued);
    const button = force(main) as HTMLElement;
    button.focus();
    now(waiting);
    await poll();
    await waitFor(() => {
      expect(rotating(main)).toBe(button);
    });
    expect(button).toHaveFocus();
    now(done);
    await poll();
    await waitFor(() => {
      expect(force(main)).toBe(button);
    });
    expect(button).toHaveFocus();
  });

  it("keeps focus on a row's menu button as a rotation starts and ends", async () => {
    const row = await show(queued);
    const button = more(row) as HTMLElement;
    button.focus();
    now(waiting);
    await poll();
    await waitFor(() => {
      expect(writeNow(row)).toBeInTheDocument();
    });
    expect(button).toHaveFocus();
    now(done);
    await poll();
    await waitFor(() => {
      expect(writeNow(row)).not.toBeInTheDocument();
    });
    expect(more(row)).toBe(button);
    expect(button).toHaveFocus();
  });

  it("keeps Write now while it has focus, once there's nothing to hurry", async () => {
    const row = await show(waiting);
    const button = writeNow(row) as HTMLElement;
    button.focus();
    now(done);
    await poll();
    await waitFor(() => {
      expect(row).not.toHaveTextContent("Rotating");
    });
    expect(button).toHaveFocus();
    expect(button).toHaveAttribute("aria-disabled", "true");
    await userEvent.click(button);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    act(() => {
      button.blur();
    });
    expect(writeNow(row)).not.toBeInTheDocument();
  });

  it("says what's new whichever tab is open, and whichever rows are shown", async () => {
    await show(waiting);
    await userEvent.click(screen.getByRole("tab", { name: /^Client secrets/ }));
    now(done);
    await poll();
    await waitFor(() => {
      expect(announced()).toBe(`${label}: Rotated.`);
    });
    const live = screen.getByRole("main").querySelector("[aria-live=polite]");
    expect(live?.closest("[role=tabpanel], [hidden]")).toBeNull();
  });
});

describe("Write now", () => {
  it("asks first, then asks Lookout, and leaves focus on its menu", async () => {
    const sent: string[] = [];
    const row = await show(waiting);
    server.use(
      handlers.writeRotationNow(asked, (_, p) => {
        sent.push(p.bindingId ?? "");
        now(asked);
      }),
    );
    await userEvent.click(writeNow(row) as HTMLElement);
    const dialog = screen.getByRole("dialog", {
      name: "Write the new client secret to Key Vault now?",
    });
    expect(dialog).toHaveTextContent(
      `Lookout is waiting until about ${formatTimeOfDay(writesAt)}, so that Entra accepts the new client secret everywhere, before it writes it to Key Vault. Writing it now skips the rest of that delay. Entra may refuse the new client secret for some sign-ins during that time. Applications that still have the current client secret keep working.`,
    );
    expect(sent).toEqual([]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Write now" }));
    await waitFor(() => {
      expect(actionDone()).toBe(
        `${label}: Writing now. Lookout writes it to Key Vault within a few seconds.`,
      );
    });
    expect(sent).toEqual([waiting.id]);
    expect(dialog).not.toBeInTheDocument();
    expect(row).toHaveTextContent("Writing to Key Vault now");
    expect(writeNow(row)).not.toBeInTheDocument();
    await waitFor(() => {
      expect(more(row)).toHaveFocus();
    });

    // What it said is over once the rotation is.
    now(done);
    await poll();
    await waitFor(() => {
      expect(actionDone()).toBeUndefined();
    });
  });

  it("says when there's nothing left to hurry, and stays open through reloads", async () => {
    const row = await show(waiting);
    await userEvent.click(writeNow(row) as HTMLElement);
    const dialog = screen.getByRole("dialog");
    now(done);
    await poll();
    await waitFor(() => {
      expect(row).not.toHaveTextContent("Rotating");
    });
    expect(dialog).toBeInTheDocument();
    // It still says when it was to be written.
    expect(dialog).toHaveTextContent(`until about ${formatTimeOfDay(writesAt)}`);
    server.use(
      handlers.writeRotationNowError(
        409,
        "not_waiting",
        "This rotation isn't waiting any more: it's writing the client secret now, or isn't running.",
      ),
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Write now" }));
    expect(await within(dialog).findByText(/isn't waiting any more/)).toHaveTextContent(
      "This rotation isn't waiting any more: it's writing the client secret now, or isn't running.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(dialog).not.toBeInTheDocument();
    expect(writeNow(row)).not.toBeInTheDocument();
    await waitFor(() => {
      expect(more(row)).toHaveFocus();
    });
  });
});

describe("forcing a rotation", () => {
  /** Forces a rotation, first choosing to write at once, and returns what was sent. */
  async function forceIt(row: HTMLElement, atOnce: boolean) {
    const sent: string[] = [];
    server.use(
      handlers.forceRotation(queued, (r) => {
        void r.text().then((body) => sent.push(body));
        now(queued);
      }),
    );
    await choose(row, "Force rotation…");
    const dialog = screen.getByRole("dialog");
    if (atOnce) {
      await userEvent.click(
        within(dialog).getByRole("checkbox", {
          name: "Write to Key Vault immediately",
          description:
            "Skips the 10-minute delay before writing to Key Vault. Entra may refuse the new client secret for some sign-ins during that time. Applications that still have the current client secret keep working.",
        }),
      );
    }
    await userEvent.click(within(dialog).getByRole("button", { name: "Force rotation" }));
    await waitFor(() => {
      expect(actionDone()).toBeDefined();
    });
    // Focus goes back to the menu it was chosen from.
    await waitFor(() => {
      expect(more(row)).toHaveFocus();
    });
    expect(sent).toHaveLength(1);
    return sent[0];
  }

  it("waits for Entra, and says so", async () => {
    const row = await show(idle);
    expect(await forceIt(row, false)).toBe("");
    expect(actionDone()).toMatch(
      /^contoso-payments\.vault\.azure\.net \/ payments-api-secret: Rotation queued\. Lookout creates the client secret, waits about 10 minutes for Entra to accept it everywhere, then writes it to Key Vault\.$/,
    );
  });

  it("writes at once if that's what was chosen, for that rotation only", async () => {
    const row = await show(idle);
    expect(JSON.parse((await forceIt(row, true)) ?? "")).toEqual({ writeNow: true });
    expect(actionDone()).toMatch(
      /^contoso-payments\.vault\.azure\.net \/ payments-api-secret: Rotation queued\. Lookout creates the client secret and writes it to Key Vault immediately\.$/,
    );
    now(done);
    await poll();
    await waitFor(() => {
      expect(within(row).queryByText("Rotation queued")).not.toBeInTheDocument();
    });
    await choose(row, "Force rotation…");
    expect(screen.getByRole("checkbox")).not.toBeChecked();
  });

  it("doesn't speak of a wait that's off, or that the binding wouldn't have", async () => {
    const row = await show(idle, { rotationPropagationWaitSeconds: 0 });
    await choose(row, "Force rotation…");
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    server.use(handlers.forceRotation(queued));
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", { name: "Force rotation" }),
    );
    await waitFor(() => {
      expect(actionDone()).toMatch(/immediately\.$/);
    });
  });

  it.each([
    [60, "1-minute"],
    [30, "30-second"],
    [90, "90-second"],
  ])("says a wait of %i seconds as it is", async (seconds, delay) => {
    const row = await show(idle, { rotationPropagationWaitSeconds: seconds });
    await choose(row, "Force rotation…");
    expect(screen.getByRole("checkbox")).toHaveAccessibleDescription(
      new RegExp(`^Skips the ${delay} delay before writing to Key Vault\\.`),
    );
  });
});
