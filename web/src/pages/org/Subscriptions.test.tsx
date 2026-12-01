import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";

import type { EntraTenant, Subscription, Team } from "../../api/client";
import {
  draftFromMasterList,
  unmappedFilterReason,
  validateSubscriptionDraft,
} from "../../subscriptions";
import { contoso, handlers, manyTeams, selfRotation, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const tenant: EntraTenant = {
  tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  displayName: "Contoso production",
  usersMaySignIn: false,
  connection: {
    clientId: "bbbbbbbb-2222-4222-8222-222222222222",
    clientSecretSetAt: "2026-11-10T09:00:00Z",
    clientSecretUnreadable: null,
  },
  writeMode: { mode: "tenant_wide", grantedPermissions: [], checkedAt: "2026-11-15T12:00:00Z" },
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

const payments: Team = {
  id: "a0a0a0a0-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 2,
  owners: [{ id: testMeWithOrgs.account.id, displayName: "Avery Operator" }],
  myRole: "owner",
  canManage: true,
  myMembershipRequest: null,
};

function subscription(over: Partial<Subscription> = {}): Subscription {
  return {
    id: "5b5b5b5b-0000-4000-8000-000000000001",
    eventKinds: ["expiry_warning", "expired"],
    rule: {
      entraTenantIds: [tenant.tenantId],
      teamIds: [],
      appRegistrationIds: [],
      appRegistrationNamePattern: "*payroll*",
      managed: false,
    },
    matchCount: 3,
    matches: "appRegistrations",
    names: { [tenant.tenantId]: tenant.displayName },
    createdAt: "2026-11-15T12:00:00Z",
    updatedAt: "2026-11-15T12:00:00Z",
    ...over,
  };
}

function useOrg() {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [tenant] }),
    handlers.teams({ teams: [payments] }),
    handlers.subscriptionPreview({ matchCount: 7, matches: "appRegistrations" }),
    // The rest of the Notifications page, where Subscriptions are.
    handlers.organizationDigest({
      cadence: "off",
      time: "08:00",
      weekday: "monday",
      timeZone: "UTC",
      nextDigestAt: null,
      recipients: 0,
      extraAddresses: 0,
      sendsToRecipientsLeft: 3,
    }),
    handlers.myTeams(),
    handlers.myTeamEmail({ timeZone: "UTC", teams: [] }),
  );
}

/** Deletes the Subscription labelled label, confirming it. */
async function deleteSubscription(label: string) {
  const item = await screen.findByRole("listitem", { name: label });
  await userEvent.click(within(item).getByRole("button", { name: "Delete" }));
  await userEvent.click(
    within(await screen.findByRole("dialog")).getByRole("button", { name: `Delete ${label}` }),
  );
}

