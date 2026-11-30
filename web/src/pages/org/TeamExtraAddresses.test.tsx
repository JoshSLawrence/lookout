import { focusManager } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it } from "vitest";

import type { Team, TeamEmail, TeamEmailReceives, TeamExtraAddress } from "../../api/client";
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

/**
 * The Team's extra addresses as the server keeps them, in its order, by
 * address ignoring case: the Team's email answers with them, and each save,
 * addition and removal changes them once it answers. The saves numbered in
 * held, the first by default, wait for release, or releaseSave for one of
 * them, so they're still out while other changes answer at once, and
 * those numbered in failed are refused instead. Each load of the Team's
 * email says whether a held save was still out when it came, and answers
 * with the addresses as they were when it came. holdLoads makes the loads
 * after it wait for the function it returns, until it's called again.
 */
function useServerAddresses(addresses: TeamExtraAddress[], held = [1], failed: number[] = []) {
  let saved = structuredClone(addresses);
  const sent: { id: string; body: TeamEmailReceives }[] = [];
  const loads: ("held" | "free")[] = [];
  let holding = 0;
  const opens = new Map<number, () => void>();
  const gates = new Map(
    held.map((n) => [
      n,
      new Promise<void>((resolve) => {
        opens.set(n, resolve);
      }),
    ]),
  );
  const releaseSave = (n: number) => {
    opens.get(n)?.();
  };
  const release = () => {
    held.forEach(releaseSave);
  };
  const byAddress = (a: TeamExtraAddress, b: TeamExtraAddress) =>
    a.address.toLowerCase().localeCompare(b.address.toLowerCase()) || a.id.localeCompare(b.id);
  let loadGate: Promise<void> | undefined;
  const holdLoads = () => {
    let open = () => {};
    const mine = new Promise<void>((resolve) => {
      open = resolve;
    });
    loadGate = mine;
    return () => {
      if (loadGate === mine) loadGate = undefined;
      open();
    };
  };
  const base = "*/api/v1/orgs/:orgSlug/teams/:teamId/email";
  server.use(
    http.get(base, async () => {
      loads.push(holding > 0 ? "held" : "free");
      const answer = managed([...saved].sort(byAddress));
      if (loadGate) await loadGate;
      return HttpResponse.json(answer);
    }),
    http.patch(`${base}/addresses/:addressId`, async ({ request, params }) => {
      const id = String(params.addressId);
      const body = (await request.json()) as TeamEmailReceives;
      sent.push({ id, body });
      const n = sent.length;
      const gate = gates.get(n);
      if (gate) {
        holding++;
        await gate;
        holding--;
      }
      if (failed.includes(n)) {
        return HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t save that. Try again." },
          { status: 500 },
        );
      }
      saved = saved.map((x) => (x.id === id ? { ...x, receives: body } : x));
      return HttpResponse.json(saved.find((x) => x.id === id));
    }),
    http.post(`${base}/addresses`, async ({ request }) => {
      const body = (await request.json()) as { address: string; receives: TeamEmailReceives };
      const added: TeamExtraAddress = {
        id: "e0e0e0e0-0000-4000-8000-000000000009",
        address: body.address,
        receives: body.receives,
        addedAt: "2026-11-16T10:00:00Z",
        lastDelivery: null,
      };
      saved = [...saved, added];
      return HttpResponse.json({ extraAddress: added, noticeSent: true }, { status: 201 });
    }),
    http.delete(`${base}/addresses/:addressId`, ({ params }) => {
      saved = saved.filter((x) => x.id !== String(params.addressId));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return { sent, loads, release, releaseSave, holdLoads };
}

/**
 * Opens the Team's Notifications tab. loaded waits until the Team's email
 * has loaded at least count times since, and the last load is in the
 * cache, which the page shows from. Two changes that finish close together
 * can both reload, which is harmless.
 */
async function openCardWithClient(loads: unknown[]) {
  const { queryClient } = renderApp(`/o/contoso/teams/${payments.id}`);
  await userEvent.click(await screen.findByRole("tab", { name: "Notifications" }));
  const card = await screen.findByRole("region", { name: "Who gets this Team’s email" });
  await within(card).findByRole("list", { name: "Extra addresses" });
  const opened = loads.length;
  const loaded = async (count: number) => {
    await waitFor(() => {
      expect(loads.length - opened).toBeGreaterThanOrEqual(count);
    });
    await waitFor(() => {
      expect(
        queryClient.getQueryState(["orgs", "contoso", "teams", payments.id, "email"])?.fetchStatus,
      ).toBe("idle");
    });
  };
  return { card, loaded, queryClient };
}

const switchTo = (card: HTMLElement, group: string, address: string) =>
  within(card).getByRole("switch", { name: `${group} to ${address}` });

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

  // #385: another address's change reloaded the Team while the first's
  // save was out, which showed its old values, and the next press on it
  // saved them back.
  describe("while one address's save is out", () => {
    afterEach(() => {
      focusManager.setFocused(undefined);
    });

    it("keeps its change through another's save, and builds its next one on it", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads, release } = useServerAddresses([stakeholders, oncall]);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      expect(
        await screen.findByText("Team digest to payments-oncall@contoso.example turned on."),
      ).toBeInTheDocument();
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(switchTo(card, "Team digest", oncall.address)).toBeChecked();

      // A second press on the first address keeps its Needs attention on.
      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      release();
      // A load once both are in, and none while the first was out.
      await loaded(1);
      expect(loads.filter((l) => l === "held")).toEqual([]);
      expect(
        await screen.findByText("Routine updates to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
        { id: oncall.id, body: { digest: true, routine: false, attention: false } },
        { id: stakeholders.id, body: { digest: true, routine: true, attention: true } },
      ]);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(switchTo(card, "Routine updates", stakeholders.address)).toBeChecked();
    });

    it("keeps its change through a reload when the window is focused again", async () => {
      useTeam(managed([stakeholders]));
      const { sent, loads, release } = useServerAddresses([stakeholders]);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      // The reload has the address as it was before the save.
      await loaded(1);
      expect(loads).toContain("held");
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();

      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      release();
      expect(
        await screen.findByText("Routine updates to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
        { id: stakeholders.id, body: { digest: true, routine: true, attention: true } },
      ]);
      await loaded(2);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(switchTo(card, "Routine updates", stakeholders.address)).toBeChecked();
    });

    it("reloads once two saves that finish together are in", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads, release } = useServerAddresses([stakeholders, oncall], [1, 2]);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      await waitFor(() => {
        expect(sent).toHaveLength(2);
      });
      // Both answer from one release.
      release();
      expect(
        await screen.findByText("Needs attention to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      expect(
        await screen.findByText("Team digest to payments-oncall@contoso.example turned on."),
      ).toBeInTheDocument();
      await loaded(1);
      expect(loads.filter((l) => l === "held")).toEqual([]);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(switchTo(card, "Team digest", oncall.address)).toBeChecked();
    });

    // The reload a save starts, after one while it was out, can take a
    // while: until it's in, the page shows what the save sent.
    it("keeps its change once its save is in, before the reload after it is", async () => {
      useTeam(managed([stakeholders]));
      const { sent, loads, release, holdLoads } = useServerAddresses([stakeholders]);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      // A reload while it's out puts the address as it was in the cache.
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await loaded(1);
      expect(loads).toContain("held");
      const releaseLoads = holdLoads();
      release();
      expect(
        await screen.findByText("Needs attention to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      // The reload after the save has started, and waits.
      await waitFor(() => {
        expect(loads.length).toBeGreaterThanOrEqual(3);
      });
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();

      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      expect(
        await screen.findByText("Routine updates to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
        { id: stakeholders.id, body: { digest: true, routine: true, attention: true } },
      ]);
      releaseLoads();
      await loaded(3);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(switchTo(card, "Routine updates", stakeholders.address)).toBeChecked();
    });

    // A load while the first save was out left the address as it was in
    // the cache, which the second save read as what to put back if it's
    // refused, though the first saved over it.
    it("puts back what the save ahead saved when the next is refused", async () => {
      useTeam(managed([stakeholders]));
      const { sent, loads, release, holdLoads } = useServerAddresses([stakeholders], [1], [2]);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await loaded(1);
      expect(loads).toContain("held");
      // The second waits behind the first, and is refused.
      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      const releaseLoads = holdLoads();
      release();
      expect(
        await within(card).findByText("Lookout couldn’t save that. Try again."),
      ).toBeInTheDocument();
      await waitFor(() => {
        expect(switchTo(card, "Routine updates", stakeholders.address)).not.toBeChecked();
      });
      // The first was saved, so Needs attention stays on.
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();

      await userEvent.click(switchTo(card, "Team digest", stakeholders.address));
      expect(
        await screen.findByText("Team digest to it-stakeholders@contoso.example turned off."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
        { id: stakeholders.id, body: { digest: true, routine: true, attention: true } },
        { id: stakeholders.id, body: { digest: false, routine: false, attention: true } },
      ]);
      releaseLoads();
      await loaded(2);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(switchTo(card, "Team digest", stakeholders.address)).not.toBeChecked();
    });

    it("shows the save after a failed one once both are in, before the reload is", async () => {
      useTeam(managed([stakeholders]));
      const { sent, loads, release, holdLoads } = useServerAddresses([stakeholders], [1], [1]);
      const { card, loaded } = await openCardWithClient(loads);
      // The first is refused; the second waits behind it, and is saved.
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      const releaseLoads = holdLoads();
      release();
      expect(
        await screen.findByText("Routine updates to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      // The row's error follows its newest save, so only the toast says
      // which was saved.
      expect(
        screen.queryByText("Needs attention to it-stakeholders@contoso.example turned on."),
      ).toBeNull();
      // The reload after them has started, and waits.
      await waitFor(() => {
        expect(loads.length).toBeGreaterThanOrEqual(2);
      });
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(switchTo(card, "Routine updates", stakeholders.address)).toBeChecked();

      await userEvent.click(switchTo(card, "Team digest", stakeholders.address));
      expect(
        await screen.findByText("Team digest to it-stakeholders@contoso.example turned off."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
        { id: stakeholders.id, body: { digest: true, routine: true, attention: true } },
        { id: stakeholders.id, body: { digest: false, routine: true, attention: true } },
      ]);
      releaseLoads();
      await loaded(2);
      expect(switchTo(card, "Team digest", stakeholders.address)).not.toBeChecked();
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
    });

    // A load in flight when a save answers read the address before it was
    // saved, and can land after the save shows what it sent.
    it("drops a load that read it before it was saved, while another's save is out", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads, release, releaseSave, holdLoads } = useServerAddresses(
        [stakeholders, oncall],
        [1, 2],
      );
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      await waitFor(() => {
        expect(sent).toHaveLength(2);
      });
      const releaseStale = holdLoads();
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(2);
      });
      // The first answers; the other is still out, so nothing reloads.
      releaseSave(1);
      expect(
        await screen.findByText("Needs attention to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      releaseStale();
      await loaded(1);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();

      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      expect(
        await screen.findByText("Routine updates to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      expect(sent[2]).toEqual({
        id: stakeholders.id,
        body: { digest: true, routine: true, attention: true },
      });
      release();
      expect(
        await screen.findByText("Team digest to payments-oncall@contoso.example turned on."),
      ).toBeInTheDocument();
      await loaded(2);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
    });

    it("drops a load that read it before it was saved, which could land before the reload after", async () => {
      useTeam(managed([stakeholders]));
      const { sent, loads, release, holdLoads } = useServerAddresses([stakeholders]);
      const { card, loaded, queryClient } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      const releaseStale = holdLoads();
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(2);
      });
      // The reload after the save waits. The one in flight is let go once
      // the save has answered, before that reload starts: dropped by then,
      // it can't land, but without the drop it would, in that gap.
      const releaseLater = holdLoads();
      const unsubscribe = queryClient.getMutationCache().subscribe((event) => {
        if (event.type === "updated" && event.action.type === "success") {
          unsubscribe();
          releaseStale();
        }
      });
      release();
      expect(
        await screen.findByText("Needs attention to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      await waitFor(() => {
        expect(loads).toHaveLength(3);
      });
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();

      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      expect(
        await screen.findByText("Routine updates to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
        { id: stakeholders.id, body: { digest: true, routine: true, attention: true } },
      ]);
      releaseLater();
      await loaded(3);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
    });

    it("drops a load that read a removed address before it went", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads, release, holdLoads } = useServerAddresses([stakeholders, oncall]);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      const releaseStale = holdLoads();
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(2);
      });
      await userEvent.click(
        within(card).getByRole("button", { name: "Remove payments-oncall@contoso.example" }),
      );
      await userEvent.click(
        within(await screen.findByRole("dialog")).getByRole("button", {
          name: "Remove payments-oncall@contoso.example",
        }),
      );
      expect(
        await screen.findByText("Removed payments-oncall@contoso.example."),
      ).toBeInTheDocument();
      releaseStale();
      await loaded(1);
      expect(within(card).queryByRole("listitem", { name: oncall.address })).toBeNull();
      release();
      expect(
        await screen.findByText("Needs attention to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      await loaded(2);
      expect(within(card).queryByRole("listitem", { name: oncall.address })).toBeNull();
    });

    it("drops a load that read the list before an address was added", async () => {
      useTeam(managed([stakeholders]));
      const { sent, loads, release, holdLoads } = useServerAddresses([stakeholders]);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      const releaseStale = holdLoads();
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(2);
      });
      await userEvent.click(within(card).getByRole("button", { name: "Add an address" }));
      const dialog = await screen.findByRole("dialog");
      await userEvent.type(
        within(dialog).getByRole("textbox", { name: "Email address" }),
        "service-desk@contoso.example",
      );
      await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
      expect(await screen.findByText("Added service-desk@contoso.example.")).toBeInTheDocument();
      releaseStale();
      await loaded(1);
      expect(
        within(card).getByRole("listitem", { name: "service-desk@contoso.example" }),
      ).toBeInTheDocument();
      release();
      expect(
        await screen.findByText("Needs attention to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      await loaded(2);
      expect(
        within(card).getByRole("listitem", { name: "service-desk@contoso.example" }),
      ).toBeInTheDocument();
    });

    it("keeps its change when another address is removed, which goes at once", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads, release } = useServerAddresses([stakeholders, oncall]);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      await userEvent.click(
        within(card).getByRole("button", { name: "Remove payments-oncall@contoso.example" }),
      );
      await userEvent.click(
        within(await screen.findByRole("dialog")).getByRole("button", {
          name: "Remove payments-oncall@contoso.example",
        }),
      );
      expect(
        await screen.findByText("Removed payments-oncall@contoso.example."),
      ).toBeInTheDocument();
      expect(within(card).queryByRole("listitem", { name: oncall.address })).toBeNull();
      expect(within(card).getByRole("heading", { name: /Extra addresses/ })).toHaveTextContent(
        "Extra addresses 1 of 20",
      );
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      release();
      expect(
        await screen.findByText("Needs attention to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      await loaded(1);
      expect(loads.filter((l) => l === "held")).toEqual([]);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(within(card).queryByRole("listitem", { name: oncall.address })).toBeNull();
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
      ]);
    });

    it("keeps its change when another address is added, which shows at once in its place", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads, release } = useServerAddresses([stakeholders, oncall]);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      await userEvent.click(within(card).getByRole("button", { name: "Add an address" }));
      const dialog = await screen.findByRole("dialog");
      await userEvent.type(
        within(dialog).getByRole("textbox", { name: "Email address" }),
        "Help-Desk@contoso.example",
      );
      await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
      expect(await screen.findByText("Added Help-Desk@contoso.example.")).toBeInTheDocument();
      // Before the other save is in: where the server puts it, by address.
      const order = () =>
        within(within(card).getByRole("list", { name: "Extra addresses" }))
          .getAllByRole("listitem")
          .map((r) => r.getAttribute("aria-label"));
      expect(order()).toEqual(["Help-Desk@contoso.example", stakeholders.address, oncall.address]);
      expect(within(card).getByRole("heading", { name: /Extra addresses/ })).toHaveTextContent(
        "Extra addresses 3 of 20",
      );
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      release();
      expect(
        await screen.findByText("Needs attention to it-stakeholders@contoso.example turned on."),
      ).toBeInTheDocument();
      await loaded(1);
      expect(loads.filter((l) => l === "held")).toEqual([]);
      expect(order()).toEqual(["Help-Desk@contoso.example", stakeholders.address, oncall.address]);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
      ]);
    });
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
