import { focusManager } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it } from "vitest";

import type {
  MyTeamEmailList,
  OrganizationDigest,
  TeamDigest,
  TeamEmailReceives,
} from "../../api/client";
import { browser } from "../../signIn";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

/** A moment as Time shows it in a time zone, less the zone's name. */
function inZone(at: string, timeZone: string) {
  return new Intl.DateTimeFormat(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
    timeZone,
  }).format(new Date(at));
}

const payments = "7e7e7e7e-0000-4000-8000-000000000001";
const identity = "7e7e7e7e-0000-4000-8000-000000000002";
const operations = "7e7e7e7e-0000-4000-8000-000000000003";

const weekly: OrganizationDigest = {
  cadence: "weekly",
  time: "08:00",
  weekday: "monday",
  timeZone: "Europe/London",
  nextDigestAt: "2026-11-23T08:00:00Z",
  recipients: 4,
  extraAddresses: 0,
  sendsToRecipientsLeft: 3,
};

const teamDigests: Record<string, TeamDigest> = {
  [payments]: {
    cadence: "weekly",
    time: "08:00",
    weekday: "monday",
    timeZone: "America/New_York",
    // 08:00 in New York.
    nextDigestAt: "2026-11-23T13:00:00Z",
    canManage: true,
    canSendToSelf: true,
    recipients: 3,
    members: 3,
    membersReceiving: 3,
    extraAddresses: 0,
    sendsToRecipientsLeft: 3,
  },
  [identity]: {
    cadence: "off",
    time: "08:00",
    weekday: "monday",
    timeZone: "UTC",
    nextDigestAt: null,
    canManage: false,
    canSendToSelf: false,
    recipients: 2,
    members: 2,
    membersReceiving: 2,
    extraAddresses: 0,
    sendsToRecipientsLeft: null,
  },
};

/** What the Account gets of its two Teams' email in Contoso. */
const yourTeamsEmail: MyTeamEmailList = {
  timeZone: "America/New_York",
  teams: [
    {
      team: { id: payments, name: "Payments" },
      role: "owner",
      digest: { cadence: "weekly", time: "08:00", weekday: "monday" },
      receives: { digest: true, routine: true, attention: true },
      locked: ["attention"],
    },
    {
      team: { id: identity, name: "Identity" },
      role: "member",
      digest: { cadence: "off", time: "08:00", weekday: "monday" },
      receives: { digest: false, routine: false, attention: true },
      locked: [],
    },
  ],
};

/** The Notifications page's requests: the Account on two Teams in Contoso and one in Fabrikam. */
function usePage(org = contoso) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(org),
    handlers.organizationDigest(weekly),
    handlers.myTeams({
      teams: [
        { organizationSlug: "contoso", team: { id: payments, name: "Payments" }, role: "owner" },
        { organizationSlug: "contoso", team: { id: identity, name: "Identity" }, role: "member" },
        {
          organizationSlug: "fabrikam",
          team: { id: operations, name: "Operations" },
          role: "member",
        },
      ],
    }),
    http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/digest", ({ params }) =>
      HttpResponse.json(teamDigests[String(params.teamId)]),
    ),
    handlers.myTeamEmail(org === contoso ? yourTeamsEmail : { timeZone: "UTC", teams: [] }),
    handlers.mySubscriptions({ subscriptions: [] }),
  );
}