describe("turning the master list's filters into a Subscription", () => {
  it("maps every filter a rule can express, and lists the rest", () => {
    const draft = draftFromMasterList({
      entraTenantId: tenant.tenantId,
      teamId: payments.id,
      name: "pay",
      claimed: true,
      expiringWithinDays: 30,
      hasExpiredClientSecrets: true,
      hasUnmanagedClientSecrets: false,
      minClientSecrets: 1,
      maxClientSecrets: 4,
      writeAccess: true,
      sort: "nextExpiry",
    });
    expect(draft).toEqual({
      subscribe: true,
      entraTenantIds: [tenant.tenantId],
      teamIds: [payments.id],
      appRegistrationNamePattern: "*pay*",
      managed: true,
      eventKinds: [
        "heads_up",
        "rotated",
        "rotation_failed",
        "deletion_warning",
        "deleted",
        "broken_binding",
        "deleted_in_entra",
      ],
      unmapped: [
        "nameSearch",
        "hasUnmanagedClientSecrets",
        "minClientSecrets",
        "maxClientSecrets",
        "expiringWithinDays",
        "hasExpiredClientSecrets",
        "writeAccess",
      ],
    });
    // It survives the URL.
    expect(
      validateSubscriptionDraft(JSON.parse(JSON.stringify(draft)) as Record<string, unknown>),
    ).toEqual(draft);
  });

  it("lists the Overview's filters, which a rule can't express", () => {
    const draft = draftFromMasterList({
      hasExpiredUnmanagedClientSecrets: true,
      unmanagedExpiringWithinDays: 30,
      hasOrphanedAttentionClientSecrets: false,
      hasSupersededClientSecrets: true,
      rotatingWithinDays: 30,
      bindingState: "attention",
    });
    expect(draft.unmapped).toEqual([
      "hasExpiredUnmanagedClientSecrets",
      "unmanagedExpiringWithinDays",
      "hasOrphanedAttentionClientSecrets",
      "hasSupersededClientSecrets",
      "rotatingWithinDays",
      "bindingState",
    ]);
    // It survives the URL.
    expect(
      validateSubscriptionDraft(JSON.parse(JSON.stringify(draft)) as Record<string, unknown>),
    ).toEqual(draft);
  });

  it("says that a search becomes a pattern, which follows other app registrations", () => {
    // In the master list, "api payroll" finds Payroll API, and part of an
    // application ID finds its app registration; the pattern finds neither.
    for (const name of ["api payroll", tenant.tenantId.slice(0, 13), "pay"]) {
      const draft = draftFromMasterList({ name });
      expect(draft.appRegistrationNamePattern).toBe(`*${name}*`);
      expect(draft.unmapped).toEqual(["nameSearch"]);
    }
    expect(unmappedFilterReason.nameSearch).toBe(
      "The master list’s search becomes a pattern for the name, which matches its words only in the order typed. The pattern ignores the application (client) ID, and doesn’t ignore accents.",
    );
    // With no search, nothing to say.
    expect(draftFromMasterList({ claimed: false }).unmapped).toBeUndefined();
  });

  it("says when the name's * or a disagreeing Team filter changes the meaning", () => {
    expect(draftFromMasterList({ name: "a*b", managed: false, claimed: true })).toEqual({
      subscribe: true,
      appRegistrationNamePattern: "*a*b*",
      managed: false,
      eventKinds: ["expiry_warning", "expired"],
      unmapped: ["nameSearch", "nameWildcard", "claimed"],
    });
    // No filters: everything.
    expect(draftFromMasterList({}).eventKinds).toHaveLength(9);
  });

  it("keeps of the Management filter whether a Team claims it, and says when that's all", () => {
    const managed = (filters: Parameters<typeof draftFromMasterList>[0]) => {
      const d = draftFromMasterList(filters);
      return [d.managed, d.unmapped];
    };
    expect(managed({ management: ["unmanaged"] })).toEqual([false, undefined]);
    expect(managed({ management: ["managed", "partially_managed", "exempt"] })).toEqual([
      true,
      undefined,
    ]);
    expect(
      managed({ management: ["managed", "partially_managed", "exempt", "unmanaged"] }),
    ).toEqual([undefined, undefined]);
    // Managed, Partially managed and Exempt each depend on client secrets
    // and exemptions now.
    expect(managed({ management: ["managed", "partially_managed"] })).toEqual([
      true,
      ["management"],
    ]);
    expect(managed({ management: ["exempt"] })).toEqual([true, ["management"]]);
    expect(managed({ management: ["partially_managed"] })).toEqual([true, ["management"]]);
    expect(managed({ management: ["managed"] })).toEqual([true, ["management"]]);
    expect(managed({ management: ["partially_managed", "unmanaged"] })).toEqual([
      undefined,
      ["management"],
    ]);
    // The yes-or-no filter, from an older link, comes first.
    expect(managed({ managed: false, management: ["partially_managed"] })).toEqual([
      false,
      ["management"],
    ]);
    const draft = draftFromMasterList({ management: ["partially_managed"] });
    expect(
      validateSubscriptionDraft(JSON.parse(JSON.stringify(draft)) as Record<string, unknown>),
    ).toEqual(draft);
  });

  it("cuts a long name to fit the pattern, keeping its closing *", () => {
    const draft = draftFromMasterList({ name: "a".repeat(250) });
    expect(draft.appRegistrationNamePattern).toBe(`*${"a".repeat(198)}*`);
    // It survives the URL whole.
    expect(
      validateSubscriptionDraft(JSON.parse(JSON.stringify(draft)) as Record<string, unknown>)
        .appRegistrationNamePattern,
    ).toBe(draft.appRegistrationNamePattern);
    // A character outside the BMP is two code units, and isn't cut in half.
    expect(draftFromMasterList({ name: `${"a".repeat(197)}🔑` }).appRegistrationNamePattern).toBe(
      `*${"a".repeat(197)}*`,
    );
  });

  it("subscribes from the master list, explaining the filters left out", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
      handlers.mySubscriptions({ subscriptions: [] }),
      handlers.createMySubscription(subscription(), (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(
      `/o/contoso/app-registrations?name=pay&claimed=false&expiringWithinDays=30&entraTenantId=${tenant.tenantId}`,
    );
    await userEvent.click(await screen.findByRole("link", { name: "Subscribe to this filter" }));

    const form = await screen.findByRole("form", { name: "New Subscription" });
    expect(window.location.pathname).toBe("/o/contoso/notifications");
    expect(screen.getByText(/“Expiring within” is a window from today/)).toBeInTheDocument();
    expect(
      screen.getByText(/The master list’s search becomes a pattern for the name/),
    ).toBeInTheDocument();
    expect(within(form).getByRole("checkbox", { name: "Contoso production" })).toBeChecked();
    expect(
      within(form).getByRole("textbox", { name: "App registration name pattern" }),
    ).toHaveValue("*pay*");
    expect(within(form).getByRole("combobox", { name: "Claimed by a Team" })).toHaveValue("no");
    expect(within(form).getByRole("checkbox", { name: "Expiry warning" })).toBeChecked();
    expect(within(form).getByRole("checkbox", { name: "Expired" })).toBeChecked();
    expect(within(form).getByRole("checkbox", { name: "Rotated" })).not.toBeChecked();
    expect(await within(form).findByText("Matches 7 app registrations now.")).toBeInTheDocument();

    await userEvent.click(within(form).getByRole("button", { name: "Subscribe" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          eventKinds: ["expiry_warning", "expired"],
          rule: {
            entraTenantIds: [tenant.tenantId],
            appRegistrationNamePattern: "*pay*",
            managed: false,
          },
        },
      ]);
    });
    expect(await screen.findByText("Subscribed.")).toBeInTheDocument();
    // The draft leaves the URL once it's saved.
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });
});

