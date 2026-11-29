import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { Team, TeamEmail, TeamExtraAddress } from "../../api/client";
import { contoso, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const payments: Team = {
  id: "a0a0a0a0-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 1,
  owners: [{ id: testMeWithOrgs.account.id, displayName: "Avery Operator" }],
  myRole: "owner",
  canManage: true,
  myMembershipRequest: null,
};

const stakeholders: TeamExtraAddress = {
  id: "e0e0e0e0-0000-4000-8000-000000000001",
  address: "it-stakeholders@contoso.example",
  receives: { digest: true, routine: false, attention: false },
  addedAt: "2026-11-16T09:00:00Z",
  lastDelivery: { status: "sent", at: "2026-11-16T09:01:00Z" },
};

const oncall: TeamExtraAddress = {
  id: "e0e0e0e0-0000-4000-8000-000000000002",
  address: "payments-oncall@contoso.example",
  receives: { digest: false, routine: false, attention: false },
  addedAt: "2026-11-16T09:00:00Z",
  lastDelivery: null,
};

const vendor: TeamExtraAddress = {
  id: "e0e0e0e0-0000-4000-8000-000000000003",
  address: "ops@fabrikam.example",
  receives: { digest: true, routine: false, attention: true },
  addedAt: "2026-11-16T09:00:00Z",
  lastDelivery: { status: "failed", at: "2026-11-16T09:01:00Z" },
  blocked: "domain",
};

function managed(extraAddresses: TeamExtraAddress[]): TeamEmail {
  return {
    members: 1,
    receiving: { digest: 1, routine: 1, attention: 1 },
    canManage: true,
    choices: [
      {
        account: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
        role: "owner",
        receives: { digest: true, routine: true, attention: true },
        locked: ["attention"],
      },
    ],
    extraAddresses,
    extraAddressLimit: 20,
    allowedDomains: { anyDomain: false, domains: ["contoso.example"] },
  };
}

function useTeam(email: TeamEmail, team: Team = payments) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.team(team),
    handlers.teamMembers({ members: [] }),
    handlers.members({ members: [] }),
    handlers.teamDigest({
      cadence: "weekly",
      time: "08:00",
      weekday: "monday",
      timeZone: "UTC",
      nextDigestAt: "2026-11-23T08:00:00Z",
      canManage: team.canManage,
      canSendToSelf: team.canManage,
      recipients: 2,
      members: 1,
      membersReceiving: 1,
      extraAddresses: 1,
      sendsToRecipientsLeft: team.canManage ? 3 : null,
    }),
    handlers.teamEmail(email),
    handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    // What the Team page counts of them: nothing.
    handlers.emptySummary(),
  );
}

async function openCard() {
  renderApp(`/o/contoso/teams/${payments.id}`);
  await userEvent.click(await screen.findByRole("tab", { name: "Notifications" }));
  return screen.findByRole("region", { name: "Who gets this Team’s email" });
}

