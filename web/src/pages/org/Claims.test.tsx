import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";

import type { AppRegistration, AppRegistrationDetail, ClaimRequest, Team } from "../../api/client";
import { contoso, fabrikam, handlers, manyTeams, testMeWithOrgs } from "../../test/handlers";
import { builtinDefaults } from "../../rotationPolicy";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const payments: Team = {
  id: "7e7e7e7e-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-01T00:00:00Z",
  memberCount: 2,
  owners: [{ id: testMeWithOrgs.account.id, displayName: "Avery Operator" }],
  myRole: "owner",
  canManage: true,
  myMembershipRequest: null,
};

const billing: Team = {
  ...payments,
  id: "7e7e7e7e-0000-4000-8000-000000000002",
  name: "Billing",
  owners: [{ id: "99999999-0000-4000-8000-000000000009", displayName: "Blake Member" }],
  myRole: null,
  canManage: false,
};

const app: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "Data Export",
  createdInEntraAt: null,
  ownerObjectIds: [],
  isEntraConnection: false,
  isMailConnection: false,
  isKeyVaultConnection: false,
  selfRotation: null,
  lookoutIsOwner: false,
  writeAccess: true,
  teamId: null,
  teamName: null,
  claimedAt: null,
  managed: false,
  management: "unmanaged",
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
    canEditNotes: false,
    claimRequests: [],
    bindings: [],
    canManageBindings: false,
    canExempt: false,
    rotationPropagationWaitSeconds: 600,
    canSeeActivity: false,
    pendingTransfer: null,
    ...over,
  };
}

const request: ClaimRequest = {
  id: "5e5e5e5e-0000-4000-8000-000000000001",
  appRegistration: {
    id: app.id,
    displayName: app.displayName,
    appId: app.appId,
    entraTenantId: app.entraTenantId,
  },
  team: { id: payments.id, name: "Payments" },
  requestedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
  justification: "Payments runs the nightly export.",
  status: "pending",
  createdAt: "2026-11-15T12:00:00Z",
  decidedAt: null,
  decidedBy: null,
  reason: null,
  automatic: false,
  canDecide: true,
  canCancel: true,
};

/** The toasts, once one says something. */
async function notifications() {
  const region = await screen.findByRole("region", { name: "Notifications" });
  await waitFor(() => {
    expect(region).not.toBeEmptyDOMElement();
  });
  return region;
}

/** The Team combobox in dialog, once it shows the Team chosen as the dialog opens. */
async function teamChosen(dialog: HTMLElement, name: string) {
  const search = within(dialog).getByRole("combobox", { name: "Team" });
  await waitFor(() => {
    expect(search).toHaveValue(name);
  });
  // It's chosen, with no list open.
  expect(search).toHaveAttribute("aria-expanded", "false");
  return search;
}

function useOrg(org = fabrikam) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(org),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.teams({ teams: [payments, billing] }),
    ...handlers.requests(),
    // The Rotation bindings tab asks for them.
    handlers.orgDefaults(builtinDefaults()),
  );
}