describe("choosing Teams for a Subscription", () => {
  it("names and finds Teams past the first 500, by name", async () => {
    const sent: unknown[] = [];
    const teams = manyTeams(600).map((t) => ({ ...t, canManage: true }));
    const linked = teams[549];
    const found = teams[576];
    if (!linked || !found) throw new Error("too few Teams");
    useOrg();
    server.use(
      handlers.teams({ teams }),
      handlers.teamsById(teams),
      ...handlers.requests(),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
      handlers.mySubscriptions({ subscriptions: [] }),
      handlers.createMySubscription(subscription(), (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/app-registrations?teamId=${linked.id}`);
    await userEvent.click(await screen.findByRole("link", { name: "Subscribe to this filter" }));

    // The draft's Team is named, though no list of Teams has it.
    const form = await screen.findByRole("form", { name: "New Subscription" });
    expect(within(form).getByRole("radio", { name: "These Teams" })).toBeChecked();
    const chosen = within(form).getByRole("list", { name: "Chosen Teams" });
    expect(await within(chosen).findByText("Team 0550")).toBeInTheDocument();

    // Another is found by name and added.
    const search = within(form).getByRole("combobox", { name: "Find a Team" });
    // A word of Team 0550 to 0559 starts with "055", so they come first,
    // then Team 0055, which contains it. Those chosen aren't offered
    // again, nor counted. The list opens in a popover, outside the form.
    await userEvent.type(search, "055");
    expect(await screen.findByRole("option", { name: "Team 0551" })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "Team 0550" })).toBeNull();
    const listbox = screen.getByRole("listbox", { name: "Find a Team" });
    expect(
      within(listbox)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(
      ["0551", "0552", "0553", "0554", "0555", "0556", "0557", "0558"].map((n) => `Team ${n}`),
    );
    expect(
      await within(form).findByText(
        "Showing 8 of 10 Teams. Type more of a name to find the others.",
      ),
    ).toBeInTheDocument();
    await userEvent.clear(search);
    await userEvent.type(search, "0577");
    await userEvent.click(await screen.findByRole("option", { name: "Team 0577" }));
    expect(within(chosen).getByText("Team 0577")).toBeInTheDocument();
    expect(search).toHaveValue("");

    await userEvent.click(within(form).getByRole("button", { name: "Subscribe" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect((sent[0] as { rule: unknown }).rule).toEqual({ teamIds: [linked.id, found.id] });
  });

  it("says a chosen Team was deleted, rather than showing its ID", async () => {
    const gone = "7e7e7e7e-0000-4000-8000-0000000000dd";
    useOrg();
    server.use(
      handlers.teamsById([]),
      ...handlers.requests(),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
      handlers.mySubscriptions({ subscriptions: [] }),
    );
    renderApp(`/o/contoso/app-registrations?teamId=${gone}`);
    await userEvent.click(await screen.findByRole("link", { name: "Subscribe to this filter" }));
    const form = await screen.findByRole("form", { name: "New Subscription" });
    const chosen = within(form).getByRole("list", { name: "Chosen Teams" });
    expect(await within(chosen).findByText("a deleted Team")).toBeInTheDocument();
    expect(chosen).not.toHaveTextContent(gone);
    expect(
      within(chosen).getByRole("button", { name: "Remove a deleted Team" }),
    ).toBeInTheDocument();
  });
});

describe("My Subscriptions", () => {
  it("keeps the focus on New Subscription after the first, as it moves above the list", async () => {
    useOrg();
    let created: Subscription[] = [];
    // The list loads again slowly, so that were the form to close first, the
    // empty list would show again, take the focus, and go with it.
    let load: () => void = () => undefined;
    const loaded = new Promise<void>((resolve) => {
      load = resolve;
    });
    let reloading = false;
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/subscriptions", async () => {
        if (created.length > 0) {
          reloading = true;
          await loaded;
        }
        return HttpResponse.json({ subscriptions: created });
      }),
      handlers.createMySubscription(subscription(), () => {
        created = [subscription()];
      }),
    );
    renderApp("/o/contoso/notifications");
    const none = (await screen.findByText("No Subscriptions yet")).parentElement;
    if (!none) throw new Error("no empty state");
    await userEvent.click(within(none).getByRole("button", { name: "New Subscription" }));
    const form = screen.getByRole("form", { name: "New Subscription" });
    expect(form).toContainElement(document.activeElement as HTMLElement);

    await userEvent.click(within(form).getByRole("button", { name: "Subscribe" }));
    await waitFor(() => {
      expect(reloading).toBe(true);
    });
    await new Promise((resolve) => setTimeout(resolve, 50));
    load();
    expect(await screen.findByRole("listitem", { name: "Subscription 1" })).toBeInTheDocument();
    expect(await screen.findByText("Subscribed.")).toBeInTheDocument();
    expect(form).not.toBeInTheDocument();
    const heading = screen.getByRole("heading", { name: "Your Subscriptions" });
    const create = within(heading.parentElement as HTMLElement).getByRole("button", {
      name: "New Subscription",
    });
    expect(create).toHaveFocus();
  });

  it("lists each Subscription with its rule and what it matches now", async () => {
    useOrg();
    server.use(
      handlers.mySubscriptions({
        subscriptions: [
          subscription(),
          subscription({
            id: "5b5b5b5b-0000-4000-8000-000000000002",
            eventKinds: ["rotated"],
            rule: {
              clientSecret: {
                appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
                keyId: "a2a2a2a2-0000-4000-8000-000000000001",
              },
            },
            matchCount: 1,
            matches: "clientSecrets",
            names: {
              "c1c1c1c1-0000-4000-8000-000000000001": "Payroll API",
              "a2a2a2a2-0000-4000-8000-000000000001": "payroll-prod",
            },
          }),
        ],
      }),
    );
    renderApp("/o/contoso/notifications");

    const first = await screen.findByRole("listitem", { name: "Subscription 1" });
    expect(first).toHaveTextContent("Expiry warning");
    expect(first).toHaveTextContent("Entra tenant: Contoso production");
    expect(first).toHaveTextContent("App registration name matches “*payroll*”");
    expect(first).toHaveTextContent("Unclaimed app registrations");
    expect(first).toHaveTextContent("Matches 3 app registrations now.");
    const second = screen.getByRole("listitem", { name: "Subscription 2" });
    expect(second).toHaveTextContent("Client secret payroll-prod of Payroll API");
    expect(second).toHaveTextContent("Matches 1 client secret now.");

    // Creating another is the section's action, above the list.
    const heading = screen.getByRole("heading", { name: "Your Subscriptions" });
    const create = within(heading.parentElement as HTMLElement).getByRole("button", {
      name: "New Subscription",
    });
    await userEvent.click(create);

    // Its form opens above the list, with the focus in it.
    const form = screen.getByRole("form", { name: "New Subscription" });
    expect(form.compareDocumentPosition(first) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(form).toContainElement(document.activeElement as HTMLElement);
    expect(screen.queryByRole("button", { name: "New Subscription" })).toBeNull();

    // Cancelled, focus goes back to the button.
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    expect(form).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New Subscription" })).toHaveFocus();
  });

  it("has one primary while a Subscription is edited: its Save, with New Subscription gone until it closes", async () => {
    useOrg();
    server.use(handlers.mySubscriptions({ subscriptions: [subscription()] }));
    renderApp("/o/contoso/notifications");
    const primaries = () =>
      within(screen.getByRole("main"))
        .getAllByRole("button")
        .filter((b) => b.dataset.variant === "primary");
    const first = await screen.findByRole("listitem", { name: "Subscription 1" });
    expect(primaries()).toEqual([screen.getByRole("button", { name: "New Subscription" })]);

    await userEvent.click(within(first).getByRole("button", { name: "Edit Subscription 1" }));
    const form = screen.getByRole("form", { name: "Edit Subscription 1" });
    expect(screen.queryByRole("button", { name: "New Subscription" })).toBeNull();
    expect(primaries()).toEqual([within(form).getByRole("button", { name: "Save" })]);
    // The focus goes to its form's first field.
    expect(form.querySelector("input")).toHaveFocus();

    // Cancelled, focus goes back to its Edit button.
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    expect(form).not.toBeInTheDocument();
    expect(primaries()).toEqual([screen.getByRole("button", { name: "New Subscription" })]);
    expect(screen.getByRole("button", { name: "Edit Subscription 1" })).toHaveFocus();
  });

  it("puts the focus back on a Subscription's Edit button once its changes are saved", async () => {
    useOrg();
    server.use(
      handlers.mySubscriptions({ subscriptions: [subscription()] }),
      http.put("*/api/v1/orgs/:orgSlug/subscriptions/:id", () => HttpResponse.json(subscription())),
    );
    renderApp("/o/contoso/notifications");
    const first = await screen.findByRole("listitem", { name: "Subscription 1" });
    await userEvent.click(within(first).getByRole("button", { name: "Edit Subscription 1" }));
    const form = screen.getByRole("form", { name: "Edit Subscription 1" });
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(form).not.toBeInTheDocument();
    });
    expect(screen.getByRole("button", { name: "Edit Subscription 1" })).toHaveFocus();
  });

  it("keeps the focus on Save while it saves, and when saving fails", async () => {
    useOrg();
    let puts = 0;
    let answer = () => {};
    const answered = new Promise<void>((resolve) => {
      answer = resolve;
    });
    server.use(
      handlers.mySubscriptions({ subscriptions: [subscription()] }),
      http.put("*/api/v1/orgs/:orgSlug/subscriptions/:id", async () => {
        puts++;
        await answered;
        return HttpResponse.json(
          {
            code: "invalid_rule",
            message: "That rule matches nothing. Choose another, then save.",
          },
          { status: 422 },
        );
      }),
    );
    renderApp("/o/contoso/notifications");
    const first = await screen.findByRole("listitem", { name: "Subscription 1" });
    await userEvent.click(within(first).getByRole("button", { name: "Edit Subscription 1" }));
    const form = screen.getByRole("form", { name: "Edit Subscription 1" });
    const save = within(form).getByRole("button", { name: "Save" });
    await userEvent.click(save);
    // Saving, it stays focusable, so the focus doesn't drop to the page.
    await waitFor(() => {
      expect(save).toHaveAttribute("aria-busy", "true");
    });
    expect(save).not.toBeDisabled();
    expect(save).toHaveAttribute("aria-disabled", "true");
    expect(save).toHaveFocus();
    // Pressed again meanwhile, it doesn't save twice.
    await userEvent.click(save);
    expect(puts).toBe(1);

    answer();
    expect(await within(form).findByText(/That rule matches nothing/)).toBeInTheDocument();
    expect(save).toHaveFocus();
  });

  it("moves the focus to the next Subscription's Edit once one is deleted, else New Subscription", async () => {
    useOrg();
    const second = subscription({ id: "5b5b5b5b-0000-4000-8000-000000000002" });
    let subscriptions = [subscription(), second];
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/subscriptions", () => HttpResponse.json({ subscriptions })),
      http.delete("*/api/v1/orgs/:orgSlug/subscriptions/:id", ({ params }) => {
        subscriptions = subscriptions.filter((x) => x.id !== params.id);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderApp("/o/contoso/notifications");

    // The second is the first now, and has the focus.
    await deleteSubscription("Subscription 1");
    await waitFor(() => {
      expect(screen.getAllByRole("listitem", { name: /^Subscription \d$/ })).toHaveLength(1);
    });
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Edit Subscription 1" })).toHaveFocus();
    });

    // With none after it, New Subscription has it.
    await deleteSubscription("Subscription 1");
    await screen.findByText("No Subscriptions yet");
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "New Subscription" })).toHaveFocus();
    });
  });

  it("moves the focus to New Subscription once the last of several is deleted", async () => {
    useOrg();
    let subscriptions = [1, 2, 3].map((n) =>
      subscription({ id: `5b5b5b5b-0000-4000-8000-00000000000${String(n)}` }),
    );
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/subscriptions", () => HttpResponse.json({ subscriptions })),
      http.delete("*/api/v1/orgs/:orgSlug/subscriptions/:id", ({ params }) => {
        subscriptions = subscriptions.filter((x) => x.id !== params.id);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderApp("/o/contoso/notifications");
    await deleteSubscription("Subscription 3");
    await waitFor(() => {
      expect(screen.getAllByRole("listitem", { name: /^Subscription \d$/ })).toHaveLength(2);
    });
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "New Subscription" })).toHaveFocus();
    });
  });

  it("moves the focus into the open form once one is deleted, with no Edit after it to take it", async () => {
    useOrg();
    let subscriptions = [1, 2, 3].map((n) =>
      subscription({ id: `5b5b5b5b-0000-4000-8000-00000000000${String(n)}` }),
    );
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/subscriptions", () => HttpResponse.json({ subscriptions })),
      http.delete("*/api/v1/orgs/:orgSlug/subscriptions/:id", ({ params }) => {
        subscriptions = subscriptions.filter((x) => x.id !== params.id);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderApp("/o/contoso/notifications");
    // The second is open in its form, so the first has no Edit after it.
    const second = await screen.findByRole("listitem", { name: "Subscription 2" });
    await userEvent.click(within(second).getByRole("button", { name: "Edit Subscription 2" }));
    const form = screen.getByRole("form", { name: "Edit Subscription 2" });

    await deleteSubscription("Subscription 1");
    await waitFor(() => {
      expect(screen.getAllByRole("listitem", { name: /^Subscription \d$/ })).toHaveLength(1);
    });
    await waitFor(() => {
      expect(form.querySelector("input")).toHaveFocus();
    });

    // With New Subscription's form open, the last has nothing after it, and
    // New Subscription is gone while its form is open.
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    await userEvent.click(screen.getByRole("button", { name: "New Subscription" }));
    const created = screen.getByRole("form", { name: "New Subscription" });
    await deleteSubscription("Subscription 2");
    await waitFor(() => {
      expect(screen.getAllByRole("listitem", { name: /^Subscription \d$/ })).toHaveLength(1);
    });
    await waitFor(() => {
      expect(created.querySelector("input")).toHaveFocus();
    });
  });

  it("moves the focus to the previous Subscription's Edit once one is deleted, with the open form's gone too", async () => {
    useOrg();
    let subscriptions = [1, 2, 3].map((n) =>
      subscription({ id: `5b5b5b5b-0000-4000-8000-00000000000${String(n)}` }),
    );
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/subscriptions", () => HttpResponse.json({ subscriptions })),
      http.delete("*/api/v1/orgs/:orgSlug/subscriptions/:id", ({ params }) => {
        // The third, open in its form here, was deleted meanwhile elsewhere,
        // as in another tab.
        subscriptions = subscriptions.filter(
          (x) => x.id !== params.id && x.id !== "5b5b5b5b-0000-4000-8000-000000000003",
        );
        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderApp("/o/contoso/notifications");
    const third = await screen.findByRole("listitem", { name: "Subscription 3" });
    await userEvent.click(within(third).getByRole("button", { name: "Edit Subscription 3" }));
    expect(screen.getByRole("form", { name: "Edit Subscription 3" })).toBeInTheDocument();

    // After the second is the third, whose form goes with it, and New
    // Subscription stays hidden, as a form is still being edited.
    await deleteSubscription("Subscription 2");
    await waitFor(() => {
      expect(screen.getAllByRole("listitem", { name: /^Subscription \d$/ })).toHaveLength(1);
    });
    expect(screen.queryByRole("form", { name: /Subscription/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "New Subscription" })).toBeNull();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Edit Subscription 1" })).toHaveFocus();
    });
  });

  it("keeps the focus on the heading when a delete fails, and says why", async () => {
    useOrg();
    const second = subscription({ id: "5b5b5b5b-0000-4000-8000-000000000002" });
    server.use(
      handlers.mySubscriptions({ subscriptions: [subscription(), second] }),
      http.delete("*/api/v1/orgs/:orgSlug/subscriptions/:id", () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn't delete the Subscription. Try again." },
          { status: 500 },
        ),
      ),
    );
    renderApp("/o/contoso/notifications");
    await deleteSubscription("Subscription 1");
    expect(await screen.findByText(/couldn't delete the Subscription/)).toBeInTheDocument();
    expect(screen.getAllByRole("listitem", { name: /^Subscription \d$/ })).toHaveLength(2);
    expect(screen.getByRole("heading", { name: "Your Subscriptions" })).toHaveFocus();
  });

  it("opens a Subscribe shortcut's old link, to the Subscriptions page, pre-filled on Notifications", async () => {
    useOrg();
    server.use(handlers.mySubscriptions({ subscriptions: [] }), handlers.teamsById([payments]));
    renderApp(
      `/o/contoso/subscriptions?subscribe=true&teamIds=${encodeURIComponent(JSON.stringify([payments.id]))}`,
    );
    const form = await screen.findByRole("form", { name: "New Subscription" });
    expect(window.location.pathname).toBe("/o/contoso/notifications");
    expect(screen.getByRole("heading", { name: "Notifications", level: 1 })).toBeInTheDocument();
    expect(within(form).getByRole("radio", { name: "These Teams" })).toBeChecked();
    expect(
      await within(within(form).getByRole("list", { name: "Chosen Teams" })).findByText("Payments"),
    ).toBeInTheDocument();
  });
});

describe("a Team page", () => {
  /** What the Team page's rail loads. */
  function useTeamRail(canManage: boolean) {
    server.use(
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
      // What the Team page counts of them: nothing.
      handlers.emptySummary(),
      handlers.teamDigest({
        cadence: "off",
        time: "08:00",
        weekday: "monday",
        timeZone: "UTC",
        nextDigestAt: null,
        canManage,
        canSendToSelf: canManage,
        recipients: 3,
        members: 3,
        membersReceiving: 3,
        extraAddresses: 0,
        sendsToRecipientsLeft: canManage ? 3 : null,
      }),
    );
  }

  it("has no Subscriptions tab, even for those who manage the Team: Teams have no Subscriptions", async () => {
    useOrg();
    useTeamRail(true);
    server.use(
      handlers.team(payments),
      handlers.teamMembers({ members: [] }),
      handlers.members({ members: [] }),
    );
    renderApp(`/o/contoso/teams/${payments.id}?tab=subscriptions`);
    // An old link to the tab opens Members.
    expect(await screen.findByRole("tab", { name: /^Members/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.queryByRole("tab", { name: /^Subscriptions/ })).not.toBeInTheDocument();
    // The Subscribe shortcut pre-fills the member's own Subscription.
    expect(
      screen.getByRole("link", { name: "Subscribe to Payments’s app registrations" }),
    ).toHaveAttribute("href", expect.stringContaining("/o/contoso/notifications?"));
  });

  it("has no Subscriptions tab for a Team member who can't manage the Team", async () => {
    useOrg();
    useTeamRail(false);
    server.use(
      handlers.team({ ...payments, myRole: "member", canManage: false }),
      handlers.teamMembers({ members: [] }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    expect(await screen.findByRole("tab", { name: /^Members/ })).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: /^Subscriptions/ })).not.toBeInTheDocument();
  });
});