describe("the Notifications page", () => {
  it("is in the sidebar for every member, in place of Subscriptions", async () => {
    usePage(fabrikam);
    renderApp("/o/fabrikam/notifications");
    const nav = await screen.findByRole("navigation", { name: "Organization" });
    const link = within(nav).getByRole("link", { name: "Notifications" });
    expect(link).toHaveAttribute("href", "/o/fabrikam/notifications");
    expect(link).toHaveAttribute("aria-current", "page");
    expect(within(nav).queryByRole("link", { name: "Subscriptions" })).toBeNull();
    expect(
      await screen.findByRole("heading", { name: "Notifications", level: 1 }),
    ).toBeInTheDocument();
  });

  it("shows your Organization digest, your Teams’ digests and your Subscriptions", async () => {
    usePage();
    renderApp("/o/contoso/notifications");
    // Its intro is one line about the page's object.
    expect(
      await screen.findByText(
        "The email Lookout sends you about Contoso, at avery@contoso.example.",
      ),
    ).toBeInTheDocument();

    // Your own Organization digest, which you change here, with Send now.
    const digest = await screen.findByRole("region", { name: "Organization digest" });
    expect(await within(digest).findByRole("form", { name: "Organization digest" })).toBeVisible();
    expect(within(digest).getByText("Weekly", { selector: "span" })).toBeInTheDocument();
    expect(within(digest).getByRole("button", { name: "Send now" })).toBeInTheDocument();
    // Its next one, in your own time zone for it.
    expect(digest).toHaveTextContent(
      `The next one is due ${inZone("2026-11-23T08:00:00Z", "Europe/London")} GMT`,
    );

    // What you get of this Organization's Teams' email only, each Team
    // linking to its Notifications tab.
    const teams = screen.getByRole("region", { name: "From your Teams" });
    const list = await within(teams).findByRole("list", { name: "Your Teams" });
    const lines = within(list).getAllByRole("listitem");
    expect(lines.map((l) => l.getAttribute("aria-label"))).toEqual(["Payments", "Identity"]);
    const [paymentsLine, identityLine] = lines;
    if (!paymentsLine || !identityLine) throw new Error("no line for each Team");
    expect(within(paymentsLine).getByRole("link", { name: "Payments" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${payments}?tab=notifications`,
    );
    expect(paymentsLine).toHaveTextContent("Team owner");
    // When its Team digest goes out, in the Organization's time zone.
    expect(paymentsLine).toHaveTextContent(
      "Team digest: Mondays at 08:00, America/New_York. You get everything.",
    );
    expect(identityLine).toHaveTextContent("Team member");
    expect(identityLine).toHaveTextContent("Team digest: It’s off. 2 turned off.");
    expect(teams).not.toHaveTextContent("Operations");
    expect(teams).toHaveTextContent(
      "Always sent: Membership requests and Claim request decisions for Payments, because you’re a Team owner there.",
    );

    // Your Subscriptions.
    expect(screen.getByRole("heading", { name: "Your Subscriptions", level: 2 })).toBeVisible();
    const none = (await screen.findByText("No Subscriptions yet")).parentElement;
    if (!none) throw new Error("no empty state");
    // With none, the empty list offers it rather than the section.
    expect(within(none).getByRole("button", { name: "New Subscription" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "New Subscription" })).toHaveLength(1);
  });

  it("has one primary action, New Subscription, with or without Subscriptions", async () => {
    const primaries = () =>
      within(screen.getByRole("main"))
        .getAllByRole("button")
        .filter((b) => b.dataset.variant === "primary");
    usePage();
    const { unmount } = renderApp("/o/contoso/notifications");
    const digest = await screen.findByRole("form", { name: "Organization digest" });
    await within(await screen.findByRole("region", { name: "From your Teams" })).findByRole(
      "list",
      { name: "Your Teams" },
    );
    await screen.findByText("No Subscriptions yet");
    // The digest's Save is the form's, not the page's.
    expect(within(digest).getByRole("button", { name: "Save" })).toHaveAttribute(
      "data-variant",
      "secondary",
    );
    expect(primaries()).toEqual([screen.getByRole("button", { name: "New Subscription" })]);
    unmount();

    server.use(
      handlers.mySubscriptions({
        subscriptions: [
          {
            id: "5b5b5b5b-0000-4000-8000-000000000001",
            eventKinds: ["expiry_warning", "expired"],
            rule: { appRegistrationNamePattern: "*payroll*" },
            matchCount: 3,
            matches: "appRegistrations",
            names: {},
            createdAt: "2026-11-15T12:00:00Z",
            updatedAt: "2026-11-15T12:00:00Z",
          },
        ],
      }),
    );
    renderApp("/o/contoso/notifications");
    await screen.findByRole("list", { name: "Subscriptions" });
    await screen.findByRole("form", { name: "Organization digest" });
    expect(primaries()).toEqual([screen.getByRole("button", { name: "New Subscription" })]);
  });

  it("gives each section a one-line intro, and says you get each email once", async () => {
    usePage();
    renderApp("/o/contoso/notifications");
    const teams = await screen.findByRole("region", { name: "From your Teams" });
    expect(
      within(teams).getByText("What each of your Teams emails you, and whether you get it."),
    ).toBeVisible();
    await within(teams).findByRole("list", { name: "Your Teams" });
    // Turning a Team's email off leaves your own Subscriptions, and nothing
    // reaches you twice.
    expect(
      within(teams).getByText(
        "Changes save as you make them, and your Teams’ Team owners and Organization admins can see what you turn off. Your own Subscriptions still reach you, and you get each email once, however many Teams and Subscriptions include you.",
      ),
    ).toBeVisible();
    expect(teams).not.toHaveTextContent("you still get that email");

    const subscriptions = screen
      .getByRole("heading", { name: "Your Subscriptions", level: 2 })
      .closest("section") as HTMLElement;
    expect(
      within(subscriptions).getByText(
        "Each emails you about the events and app registrations you choose, as they happen.",
      ),
    ).toBeVisible();
  });

  it("says when you're on no Team, and where to find one", async () => {
    usePage();
    server.use(handlers.myTeamEmail({ timeZone: "UTC", teams: [] }));
    renderApp("/o/contoso/notifications");
    const teams = await screen.findByRole("region", { name: "From your Teams" });
    expect(await within(teams).findByText(/aren’t on any Team here/)).toBeInTheDocument();
    expect(within(teams).queryByRole("switch")).toBeNull();
    expect(within(teams).getByRole("link", { name: "Find a Team" })).toHaveAttribute(
      "href",
      "/o/contoso/teams?mine=false",
    );
  });

  it("points Organization admins to Notification timing and the Email page", async () => {
    usePage();
    renderApp("/o/contoso/notifications");
    expect(
      await screen.findByRole("link", { name: "Defaults’ Notification timing" }),
    ).toHaveAttribute("href", "/o/contoso/defaults#notification-timing");
    expect(within(screen.getByRole("main")).getByRole("link", { name: "Email" })).toHaveAttribute(
      "href",
      "/o/contoso/email",
    );
  });

  it("doesn't point members to Organization admins’ settings", async () => {
    usePage(fabrikam);
    renderApp("/o/fabrikam/notifications");
    await screen.findByRole("region", { name: "Organization digest" });
    expect(screen.queryByRole("link", { name: "Defaults’ Notification timing" })).toBeNull();
  });
});

describe("From your Teams", () => {
  /**
   * The Account's Teams' email as the server keeps it: GET answers with it,
   * and each PUT saves to it, unless answer returns a response instead.
   * onLoad hears each GET, which answers with the list as it was when it
   * came, once onLoad's promise is done.
   */
  function useServerTeamEmail(
    answer: (body: TeamEmailReceives) => Promise<Response | undefined> = () =>
      Promise.resolve(undefined),
    onLoad: () => Promise<void> = () => Promise.resolve(),
  ) {
    let saved = structuredClone(yourTeamsEmail);
    const sent: { teamId: string; body: TeamEmailReceives }[] = [];
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/team-email", async () => {
        const now = saved;
        await onLoad();
        return HttpResponse.json(now);
      }),
      http.put("*/api/v1/orgs/:orgSlug/teams/:teamId/email/me", async ({ request, params }) => {
        const body = (await request.json()) as TeamEmailReceives;
        const teamId = String(params.teamId);
        sent.push({ teamId, body });
        const instead = await answer(body);
        if (instead) return instead;
        saved = {
          ...saved,
          teams: saved.teams.map((t) => (t.team.id === teamId ? { ...t, receives: body } : t)),
        };
        return HttpResponse.json(saved.teams.find((t) => t.team.id === teamId));
      }),
    );
    return sent;
  }

  async function row(name: string) {
    const teams = await screen.findByRole("region", { name: "From your Teams" });
    return within(teams).findByRole("listitem", { name });
  }

  it("shows a switch for each group of each Team’s email, with its state", async () => {
    usePage();
    renderApp("/o/contoso/notifications");
    const identityRow = await row("Identity");
    const digest = within(identityRow).getByRole("switch", { name: "Team digest from Identity" });
    const routine = within(identityRow).getByRole("switch", {
      name: "Routine updates from Identity",
    });
    const attention = within(identityRow).getByRole("switch", {
      name: "Needs attention from Identity",
    });
    expect(digest).not.toBeChecked();
    expect(routine).not.toBeChecked();
    expect(attention).toBeChecked();
    expect(attention).toBeEnabled();
    expect(attention).not.toHaveAttribute("aria-disabled");
  });

  it("locks a Team owner’s Needs attention on, saying why", async () => {
    usePage();
    const sent = useServerTeamEmail();
    renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const attention = within(paymentsRow).getByRole("switch", {
      name: "Needs attention from Payments",
    });
    expect(attention).toBeChecked();
    expect(attention).toHaveAttribute("aria-disabled", "true");
    expect(attention).toHaveAccessibleDescription("Always on for Team owners");
    await userEvent.click(attention);
    expect(attention).toBeChecked();
    expect(sent).toEqual([]);
    // A Team owner can still turn the others off.
    expect(
      within(paymentsRow).getByRole("switch", { name: "Routine updates from Payments" }),
    ).not.toHaveAttribute("aria-disabled");
  });

  it("shows a change at once, and saves it with all three groups", async () => {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    usePage();
    const sent = useServerTeamEmail(async () => {
      await held;
      return undefined;
    });
    renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const routine = within(paymentsRow).getByRole("switch", {
      name: "Routine updates from Payments",
    });
    await userEvent.click(routine);
    // Before the server answers.
    expect(routine).not.toBeChecked();
    expect(paymentsRow).toHaveTextContent("1 turned off.");
    await waitFor(() => {
      expect(sent).toEqual([
        { teamId: payments, body: { digest: true, routine: false, attention: true } },
      ]);
    });
    release();
    expect(
      await screen.findByText("Routine updates from the Payments Team turned off."),
    ).toBeInTheDocument();
    expect(routine).not.toBeChecked();
  });

  it("sends the other groups as they are now, so a second change keeps the first", async () => {
    usePage();
    const sent = useServerTeamEmail();
    renderApp("/o/contoso/notifications");
    const identityRow = await row("Identity");
    await userEvent.click(
      within(identityRow).getByRole("switch", { name: "Team digest from Identity" }),
    );
    await userEvent.click(
      within(identityRow).getByRole("switch", { name: "Needs attention from Identity" }),
    );
    await waitFor(() => {
      expect(sent.map((s) => s.body)).toEqual([
        { digest: true, routine: false, attention: true },
        { digest: true, routine: false, attention: false },
      ]);
    });
    await waitFor(() => {
      expect(identityRow).toHaveTextContent("2 turned off.");
    });
    expect(
      within(identityRow).getByRole("switch", { name: "Team digest from Identity" }),
    ).toBeChecked();
  });

  it("saves quick presses in order, so the last one wins", async () => {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    // What the server saved, in the order it saved them. The first request
    // is held, so a second one sent alongside it would be saved first.
    const saved: boolean[] = [];
    usePage();
    const sent = useServerTeamEmail(async (body) => {
      if (sent.length === 1) await held;
      saved.push(body.routine);
      return undefined;
    });
    renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const routine = within(paymentsRow).getByRole("switch", {
      name: "Routine updates from Payments",
    });
    await userEvent.click(routine);
    await userEvent.click(routine);
    // Both show at once, and the second waits for the first.
    expect(routine).toBeChecked();
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    release();
    await waitFor(() => {
      expect(saved).toEqual([false, true]);
    });
    expect(sent.map((s) => s.body.routine)).toEqual([false, true]);
    expect(
      await screen.findByText("Routine updates from the Payments Team turned on."),
    ).toBeInTheDocument();
    expect(routine).toBeChecked();
  });

  // #385: another Team's save reloaded the list, which has every Team, while
  // the first's was out, which showed its old values, and the next press on
  // it saved them back.
  describe("while one Team's save is out", () => {
    afterEach(() => {
      focusManager.setFocused(undefined);
    });

    /**
     * Holds the saves numbered in held until release, or releaseSave for
     * one of them, and refuses those numbered in failed, and notes, for each
     * load of the list, whether a held save was still out. holdLoads makes
     * the loads after it wait for the function it returns, until it's
     * called again. answer and onLoad go to useServerTeamEmail.
     */
    function holdSaves(held = [1], failed: number[] = []) {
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
      let saves = 0;
      let holding = 0;
      const loads: ("held" | "free")[] = [];
      let loadGate: Promise<void> | undefined;
      return {
        loads,
        release: () => {
          held.forEach(releaseSave);
        },
        releaseSave,
        holdLoads: () => {
          let openLoads = () => {};
          const mine = new Promise<void>((resolve) => {
            openLoads = resolve;
          });
          loadGate = mine;
          return () => {
            if (loadGate === mine) loadGate = undefined;
            openLoads();
          };
        },
        answer: async () => {
          saves++;
          const n = saves;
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
          return undefined;
        },
        onLoad: async () => {
          loads.push(holding > 0 ? "held" : "free");
          if (loadGate) await loadGate;
        },
      };
    }

    /**
     * Opens the page. loaded waits until the list has loaded at least count
     * times since, and the last load is in the cache.
     */
    async function openPage(loads: unknown[]) {
      const { queryClient } = renderApp("/o/contoso/notifications");
      const identityRow = await row("Identity");
      const paymentsRow = await row("Payments");
      const shown = loads.length;
      const loaded = async (count: number) => {
        await waitFor(() => {
          expect(loads.length - shown).toBeGreaterThanOrEqual(count);
        });
        await waitFor(() => {
          expect(queryClient.getQueryState(["orgs", "contoso", "team-email"])?.fetchStatus).toBe(
            "idle",
          );
        });
      };
      return { loaded, identityRow, paymentsRow, queryClient };
    }
    const switchFrom = (r: HTMLElement, group: string, team: string) =>
      within(r).getByRole("switch", { name: `${group} from ${team}` });

    it("keeps its change through another Team's save, and builds the next on it", async () => {
      const { loads, release, answer, onLoad } = holdSaves();
      usePage();
      const sent = useServerTeamEmail(answer, onLoad);
      const { loaded, identityRow, paymentsRow } = await openPage(loads);
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
      expect(
        await screen.findByText("Routine updates from the Payments Team turned off."),
      ).toBeInTheDocument();
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();

      // A second press on the first Team keeps its Needs attention off.
      await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
      release();
      // A load once all are in, and none while the first was out.
      await loaded(1);
      expect(loads.filter((l) => l === "held")).toEqual([]);
      expect(
        await screen.findByText("Team digest from the Identity Team turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: identity, body: { digest: false, routine: false, attention: false } },
        { teamId: payments, body: { digest: true, routine: false, attention: true } },
        { teamId: identity, body: { digest: true, routine: false, attention: false } },
      ]);
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(switchFrom(identityRow, "Team digest", "Identity")).toBeChecked();
    });

    it("keeps its change through a reload when the window is focused again", async () => {
      const { loads, release, answer, onLoad } = holdSaves();
      usePage();
      const sent = useServerTeamEmail(answer, onLoad);
      const { loaded, identityRow } = await openPage(loads);
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      // The reload has the Team as it was before the save.
      await loaded(1);
      expect(loads).toContain("held");
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(identityRow).toHaveTextContent("3 turned off.");

      await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
      release();
      expect(
        await screen.findByText("Team digest from the Identity Team turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: identity, body: { digest: false, routine: false, attention: false } },
        { teamId: identity, body: { digest: true, routine: false, attention: false } },
      ]);
      await loaded(2);
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(switchFrom(identityRow, "Team digest", "Identity")).toBeChecked();
    });

    // The reload a save starts, after one while it was out, can take a
    // while: until it's in, the page shows what the save sent.
    it("keeps its change once its save is in, before the reload after it is", async () => {
      const { loads, release, holdLoads, answer, onLoad } = holdSaves();
      usePage();
      const sent = useServerTeamEmail(answer, onLoad);
      const { loaded, identityRow } = await openPage(loads);
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      // A reload while it's out puts the Team as it was in the cache.
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await loaded(1);
      expect(loads).toContain("held");
      const releaseLoads = holdLoads();
      const shown = loads.length;
      release();
      expect(
        await screen.findByText("Needs attention from the Identity Team turned off."),
      ).toBeInTheDocument();
      // The reload after the save has started, and waits.
      await waitFor(() => {
        expect(loads.length).toBeGreaterThan(shown);
      });
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();

      await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
      expect(
        await screen.findByText("Team digest from the Identity Team turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: identity, body: { digest: false, routine: false, attention: false } },
        { teamId: identity, body: { digest: true, routine: false, attention: false } },
      ]);
      releaseLoads();
      await loaded(3);
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(switchFrom(identityRow, "Team digest", "Identity")).toBeChecked();
    });

    // A load while the first save was out left the Team as it was in the
    // cache, which the second save read as what to put back if it's
    // refused, though the first saved over it.
    it("puts back what the save ahead saved when the next is refused", async () => {
      const { loads, release, holdLoads, answer, onLoad } = holdSaves([1], [2]);
      usePage();
      const sent = useServerTeamEmail(answer, onLoad);
      const { loaded, identityRow } = await openPage(loads);
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await loaded(1);
      expect(loads).toContain("held");
      // The second waits behind the first, and is refused.
      await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
      const releaseLoads = holdLoads();
      release();
      expect(
        await within(identityRow).findByText("Lookout couldn’t save that. Try again."),
      ).toBeInTheDocument();
      await waitFor(() => {
        expect(switchFrom(identityRow, "Team digest", "Identity")).not.toBeChecked();
      });
      // The first was saved, so Needs attention stays off.
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();

      await userEvent.click(switchFrom(identityRow, "Routine updates", "Identity"));
      expect(
        await screen.findByText("Routine updates from the Identity Team turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: identity, body: { digest: false, routine: false, attention: false } },
        { teamId: identity, body: { digest: true, routine: false, attention: false } },
        { teamId: identity, body: { digest: false, routine: true, attention: false } },
      ]);
      releaseLoads();
      await loaded(2);
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(switchFrom(identityRow, "Routine updates", "Identity")).toBeChecked();
    });

    it("shows the save after a failed one once both are in, before the reload is", async () => {
      const { loads, release, holdLoads, answer, onLoad } = holdSaves([1], [1]);
      usePage();
      const sent = useServerTeamEmail(answer, onLoad);
      const { loaded, identityRow } = await openPage(loads);
      // The first is refused; the second waits behind it, and is saved.
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      const releaseLoads = holdLoads();
      const shown = loads.length;
      release();
      expect(
        await screen.findByText("Team digest from the Identity Team turned on."),
      ).toBeInTheDocument();
      // The row's error follows its newest save, so only the toast says
      // which was saved.
      expect(screen.queryByText("Needs attention from the Identity Team turned off.")).toBeNull();
      // The reload after them has started, and waits.
      await waitFor(() => {
        expect(loads.length).toBeGreaterThan(shown);
      });
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(switchFrom(identityRow, "Team digest", "Identity")).toBeChecked();

      await userEvent.click(switchFrom(identityRow, "Routine updates", "Identity"));
      expect(
        await screen.findByText("Routine updates from the Identity Team turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: identity, body: { digest: false, routine: false, attention: false } },
        { teamId: identity, body: { digest: true, routine: false, attention: false } },
        { teamId: identity, body: { digest: true, routine: true, attention: false } },
      ]);
      releaseLoads();
      await loaded(1);
      expect(switchFrom(identityRow, "Routine updates", "Identity")).toBeChecked();
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
    });

    // A load in flight when a save answers read the list before it was
    // saved, and can land after the save shows what it sent.
    it("drops a load that read it before it was saved, while another Team's save is out", async () => {
      const { loads, release, releaseSave, holdLoads, answer, onLoad } = holdSaves([1, 2]);
      usePage();
      const sent = useServerTeamEmail(answer, onLoad);
      const { loaded, identityRow, paymentsRow } = await openPage(loads);
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
      await waitFor(() => {
        expect(sent).toHaveLength(2);
      });
      const releaseStale = holdLoads();
      const shown = loads.length;
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(shown + 1);
      });
      // The first answers; the other is still out, so nothing reloads.
      releaseSave(1);
      expect(
        await screen.findByText("Needs attention from the Identity Team turned off."),
      ).toBeInTheDocument();
      releaseStale();
      await loaded(1);
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();

      await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
      expect(
        await screen.findByText("Team digest from the Identity Team turned on."),
      ).toBeInTheDocument();
      expect(sent[2]).toEqual({
        teamId: identity,
        body: { digest: true, routine: false, attention: false },
      });
      release();
      expect(
        await screen.findByText("Routine updates from the Payments Team turned off."),
      ).toBeInTheDocument();
      await loaded(2);
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
    });

    it("drops a load that read it before it was saved, which could land before the reload after", async () => {
      const { loads, release, holdLoads, answer, onLoad } = holdSaves();
      usePage();
      const sent = useServerTeamEmail(answer, onLoad);
      const { loaded, identityRow, queryClient } = await openPage(loads);
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      const releaseStale = holdLoads();
      const shown = loads.length;
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(shown + 1);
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
        await screen.findByText("Needs attention from the Identity Team turned off."),
      ).toBeInTheDocument();
      await waitFor(() => {
        expect(loads).toHaveLength(shown + 2);
      });
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();

      await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
      expect(
        await screen.findByText("Team digest from the Identity Team turned on."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: identity, body: { digest: false, routine: false, attention: false } },
        { teamId: identity, body: { digest: true, routine: false, attention: false } },
      ]);
      releaseLater();
      await loaded(3);
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
    });

    it("reloads once two Teams' saves that finish together are in", async () => {
      const { loads, release, answer, onLoad } = holdSaves([1, 2]);
      usePage();
      const sent = useServerTeamEmail(answer, onLoad);
      const { loaded, identityRow, paymentsRow } = await openPage(loads);
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
      await waitFor(() => {
        expect(sent).toHaveLength(2);
      });
      // Both answer from one release.
      release();
      expect(
        await screen.findByText("Needs attention from the Identity Team turned off."),
      ).toBeInTheDocument();
      expect(
        await screen.findByText("Routine updates from the Payments Team turned off."),
      ).toBeInTheDocument();
      await loaded(1);
      expect(loads.filter((l) => l === "held")).toEqual([]);
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(switchFrom(paymentsRow, "Routine updates", "Payments")).not.toBeChecked();
    });
  });

  it("goes back, and says why, when saving fails", async () => {
    usePage();
    const sent = useServerTeamEmail(() =>
      Promise.resolve(
        HttpResponse.json(
          {
            code: "team_owner_always_receives",
            message:
              "A Team owner always gets the Team’s Needs attention emails. Ask another Team owner to make you a Team member first.",
          },
          { status: 409 },
        ),
      ),
    );
    // Only the first load answers, so what shows after the failure is the
    // page's own rollback, not a reload.
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/team-email", () => HttpResponse.json(yourTeamsEmail), {
        once: true,
      }),
      http.get("*/api/v1/orgs/:orgSlug/team-email", () => new Promise<never>(() => {})),
    );
    renderApp("/o/contoso/notifications");
    const identityRow = await row("Identity");
    const attention = within(identityRow).getByRole("switch", {
      name: "Needs attention from Identity",
    });
    await userEvent.click(attention);
    expect(
      await within(identityRow).findByText(/A Team owner always gets the Team’s Needs attention/),
    ).toBeInTheDocument();
    expect(attention).toBeChecked();
    expect(sent).toHaveLength(1);
    expect(screen.queryByText("Needs attention from the Identity Team turned off.")).toBeNull();
  });

  describe("an email footer's stop link", () => {
    const stopLink = (team: string, stop: string) =>
      `/o/contoso/notifications?team=${team}&stop=${stop}`;

    it("needs a sign-in, and returns to the link after it", async () => {
      server.use(handlers.getMeta(), handlers.getMeUnauthorized());
      renderApp(stopLink(identity, "attention"));
      await screen.findByText("Signing you in…");
      expect(browser.replace).toHaveBeenCalledExactlyOnceWith(
        `/api/v1/auth/login?returnTo=${encodeURIComponent(stopLink(identity, "attention"))}`,
      );
    });

    it("highlights the Team, asks first, and turns the group off only on Turn off", async () => {
      usePage();
      const sent = useServerTeamEmail();
      renderApp(stopLink(identity, "attention"));
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails from the Identity Team?",
      });
      expect(dialog).toHaveAccessibleDescription(
        "You’ll stop getting Rotation failed, Broken binding, Deleted in Entra, orphaned client secret, Expiry warning and Expired emails from the Identity Team. You’ll get nothing else from it as a Team member. You can turn it back on here.",
      );
      // Opening the link changed nothing, and it has left the URL, so a
      // reload doesn't ask again.
      expect(sent).toEqual([]);
      await waitFor(() => {
        expect(window.location.search).toBe("");
      });
      expect(window.location.pathname).toBe("/o/contoso/notifications");

      await userEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
      await waitFor(() => {
        expect(sent).toEqual([
          { teamId: identity, body: { digest: false, routine: false, attention: false } },
        ]);
      });
      expect(
        await screen.findByText("Needs attention from the Identity Team turned off."),
      ).toBeInTheDocument();
      expect(screen.queryByRole("dialog")).toBeNull();
      // The Team's row stays marked, with its switch now off and focused.
      const identityRow = await row("Identity");
      expect(identityRow).toHaveAttribute("data-highlighted", "true");
      expect(await row("Payments")).not.toHaveAttribute("data-highlighted");
      const attention = within(identityRow).getByRole("switch", {
        name: "Needs attention from Identity",
      });
      expect(attention).not.toBeChecked();
      expect(attention).toHaveFocus();
    });

    it("changes nothing on Keep getting them", async () => {
      usePage();
      const sent = useServerTeamEmail();
      renderApp(stopLink(payments, "routine"));
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Routine updates from the Payments Team?",
      });
      expect(dialog).toHaveAccessibleDescription(
        "You’ll stop getting Heads-up, Rotated, Deletion warning and Deleted emails from the Payments Team. You keep its Team digest and Needs attention emails. You can turn it back on here.",
      );
      await userEvent.click(within(dialog).getByRole("button", { name: "Keep getting them" }));
      expect(screen.queryByRole("dialog")).toBeNull();
      const routine = within(await row("Payments")).getByRole("switch", {
        name: "Routine updates from Payments",
      });
      expect(routine).toBeChecked();
      expect(routine).toHaveFocus();
      expect(sent).toEqual([]);
      expect(window.location.search).toBe("");
    });

    it.each([
      [
        "a group Lookout doesn't have",
        stopLink(identity, "everything"),
        "Lookout can’t read that link",
      ],
      ["a Team that isn't an ID", stopLink("payments", "routine"), "Lookout can’t read that link"],
      ["no Team", "/o/contoso/notifications?stop=routine", "Lookout can’t read that link"],
      ["no group", `/o/contoso/notifications?team=${identity}`, "Lookout can’t read that link"],
      [
        "another Organization's Team",
        stopLink(operations, "routine"),
        "That Team isn’t one of yours",
      ],
      [
        "a group already off",
        stopLink(identity, "routine"),
        "You’ve already turned off Routine updates from the Identity Team",
      ],
      [
        "a Team owner's Needs attention",
        stopLink(payments, "attention"),
        "Team owners always get these",
      ],
    ])("says why it changes nothing for %s", async (_, path, title) => {
      usePage();
      const sent = useServerTeamEmail();
      renderApp(path);
      const teams = await screen.findByRole("region", { name: "From your Teams" });
      expect(await within(teams).findByText(title)).toBeInTheDocument();
      expect(screen.queryByRole("dialog")).toBeNull();
      await waitFor(() => {
        expect(window.location.search).toBe("");
      });
      expect(sent).toEqual([]);
      // The page still works as without the link.
      expect(within(teams).getByRole("list", { name: "Your Teams" })).toBeInTheDocument();
    });
  });
});