describe("A Team's extra addresses", () => {
  it("shows a Team owner each address, what it gets, and why it may get nothing", async () => {
    useTeam(managed([stakeholders, oncall, vendor]));
    const card = await openCard();
    const list = await within(card).findByRole("list", { name: "Extra addresses" });
    expect(within(card).getByRole("heading", { name: /Extra addresses/ })).toHaveTextContent(
      "Extra addresses 3 of 20",
    );
    const rows = within(list).getAllByRole("listitem");
    expect(rows.map((r) => r.getAttribute("aria-label"))).toEqual([
      "it-stakeholders@contoso.example",
      "payments-oncall@contoso.example",
      "ops@fabrikam.example",
    ]);
    const row = (name: string) => within(list).getByRole("listitem", { name });
    const first = row(stakeholders.address);
    const paused = row(oncall.address);
    const blocked = row(vendor.address);
    expect(first).toHaveTextContent("Gets 1 of 3. Last sent");
    expect(paused).toHaveTextContent("Paused. Gets nothing. Not emailed yet.");
    expect(blocked).toHaveTextContent(
      "Blocked: domain not allowedGets nothing: its domain isn’t one of the allowed domains, which Organization admins choose under Administration › Email.",
    );
    const digest = within(first).getByRole("switch", {
      name: "Team digest to it-stakeholders@contoso.example",
    });
    expect(digest).toBeChecked();
    expect(
      within(first).getByRole("switch", {
        name: "Needs attention to it-stakeholders@contoso.example",
      }),
    ).not.toBeChecked();
    // A blocked address's switches can't change until it's unblocked.
    for (const s of within(blocked).getAllByRole("switch")) expect(s).toBeDisabled();
    expect(card).toHaveTextContent("Extra addresses get what a Team owner switches on.");
  });

  it("saves a switch at once, with all three groups, Needs attention off allowed", async () => {
    const sent: unknown[] = [];
    // The save answers only when the test says, so the switch has to be on
    // before then. Answered at once, the save and the refetch after it can
    // both finish before userEvent.click returns (#383).
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const saved: TeamExtraAddress = {
      ...stakeholders,
      receives: { digest: true, routine: false, attention: true },
    };
    useTeam(managed([stakeholders]));
    server.use(
      http.patch(
        "*/api/v1/orgs/:orgSlug/teams/:teamId/email/addresses/:addressId",
        async ({ request, params }) => {
          sent.push({ id: params.addressId, body: await request.json() });
          await held;
          // Then the Team's email says what was saved, as the server's does.
          server.use(handlers.teamEmail(managed([saved])));
          return HttpResponse.json(saved);
        },
      ),
    );
    const card = await openCard();
    const attention = () =>
      within(card).getByRole("switch", {
        name: "Needs attention to it-stakeholders@contoso.example",
      });
    await userEvent.click(
      await within(card).findByRole("switch", {
        name: "Needs attention to it-stakeholders@contoso.example",
      }),
    );
    // Before the server answers.
    await waitFor(() => {
      expect(attention()).toBeChecked();
    });
    await waitFor(() => {
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
      ]);
    });
    // Still on while the save waits for its answer.
    expect(attention()).toBeChecked();
    release();
    expect(
      await screen.findByText("Needs attention to it-stakeholders@contoso.example turned on."),
    ).toBeInTheDocument();
    expect(attention()).toBeChecked();
  });

  it("isn't shown to a Team member, whose answer has none", async () => {
    useTeam(
      { members: 1, receiving: { digest: 1, routine: 1, attention: 1 }, canManage: false },
      { ...payments, myRole: "member", canManage: false },
    );
    const card = await openCard();
    await within(card).findByText(
      "Only Team owners and Organization admins see who turned what off.",
    );
    expect(within(card).queryByRole("heading", { name: /Extra addresses/ })).toBeNull();
    expect(within(card).queryByRole("button", { name: "Add an address" })).toBeNull();
    expect(card).not.toHaveTextContent("Extra addresses get what a Team owner switches on.");
  });

  it("adds an address with the Team digest only to start", async () => {
    const sent: unknown[] = [];
    useTeam(managed([]));
    server.use(
      handlers.addTeamExtraAddress(
        {
          extraAddress: {
            ...stakeholders,
            address: "service-desk@contoso.example",
            lastDelivery: null,
          },
          noticeSent: true,
        },
        (r) => {
          void r.json().then((b: unknown) => sent.push(b));
        },
      ),
    );
    const card = await openCard();
    expect(await within(card).findByText(/No extra addresses\./)).toBeInTheDocument();
    await userEvent.click(within(card).getByRole("button", { name: "Add an address" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Add an address to the Payments Team’s email",
    });
    expect(within(dialog).getByRole("checkbox", { name: /Team digest/ })).toBeChecked();
    expect(within(dialog).getByRole("checkbox", { name: /Routine updates/ })).not.toBeChecked();
    expect(within(dialog).getByRole("checkbox", { name: /Needs attention/ })).not.toBeChecked();
    const field = within(dialog).getByRole("textbox", { name: "Email address" });
    expect(field).toHaveAccessibleDescription(
      "Must be at contoso.example. Organization admins choose the allowed domains.",
    );
    await userEvent.type(field, "Service-Desk@contoso.example");
    await userEvent.click(within(dialog).getByRole("checkbox", { name: /Routine updates/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          address: "Service-Desk@contoso.example",
          receives: { digest: true, routine: true, attention: false },
        },
      ]);
    });
    expect(await screen.findByText("Added service-desk@contoso.example.")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("catches what it can before sending, and shows the server's refusals by the field", async () => {
    let posted = 0;
    useTeam(managed([stakeholders]));
    server.use(
      http.post("*/api/v1/orgs/:orgSlug/teams/:teamId/email/addresses", () => {
        posted++;
        return HttpResponse.json(
          {
            code: "is_organization_member",
            message:
              "dana@contoso.example is an Organization member. Add them to the Team, or they can set up their own Subscription.",
          },
          { status: 409 },
        );
      }),
    );
    const card = await openCard();
    await userEvent.click(await within(card).findByRole("button", { name: "Add an address" }));
    const dialog = await screen.findByRole("dialog");
    const field = within(dialog).getByRole("textbox", { name: "Email address" });
    const add = within(dialog).getByRole("button", { name: "Add address" });

    await userEvent.click(add);
    expect(field).toHaveAccessibleDescription(
      /Enter one email address, such as it-team@contoso\.example\./,
    );
    expect(field).toHaveAttribute("aria-invalid", "true");
    await userEvent.type(field, "IT <it@contoso.example>");
    await userEvent.click(add);
    expect(field).toHaveAccessibleDescription(/Enter one email address/);
    await userEvent.clear(field);
    await userEvent.type(field, "ops@fabrikam.example");
    await userEvent.click(add);
    expect(field).toHaveAccessibleDescription(
      /fabrikam\.example isn’t an allowed domain\. Ask an Organization admin to add it under Administration › Email\./,
    );
    expect(posted).toBe(0);

    await userEvent.clear(field);
    await userEvent.type(field, "dana@contoso.example");
    await userEvent.click(add);
    await waitFor(() => {
      expect(field).toHaveAccessibleDescription(/dana@contoso\.example is an Organization member/);
    });
    expect(posted).toBe(1);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("can't add a 21st", async () => {
    const full = Array.from({ length: 20 }, (_, i) => ({
      ...stakeholders,
      id: `e0e0e0e0-0000-4000-8000-0000000001${String(i).padStart(2, "0")}`,
      address: `list-${String(i)}@contoso.example`,
    }));
    useTeam(managed(full));
    const card = await openCard();
    expect(await within(card).findByRole("button", { name: "Add an address" })).toBeDisabled();
  });

  it("says why an address gets nothing while no domain is allowed", async () => {
    useTeam({
      ...managed([{ ...stakeholders, blocked: "domain" }]),
      allowedDomains: { anyDomain: false, domains: [] },
    });
    const card = await openCard();
    const add = await within(card).findByRole("button", { name: "Add an address" });
    expect(add).toBeDisabled();
    expect(add).toHaveAttribute("title", expect.stringMatching(/No domain is allowed/));
    const row = within(card).getByRole("listitem", { name: stakeholders.address });
    expect(row).toHaveTextContent("Blocked: domain not allowed");
    // Its switches are off limits until its domain is allowed again.
    for (const s of within(row).getAllByRole("switch")) expect(s).toBeDisabled();
  });

  it("takes an address in any of the allowed domains, or any with Any domain", async () => {
    const sent: string[] = [];
    useTeam({
      ...managed([]),
      allowedDomains: { anyDomain: false, domains: ["contoso.example", "fabrikam.example"] },
    });
    server.use(
      handlers.addTeamExtraAddress(
        { extraAddress: { ...stakeholders, address: "ops@Fabrikam.example" }, noticeSent: true },
        (r) => {
          void r.json().then((b: { address: string }) => sent.push(b.address));
        },
      ),
    );
    const card = await openCard();
    await userEvent.click(await within(card).findByRole("button", { name: "Add an address" }));
    const dialog = await screen.findByRole("dialog");
    const field = within(dialog).getByRole("textbox", { name: "Email address" });
    expect(field).toHaveAccessibleDescription(
      "Must be at contoso.example or fabrikam.example. Organization admins choose the allowed domains.",
    );
    await userEvent.type(field, "ops@eu.fabrikam.example");
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    expect(field).toHaveAccessibleDescription(/eu\.fabrikam\.example isn’t an allowed domain/);
    await userEvent.clear(field);
    await userEvent.type(field, "ops@Fabrikam.example");
    await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
    await waitFor(() => {
      expect(sent).toEqual(["ops@Fabrikam.example"]);
    });
  });

  it("removes an address after asking", async () => {
    let removed = "";
    useTeam(managed([stakeholders]));
    server.use(
      handlers.removeTeamExtraAddress((_r, params) => {
        removed = params.addressId ?? "";
      }),
    );
    const card = await openCard();
    await userEvent.click(
      await within(card).findByRole("button", { name: "Remove it-stakeholders@contoso.example" }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("It stops getting the Payments Team’s email at once.");
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Remove it-stakeholders@contoso.example" }),
    );
    await waitFor(() => {
      expect(removed).toBe(stakeholders.id);
    });
    expect(await screen.findByText("Removed it-stakeholders@contoso.example.")).toBeInTheDocument();
  });
});
