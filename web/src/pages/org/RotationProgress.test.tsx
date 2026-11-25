import { focusManager } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { AppRegistration, AppRegistrationDetail, RotationBinding } from "../../api/client";
import { ROTATION_REFRESH_MS, formatTimeOfDay } from "../../rotation";
import { builtinDefaults } from "../../rotationPolicy";
import { contoso, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const name = "payments-api-secret";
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
  deletedInEntraAt: null,
  lastSyncedAt: "2026-11-15T12:00:00Z",
  refreshedAt: null,
  clientSecretCount: 1,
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
  },
  invalidReason: null,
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
    addedAt: "2026-05-26T09:04:00Z",
    supersededAt: null,
    cleanupQueued: false,
    cleanupError: null,
  },
  supersededClientSecrets: [
    {
      keyId: "6d6d6d6d-0000-4000-8000-000000000001",
      clientSecretId: "5c5c5c5c-0000-4000-8000-000000000001",
      displayName: "payments-prod",
      hint: "abc",
      endAt: inDays(8),
      addedAt: "2026-05-16T09:59:00Z",
      supersededAt: "2026-05-26T09:04:00Z",
      cleanupQueued: false,
      cleanupError: null,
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

/** How often the page has loaded the app registration. */
let loads = 0;

/** What the API says of the app registration from now on. */
function now(b: RotationBinding, over: Partial<AppRegistrationDetail> = {}) {
  server.use(
    handlers.appRegistration(
      {
        appRegistration: app,
        note: emptyNote,
        clientSecretNotes: [],
        canEditNotes: true,
        claimRequests: [],
        bindings: [b],
        appRegistrationDefault: {
          vaultUri: null,
          overrides: {},
          extraRecipients: [],
          updatedAt: null,
        },
        canManageBindings: true,
        rotationPropagationWaitSeconds: 600,
        canSeeActivity: false,
        ...over,
      },
      () => {
        loads++;
      },
    ),
  );
}

async function show(b: RotationBinding, over: Partial<AppRegistrationDetail> = {}) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.teams({ teams: [] }),
    handlers.claimRequests([]),
    handlers.orgDefaults(builtinDefaults()),
    handlers.teamKeyVaults([]),
  );
  now(b, over);
  renderApp(`/o/contoso/app-registrations/${app.id}`);
  return screen.findByRole("listitem", { name: `Rotation binding ${name}` });
}

/** Lets one poll's time pass, for the page to load what the API says now. */
async function poll() {
  const before = loads;
  await act(() => vi.advanceTimersByTimeAsync(ROTATION_REFRESH_MS));
  await waitFor(() => {
    expect(loads).toBeGreaterThan(before);
  });
}

/** What the card says beside a term. */
function said(card: HTMLElement, term: string) {
  return within(card).getByText(term, { selector: "dt" }).nextElementSibling;
}

const force = (card: HTMLElement) =>
  within(card).queryByRole("button", { name: `Force rotation of ${name}` });
const rotating = (card: HTMLElement) =>
  within(card).queryByRole("button", { name: `Rotating ${name}` });
const writeNow = (card: HTMLElement) =>
  within(card).queryByRole("button", { name: `Write ${name} to Key Vault now` });
const announced = (card: HTMLElement) => card.querySelector("[aria-live=polite]")?.textContent;

beforeEach(() => {
  loads = 0;
  // Only what polls: the rest of the page keeps real time.
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
});
afterEach(() => {
  vi.useRealTimers();
  focusManager.setFocused(undefined);
});

