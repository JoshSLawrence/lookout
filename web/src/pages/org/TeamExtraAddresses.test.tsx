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

/** A switch of an extra address, by its name, saved or not. */
const switchTo = (card: HTMLElement, group: string, address: string) =>
  within(card).getByRole("switch", {
    name: new RegExp(`^${group} to ${address.replaceAll(".", "\\.")}( not saved)?$`),
  });

/** The Notifications tab's one settings form, which has the extra addresses' switches. */
const theForm = () => screen.getByRole("form", { name: "Team notifications of Payments" });
const bar = () => within(theForm()).queryByRole("region", { name: "Unsaved changes" });
const theBar = () => within(theForm()).getByRole("region", { name: "Unsaved changes" });
const saveButton = () => within(theBar()).getByRole("button", { name: "Save" });
/** The form's own status line, which says what each change and Save did. */
function formStatus() {
  const status = theForm().querySelector<HTMLElement>(':scope > p[role="status"]');
  if (!status) throw new Error("no status line");
  return status;
}
const emailKey = ["orgs", "contoso", "teams", payments.id, "email"];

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

  it("changes nothing until Save, which sends each address changed, all three groups", async () => {
    useTeam(managed([stakeholders, oncall]));
    const { sent, loads } = useServerAddresses([stakeholders, oncall], []);
    const { card, loaded } = await openCardWithClient(loads);
    // Its switches are the tab's form's, with the Team digest's settings.
    expect(theForm()).toContainElement(card);
    expect(bar()).toBeNull();
    await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
    await userEvent.click(switchTo(card, "Team digest", oncall.address));
    expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
    expect(switchTo(card, "Needs attention", stakeholders.address)).toHaveAccessibleName(
      "Needs attention to it-stakeholders@contoso.example not saved",
    );
    // Its row says what it gets as the switches show.
    expect(within(card).getByRole("listitem", { name: oncall.address })).toHaveTextContent(
      "Gets 1 of 3.",
    );
    expect(theBar()).toHaveTextContent("2 unsaved changes");
    expect(sent).toEqual([]);

    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 2 changes.");
    });
    // Needs attention off is allowed, as its Team owners always get it.
    expect(sent).toEqual([
      { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
      { id: oncall.id, body: { digest: true, routine: false, attention: false } },
    ]);
    // The bar says it: there's no toast.
    expect(screen.queryByText(/turned on\./)).toBeNull();
    // Save has gone with the bar's buttons: focus is back on the switch
    // that last had it.
    expect(switchTo(card, "Team digest", oncall.address)).toHaveFocus();
    await loaded(1);
    expect(switchTo(card, "Needs attention", stakeholders.address)).toHaveAccessibleName(
      "Needs attention to it-stakeholders@contoso.example",
    );
    expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
    expect(switchTo(card, "Team digest", oncall.address)).toBeChecked();
  });

  it("sends nothing for a switch pressed back, and puts every switch back on Discard", async () => {
    useTeam(managed([stakeholders, oncall]));
    const { sent, loads } = useServerAddresses([stakeholders, oncall], []);
    const { card } = await openCardWithClient(loads);
    await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
    await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
    expect(bar()).toBeNull();
    await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
    await userEvent.click(switchTo(card, "Team digest", oncall.address));
    expect(theBar()).toHaveTextContent("2 unsaved changes");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Discard" }));
    expect(bar()).toBeNull();
    expect(formStatus()).toHaveTextContent("Discarded 2 changes.");
    // Discard has gone with the bar: focus is back on the switch that last had it.
    expect(switchTo(card, "Team digest", oncall.address)).toHaveFocus();
    expect(switchTo(card, "Routine updates", stakeholders.address)).not.toBeChecked();
    expect(switchTo(card, "Team digest", oncall.address)).not.toBeChecked();
    expect(sent).toEqual([]);
  });

  // #385: two groups turned on for one address both stay on, once saved.
  it("saves two groups turned on for one address in one request, and both stay on", async () => {
    useTeam(managed([stakeholders]));
    const { sent, loads } = useServerAddresses([stakeholders], []);
    const { card, loaded } = await openCardWithClient(loads);
    await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
    await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 2 changes.");
    });
    expect(sent).toEqual([
      { id: stakeholders.id, body: { digest: true, routine: true, attention: true } },
    ]);
    await loaded(1);
    expect(switchTo(card, "Routine updates", stakeholders.address)).toBeChecked();
    expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
    expect(within(card).getByRole("listitem", { name: stakeholders.address })).toHaveTextContent(
      "Gets 3 of 3.",
    );
  });

  it("while it saves, disables every switch, and starts no second save", async () => {
    useTeam(managed([stakeholders]));
    const { sent, loads, release } = useServerAddresses([stakeholders]);
    const { card } = await openCardWithClient(loads);
    await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(theBar()).toHaveTextContent("Saving 1 change…");
    expect(switchTo(card, "Routine updates", stakeholders.address)).toBeDisabled();
    expect(within(card).getByRole("button", { name: "Add an address" })).toBeDisabled();
    // Save keeps focus, and its press does nothing more.
    await userEvent.click(within(theBar()).getByRole("button", { name: /^Sav/ }));
    release();
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(sent).toHaveLength(1);
    expect(switchTo(card, "Routine updates", stakeholders.address)).toBeEnabled();
  });

  it("keeps what saved and what didn't apart, when one address's save is refused", async () => {
    useTeam(managed([stakeholders, oncall]));
    const { sent, loads } = useServerAddresses([stakeholders, oncall], [], [2]);
    const { card } = await openCardWithClient(loads);
    await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
    await userEvent.click(switchTo(card, "Team digest", oncall.address));
    await userEvent.click(saveButton());
    const alert = await within(theBar()).findByRole("alert");
    expect(alert).toHaveTextContent(
      "Saved 1 of 2 changes.What payments-oncall@contoso.example gets didn’t save: Lookout couldn’t save that. Try again.",
    );
    // What saved is saved; what didn't keeps its mark, and says why under its row.
    expect(switchTo(card, "Needs attention", stakeholders.address)).toHaveAccessibleName(
      "Needs attention to it-stakeholders@contoso.example",
    );
    expect(switchTo(card, "Team digest", oncall.address)).toHaveAccessibleName(
      "Team digest to payments-oncall@contoso.example not saved",
    );
    expect(switchTo(card, "Team digest", oncall.address)).toBeChecked();
    expect(
      within(within(card).getByRole("listitem", { name: oncall.address })).getByText(
        "Lookout couldn’t save that. Try again.",
      ),
    ).toBeInTheDocument();
    expect(theBar()).toHaveTextContent("1 unsaved change");

    // Save sends only what's left.
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(sent.map((x) => x.id)).toEqual([stakeholders.id, oncall.id, oncall.id]);
  });

  it("reloads the Team after a save, for what an address changes elsewhere", async () => {
    let digestLoads = 0;
    useTeam(managed([stakeholders]));
    const { loads } = useServerAddresses([stakeholders], []);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/digest", () => {
        digestLoads++;
        return HttpResponse.json({
          cadence: "weekly",
          time: "08:00",
          weekday: "monday",
          timeZone: "UTC",
          nextDigestAt: "2026-11-23T08:00:00Z",
          canManage: true,
          canSendToSelf: true,
          recipients: 2,
          members: 1,
          membersReceiving: 1,
          extraAddresses: 1,
          sendsToRecipientsLeft: 3,
        });
      }),
    );
    const { card, loaded } = await openCardWithClient(loads);
    const before = digestLoads;
    await userEvent.click(switchTo(card, "Team digest", stakeholders.address));
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    await loaded(1);
    // The Team digest's count of recipients, among the rest of the Team.
    expect(digestLoads).toBeGreaterThan(before);
  });

  // #385: a reload of the Team's email answered during the save, with the
  // address as it was before it, and showed that.
  describe("with a reload of the Team's email out as it saves", () => {
    afterEach(() => {
      focusManager.setFocused(undefined);
    });

    it("keeps what it saved when a reload on focus, sent during the save, answers after it", async () => {
      useTeam(managed([stakeholders]));
      const { sent, loads, release, holdLoads } = useServerAddresses([stakeholders]);
      const { card, loaded, queryClient } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      // A reload on focus, while the save is out, reads the address from
      // before it, and is held until after the save.
      const releaseStale = holdLoads();
      const before = loads.length;
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(before + 1);
      });
      expect(loads.at(-1)).toBe("held");
      // Loads after it answer at once.
      holdLoads()();
      release();
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      releaseStale();
      await loaded(1);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(
        queryClient
          .getQueryData<TeamEmail>(emailKey)
          ?.extraAddresses?.find((x) => x.id === stakeholders.id)?.receives,
      ).toEqual({ digest: true, routine: false, attention: true });

      // The next change builds on it.
      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(sent).toHaveLength(2);
      });
      expect(sent[1]).toEqual({
        id: stakeholders.id,
        body: { digest: true, routine: true, attention: true },
      });
    });

    it("drops a load from before the save that would land between two addresses' answers", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads, releaseSave, holdLoads } = useServerAddresses(
        [stakeholders, oncall],
        [1, 2],
      );
      const { card, queryClient } = await openCardWithClient(loads);
      const cached = (id: string) =>
        queryClient.getQueryData<TeamEmail>(emailKey)?.extraAddresses?.find((x) => x.id === id)
          ?.receives;
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(sent).toHaveLength(2);
      });
      // A reload on focus reads the list from before both saves, and is held.
      const releaseStale = holdLoads();
      const before = loads.length;
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(before + 1);
      });
      // Every load after it fails, so only what the saves answered can show
      // what's saved.
      server.use(
        http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/email", () =>
          HttpResponse.json(
            { code: "internal", message: "Lookout couldn’t load that." },
            { status: 500 },
          ),
        ),
      );
      // The first answers, then the old load is let go while the other is
      // still out.
      releaseSave(1);
      await waitFor(() => {
        expect(cached(stakeholders.id)).toEqual({ digest: true, routine: false, attention: true });
      });
      releaseStale();
      await waitFor(() => {
        expect(queryClient.getQueryState(emailKey)?.fetchStatus).toBe("idle");
      });
      releaseSave(2);
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 2 changes.");
      });
      expect(cached(stakeholders.id)).toEqual({ digest: true, routine: false, attention: true });
      expect(cached(oncall.id)).toEqual({ digest: true, routine: false, attention: false });
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(switchTo(card, "Team digest", oncall.address)).toBeChecked();
    });

    it("shows what it saved, from the answer, when the reload after it fails", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads } = useServerAddresses([stakeholders, oncall], []);
      const { card, queryClient } = await openCardWithClient(loads);
      // Every load from now on fails, so only the save's answer can show it.
      server.use(
        http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/email", () =>
          HttpResponse.json(
            { code: "internal", message: "Lookout couldn’t load that." },
            { status: 500 },
          ),
        ),
      );
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      expect(sent).toHaveLength(1);
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(
        queryClient
          .getQueryData<TeamEmail>(emailKey)
          ?.extraAddresses?.find((x) => x.id === stakeholders.id)?.receives,
      ).toEqual({ digest: true, routine: false, attention: true });
      // The other address is as it was.
      expect(switchTo(card, "Team digest", oncall.address)).not.toBeChecked();
    });
  });

  describe("with changes unsaved, Add and Remove happen at once in their dialogs", () => {
    it("removes an address with its own change, and keeps another's", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads } = useServerAddresses([stakeholders, oncall], []);
      const { card } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      expect(theBar()).toHaveTextContent("2 unsaved changes");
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
      // Its change went with it; the other is still to save.
      expect(theBar()).toHaveTextContent("1 unsaved change");
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(sent).toEqual([]);
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
      ]);
    });

    /**
     * Holds each DELETE until release is called, then answers as answer
     * says, or else as the server set up by useServerAddresses does.
     */
    function holdRemovals(answer: () => Response | undefined = () => undefined) {
      let release = () => {};
      const gate = new Promise<void>((resolve) => {
        release = resolve;
      });
      server.use(
        http.delete("*/api/v1/orgs/:orgSlug/teams/:teamId/email/addresses/:addressId", async () => {
          await gate;
          return answer();
        }),
      );
      return { release };
    }

    async function confirmRemove(card: HTMLElement, address: string) {
      await userEvent.click(within(card).getByRole("button", { name: `Remove ${address}` }));
      await userEvent.click(
        within(await screen.findByRole("dialog")).getByRole("button", {
          name: `Remove ${address}`,
        }),
      );
    }

    it("leaves an address out once its removal is confirmed: a Save meanwhile neither counts nor sends it", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads } = useServerAddresses([stakeholders, oncall], []);
      const { release } = holdRemovals();
      const { card } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      expect(theBar()).toHaveTextContent("2 unsaved changes");
      await confirmRemove(card, oncall.address);
      // Its DELETE is still out: its change has gone from the form already.
      expect(theBar()).toHaveTextContent("1 unsaved change");
      expect(switchTo(card, "Team digest", oncall.address)).toBeDisabled();
      expect(switchTo(card, "Team digest", oncall.address)).not.toBeChecked();
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: false, attention: true } },
      ]);
      release();
      expect(
        await screen.findByText("Removed payments-oncall@contoso.example."),
      ).toBeInTheDocument();
      expect(within(card).queryByRole("listitem", { name: oncall.address })).toBeNull();
      expect(sent).toHaveLength(1);
    });

    it("puts an address back in the form, as saved, when its removal fails", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads } = useServerAddresses([stakeholders, oncall], []);
      const { release } = holdRemovals(() =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t remove that. Try again." },
          { status: 500 },
        ),
      );
      const { card } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      await confirmRemove(card, oncall.address);
      expect(bar()).toBeNull();
      release();
      const row = within(card).getByRole("listitem", { name: oncall.address });
      expect(
        await within(row).findByText("Lookout couldn’t remove that. Try again."),
      ).toBeInTheDocument();
      // Its change went with the removal; a new one counts, and saves.
      expect(switchTo(card, "Team digest", oncall.address)).toBeEnabled();
      expect(switchTo(card, "Team digest", oncall.address)).not.toBeChecked();
      await userEvent.click(switchTo(card, "Routine updates", oncall.address));
      expect(theBar()).toHaveTextContent("1 unsaved change");
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      expect(sent).toEqual([
        { id: oncall.id, body: { digest: false, routine: true, attention: false } },
      ]);
    });

    it("no longer says why an address didn't save once it's being removed", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { loads } = useServerAddresses([stakeholders, oncall], [], [1, 2]);
      holdRemovals();
      const { card } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      await userEvent.click(saveButton());
      const alert = await within(theBar()).findByRole("alert");
      expect(alert).toHaveTextContent("What payments-oncall@contoso.example gets didn’t save");
      await confirmRemove(card, oncall.address);
      // Only the address that's staying is said not to have saved.
      expect(within(theBar()).getByRole("alert").textContent).toBe(
        "Nothing was saved.What it-stakeholders@contoso.example gets didn’t save: Lookout couldn’t save that. Try again.Your changes are still here.",
      );
      expect(theBar()).toHaveTextContent("1 unsaved change");
      expect(
        within(within(card).getByRole("listitem", { name: oncall.address })).queryByText(
          "Lookout couldn’t save that. Try again.",
        ),
      ).toBeNull();
    });

    it("says why its removal failed under it, not why an earlier Save didn't save it", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { loads } = useServerAddresses([stakeholders, oncall], [], [1, 2]);
      const { release } = holdRemovals(() =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t remove that. Try again." },
          { status: 500 },
        ),
      );
      const { card } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      await userEvent.click(saveButton());
      await within(theBar()).findByRole("alert");
      await confirmRemove(card, oncall.address);
      release();
      const row = within(card).getByRole("listitem", { name: oncall.address });
      expect(
        await within(row).findByText("Lookout couldn’t remove that. Try again."),
      ).toBeInTheDocument();
      // Back in the form, with nothing said of the Save before.
      expect(within(row).queryByText("Lookout couldn’t save that. Try again.")).toBeNull();
      expect(within(theBar()).getByRole("alert").textContent).toBe(
        "Nothing was saved.What it-stakeholders@contoso.example gets didn’t save: Lookout couldn’t save that. Try again.Your changes are still here.",
      );
      expect(theBar()).toHaveTextContent("1 unsaved change");
    });

    it("says nothing of an earlier failure under an address added again after it was removed", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { loads } = useServerAddresses([stakeholders, oncall], [], [1]);
      const { card } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(switchTo(card, "Team digest", oncall.address));
      await userEvent.click(saveButton());
      // stakeholders' is sent first, and refused.
      expect(await within(theBar()).findByRole("alert")).toHaveTextContent(
        "What it-stakeholders@contoso.example gets didn’t save",
      );
      await confirmRemove(card, stakeholders.address);
      expect(
        await screen.findByText("Removed it-stakeholders@contoso.example."),
      ).toBeInTheDocument();
      await userEvent.click(within(card).getByRole("button", { name: "Add an address" }));
      const dialog = await screen.findByRole("dialog");
      await userEvent.type(
        within(dialog).getByRole("textbox", { name: "Email address" }),
        stakeholders.address,
      );
      await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
      expect(await screen.findByText(`Added ${stakeholders.address}.`)).toBeInTheDocument();
      const again = within(card).getByRole("listitem", { name: stakeholders.address });
      expect(within(again).queryByText("Lookout couldn’t save that. Try again.")).toBeNull();
      expect(bar()).toBeNull();
    });

    it("adds an address, which shows at once in its place, and keeps the others' changes unsaved", async () => {
      useTeam(managed([stakeholders, oncall]));
      const { sent, loads } = useServerAddresses([stakeholders, oncall], []);
      const { card, loaded } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Needs attention", stakeholders.address));
      await userEvent.click(within(card).getByRole("button", { name: "Add an address" }));
      const dialog = await screen.findByRole("dialog");
      await userEvent.type(
        within(dialog).getByRole("textbox", { name: "Email address" }),
        "Help-Desk@contoso.example",
      );
      await userEvent.click(within(dialog).getByRole("button", { name: "Add address" }));
      expect(await screen.findByText("Added Help-Desk@contoso.example.")).toBeInTheDocument();
      // Where the server puts it, by address.
      const order = () =>
        within(within(card).getByRole("list", { name: "Extra addresses" }))
          .getAllByRole("listitem")
          .map((r) => r.getAttribute("aria-label"));
      expect(order()).toEqual(["Help-Desk@contoso.example", stakeholders.address, oncall.address]);
      expect(within(card).getByRole("heading", { name: /Extra addresses/ })).toHaveTextContent(
        "Extra addresses 3 of 20",
      );
      await loaded(1);
      // Adding saved only itself: the other change is still to save.
      expect(sent).toEqual([]);
      expect(theBar()).toHaveTextContent("1 unsaved change");
      expect(switchTo(card, "Needs attention", stakeholders.address)).toBeChecked();
      expect(order()).toEqual(["Help-Desk@contoso.example", stakeholders.address, oncall.address]);
    });
  });

  describe("on leaving with changes unsaved", () => {
    const dialog = () => screen.getByRole("dialog", { name: "Leave without saving?" });

    it("asks on another tab: Keep editing stays, Discard changes goes, and coming back shows what's saved", async () => {
      useTeam(managed([stakeholders]));
      const { sent, loads } = useServerAddresses([stakeholders], []);
      const { card } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
      expect(dialog()).toHaveAccessibleDescription(
        "You have 1 unsaved change on the Payments Team’s Notifications tab. If you leave, they’re discarded.",
      );
      expect(within(dialog()).getByRole("button", { name: "Keep editing" })).toHaveFocus();
      await userEvent.click(within(dialog()).getByRole("button", { name: "Keep editing" }));
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(screen.getByRole("tab", { name: "Notifications" })).toHaveAttribute(
        "aria-selected",
        "true",
      );
      expect(switchTo(card, "Routine updates", stakeholders.address)).toBeChecked();

      await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
      await userEvent.click(within(dialog()).getByRole("button", { name: "Discard changes" }));
      await waitFor(() => {
        expect(screen.getByRole("tab", { name: /^Members/ })).toHaveAttribute(
          "aria-selected",
          "true",
        );
      });
      expect(sent).toEqual([]);
      await userEvent.click(screen.getByRole("tab", { name: "Notifications" }));
      const again = await screen.findByRole("region", { name: "Who gets this Team’s email" });
      expect(switchTo(again, "Routine updates", stakeholders.address)).not.toBeChecked();
      expect(bar()).toBeNull();
    });

    it("saves every change, then goes, with Save and leave", async () => {
      useTeam(managed([stakeholders]));
      const { sent, loads } = useServerAddresses([stakeholders], []);
      const { card } = await openCardWithClient(loads);
      await userEvent.click(switchTo(card, "Routine updates", stakeholders.address));
      await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
      await userEvent.click(within(dialog()).getByRole("button", { name: "Save and leave" }));
      await waitFor(() => {
        expect(screen.getByRole("tab", { name: /^Members/ })).toHaveAttribute(
          "aria-selected",
          "true",
        );
      });
      expect(sent).toEqual([
        { id: stakeholders.id, body: { digest: true, routine: true, attention: false } },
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
