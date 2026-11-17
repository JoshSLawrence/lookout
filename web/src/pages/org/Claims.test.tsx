import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { AppRegistration, AppRegistrationDetail, ClaimRequest, Team } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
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
  selfRotation: null,
  lookoutIsOwner: false,
  writeAccess: true,
  teamId: null,
  teamName: null,
  claimedAt: null,
  managed: false,
  deletedInEntraAt: null,
  lastSyncedAt: "2026-11-15T12:00:00Z",
  refreshedAt: null,
  clientSecretCount: 0,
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
    appRegistrationDefault: { vaultUri: null, overrides: {}, extraRecipients: [], updatedAt: null },
    canManageBindings: false,
    canSeeActivity: false,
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

function useOrg(org = fabrikam) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(org),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.teams({ teams: [payments, billing] }),
    handlers.claimRequests([]),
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
    const claim = screen.getByRole("dialog", { name: "Claim Data Export" });
    // Only the Teams the Account can manage are offered.
    expect(within(claim).getByRole("combobox", { name: "Team" })).toHaveTextContent("Payments");
    expect(within(claim).queryByRole("option", { name: "Billing" })).toBeNull();
    await userEvent.click(within(claim).getByRole("button", { name: "Claim for this Team" }));
    expect(await within(claim).findByText(/aren't one of this app registration's Entra owners/));

    await userEvent.click(within(claim).getByRole("button", { name: "Request it instead" }));
    const form = screen.getByRole("dialog", { name: "Request Data Export" });
    expect(claim).not.toBeInTheDocument();
    await userEvent.type(
      within(form).getByRole("textbox", { name: "Justification" }),
      "Payments runs the nightly export.",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Submit claim request" }));
    expect(await notifications()).toHaveTextContent("Requested Data Export for Payments.");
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
    const dialog = screen.getByRole("dialog", { name: "Claim Data Export" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Claim for this Team" }));
    const toast = await notifications();
    expect(toast).toHaveTextContent(
      "Claimed Data Export for Payments directly, as one of its Entra owners.",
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

  it("releases with confirmation, listing the Rotation bindings it deletes", async () => {
    const released: string[] = [];
    useOrg();
    const claimed = { ...app, teamId: payments.id, teamName: "Payments" };
    server.use(
      handlers.appRegistration(detail({ appRegistration: claimed })),
      handlers.releaseAppRegistration({ appRegistration: detail(), deletedBindings: [] }, (r) =>
        released.push(r.url),
      ),
    );
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    expect(await screen.findByRole("link", { name: "Payments" })).toBeInTheDocument();
    await userEvent.click(await screen.findByRole("button", { name: "Release Data Export" }));
    const form = screen.getByRole("dialog", { name: "Release Data Export" });
    expect(form).toHaveTextContent("It has no Rotation bindings, so releasing deletes none.");
    expect(form).toHaveTextContent("Nothing changes in Entra or Key Vault, and its Notes stay.");
    expect(released).toEqual([]);
    await userEvent.click(within(form).getByRole("button", { name: "Release" }));
    expect(await notifications()).toHaveTextContent("Released Data Export.");
    expect(released).toHaveLength(1);
  });

  it("lets the requester cancel their pending request", async () => {
    useOrg();
    server.use(handlers.appRegistration(detail({ claimRequests: [request] })));
    renderApp(`/o/fabrikam/app-registrations/${app.id}`);
    const section = await screen.findByRole("region", { name: "Pending claim requests" });
    expect(section).toHaveTextContent("Payments runs the nightly export.");
    expect(
      within(section).getByRole("button", { name: "Cancel the claim request of Payments" }),
    ).toBeInTheDocument();
  });
});

describe("the Requests view", () => {
  it("shows the pending count in the nav and approves with a reason", async () => {
    const approved: unknown[] = [];
    useOrg(contoso);
    server.use(
      handlers.claimRequests([request]),
      handlers.approveClaimRequest({ ...request, status: "approved" }, (r) => {
        void r
          .clone()
          .json()
          .then((b: unknown) => approved.push(b));
      }),
    );
    renderApp("/o/contoso/requests");
    expect(await screen.findByRole("link", { name: "Requests, 1 pending" })).toBeInTheDocument();
    const item = await screen.findByRole("listitem", {
      name: "Payments’s request for Data Export",
    });
    expect(item).toHaveTextContent("Payments runs the nightly export.");
    await userEvent.type(within(item).getByRole("textbox", { name: "Reason (optional)" }), "OK");
    await userEvent.click(
      within(item).getByRole("button", { name: "Approve Payments’s request for Data Export" }),
    );
    await waitFor(() => {
      expect(approved).toEqual([{ reason: "OK" }]);
    });
  });
});