describe("claiming an app registration", () => {
  it("falls back to a claim request when the Team owner isn't an Entra owner", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(detail()),
      handlers.claimNotEntraOwner(
        "You aren't one of this app registration's Entra owners, so you can't claim it directly.",
      ),
      handlers.createClaimRequest(request, (r) => {
        void r
          .clone()
          .json()
          .then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);

    await userEvent.click(await screen.findByRole("button", { name: "Claim Data Export" }));
    const claim = screen.getByRole("dialog", { name: "Claim the app registration Data Export" });
    // Only the Teams the Account can manage are offered, the first chosen,
    // and ↓ lists them.
    const search = await teamChosen(claim, "Payments");
    await userEvent.type(search, "{ArrowDown}");
    expect(await within(claim).findByRole("option", { name: "Payments" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(within(claim).queryByRole("option", { name: "Billing" })).toBeNull();
    await userEvent.keyboard("{Escape}");
    expect(search).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(within(claim).getByRole("button", { name: "Claim for this Team" }));
    expect(await within(claim).findByText(/aren't one of this app registration's Entra owners/));

    await userEvent.click(within(claim).getByRole("button", { name: "Request it instead" }));
    const form = screen.getByRole("dialog", { name: "Request the app registration Data Export" });
    expect(claim).not.toBeInTheDocument();
    await userEvent.type(
      within(form).getByRole("textbox", { name: "Justification" }),
      "Payments runs the nightly export.",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Send request" }));
    expect(await notifications()).toHaveTextContent("Requested Data Export for the Payments Team.");
    expect(form).not.toBeInTheDocument();
    expect(sent).toEqual([
      { teamId: payments.id, justification: "Payments runs the nightly export." },
    ]);
  });

  it("says when the ownership check used the mirrored Entra owners", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(detail()),
      handlers.claimAppRegistration({
        appRegistration: detail({
          appRegistration: { ...app, teamId: payments.id, teamName: "Payments" },
        }),
        method: "entraOwner",
        ownerCheck: {
          source: "mirrored",
          message: "Lookout checked the Entra owners it last mirrored rather than asking Entra.",
        },
      }),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Claim Data Export" }));
    const dialog = screen.getByRole("dialog", { name: "Claim the app registration Data Export" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Claim for this Team" }));
    const toast = await notifications();
    expect(toast).toHaveTextContent(
      "Claimed Data Export for the Payments Team directly, as one of its Entra owners.",
    );
    expect(toast).toHaveTextContent(
      "Lookout checked the Entra owners it last mirrored rather than asking Entra.",
    );
    expect(dialog).not.toBeInTheDocument();
  });

  it("offers no claim on a connection app registration", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(detail({ appRegistration: { ...app, isMailConnection: true } })),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    expect(await screen.findByText(/app registration of the Mail connection/)).toBeInTheDocument();
    expect(screen.getByText("Lookout connection")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Claim|Request/ })).toBeNull();
  });

  it("offers no claim or binding on a Key Vault connection's, and shows members nothing of its self-rotation", async () => {
    useOrg();
    let asked = false;
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/key-vault-connections", () => {
        asked = true;
        return HttpResponse.json({ connections: [], entraConnections: [] });
      }),
      handlers.appRegistration(
        detail({ appRegistration: { ...app, isKeyVaultConnection: true, managed: true } }),
      ),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    expect(
      await screen.findByText(/app registration of a Key Vault connection/),
    ).toBeInTheDocument();
    expect(screen.getAllByText("Lookout connection")[0]).toBeInTheDocument();
    expect(
      screen.getByText(/Lookout keeps a client secret of this app registration for a Key Vault/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Self-rotation/)).toBeNull();
    expect(screen.queryByText(/Lookout rotates/)).toBeNull();
    // Where admins manage it, in words: a member can't open it, nor ask for it.
    expect(
      screen.getByText(/Organization admins manage it on the Key Vaults page’s Connections tab\./),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("link", { name: /Connections|Key Vault connection’s page/ }),
    ).toBeNull();
    expect(asked).toBe(false);
    expect(screen.queryByRole("button", { name: /Claim|Request|Bind/ })).toBeNull();
  });

  it("says how many exemptions releasing ends", async () => {
    useOrg();
    const exemption = {
      reason: "Rotated by hand",
      expiryWarnings: true,
      setBy: null,
      setAt: "2026-11-12T15:31:00Z",
    };
    const secret = {
      id: "5c5c5c5c-0000-4000-8000-000000000009",
      keyId: "6d6d6d6d-0000-4000-8000-000000000009",
      displayName: "export",
      hint: null,
      startAt: null,
      endAt: null,
      cleanupAt: null,
      managed: false,
      superseded: false,
      orphaned: false,
    };
    const claimed = {
      ...app,
      teamId: payments.id,
      teamName: "Payments",
      exemption,
      clientSecrets: [
        { ...secret, exemption: { ...exemption, inherited: false } },
        {
          ...secret,
          id: "5c5c5c5c-0000-4000-8000-000000000010",
          exemption: { ...exemption, inherited: true },
        },
      ],
    };
    server.use(handlers.appRegistration(detail({ appRegistration: claimed })));
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Release Data Export" }));
    const form = screen.getByRole("dialog", { name: "Release the app registration Data Export" });
    // Its own and one client secret's own; the other takes it from the app registration.
    expect(form).toHaveTextContent(
      "It also ends its 2 exemptions, whose reasons stay in the audit log.",
    );
  });

  it("releases with confirmation, listing the Rotation bindings it deletes", async () => {
    const released: string[] = [];
    useOrg();
    const claimed = { ...app, teamId: payments.id, teamName: "Payments" };
    server.use(
      handlers.appRegistration(detail({ appRegistration: claimed })),
      handlers.releaseAppRegistration(
        { appRegistration: detail(), deletedBindings: [], endedExemptions: 0 },
        (r) => released.push(r.url),
      ),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    expect(await screen.findByRole("link", { name: "Payments" })).toBeInTheDocument();
    await userEvent.click(await screen.findByRole("button", { name: "Release Data Export" }));
    const form = screen.getByRole("dialog", { name: "Release the app registration Data Export" });
    expect(form).toHaveTextContent("It has no Rotation bindings, so releasing deletes none.");
    expect(form).toHaveTextContent("Nothing changes in Entra or Key Vault, and its Notes stay.");
    expect(form).not.toHaveTextContent(/exemption/);
    expect(released).toEqual([]);
    await userEvent.click(within(form).getByRole("button", { name: "Release" }));
    expect(await notifications()).toHaveTextContent("Released Data Export from the Payments Team.");
    expect(released).toHaveLength(1);
  });

  it("lets the requester cancel their pending request", async () => {
    useOrg();
    server.use(handlers.appRegistration(detail({ claimRequests: [request] })));
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    const section = await screen.findByRole("region", { name: "Pending claim requests" });
    expect(section).toHaveTextContent("Payments runs the nightly export.");
    // Before the page's tabs, so it's first whichever is open, on a phone too.
    const bindings = screen.getByRole("tab", { name: "Rotation bindings, 0" });
    expect(section.compareDocumentPosition(bindings)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(section.closest("aside, [role=tabpanel]")).toBeNull();
    expect(
      within(section).getByRole("button", {
        name: "Cancel the claim request of the Payments Team",
      }),
    ).toBeInTheDocument();
  });

  it("offers Cancel only where the API says the Account may cancel", async () => {
    useOrg();
    // Submitted by the signed-in Account, but no longer cancellable by it.
    server.use(
      handlers.appRegistration(detail({ claimRequests: [{ ...request, canCancel: false }] })),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    const section = await screen.findByRole("region", { name: "Pending claim requests" });
    expect(section).toHaveTextContent("Payments runs the nightly export.");
    expect(within(section).queryByRole("button", { name: /Cancel/ })).toBeNull();
  });
});

describe("claiming in an Organization with more Teams than the API lists at once", () => {
  /** What the claim sent, once it's sent. */
  function useClaim(team: Team, asAdmin = false) {
    const sent: unknown[] = [];
    server.use(
      handlers.claimAppRegistration(
        {
          appRegistration: detail({
            appRegistration: { ...app, teamId: team.id, teamName: team.name },
          }),
          method: asAdmin ? "organizationAdmin" : "entraOwner",
          ownerCheck: { source: asAdmin ? "notNeeded" : "live", message: null },
        },
        (r) => {
          void r
            .clone()
            .json()
            .then((b: unknown) => sent.push(b));
        },
      ),
    );
    return sent;
  }

  it("lets a Team owner claim for a Team that sorts after the first 500", async () => {
    // The Account owns only the last Team by name, after 600 others.
    const last: Team = { ...payments, id: "7e7e7e7e-0000-4000-8000-0000000000ff", name: "Zeta" };
    useOrg();
    server.use(
      handlers.teams({ teams: [...manyTeams(600), last] }),
      handlers.appRegistration(detail()),
    );
    const sent = useClaim(last);
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);

    await userEvent.click(await screen.findByRole("button", { name: "Claim Data Export" }));
    const dialog = screen.getByRole("dialog", { name: "Claim the app registration Data Export" });
    await teamChosen(dialog, "Zeta");
    await userEvent.click(within(dialog).getByRole("button", { name: "Claim for this Team" }));
    expect(await notifications()).toHaveTextContent(
      "Claimed Data Export for the Zeta Team directly",
    );
    expect(sent).toEqual([{ teamId: last.id }]);
  });

  it("lets a Team owner release from a Team that sorts after the first 500", async () => {
    const last: Team = { ...payments, id: "7e7e7e7e-0000-4000-8000-0000000000ff", name: "Zeta" };
    useOrg();
    server.use(
      handlers.teams({ teams: [...manyTeams(600), last] }),
      handlers.appRegistration(
        detail({ appRegistration: { ...app, teamId: last.id, teamName: last.name } }),
      ),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Release Data Export" }));
    expect(
      screen.getByRole("dialog", { name: "Release the app registration Data Export" }),
    ).toHaveTextContent("Release it from the Zeta Team?");
  });

  it("lets an Organization admin find any Team by name and claim for it", async () => {
    const asked: URLSearchParams[] = [];
    // An Organization admin can manage every Team.
    const teams = manyTeams(600).map((t) => ({ ...t, canManage: true }));
    const target = teams[598] as Team;
    useOrg(contoso);
    server.use(
      handlers.teams({ teams }, (r) => asked.push(new URL(r.url).searchParams)),
      handlers.appRegistration(detail()),
    );
    const sent = useClaim(target, true);
    renderApp(`/o/contoso/app-registrations/${app.id}`);

    await userEvent.click(await screen.findByRole("button", { name: "Claim Data Export" }));
    const dialog = screen.getByRole("dialog", { name: "Claim the app registration Data Export" });
    // The first Team is chosen, and ↓ lists the first of them, saying more match.
    const search = await teamChosen(dialog, "Team 0001");
    await userEvent.type(search, "{ArrowDown}");
    expect(await within(dialog).findByRole("option", { name: "Team 0001" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(within(dialog).getAllByRole("option")).toHaveLength(8);
    expect(
      within(within(dialog).getByRole("listbox").parentElement as HTMLElement).getByText(
        "Showing 8 of 600 Teams. Type more of a name to find the others.",
      ),
    ).toBeInTheDocument();

    await userEvent.clear(search);
    await userEvent.type(search, "0599");
    await userEvent.click(await within(dialog).findByRole("option", { name: "Team 0599" }));
    expect(search).toHaveValue("Team 0599");
    expect(search).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(within(dialog).getByRole("button", { name: "Claim for this Team" }));
    expect(await notifications()).toHaveTextContent(
      "Claimed Data Export for the Team 0599 Team directly",
    );
    expect(sent).toEqual([{ teamId: target.id }]);
    // An admin's Teams aren't only their own, and no list asks past the API's limit.
    expect(asked.some((q) => q.get("q") === "0599" && q.get("mine") !== "true")).toBe(true);
    expect(asked.every((q) => Number(q.get("limit")) <= 500)).toBe(true);
  });

  it("offers a Team owner every Team they own, though they're on more than a page of Teams", async () => {
    // A member of 25 Teams, the Team owner of only Yak and Zeta, the last two by name.
    const on = manyTeams(23).map((t) => ({ ...t, myRole: "member" as const }));
    const yak: Team = { ...payments, id: "7e7e7e7e-0000-4000-8000-0000000000fe", name: "Yak" };
    const zeta: Team = { ...payments, id: "7e7e7e7e-0000-4000-8000-0000000000ff", name: "Zeta" };
    useOrg();
    server.use(
      handlers.teams({ teams: [...on, yak, zeta, ...manyTeams(600).slice(23)] }),
      handlers.appRegistration(detail()),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);

    await userEvent.click(await screen.findByRole("button", { name: "Claim Data Export" }));
    const dialog = screen.getByRole("dialog", { name: "Claim the app registration Data Export" });
    // Yak is chosen, and ↓ lists both, and only them.
    const search = await teamChosen(dialog, "Yak");
    await userEvent.type(search, "{ArrowDown}");
    expect(await within(dialog).findByRole("option", { name: "Yak" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(within(dialog).getByRole("option", { name: "Zeta" })).toBeInTheDocument();
    expect(within(dialog).getAllByRole("option")).toHaveLength(2);
    expect(await within(dialog).findByText("2 Teams match.")).toBeInTheDocument();

    // Part of a name finds one.
    await userEvent.clear(search);
    await userEvent.type(search, "et");
    expect(await within(dialog).findByText("1 Team matches.")).toBeInTheDocument();
    expect(within(dialog).getAllByRole("option")).toHaveLength(1);
    await userEvent.click(within(dialog).getByRole("option", { name: "Zeta" }));
    expect(search).toHaveValue("Zeta");
    expect(search).toHaveAttribute("aria-expanded", "false");
  });
});

describe("the Team search in the Claim and Request dialogs", () => {
  // A second Team the Account owns, to pick over Payments.
  const platform: Team = {
    ...payments,
    id: "7e7e7e7e-0000-4000-8000-000000000003",
    name: "Platform",
  };

  /** Renders the app registration with Payments and Platform to pick from; what's sent, once it is. */
  function useTeamsToPick() {
    const sent: unknown[] = [];
    const record = (r: Request) => {
      void r
        .clone()
        .json()
        .then((b: unknown) => sent.push(b));
    };
    useOrg();
    server.use(
      handlers.teams({ teams: [payments, platform, billing] }),
      handlers.appRegistration(detail()),
      handlers.claimAppRegistration(
        {
          appRegistration: detail({
            appRegistration: { ...app, teamId: payments.id, teamName: payments.name },
          }),
          method: "entraOwner",
          ownerCheck: { source: "live", message: null },
        },
        record,
      ),
      handlers.createClaimRequest(request, record),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    return sent;
  }

  // Each dialog has Payments chosen; its name is replaced with part of
  // Platform's, which un-chooses it.
  it.each([
    ["Claim", "Claim for this Team", { teamId: platform.id }],
    [
      "Request",
      "Send request",
      { teamId: platform.id, justification: "Platform runs the nightly export." },
    ],
  ])(
    "sends nothing on Enter in the %s dialog's search, and Enter picks the highlighted Team",
    async (action, submit, body) => {
      const sent = useTeamsToPick();
      await userEvent.click(await screen.findByRole("button", { name: `${action} Data Export` }));
      const dialog = screen.getByRole("dialog", {
        name: `${action} the app registration Data Export`,
      });
      const search = await teamChosen(dialog, "Payments");
      const justification = within(dialog).queryByRole("textbox", { name: "Justification" });
      if (justification) await userEvent.type(justification, "Platform runs the nightly export.");
      const verb = within(dialog).getByRole("button", { name: submit });
      await userEvent.clear(search);
      // Changing the text clears the choice, so the verb waits for another.
      expect(verb).toBeDisabled();
      // Enter before the results arrive picks nothing, nor submits.
      await userEvent.type(search, "Pla{Enter}");
      // Long enough for a request it sent to have arrived.
      await new Promise((resolve) => setTimeout(resolve, 200));
      expect(sent).toEqual([]);
      expect(dialog).toBeInTheDocument();
      expect(search).toHaveValue("Pla");

      // Enter picks the highlighted Team, and doesn't submit the form either.
      expect(await within(dialog).findByText("1 Team matches.")).toBeInTheDocument();
      const option = within(dialog).getByRole("option", { name: "Platform" });
      await userEvent.keyboard("{ArrowDown}");
      expect(search).toHaveAttribute("aria-activedescendant", option.id);
      await userEvent.keyboard("{Enter}");
      expect(search).toHaveValue("Platform");
      expect(search).toHaveAttribute("aria-expanded", "false");
      expect(search).toHaveFocus();
      await new Promise((resolve) => setTimeout(resolve, 200));
      expect(sent).toEqual([]);

      await userEvent.click(verb);
      await waitFor(() => {
        expect(sent).toEqual([body]);
      });
    },
  );

  // Most browsers mark an Enter that confirms IME composition, as for
  // Japanese; Safari sends it with keyCode 229 instead.
  it.each([
    ["isComposing", { isComposing: true }],
    ["keyCode 229", { keyCode: 229 }],
  ])("doesn't pick on an Enter that confirms IME composition (%s)", async (_, init) => {
    useTeamsToPick();
    await userEvent.click(await screen.findByRole("button", { name: "Claim Data Export" }));
    const dialog = screen.getByRole("dialog", { name: "Claim the app registration Data Export" });
    const search = await teamChosen(dialog, "Payments");
    await userEvent.clear(search);
    await userEvent.type(search, "Pla");
    expect(await within(dialog).findByText("1 Team matches.")).toBeInTheDocument();
    const option = within(dialog).getByRole("option", { name: "Platform" });
    await userEvent.keyboard("{ArrowDown}");
    expect(search).toHaveAttribute("aria-activedescendant", option.id);
    fireEvent.keyDown(search, { key: "Enter", ...init });
    // Only the pick is under test: fireEvent never submits a form, and the
    // userEvent "{Enter}" tests above cover sending.
    expect(option).toHaveAttribute("aria-selected", "false");
    expect(search).toHaveValue("Pla");
  });
});