describe("a binding's rotation in progress", () => {
  it("says when it writes to Key Vault, and that it's rotating", async () => {
    const card = await show(waiting);
    expect(within(card).getByText("Rotating", { selector: "span" })).toBeInTheDocument();
    expect(within(card).queryByText("Rotation queued")).not.toBeInTheDocument();
    const row = said(card, "Rotation");
    expect(row).toHaveTextContent(
      `Writes it to Key Vault at about ${formatTimeOfDay(writesAt)}, once Entra has had time to accept it everywhere.`,
    );
    expect(row).toHaveTextContent(/^Created the new client secret at /);
    expect(row?.querySelector("time")).toHaveAttribute("datetime", createdAt);
    expect(said(card, "Schedule")).toHaveTextContent(/^Next — · last/);
    expect(force(card)).not.toBeInTheDocument();
    // Focusable, so focus isn't lost as it starts, and does nothing.
    expect(rotating(card)).toHaveAttribute("aria-disabled", "true");
    expect(rotating(card)).toBeEnabled();
    await userEvent.click(rotating(card) as HTMLElement);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(writeNow(card)).toBeInTheDocument();
  });

  it.each([
    [
      "it hasn't created the client secret yet",
      { ...queued, rotation: { ...rotation, createdAt: null, writesAt: null } },
      /^Started at .*\. Creating the new client secret\.$/,
    ],
    [
      "someone asked to write now",
      asked,
      new RegExp(
        `^Created the new client secret at .*\\. Writing it to Key Vault now, as Alex Chen asked at ${formatTimeOfDay(askedAt)}\\.$`,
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
      /^Created the new client secret at .*\. Writing it to Key Vault now\.$/,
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
      /^Writing the new client secret to Key Vault now: the current one expires in 5 min, so waiting would be worse\.$/,
    ],
    [
      "the binding is broken",
      { ...waiting, state: "broken" as const, rotation: { ...rotation, writesAt: null } },
      /the current one is gone from Entra, so waiting would be worse\.$/,
    ],
  ])("says so when %s", async (_, b, text) => {
    const card = await show(b);
    expect(said(card, "Rotation")).toHaveTextContent(text);
    expect(writeNow(card)).not.toBeInTheDocument();
  });

  it("offers nothing to those who can't manage the binding", async () => {
    const card = await show(waiting, { canManageBindings: false });
    expect(said(card, "Rotation")).toHaveTextContent(/Writes it to Key Vault at about/);
    expect(writeNow(card)).not.toBeInTheDocument();
    expect(rotating(card)).not.toBeInTheDocument();
  });
});

describe("the self-updating card", () => {
  it("follows a rotation to its end, and then stops reloading", async () => {
    const card = await show(queued);
    expect(within(card).getByText("Rotation queued")).toBeInTheDocument();
    // Nothing has changed yet, so nothing's announced.
    expect(announced(card)).toBe("");

    now(waiting);
    await poll();
    await within(card).findByText("Rotating", { selector: "span" });
    expect(announced(card)).toBe(
      `${name}: Created the new client secret. Writes it to Key Vault at about ${formatTimeOfDay(writesAt)}.`,
    );

    // Nothing new is nothing to announce again.
    const before = announced(card);
    await poll();
    expect(announced(card)).toBe(before);

    now(asked);
    await poll();
    await waitFor(() => {
      expect(announced(card)).toBe(`${name}: Writing the new client secret to Key Vault now.`);
    });

    now(done);
    await poll();
    await waitFor(() => {
      expect(announced(card)).toBe(`${name}: Rotated.`);
    });
    expect(force(card)).toBeInTheDocument();
    expect(within(card).queryByText("Schedule")).not.toBeInTheDocument();

    // It loads once more, for the rest of the page, and no more.
    await waitFor(() => {
      expect(loads).toBe(6);
    });
    await act(() => vi.advanceTimersByTimeAsync(10 * ROTATION_REFRESH_MS));
    expect(loads).toBe(6);
  });

  it("says when the rotation failed", async () => {
    const card = await show(waiting);
    now({ ...queued, consecutiveFailures: 1, lastError: "Lookout couldn't write it." });
    await poll();
    await waitFor(() => {
      expect(announced(card)).toBe(`${name}: Rotation failed. Lookout couldn't write it.`);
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
    const card = await show(waiting);
    await userEvent.click(writeNow(card) as HTMLElement);
    // Not one that's retried first, which takes seconds.
    server.use(handlers.appRegistrationError(400, "bad_request", "It couldn’t be reloaded."));
    await act(() => vi.advanceTimersByTimeAsync(ROTATION_REFRESH_MS));
    expect(await screen.findByText("It couldn’t be reloaded.")).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(card).toBeInTheDocument();

    // It's over once a reload works.
    now(waiting);
    await poll();
    await waitFor(() => {
      expect(screen.queryByText("It couldn’t be reloaded.")).not.toBeInTheDocument();
    });
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("gives way when a reload says the app registration is gone", async () => {
    const card = await show(waiting);
    server.use(
      handlers.appRegistrationError(404, "app_registration_not_found", "There’s no such one."),
    );
    await act(() => vi.advanceTimersByTimeAsync(ROTATION_REFRESH_MS));
    expect(
      await screen.findByRole("heading", { name: "App registration not found" }),
    ).toBeInTheDocument();
    expect(card).not.toBeInTheDocument();
  });

  it("says a cleanup waits for the rotation in progress", async () => {
    const card = await show(waiting);
    server.use(handlers.forceCleanup(waiting));
    await userEvent.click(within(card).getByRole("button", { name: "Clean up payments-prod" }));
    await userEvent.type(screen.getByLabelText("App registration name"), "Payments API");
    await userEvent.click(screen.getByRole("button", { name: "Delete from Entra" }));
    expect(await within(card).findByRole("status")).toHaveTextContent(
      /^Cleanup queued\. Lookout deletes payments-prod from Entra once the rotation in progress is done; reload to see it\.$/,
    );
  });

  it("keeps what's typed in another dialog of the card as a rotation starts and ends", async () => {
    const card = await show(queued);
    await userEvent.click(within(card).getByRole("button", { name: "Clean up payments-prod" }));
    const typed = screen.getByLabelText("App registration name");
    await userEvent.type(typed, "Payments A");
    for (const next of [waiting, asked, done]) {
      now(next);
      await poll();
      await waitFor(() => {
        expect(card.querySelector("dl")?.textContent.includes("Schedule")).toBe(next !== done);
      });
      expect(typed).toBeInTheDocument();
      expect(typed).toHaveValue("Payments A");
      expect(typed).toHaveFocus();
    }
  });

  it("keeps focus on the rotation button as a rotation starts and ends", async () => {
    const card = await show(queued);
    const button = force(card) as HTMLElement;
    button.focus();
    now(waiting);
    await poll();
    await waitFor(() => {
      expect(rotating(card)).toBe(button);
    });
    expect(button).toHaveFocus();
    now(done);
    await poll();
    await waitFor(() => {
      expect(force(card)).toBe(button);
    });
    expect(button).toHaveFocus();
  });

  it("keeps Write now while it has focus, once there's nothing to hurry", async () => {
    const card = await show(waiting);
    const button = writeNow(card) as HTMLElement;
    button.focus();
    now(done);
    await poll();
    await waitFor(() => {
      expect(force(card)).toBeInTheDocument();
    });
    expect(button).toHaveFocus();
    expect(button).toHaveAttribute("aria-disabled", "true");
    await userEvent.click(button);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    act(() => {
      button.blur();
    });
    expect(writeNow(card)).not.toBeInTheDocument();
  });
});

describe("Write now", () => {
  it("asks first, then asks Lookout, and leaves focus on the card", async () => {
    const sent: string[] = [];
    const card = await show(waiting);
    server.use(
      handlers.writeRotationNow(asked, (_, p) => {
        sent.push(p.bindingId ?? "");
        now(asked);
      }),
    );
    await userEvent.click(writeNow(card) as HTMLElement);
    const dialog = screen.getByRole("dialog", {
      name: "Write the new client secret to Key Vault now?",
    });
    expect(dialog).toHaveTextContent(
      `Lookout is waiting until about ${formatTimeOfDay(writesAt)}, so that Entra accepts the new client secret everywhere, before it writes it to Key Vault. Writing it now skips the rest of that delay. Entra may refuse the new client secret for some sign-ins during that time. Applications that still have the current client secret keep working.`,
    );
    expect(sent).toEqual([]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Write now" }));
    expect(await within(card).findByRole("status")).toHaveTextContent(
      /^Writing now\. Lookout writes it to Key Vault within a few seconds\.$/,
    );
    expect(sent).toEqual([waiting.id]);
    expect(dialog).not.toBeInTheDocument();
    expect(said(card, "Rotation")).toHaveTextContent(/as Alex Chen asked at/);
    expect(writeNow(card)).not.toBeInTheDocument();
    await waitFor(() => {
      expect(rotating(card)).toHaveFocus();
    });

    // What it said is over once the rotation is.
    now(done);
    await poll();
    await waitFor(() => {
      expect(within(card).queryByRole("status")).not.toBeInTheDocument();
    });
  });

  it("says when there's nothing left to hurry, and stays open through reloads", async () => {
    const card = await show(waiting);
    await userEvent.click(writeNow(card) as HTMLElement);
    const dialog = screen.getByRole("dialog");
    now(done);
    await poll();
    await waitFor(() => {
      expect(card).toHaveTextContent(/^.*Active/);
    });
    expect(dialog).toBeInTheDocument();
    // It still says when it was to be written.
    expect(dialog).toHaveTextContent(`until about ${formatTimeOfDay(writesAt)}`);
    server.use(
      handlers.writeRotationNowError(
        409,
        "not_waiting",
        "This rotation has already written the client secret, or isn't running.",
      ),
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Write now" }));
    expect(await within(dialog).findByText(/already written the client secret/)).toHaveTextContent(
      "This rotation has already written the client secret, or isn't running.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(dialog).not.toBeInTheDocument();
    expect(writeNow(card)).not.toBeInTheDocument();
    await waitFor(() => {
      expect(force(card)).toHaveFocus();
    });
  });
});

describe("forcing a rotation", () => {
  /** Forces a rotation, first choosing to write at once, and returns what was sent. */
  async function forceIt(card: HTMLElement, atOnce: boolean) {
    const sent: string[] = [];
    server.use(
      handlers.forceRotation(queued, (r) => {
        void r.text().then((body) => sent.push(body));
        now(queued);
      }),
    );
    await userEvent.click(force(card) as HTMLElement);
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
    await within(card).findByRole("status");
    expect(sent).toHaveLength(1);
    return sent[0];
  }

  it("waits for Entra, and says so", async () => {
    const card = await show(idle);
    expect(await forceIt(card, false)).toBe("");
    expect(within(card).getByRole("status")).toHaveTextContent(
      /^Rotation queued\. Lookout creates the client secret, waits about 10 minutes for Entra to accept it everywhere, then writes it to Key Vault\.$/,
    );
  });

  it("writes at once if that's what was chosen, for that rotation only", async () => {
    const card = await show(idle);
    expect(JSON.parse((await forceIt(card, true)) ?? "")).toEqual({ writeNow: true });
    expect(within(card).getByRole("status")).toHaveTextContent(
      /^Rotation queued\. Lookout creates the client secret and writes it to Key Vault immediately\.$/,
    );
    now(done);
    await poll();
    await waitFor(() => {
      expect(within(card).queryByText("Rotation queued")).not.toBeInTheDocument();
    });
    await userEvent.click(force(card) as HTMLElement);
    expect(screen.getByRole("checkbox")).not.toBeChecked();
  });

  it("doesn't speak of a wait that's off, or that the binding wouldn't have", async () => {
    const card = await show(idle, { rotationPropagationWaitSeconds: 0 });
    await userEvent.click(force(card) as HTMLElement);
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    server.use(handlers.forceRotation(queued));
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", { name: "Force rotation" }),
    );
    expect(await within(card).findByRole("status")).toHaveTextContent(/immediately\.$/);
  });

  it.each([
    [60, "1-minute"],
    [30, "30-second"],
    [90, "90-second"],
  ])("says a wait of %i seconds as it is", async (seconds, delay) => {
    const card = await show(idle, { rotationPropagationWaitSeconds: seconds });
    await userEvent.click(force(card) as HTMLElement);
    expect(screen.getByRole("checkbox")).toHaveAccessibleDescription(
      new RegExp(`^Skips the ${delay} delay before writing to Key Vault\\.`),
    );
  });
});
