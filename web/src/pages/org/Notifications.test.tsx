import { focusManager } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";

import type {
  MyTeamEmailList,
  OrganizationAdminEmailReceives,
  OrganizationDigest,
  TeamDigest,
  TeamEmailReceives,
} from "../../api/client";
import { SAVE_TIMEOUT_MS, tooSlow } from "../../components/ui/useSettingsForm";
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
  monthDay: 1,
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
    monthDay: 1,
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
    monthDay: 1,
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
      digest: { cadence: "weekly", time: "08:00", weekday: "monday", monthDay: 1 },
      receives: { digest: true, routine: true, attention: true },
    },
    {
      team: { id: identity, name: "Identity" },
      role: "member",
      digest: { cadence: "off", time: "08:00", weekday: "monday", monthDay: 1 },
      receives: { digest: false, routine: false, attention: true },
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
    // In Contoso, an Organization admin, who gets all of Organization admin email.
    handlers.myOrganizationAdminEmail({ receives: allAdminEmail }),
  );
}

/** Every group of Organization admin email. */
const allAdminEmail: OrganizationAdminEmailReceives = {
  routine: true,
  attention: true,
  claimRequests: true,
};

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

    // Your own Organization digest, which you change here, with Send now,
    // in the page's one settings form with From your Teams.
    const form = screen.getByRole("form", { name: "Notifications" });
    const digest = await within(form).findByRole("region", { name: "Organization digest" });
    expect(await within(digest).findByRole("combobox", { name: "How often" })).toHaveValue(
      "weekly",
    );
    expect(within(digest).getByText("Weekly", { selector: "span" })).toBeInTheDocument();
    expect(within(digest).getByRole("button", { name: "Send now" })).toBeInTheDocument();
    // Its next one, in your own time zone for it.
    expect(digest).toHaveTextContent(
      `The next one is due ${inZone("2026-11-23T08:00:00Z", "Europe/London")} GMT`,
    );

    // What you get of this Organization's Teams' email only, each Team
    // linking to its Notifications tab.
    const teams = within(form).getByRole("region", { name: "From your Teams" });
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
      "Always sent: Membership requests and Claim request decisions for the Teams you own. A Team digest you send yourself with Send now always arrives too.",
    );

    // Your Subscriptions, which have their own form, outside it.
    expect(screen.getByRole("heading", { name: "Your Subscriptions", level: 2 })).toBeVisible();
    expect(form).not.toContainElement(
      screen.getByRole("heading", { name: "Your Subscriptions", level: 2 }),
    );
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
    const digest = await screen.findByRole("region", { name: "Organization digest" });
    await within(await screen.findByRole("region", { name: "From your Teams" })).findByRole(
      "list",
      { name: "Your Teams" },
    );
    await screen.findByText("No Subscriptions yet");
    // Nothing to save, so no Save: the settings' Save is in the save bar,
    // which comes with the first change.
    expect(within(digest).getByRole("combobox", { name: "How often" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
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
    await screen.findByRole("combobox", { name: "How often" });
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
        "Your Teams’ Team owners and Organization admins can see what you turn off. Your own Subscriptions still reach you, and you get each email once, however many Teams and Subscriptions include you.",
      ),
    ).toBeVisible();
    expect(teams).not.toHaveTextContent("you still get that email");
    // They save with the page's Save, not as they're made.
    expect(teams).not.toHaveTextContent("Changes save as you make them");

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

/** The page's one settings form: the Organization digest and From your Teams. */
const theForm = () => screen.getByRole("form", { name: "Notifications" });
/** The save bar, if it's there. */
const bar = () => within(theForm()).queryByRole("region", { name: "Unsaved changes" });
const theBar = () => within(theForm()).getByRole("region", { name: "Unsaved changes" });
const saveButton = () => within(theBar()).getByRole("button", { name: "Save" });
/** The form's own status line, which says what each change and Save did. */
function formStatus() {
  const status = theForm().querySelector<HTMLElement>(':scope > p[role="status"]');
  if (!status) throw new Error("no status line");
  return status;
}
/** A Team's switch for a group, by its name, whether or not it's saved. */
const switchFrom = (r: HTMLElement, group: string, team: string) =>
  within(r).getByRole("switch", { name: new RegExp(`^${group} from ${team}( not saved)?$`) });

/**
 * The Account's Teams' email as the server keeps it: GET answers with it,
 * and each PUT saves to it, unless answer returns a response instead.
 * onLoad hears each GET, which answers with the list as it was when it
 * came, once onLoad's promise is done. change changes it as someone else
 * would, elsewhere.
 */
function useServerTeamEmail(
  answer: (body: TeamEmailReceives, teamId: string) => Promise<Response | undefined> = () =>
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
      const instead = await answer(body, teamId);
      if (instead) return instead;
      saved = {
        ...saved,
        teams: saved.teams.map((t) => (t.team.id === teamId ? { ...t, receives: body } : t)),
      };
      return HttpResponse.json(saved.teams.find((t) => t.team.id === teamId));
    }),
  );
  const change = (teamId: string, receives: TeamEmailReceives) => {
    saved = {
      ...saved,
      teams: saved.teams.map((t) => (t.team.id === teamId ? { ...t, receives } : t)),
    };
  };
  // Not enumerable, so sent still equals a plain list of what was sent.
  Object.defineProperty(sent, "change", { value: change, enumerable: false });
  return sent as typeof sent & { change: typeof change };
}

/** The PUTs a list of them sent, by Team, in a fixed order, as one Save sends them together. */
const byTeam = (sent: { teamId: string; body: TeamEmailReceives }[]) =>
  [...sent].sort((a, b) => a.teamId.localeCompare(b.teamId));

async function row(name: string) {
  const teams = await screen.findByRole("region", { name: "From your Teams" });
  return within(teams).findByRole("listitem", { name });
}

/** A request the test holds until release is called. */
function held() {
  let release = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  return { gate, release };
}

const refused = (message: string, status = 403) =>
  HttpResponse.json({ code: "not_team_member", message }, { status });
/** What the server says to someone no longer on the Team, such as one removed meanwhile. */
const notMemberMessage =
  "Only the Team's own members choose which of its email they get. Ask one of its Team owners to add you to the Team first.";

describe("From your Teams", () => {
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

  // A long name is two lines at most, then cut, and its role's Pill is on
  // the line under it (direction.md, Names). jsdom has no layout, so e2e
  // (scale.spec.ts) checks the lines; this checks the markup that makes them.
  it("puts each Team's name in a Name of two lines, and its role's Pill under it", async () => {
    usePage();
    renderApp("/o/contoso/notifications");
    const identityRow = await row("Identity");
    const link = within(identityRow).getByRole("link", { name: "Identity" });
    const name = link.parentElement;
    expect(name).toHaveAttribute("data-name");
    expect(name).toHaveAttribute("data-lines", "2");
    expect(name?.childNodes).toHaveLength(1);
    const pill = within(identityRow).getByText(/^Team (owner|member)$/);
    expect(pill.closest("[data-name]")).toBeNull();
    // Under the name: in the line after the one that holds it.
    expect(name?.compareDocumentPosition(pill)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(pill.closest("p")).toHaveTextContent(/^Team (owner|member)Team digest:/);
  });

  it("lets a Team owner turn Needs attention off, as any Team member", async () => {
    usePage();
    const sent = useServerTeamEmail();
    renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const attention = within(paymentsRow).getByRole("switch", {
      name: "Needs attention from Payments",
    });
    expect(attention).toBeChecked();
    expect(attention).not.toHaveAttribute("aria-disabled");
    expect(attention).not.toHaveAccessibleDescription();
    expect(paymentsRow).not.toHaveTextContent("Always on");
    await userEvent.click(attention);
    expect(attention).not.toBeChecked();
    expect(attention).toHaveAccessibleName("Needs attention from Payments not saved");
    expect(theBar()).toHaveTextContent("1 unsaved change");
    expect(sent).toEqual([]);

    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(sent).toEqual([
      { teamId: payments, body: { digest: true, routine: true, attention: false } },
    ]);
    expect(attention).not.toBeChecked();
    expect(attention).toHaveAccessibleName("Needs attention from Payments");
  });

  it("changes nothing until Save, which sends each Team changed, all three groups, and the digest", async () => {
    const digestSent: unknown[] = [];
    usePage();
    server.use(
      handlers.setOrganizationDigest({ ...weekly, cadence: "daily" }, (r) => {
        void r.json().then((b: unknown) => digestSent.push(b));
      }),
    );
    let loads = 0;
    const sent = useServerTeamEmail(undefined, () => {
      loads++;
      return Promise.resolve();
    });
    const { queryClient } = renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const identityRow = await row("Identity");
    expect(bar()).toBeNull();
    expect(formStatus()).toHaveTextContent(/^$/);

    const routine = switchFrom(paymentsRow, "Routine updates", "Payments");
    await userEvent.click(routine);
    // It shows at once, marked as not saved, and the bar comes with the first change.
    expect(routine).not.toBeChecked();
    expect(routine).toHaveAccessibleName("Routine updates from Payments not saved");
    expect(routine).toHaveFocus();
    expect(paymentsRow).toHaveTextContent("1 turned off.");
    expect(theBar()).toHaveTextContent("1 unsaved change");
    expect(formStatus()).toHaveTextContent("1 unsaved change");

    await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
    await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
    await userEvent.selectOptions(
      within(theForm()).getByRole("combobox", { name: /^How often/ }),
      "daily",
    );
    expect(theBar()).toHaveTextContent("4 unsaved changes");
    expect(theForm().querySelectorAll("[data-changed]")).toHaveLength(4);
    expect(saveButton()).toHaveAccessibleDescription("4 unsaved changes");
    expect(sent).toEqual([]);
    expect(digestSent).toEqual([]);

    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 4 changes.");
    });
    expect(theBar()).toHaveTextContent("Saved 4 changes.");
    // A request for each Team that changed, with all three groups, and one
    // for the digest.
    expect(byTeam(sent)).toEqual([
      { teamId: payments, body: { digest: true, routine: false, attention: true } },
      { teamId: identity, body: { digest: true, routine: false, attention: false } },
    ]);
    expect(digestSent).toEqual([
      {
        cadence: "daily",
        time: "08:00",
        weekday: "monday",
        monthDay: 1,
        timeZone: "Europe/London",
      },
    ]);
    // One reload of the list after the last request, not one for each Team.
    expect(loads).toBe(2);
    expect(queryClient.getQueryState(["orgs", "contoso", "team-email"])?.fetchStatus).toBe("idle");
    // Saved, nothing is marked, and there's no toast: the bar says it.
    expect(theForm().querySelector("[data-changed]")).toBeNull();
    expect(switchFrom(paymentsRow, "Routine updates", "Payments")).toHaveAccessibleName(
      "Routine updates from Payments",
    );
    expect(switchFrom(paymentsRow, "Routine updates", "Payments")).not.toBeChecked();
    expect(switchFrom(identityRow, "Team digest", "Identity")).toBeChecked();
    expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
    expect(screen.queryByText(/from the Payments Team turned off/)).toBeNull();
  });

  it("sends nothing for a switch pressed back, and nothing for a Team with no change", async () => {
    usePage();
    const sent = useServerTeamEmail();
    renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const identityRow = await row("Identity");
    const routine = switchFrom(paymentsRow, "Routine updates", "Payments");
    await userEvent.click(routine);
    await userEvent.click(routine);
    // Put back, it's no change, and the bar goes.
    expect(routine).toBeChecked();
    expect(routine).toHaveAccessibleName("Routine updates from Payments");
    expect(bar()).toBeNull();

    await userEvent.click(routine);
    await userEvent.click(switchFrom(identityRow, "Routine updates", "Identity"));
    await userEvent.click(switchFrom(identityRow, "Routine updates", "Identity"));
    expect(theBar()).toHaveTextContent("1 unsaved change");
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(sent).toEqual([
      { teamId: payments, body: { digest: true, routine: false, attention: true } },
    ]);
  });

  it("while it saves, disables every switch and the digest, and starts no second save", async () => {
    const { gate, release } = held();
    usePage();
    const sent = useServerTeamEmail(async () => {
      await gate;
      return undefined;
    });
    renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const identityRow = await row("Identity");
    await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
    const save = saveButton();
    await userEvent.click(save);
    await waitFor(() => {
      expect(theBar()).toHaveTextContent("Saving 1 change…");
    });
    expect(save).toHaveFocus();
    expect(save).toHaveAttribute("aria-disabled", "true");
    expect(within(theBar()).getByRole("button", { name: "Discard" })).toBeDisabled();
    expect(switchFrom(paymentsRow, "Routine updates", "Payments")).toBeDisabled();
    expect(switchFrom(identityRow, "Team digest", "Identity")).toBeDisabled();
    expect(within(theForm()).getByRole("combobox", { name: "How often" })).toBeDisabled();
    // Neither a press nor a second submit sends anything more.
    await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
    await userEvent.click(save);
    fireEvent.submit(theForm());
    expect(sent).toHaveLength(1);
    release();
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(sent).toHaveLength(1);
    expect(switchFrom(identityRow, "Team digest", "Identity")).toBeEnabled();
    expect(switchFrom(identityRow, "Team digest", "Identity")).not.toBeChecked();
  });

  it("puts every setting back on Discard, without asking, and sends nothing", async () => {
    const digestSent: unknown[] = [];
    usePage();
    server.use(
      handlers.setOrganizationDigest(weekly, (r) => {
        void r.json().then((b: unknown) => digestSent.push(b));
      }),
    );
    const sent = useServerTeamEmail();
    renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const identityRow = await row("Identity");
    await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
    await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
    await userEvent.selectOptions(
      within(theForm()).getByRole("combobox", { name: /^Day/ }),
      "friday",
    );
    expect(theBar()).toHaveTextContent("3 unsaved changes");

    await userEvent.click(within(theBar()).getByRole("button", { name: "Discard" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(bar()).toBeNull();
    expect(formStatus()).toHaveTextContent("Discarded 3 changes.");
    expect(switchFrom(paymentsRow, "Routine updates", "Payments")).toBeChecked();
    expect(switchFrom(identityRow, "Needs attention", "Identity")).toBeChecked();
    expect(within(theForm()).getByRole("combobox", { name: "Day" })).toHaveValue("monday");
    expect(theForm().querySelector("[data-changed]")).toBeNull();
    expect(sent).toEqual([]);
    expect(digestSent).toEqual([]);
  });

  it("still says why a Team didn't save once it's renamed", async () => {
    usePage();
    useServerTeamEmail((_body, teamId) =>
      Promise.resolve(teamId === identity ? refused(notMemberMessage) : undefined),
    );
    const { queryClient } = renderApp("/o/contoso/notifications");
    await userEvent.click(switchFrom(await row("Identity"), "Needs attention", "Identity"));
    await userEvent.click(saveButton());
    await within(theBar()).findByRole("alert");
    // A reload brings it with a new name, as someone renamed it elsewhere.
    act(() => {
      queryClient.setQueryData<MyTeamEmailList>(["orgs", "contoso", "team-email"], (old) =>
        old
          ? {
              ...old,
              teams: old.teams.map((t) =>
                t.team.id === identity ? { ...t, team: { ...t.team, name: "Identity Access" } } : t,
              ),
            }
          : old,
      );
    });
    const renamed = await row("Identity Access");
    await act(() => new Promise((r) => setTimeout(r, 20)));
    expect(within(renamed).getByText(notMemberMessage)).toBeInTheDocument();
    expect(switchFrom(renamed, "Needs attention", "Identity Access")).toHaveAccessibleName(
      "Needs attention from Identity Access not saved",
    );
    expect(within(theBar()).getByRole("alert")).toHaveTextContent(notMemberMessage);
    expect(theBar()).toHaveTextContent("1 unsaved change");
  });

  it("keeps what saved and what didn't apart, when one Team's save is refused", async () => {
    let refuse = true;
    usePage();
    const sent = useServerTeamEmail((_body, teamId) =>
      Promise.resolve(refuse && teamId === identity ? refused(notMemberMessage) : undefined),
    );
    renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const identityRow = await row("Identity");
    await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
    await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
    await userEvent.click(saveButton());

    const alert = await within(theBar()).findByRole("alert");
    expect(alert).toHaveTextContent(
      `Saved 1 of 2 changes.Your email from the Identity Team didn’t save: ${notMemberMessage}`,
    );
    // What saved is saved; what didn't keeps its change and its mark, and
    // says why under its row.
    expect(switchFrom(paymentsRow, "Routine updates", "Payments")).toHaveAccessibleName(
      "Routine updates from Payments",
    );
    expect(switchFrom(paymentsRow, "Routine updates", "Payments")).not.toBeChecked();
    const attention = switchFrom(identityRow, "Needs attention", "Identity");
    expect(attention).toHaveAccessibleName("Needs attention from Identity not saved");
    expect(attention).not.toBeChecked();
    expect(within(identityRow).getByText(notMemberMessage)).toBeInTheDocument();
    expect(within(paymentsRow).queryByText(notMemberMessage)).toBeNull();
    expect(theBar()).toHaveTextContent("1 unsaved change");

    // The next Save sends only what's left.
    refuse = false;
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    expect(sent.slice(2)).toEqual([
      { teamId: identity, body: { digest: false, routine: false, attention: false } },
    ]);
    expect(within(identityRow).queryByText(notMemberMessage)).toBeNull();
    expect(switchFrom(identityRow, "Needs attention", "Identity")).toHaveAccessibleName(
      "Needs attention from Identity",
    );
  });

  it("says nothing was saved when no Team's save goes through, and keeps every change", async () => {
    usePage();
    useServerTeamEmail(() =>
      Promise.resolve(
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t save that. Try again." },
          { status: 500 },
        ),
      ),
    );
    renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const identityRow = await row("Identity");
    await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
    await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
    await userEvent.click(saveButton());
    const alert = await within(theBar()).findByRole("alert");
    expect(alert).toHaveTextContent(/^Nothing was saved\./);
    expect(alert).toHaveTextContent(
      "Your email from the Payments Team didn’t save: Lookout couldn’t save that. Try again.",
    );
    expect(alert).toHaveTextContent(
      "Your email from the Identity Team didn’t save: Lookout couldn’t save that. Try again.",
    );
    expect(alert).toHaveTextContent("Your changes are still here.");
    expect(theBar()).toHaveTextContent("2 unsaved changes");
    expect(switchFrom(paymentsRow, "Routine updates", "Payments")).not.toBeChecked();
    expect(switchFrom(identityRow, "Team digest", "Identity")).toBeChecked();
  });

  it("moves the switches nobody touched on a reload, and keeps the changes", async () => {
    usePage();
    const sent = useServerTeamEmail();
    const { queryClient } = renderApp("/o/contoso/notifications");
    const paymentsRow = await row("Payments");
    const identityRow = await row("Identity");
    await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
    // Someone else, elsewhere, turns off Payments' Routine updates, and
    // Identity's Team digest on: a reload brings both.
    sent.change(payments, { digest: true, routine: false, attention: true });
    sent.change(identity, { digest: true, routine: false, attention: true });
    await act(() => queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "team-email"] }));
    await waitFor(() => {
      expect(switchFrom(paymentsRow, "Routine updates", "Payments")).not.toBeChecked();
    });
    expect(switchFrom(paymentsRow, "Routine updates", "Payments")).toHaveAccessibleName(
      "Routine updates from Payments",
    );
    expect(switchFrom(identityRow, "Team digest", "Identity")).toBeChecked();
    // The change made here stays, and is still the only one.
    expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
    expect(theBar()).toHaveTextContent("1 unsaved change");

    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 1 change.");
    });
    // Built on what's saved now: the Team digest someone else turned on stays on.
    expect(sent).toEqual([
      { teamId: identity, body: { digest: true, routine: false, attention: false } },
    ]);
  });

  it("doesn't ask as a Subscribe shortcut's draft leaves the URL, with a change unsaved", async () => {
    usePage();
    useServerTeamEmail();
    // What the new Subscription's form previews as it opens.
    server.use(handlers.subscriptionPreview({ matchCount: 2, matches: "appRegistrations" }));
    renderApp("/o/contoso/notifications?subscribe=true&teamNamePattern=*pay*");
    const subscription = await screen.findByRole("form", { name: "New Subscription" });
    await userEvent.click(switchFrom(await row("Payments"), "Routine updates", "Payments"));
    // Closing the new Subscription takes its draft out of the URL: the
    // page's own clean-up, not leaving.
    await userEvent.click(within(subscription).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
    expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
    expect(window.location.pathname).toBe("/o/contoso/notifications");
    expect(theBar()).toHaveTextContent("1 unsaved change");
    expect(switchFrom(await row("Payments"), "Routine updates", "Payments")).not.toBeChecked();
  });

  it("drops a change to a Team that leaves the list, rather than count what it can't send", async () => {
    usePage();
    const sent = useServerTeamEmail();
    const { queryClient } = renderApp("/o/contoso/notifications");
    await userEvent.click(switchFrom(await row("Identity"), "Team digest", "Identity"));
    expect(theBar()).toHaveTextContent("1 unsaved change");
    // The Account leaves Identity, elsewhere: the reload has only Payments.
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/team-email", () =>
        HttpResponse.json({
          ...yourTeamsEmail,
          teams: yourTeamsEmail.teams.filter((t) => t.team.id !== identity),
        }),
      ),
    );
    await act(() => queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "team-email"] }));
    await waitFor(() => {
      expect(
        within(screen.getByRole("region", { name: "From your Teams" })).queryByRole("listitem", {
          name: "Identity",
        }),
      ).toBeNull();
    });
    expect(bar()).toBeNull();
    expect(theForm().querySelector("[data-changed]")).toBeNull();
    expect(sent).toEqual([]);

    // Back on it, the old change doesn't come back.
    server.use(handlers.myTeamEmail(yourTeamsEmail));
    await act(() => queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "team-email"] }));
    expect(switchFrom(await row("Identity"), "Team digest", "Identity")).not.toBeChecked();
    expect(bar()).toBeNull();
  });

  it("reloads, after a save, only the Teams whose choices saved, and the list", async () => {
    usePage();
    const sent = useServerTeamEmail((_body, teamId) =>
      Promise.resolve(teamId === identity ? refused(notMemberMessage) : undefined),
    );
    const { queryClient } = renderApp("/o/contoso/notifications");
    const teamKey = (teamId: string) => ["orgs", "contoso", "teams", teamId, "email"];
    queryClient.setQueryData(teamKey(payments), { members: 3 });
    queryClient.setQueryData(teamKey(identity), { members: 2 });
    await userEvent.click(switchFrom(await row("Payments"), "Routine updates", "Payments"));
    await userEvent.click(switchFrom(await row("Identity"), "Team digest", "Identity"));
    await userEvent.click(saveButton());
    await within(theBar()).findByRole("alert");
    expect(sent).toHaveLength(2);
    expect(queryClient.getQueryState(teamKey(payments))?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(teamKey(identity))?.isInvalidated).toBe(false);
  });

  // #385: a reload that started while a save was out answered after it, and
  // put back the values from before. One Save, with the settings disabled
  // while it runs, and one reload after it, leave no way for that to happen.
  describe("with a reload of the list out as it saves", () => {
    afterEach(() => {
      focusManager.setFocused(undefined);
    });

    /**
     * Notes each load of the list, and holds those that start while hold
     * is set until its release is called.
     */
    function holdLoads() {
      const loads: string[] = [];
      let gate: Promise<void> | undefined;
      return {
        loads,
        onLoad: async () => {
          loads.push("load");
          if (gate) await gate;
        },
        hold: () => {
          const h = held();
          gate = h.gate;
          return () => {
            gate = undefined;
            h.release();
          };
        },
      };
    }

    it("keeps what it saved when a reload on focus, sent during the save, answers after it", async () => {
      const save = held();
      const { loads, onLoad, hold } = holdLoads();
      usePage();
      const sent = useServerTeamEmail(async () => {
        await save.gate;
        return undefined;
      }, onLoad);
      const { queryClient } = renderApp("/o/contoso/notifications");
      const identityRow = await row("Identity");
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(sent).toHaveLength(1);
      });
      // A reload on focus, while the save is out, reads the list from before
      // it, and is held until after the save.
      const releaseStale = hold();
      const before = loads.length;
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(before + 1);
      });
      // Loads after it answer at once.
      hold()();
      save.release();
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      releaseStale();
      await waitFor(() => {
        expect(queryClient.getQueryState(["orgs", "contoso", "team-email"])?.fetchStatus).toBe(
          "idle",
        );
      });
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(switchFrom(identityRow, "Needs attention", "Identity")).toHaveAccessibleName(
        "Needs attention from Identity",
      );
      expect(identityRow).toHaveTextContent("3 turned off.");
      expect(
        queryClient
          .getQueryData<MyTeamEmailList>(["orgs", "contoso", "team-email"])
          ?.teams.find((t) => t.team.id === identity)?.receives,
      ).toEqual({ digest: false, routine: false, attention: false });

      // The next change builds on it.
      await userEvent.click(switchFrom(identityRow, "Team digest", "Identity"));
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(sent).toHaveLength(2);
      });
      expect(sent[1]).toEqual({
        teamId: identity,
        body: { digest: true, routine: false, attention: false },
      });
    });

    it("drops a load from before the save that would land between two Teams' answers", async () => {
      const identitySave = held();
      const paymentsSave = held();
      const { loads, onLoad, hold } = holdLoads();
      usePage();
      const sent = useServerTeamEmail(async (_body, teamId) => {
        await (teamId === identity ? identitySave : paymentsSave).gate;
        return undefined;
      }, onLoad);
      const { queryClient } = renderApp("/o/contoso/notifications");
      const identityRow = await row("Identity");
      const paymentsRow = await row("Payments");
      const cached = (teamId: string) =>
        queryClient
          .getQueryData<MyTeamEmailList>(["orgs", "contoso", "team-email"])
          ?.teams.find((t) => t.team.id === teamId)?.receives;
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(sent).toHaveLength(2);
      });
      // A reload on focus reads the list from before both saves, and is held.
      const releaseStale = hold();
      const before = loads.length;
      focusManager.setFocused(false);
      focusManager.setFocused(true);
      await waitFor(() => {
        expect(loads).toHaveLength(before + 1);
      });
      // Every load after it fails, so only what the saves answered can show
      // what's saved.
      server.use(
        http.get("*/api/v1/orgs/:orgSlug/team-email", () =>
          HttpResponse.json(
            { code: "internal", message: "Lookout couldn’t load that." },
            {
              status: 500,
            },
          ),
        ),
      );
      // Identity's answers first, then the old load is let go while
      // Payments' is still out.
      identitySave.release();
      await waitFor(() => {
        expect(cached(identity)).toEqual({ digest: false, routine: false, attention: false });
      });
      releaseStale();
      await waitFor(() => {
        expect(queryClient.getQueryState(["orgs", "contoso", "team-email"])?.fetchStatus).toBe(
          "idle",
        );
      });
      paymentsSave.release();
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 2 changes.");
      });
      expect(cached(identity)).toEqual({ digest: false, routine: false, attention: false });
      expect(cached(payments)).toEqual({ digest: true, routine: false, attention: true });
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(switchFrom(paymentsRow, "Routine updates", "Payments")).not.toBeChecked();
    });

    it("shows what it saved, from the answer, when the reload after it fails", async () => {
      usePage();
      const sent = useServerTeamEmail();
      const { queryClient } = renderApp("/o/contoso/notifications");
      const identityRow = await row("Identity");
      // Every load from now on fails, so only the save's answer can show it.
      server.use(
        http.get("*/api/v1/orgs/:orgSlug/team-email", () =>
          HttpResponse.json(
            { code: "internal", message: "Lookout couldn’t load that." },
            { status: 500 },
          ),
        ),
      );
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      expect(sent).toHaveLength(1);
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      expect(
        queryClient
          .getQueryData<MyTeamEmailList>(["orgs", "contoso", "team-email"])
          ?.teams.find((t) => t.team.id === identity)?.receives,
      ).toEqual({ digest: false, routine: false, attention: false });
      // The other Team is as it was.
      expect(switchFrom(await row("Payments"), "Routine updates", "Payments")).toBeChecked();
    });
  });

  describe("on leaving with changes unsaved", () => {
    const dialog = () => screen.getByRole("dialog", { name: "Leave without saving?" });
    const overview = () =>
      within(screen.getByRole("navigation", { name: "Organization" })).getByRole("link", {
        name: "Overview",
      });
    function useOverview() {
      server.use(handlers.teams({ teams: [] }), handlers.emptySummary());
    }

    it("asks on a link: Keep editing stays, Discard changes goes, and coming back shows what's saved", async () => {
      usePage();
      useOverview();
      const sent = useServerTeamEmail();
      renderApp("/o/contoso/notifications");
      const paymentsRow = await row("Payments");
      await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
      await userEvent.click(switchFrom(await row("Identity"), "Team digest", "Identity"));
      await userEvent.click(overview());
      expect(dialog()).toHaveAccessibleDescription(
        "You have 2 unsaved changes on Notifications. If you leave, they’re discarded.",
      );
      expect(within(dialog()).getByRole("button", { name: "Keep editing" })).toHaveFocus();
      await userEvent.click(within(dialog()).getByRole("button", { name: "Keep editing" }));
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(window.location.pathname).toBe("/o/contoso/notifications");
      expect(switchFrom(paymentsRow, "Routine updates", "Payments")).not.toBeChecked();
      expect(theBar()).toHaveTextContent("2 unsaved changes");

      await userEvent.click(overview());
      await userEvent.click(within(dialog()).getByRole("button", { name: "Discard changes" }));
      expect(await screen.findByRole("heading", { level: 1, name: "Contoso" })).toBeInTheDocument();
      expect(sent).toEqual([]);
      await userEvent.click(
        within(screen.getByRole("navigation", { name: "Organization" })).getByRole("link", {
          name: "Notifications",
        }),
      );
      expect(switchFrom(await row("Payments"), "Routine updates", "Payments")).toBeChecked();
      expect(bar()).toBeNull();
    });

    it("saves every change, then goes, with Save and leave", async () => {
      usePage();
      useOverview();
      const sent = useServerTeamEmail();
      renderApp("/o/contoso/notifications");
      await userEvent.click(switchFrom(await row("Payments"), "Routine updates", "Payments"));
      await userEvent.click(switchFrom(await row("Identity"), "Team digest", "Identity"));
      await userEvent.click(overview());
      await userEvent.click(within(dialog()).getByRole("button", { name: "Save and leave" }));
      expect(await screen.findByRole("heading", { level: 1, name: "Contoso" })).toBeInTheDocument();
      expect(byTeam(sent)).toEqual([
        { teamId: payments, body: { digest: true, routine: false, attention: true } },
        { teamId: identity, body: { digest: true, routine: false, attention: true } },
      ]);
    });

    it("stays, and the bar says why, when Save and leave can't save a Team", async () => {
      usePage();
      useOverview();
      useServerTeamEmail(() => Promise.resolve(refused(notMemberMessage)));
      renderApp("/o/contoso/notifications");
      const identityRow = await row("Identity");
      await userEvent.click(switchFrom(identityRow, "Needs attention", "Identity"));
      await userEvent.click(overview());
      await userEvent.click(within(dialog()).getByRole("button", { name: "Save and leave" }));
      // The question closes once the save's end has rendered.
      await waitFor(() => {
        expect(screen.queryByRole("dialog")).toBeNull();
      });
      expect(within(theBar()).getByRole("alert")).toHaveTextContent(
        `Nothing was saved.Your email from the Identity Team didn’t save: ${notMemberMessage}`,
      );
      expect(window.location.pathname).toBe("/o/contoso/notifications");
      expect(switchFrom(identityRow, "Needs attention", "Identity")).not.toBeChecked();
      // Focus is back on the switch that last had it, not lost.
      await waitFor(() => {
        expect(switchFrom(identityRow, "Needs attention", "Identity")).toHaveFocus();
      });
    });

    it("asks on Back, and Discard changes goes where Back went", async () => {
      usePage();
      useOverview();
      const sent = useServerTeamEmail();
      renderApp("/o/contoso");
      await userEvent.click(
        within(await screen.findByRole("navigation", { name: "Organization" })).getByRole("link", {
          name: "Notifications",
        }),
      );
      const paymentsRow = await row("Payments");
      await userEvent.click(switchFrom(paymentsRow, "Routine updates", "Payments"));
      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      await userEvent.click(within(dialog()).getByRole("button", { name: "Keep editing" }));
      await waitFor(() => {
        expect(window.location.pathname).toBe("/o/contoso/notifications");
      });
      expect(switchFrom(paymentsRow, "Routine updates", "Payments")).not.toBeChecked();

      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      await userEvent.click(within(dialog()).getByRole("button", { name: "Discard changes" }));
      expect(await screen.findByRole("heading", { level: 1, name: "Contoso" })).toBeInTheDocument();
      // Forward shows what's saved, never the draft.
      act(() => {
        window.history.forward();
      });
      expect(switchFrom(await row("Payments"), "Routine updates", "Payments")).toBeChecked();
      expect(bar()).toBeNull();
      expect(sent).toEqual([]);
    });

    it("asks before Sign out ends the session", async () => {
      const signedOut: Request[] = [];
      usePage();
      server.use(
        handlers.signOut((request) => {
          signedOut.push(request);
        }),
        handlers.getMeta(),
      );
      const sent = useServerTeamEmail();
      renderApp("/o/contoso/notifications");
      await userEvent.click(switchFrom(await row("Payments"), "Routine updates", "Payments"));
      const signOut = async () => {
        await userEvent.click(screen.getByRole("button", { name: "Account menu" }));
        await userEvent.click(await screen.findByRole("menuitem", { name: "Sign out" }));
      };
      await signOut();
      await userEvent.click(within(dialog()).getByRole("button", { name: "Keep editing" }));
      expect(signedOut).toEqual([]);
      expect(theBar()).toHaveTextContent("1 unsaved change");

      await signOut();
      await userEvent.click(within(dialog()).getByRole("button", { name: "Save and leave" }));
      expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
      expect(signedOut).toHaveLength(1);
      expect(sent).toEqual([
        { teamId: payments, body: { digest: true, routine: false, attention: true } },
      ]);
    });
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

    it("highlights the Team, asks first, and saves the group off at once on Turn off", async () => {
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
      // Saved at once, an action: the dialog was the question, so there's no
      // Save to press, and nothing for the bar to say. As the person came
      // from an email, a toast says what stopped.
      expect(
        await screen.findByText("Needs attention from the Identity Team turned off."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: identity, body: { digest: false, routine: false, attention: false } },
      ]);
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(bar()).toBeNull();
      // The Team's row stays marked, with its switch now off, saved and focused.
      const identityRow = await row("Identity");
      expect(identityRow).toHaveAttribute("data-highlighted", "true");
      expect(await row("Payments")).not.toHaveAttribute("data-highlighted");
      const attention = within(identityRow).getByRole("switch", {
        name: "Needs attention from Identity",
      });
      expect(attention).not.toBeChecked();
      await waitFor(() => {
        expect(attention).toHaveFocus();
      });
    });

    it("stays open, and says why, when Turn off can't save it, and changes nothing", async () => {
      usePage();
      const sent = useServerTeamEmail(() => Promise.resolve(refused(notMemberMessage)));
      renderApp(stopLink(identity, "attention"));
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails from the Identity Team?",
      });
      const turnOff = within(dialog).getByRole("button", { name: "Turn off" });
      await userEvent.click(turnOff);
      expect(await within(dialog).findByRole("alert")).toHaveTextContent(notMemberMessage);
      expect(sent).toHaveLength(1);
      // Focus stays on Turn off, to try again.
      expect(turnOff).toHaveFocus();
      // Not saved, so no toast says it stopped, and the form has no change.
      expect(screen.queryByText(/from the Identity Team turned off/)).toBeNull();
      await userEvent.click(within(dialog).getByRole("button", { name: "Keep getting them" }));
      expect(screen.queryByRole("dialog")).toBeNull();
      const attention = switchFrom(await row("Identity"), "Needs attention", "Identity");
      expect(attention).toBeChecked();
      expect(attention).toHaveAccessibleName("Needs attention from Identity");
      expect(bar()).toBeNull();
    });

    // The digest can load, and be changed, before the Teams do and the link
    // is read (#388, review of slice 2).
    it("saves only its own change, and asks nothing as the link leaves the URL, with a digest change unsaved", async () => {
      const digestSent: unknown[] = [];
      usePage();
      server.use(
        handlers.setOrganizationDigest({ ...weekly, cadence: "daily" }, (r) => {
          void r.json().then((b: unknown) => digestSent.push(b));
        }),
      );
      const list = held();
      const sent = useServerTeamEmail(undefined, () => list.gate);
      renderApp(stopLink(identity, "attention"));
      await userEvent.selectOptions(
        await screen.findByRole("combobox", { name: /^How often/ }),
        "daily",
      );
      expect(theBar()).toHaveTextContent("1 unsaved change");
      list.release();

      // Reading the link takes it out of the URL: the page's own clean-up,
      // which doesn't ask about the digest's change.
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails from the Identity Team?",
      });
      await waitFor(() => {
        expect(window.location.search).toBe("");
      });
      expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();

      await userEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
      expect(
        await screen.findByText("Needs attention from the Identity Team turned off."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: identity, body: { digest: false, routine: false, attention: false } },
      ]);
      expect(digestSent).toEqual([]);
      // The digest's change is still there, unsaved, for the bar.
      await waitFor(() => {
        expect(theBar()).toHaveTextContent("1 unsaved change");
      });
      expect(within(theForm()).getByRole("combobox", { name: /^How often/ })).toHaveValue("daily");
      expect(within(theForm()).getByRole("combobox", { name: /^How often/ })).toHaveAccessibleName(
        "How often not saved",
      );
      const attention = switchFrom(await row("Identity"), "Needs attention", "Identity");
      expect(attention).not.toBeChecked();
      expect(attention).toHaveAccessibleName("Needs attention from Identity");
    });

    it("keeps the digest's reason from a failed Save, once Turn off has saved", async () => {
      usePage();
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/organization-digest", () =>
          HttpResponse.json(
            { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
            { status: 503 },
          ),
        ),
      );
      const list = held();
      const sent = useServerTeamEmail(undefined, () => list.gate);
      renderApp(stopLink(identity, "attention"));
      await userEvent.selectOptions(
        await screen.findByRole("combobox", { name: /^How often/ }),
        "daily",
      );
      await userEvent.click(saveButton());
      // The save's reload of the list lets the Teams load too.
      list.release();
      const digestFailed =
        "The Organization digest didn’t save: Lookout couldn’t reach its database. Try again.";
      // Under the stop link's dialog, which hides the page from roles.
      await waitFor(() => {
        expect(document.querySelector('[data-save-bar] [role="alert"]')).toHaveTextContent(
          digestFailed,
        );
      });
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails from the Identity Team?",
      });
      await userEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
      expect(
        await screen.findByText("Needs attention from the Identity Team turned off."),
      ).toBeInTheDocument();
      expect(sent).toHaveLength(1);
      // The digest still didn't save, and the bar still says why.
      expect(within(theBar()).getByRole("alert")).toHaveTextContent(digestFailed);
      expect(theBar()).toHaveTextContent("1 unsaved change");
    });

    it("says nothing turned off when the Team has left the list before Turn off could save", async () => {
      const digestSave = held();
      usePage();
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/organization-digest", async () => {
          await digestSave.gate;
          return HttpResponse.json({ ...weekly, cadence: "daily" });
        }),
      );
      const list = held();
      const sent = useServerTeamEmail(undefined, () => list.gate);
      const { queryClient } = renderApp(stopLink(identity, "attention"));
      await userEvent.selectOptions(
        await screen.findByRole("combobox", { name: /^How often/ }),
        "daily",
      );
      await userEvent.click(saveButton());
      list.release();
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails from the Identity Team?",
      });
      await userEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
      // The Account leaves Identity, elsewhere, while the digest saves.
      server.use(
        http.get("*/api/v1/orgs/:orgSlug/team-email", () =>
          HttpResponse.json({
            ...yourTeamsEmail,
            teams: yourTeamsEmail.teams.filter((t) => t.team.id !== identity),
          }),
        ),
      );
      await act(() =>
        queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "team-email"] }),
      );
      digestSave.release();
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      await act(() => new Promise((r) => setTimeout(r, 50)));
      expect(sent).toEqual([]);
      expect(screen.queryByText(/from the Identity Team turned off/)).toBeNull();
    });

    for (const close of ["Keep getting them", "Turn off"] as const) {
      it(`leaves focus in "Leave without saving?" when ${close} closes the stop link's dialog over it`, async () => {
        usePage();
        server.use(handlers.teams({ teams: [] }), handlers.emptySummary());
        const list = held();
        const sent = useServerTeamEmail(undefined, () => list.gate);
        renderApp(stopLink(identity, "attention"));
        await userEvent.selectOptions(
          await screen.findByRole("combobox", { name: /^How often/ }),
          "daily",
        );
        await userEvent.click(
          within(screen.getByRole("navigation", { name: "Organization" })).getByRole("link", {
            name: "Overview",
          }),
        );
        const leave = await screen.findByRole("dialog", { name: "Leave without saving?" });
        const keep = within(leave).getByRole("button", { name: "Keep editing" });
        expect(keep).toHaveFocus();
        // The Teams load, and the stop link's dialog opens over the question.
        list.release();
        const stop = await screen.findByRole("dialog", {
          name: "Turn off Needs attention emails from the Identity Team?",
        });
        await userEvent.click(within(stop).getByRole("button", { name: close }));
        await waitFor(() => {
          expect(
            screen.queryByRole("dialog", {
              name: "Turn off Needs attention emails from the Identity Team?",
            }),
          ).toBeNull();
        });
        // Back to the question, not to the switch behind it.
        await waitFor(() => {
          expect(keep).toHaveFocus();
        });
        // Turn off is an action: the question is as it was, about the digest.
        expect(within(leave).getByRole("status")).toHaveTextContent(/^$/);
        expect(leave).toHaveAccessibleDescription(
          "You have 1 unsaved change on Notifications. If you leave, they’re discarded.",
        );
        expect(sent).toHaveLength(close === "Turn off" ? 1 : 0);
      });
    }

    it("waits for a save already under way, then saves its own change alone", async () => {
      const digestSave = held();
      const digestSent: unknown[] = [];
      usePage();
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/organization-digest", async ({ request }) => {
          digestSent.push(await request.json());
          await digestSave.gate;
          return HttpResponse.json({ ...weekly, cadence: "daily" });
        }),
      );
      const list = held();
      const sent = useServerTeamEmail(undefined, () => list.gate);
      renderApp(stopLink(identity, "attention"));
      await userEvent.selectOptions(
        await screen.findByRole("combobox", { name: /^How often/ }),
        "daily",
      );
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(theBar()).toHaveTextContent("Saving 1 change…");
      });
      list.release();
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails from the Identity Team?",
      });
      const turnOff = within(dialog).getByRole("button", { name: "Turn off" });
      await userEvent.click(turnOff);
      // Nothing of its own yet: the digest's save is still out, and the
      // dialog says it's turning off, with nothing else to press.
      expect(turnOff).toHaveTextContent("Turning off…");
      expect(within(dialog).getByRole("button", { name: "Keep getting them" })).toBeDisabled();
      await act(() => new Promise((r) => setTimeout(r, 50)));
      expect(sent).toEqual([]);
      digestSave.release();
      expect(
        await screen.findByText("Needs attention from the Identity Team turned off."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: identity, body: { digest: false, routine: false, attention: false } },
      ]);
      expect(digestSent).toHaveLength(1);
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      const attention = switchFrom(await row("Identity"), "Needs attention", "Identity");
      expect(attention).not.toBeChecked();
      expect(attention).toHaveAccessibleName("Needs attention from Identity");
      expect(theForm().querySelector("[data-changed]")).toBeNull();
    });

    it("says why, and can be closed, when Turn off gets no answer in 30 seconds", async () => {
      usePage();
      const sent = useServerTeamEmail(() => new Promise<Response | undefined>(() => undefined));
      renderApp(stopLink(identity, "attention"));
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails from the Identity Team?",
      });
      vi.useFakeTimers();
      try {
        fireEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
        await vi.advanceTimersByTimeAsync(SAVE_TIMEOUT_MS);
        // And what the failure then schedules, such as the query client's notice.
        await vi.advanceTimersByTimeAsync(50);
      } finally {
        vi.useRealTimers();
      }
      expect(await within(dialog).findByRole("alert")).toHaveTextContent(tooSlow);
      expect(sent).toHaveLength(1);
      await userEvent.click(within(dialog).getByRole("button", { name: "Keep getting them" }));
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(screen.queryByText(/from the Identity Team turned off/)).toBeNull();
    });

    it("asks a Team owner to turn off Needs attention, as any Team member", async () => {
      usePage();
      const sent = useServerTeamEmail();
      renderApp(stopLink(payments, "attention"));
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails from the Payments Team?",
      });
      expect(dialog).toHaveAccessibleDescription(
        "You’ll stop getting Rotation failed, Broken binding, Deleted in Entra, orphaned client secret, Expiry warning and Expired emails from the Payments Team. You keep its Team digest and Routine updates. You can turn it back on here.",
      );
      await userEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
      expect(
        await screen.findByText("Needs attention from the Payments Team turned off."),
      ).toBeInTheDocument();
      expect(sent).toEqual([
        { teamId: payments, body: { digest: true, routine: true, attention: false } },
      ]);
      expect(
        within(await row("Payments")).getByRole("switch", {
          name: "Needs attention from Payments",
        }),
      ).not.toBeChecked();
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
      expect(bar()).toBeNull();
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

// admin-email.md slice 4: an Organization admin's Opt-outs of Organization
// admin email, on the Notifications page, in its one settings form.

/**
 * What the Organization admin gets as one, as the server keeps it: GET
 * answers with it, and each PUT saves to it, unless answer returns a
 * response instead.
 */
function useServerAdminEmail(
  receives: OrganizationAdminEmailReceives = allAdminEmail,
  answer: (body: OrganizationAdminEmailReceives) => Promise<Response | undefined> = () =>
    Promise.resolve(undefined),
) {
  let saved = { ...receives };
  const sent: OrganizationAdminEmailReceives[] = [];
  server.use(
    http.get("*/api/v1/orgs/:orgSlug/organization-admin-email/me", () =>
      HttpResponse.json({ receives: saved }),
    ),
    http.put("*/api/v1/orgs/:orgSlug/organization-admin-email/me", async ({ request }) => {
      const body = (await request.json()) as OrganizationAdminEmailReceives;
      sent.push(body);
      const instead = await answer(body);
      if (instead) return instead;
      saved = body;
      return HttpResponse.json({ receives: saved });
    }),
  );
  return sent;
}

/** The As an Organization admin card. */
async function adminCard() {
  const card = await screen.findByRole("region", { name: "As an Organization admin" });
  // Once what the admin gets has loaded.
  await within(card).findByRole("list", { name: "Organization admin email you get" });
  return card;
}

/** The card's switch for a group, saved or not. */
const adminSwitch = (card: HTMLElement, group: string) =>
  within(card).getByRole("switch", {
    name: new RegExp(`^${group} as an Organization admin( not saved)?$`),
  });

describe("As an Organization admin", () => {
  it("comes after From your Teams, for an Organization admin, with a switch for each group", async () => {
    usePage();
    useServerAdminEmail({ routine: true, attention: false, claimRequests: true });
    renderApp("/o/contoso/notifications");
    const card = await adminCard();
    // In the page's one form, after From your Teams.
    expect(theForm()).toContainElement(card);
    const teams = screen.getByRole("region", { name: "From your Teams" });
    expect(teams.compareDocumentPosition(card) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(card).toHaveTextContent(
      "What Lookout emails every Organization admin of Contoso, and whether you get it.",
    );
    const rows = await within(card).findAllByRole("listitem");
    expect(rows.map((r) => r.getAttribute("aria-label"))).toEqual([
      "Routine updates",
      "Needs attention",
      "Claim requests",
    ]);
    // Each with its line of what it holds, from the same words as the Email page's.
    expect(rows[0]).toHaveTextContent("Lookout rotated a connection’s client secret.");
    expect(rows[1]).toHaveTextContent(
      "A connection, a Registered vault or a Rotation binding has a problem or works again, or Lookout found an orphaned client secret.",
    );
    expect(rows[2]).toHaveTextContent("A Team asks to claim an app registration.");
    expect(adminSwitch(card, "Routine updates")).toBeChecked();
    expect(adminSwitch(card, "Needs attention")).not.toBeChecked();
    expect(adminSwitch(card, "Claim requests")).toBeChecked();
    // Its foot says who sees it, and what still reaches them, once.
    expect(card).toHaveTextContent(
      "Other Organization admins can see what you turn off. Your Teams and your own Subscriptions still reach you, and you get each email once.",
    );
    expect(within(card).getByRole("link", { name: "Other Organization admins" })).toHaveAttribute(
      "href",
      "/o/contoso/email/organization-admins",
    );
    expect(bar()).toBeNull();
  });

  it("isn't there for a member who isn't an Organization admin, and isn't asked for", async () => {
    usePage(fabrikam);
    const asked: string[] = [];
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/organization-admin-email/me", ({ request }) => {
        asked.push(request.url);
        return HttpResponse.json(
          { code: "organization_admin_required", message: "Organization admins only." },
          { status: 403 },
        );
      }),
    );
    renderApp("/o/fabrikam/notifications");
    await screen.findByRole("region", { name: "From your Teams" });
    await act(() => new Promise((r) => setTimeout(r, 50)));
    expect(screen.queryByRole("region", { name: "As an Organization admin" })).toBeNull();
    expect(screen.queryByText(/Organization admin email/)).toBeNull();
    expect(asked).toEqual([]);
  });

  it("changes nothing until Save, which sends all three groups in one request, with the rest of the page", async () => {
    const digestSent: unknown[] = [];
    usePage();
    server.use(
      handlers.setOrganizationDigest({ ...weekly, cadence: "daily" }, (r) => {
        void r.json().then((b: unknown) => digestSent.push(b));
      }),
    );
    const teamSent = useServerTeamEmail();
    const sent = useServerAdminEmail();
    const reloads: string[] = [];
    const { queryClient } = renderApp("/o/contoso/notifications");
    const card = await adminCard();
    await userEvent.click(adminSwitch(card, "Routine updates"));
    await userEvent.click(adminSwitch(card, "Claim requests"));
    expect(adminSwitch(card, "Routine updates")).not.toBeChecked();
    expect(adminSwitch(card, "Routine updates")).toHaveAccessibleName(
      "Routine updates as an Organization admin not saved",
    );
    await userEvent.selectOptions(
      within(theForm()).getByRole("combobox", { name: /^How often/ }),
      "daily",
    );
    expect(theBar()).toHaveTextContent("3 unsaved changes");
    expect(sent).toEqual([]);
    // The Email page's counts and choices, reloaded once it saves.
    queryClient.getQueryCache().subscribe((event) => {
      if (event.type === "updated" && event.action.type === "invalidate") {
        reloads.push(JSON.stringify(event.query.queryKey));
      }
    });
    queryClient.setQueryData(["orgs", "contoso", "organization-admin-email"], {});

    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(formStatus()).toHaveTextContent("Saved 3 changes.");
    });
    expect(sent).toEqual([{ routine: false, attention: true, claimRequests: false }]);
    expect(digestSent).toHaveLength(1);
    expect(teamSent).toEqual([]);
    expect(reloads).toContain(JSON.stringify(["orgs", "contoso", "organization-admin-email"]));
    expect(adminSwitch(card, "Routine updates")).toHaveAccessibleName(
      "Routine updates as an Organization admin",
    );
    expect(adminSwitch(card, "Routine updates")).not.toBeChecked();
    expect(adminSwitch(card, "Claim requests")).not.toBeChecked();
    expect(theForm().querySelector("[data-changed]")).toBeNull();
  });

  it("sends nothing for a switch pressed back, and puts every switch back on Discard", async () => {
    usePage();
    const sent = useServerAdminEmail();
    renderApp("/o/contoso/notifications");
    const card = await adminCard();
    await userEvent.click(adminSwitch(card, "Needs attention"));
    await userEvent.click(adminSwitch(card, "Needs attention"));
    expect(bar()).toBeNull();
    await userEvent.click(adminSwitch(card, "Needs attention"));
    await userEvent.click(adminSwitch(card, "Routine updates"));
    expect(theBar()).toHaveTextContent("2 unsaved changes");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Discard" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(formStatus()).toHaveTextContent("Discarded 2 changes.");
    expect(adminSwitch(card, "Needs attention")).toBeChecked();
    expect(adminSwitch(card, "Routine updates")).toBeChecked();
    expect(sent).toEqual([]);
  });

  it("keeps a change that didn't save, with why under the card's rows and in the bar", async () => {
    usePage();
    const sent = useServerAdminEmail(allAdminEmail, () =>
      Promise.resolve(
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          { status: 503 },
        ),
      ),
    );
    renderApp("/o/contoso/notifications");
    const card = await adminCard();
    await userEvent.click(adminSwitch(card, "Needs attention"));
    await userEvent.click(saveButton());
    expect(await within(theBar()).findByRole("alert")).toHaveTextContent(
      "Nothing was saved.What you get as an Organization admin didn’t save: Lookout couldn’t reach its database. Try again.",
    );
    expect(sent).toHaveLength(1);
    expect(card).toHaveTextContent("Lookout couldn’t reach its database. Try again.");
    expect(adminSwitch(card, "Needs attention")).toHaveAccessibleName(
      "Needs attention as an Organization admin not saved",
    );
    expect(adminSwitch(card, "Needs attention")).not.toBeChecked();
  });

  describe("an email footer's stop link", () => {
    const stopLink = (stop: string) =>
      `/o/contoso/notifications?as=organization-admin&stop=${stop}`;

    it("marks the group, asks first, and saves it off at once on Turn off", async () => {
      usePage();
      const teamSent = useServerTeamEmail();
      const sent = useServerAdminEmail({ routine: false, attention: true, claimRequests: true });
      renderApp(stopLink("attention"));
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails as an Organization admin?",
      });
      expect(dialog).toHaveAccessibleDescription(
        "You’ll stop getting the emails that go to every Organization admin of Contoso when a connection, a Registered vault or a Rotation binding has a problem. A Team you’re on, or one of your own Subscriptions, still reaches you. You can turn it back on here.",
      );
      // Opening the link changed nothing, and it has left the URL, so a
      // reload doesn't ask again. From your Teams says nothing of it.
      expect(sent).toEqual([]);
      await waitFor(() => {
        expect(window.location.search).toBe("");
      });
      expect(window.location.pathname).toBe("/o/contoso/notifications");
      expect(screen.queryByText("Lookout can’t read that link")).toBeNull();

      await userEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
      // Saved at once, an action, built from what's saved: a toast says
      // what stopped, and the bar has nothing to say.
      expect(
        await screen.findByText("Needs attention as an Organization admin turned off."),
      ).toBeInTheDocument();
      expect(sent).toEqual([{ routine: false, attention: false, claimRequests: true }]);
      expect(teamSent).toEqual([]);
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(bar()).toBeNull();
      // Its row stays marked, its switch now off, saved and focused.
      const card = await adminCard();
      const marked = within(card).getByRole("listitem", { name: "Needs attention" });
      expect(marked).toHaveAttribute("data-highlighted", "true");
      expect(within(card).getByRole("listitem", { name: "Routine updates" })).not.toHaveAttribute(
        "data-highlighted",
      );
      const attention = adminSwitch(card, "Needs attention");
      expect(attention).not.toBeChecked();
      expect(attention).toHaveAccessibleName("Needs attention as an Organization admin");
      await waitFor(() => {
        expect(attention).toHaveFocus();
      });
    });

    it("says only what stops for a group that comes no other way", async () => {
      usePage();
      useServerAdminEmail();
      renderApp(stopLink("claim_requests"));
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Claim requests as an Organization admin?",
      });
      expect(dialog).toHaveAccessibleDescription(
        "You’ll stop getting the emails that go to every Organization admin of Contoso when a Team asks to claim an app registration. You can turn it back on here.",
      );
    });

    it("changes nothing on Keep getting them", async () => {
      usePage();
      const sent = useServerAdminEmail();
      renderApp(stopLink("routine"));
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Routine updates as an Organization admin?",
      });
      await userEvent.click(within(dialog).getByRole("button", { name: "Keep getting them" }));
      expect(screen.queryByRole("dialog")).toBeNull();
      const routine = adminSwitch(await adminCard(), "Routine updates");
      expect(routine).toBeChecked();
      expect(routine).toHaveFocus();
      expect(sent).toEqual([]);
      expect(bar()).toBeNull();
      expect(window.location.search).toBe("");
    });

    it("stays open, and says why, when Turn off can't save it, and changes nothing", async () => {
      usePage();
      const sent = useServerAdminEmail(allAdminEmail, () =>
        Promise.resolve(
          HttpResponse.json(
            { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
            { status: 503 },
          ),
        ),
      );
      renderApp(stopLink("attention"));
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails as an Organization admin?",
      });
      const turnOff = within(dialog).getByRole("button", { name: "Turn off" });
      await userEvent.click(turnOff);
      expect(await within(dialog).findByRole("alert")).toHaveTextContent(
        "Lookout couldn’t reach its database. Try again.",
      );
      expect(sent).toHaveLength(1);
      expect(turnOff).toHaveFocus();
      await userEvent.click(within(dialog).getByRole("button", { name: "Keep getting them" }));
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(adminSwitch(await adminCard(), "Needs attention")).toBeChecked();
      expect(screen.queryByText(/as an Organization admin turned off/)).toBeNull();
      expect(bar()).toBeNull();
    });

    it("saves only its own group, from what's saved, leaving the page's changes unsaved", async () => {
      usePage();
      const digestSent: unknown[] = [];
      server.use(
        handlers.setOrganizationDigest({ ...weekly, cadence: "daily" }, (r) => {
          void r.json().then((b: unknown) => digestSent.push(b));
        }),
      );
      const sent = useServerAdminEmail();
      // What the admin gets loads after the digest is changed.
      const mine = held();
      server.use(
        http.get("*/api/v1/orgs/:orgSlug/organization-admin-email/me", async () => {
          await mine.gate;
          return HttpResponse.json({ receives: allAdminEmail });
        }),
      );
      renderApp(stopLink("attention"));
      await userEvent.selectOptions(
        await screen.findByRole("combobox", { name: /^How often/ }),
        "daily",
      );
      expect(theBar()).toHaveTextContent("1 unsaved change");
      mine.release();
      // Reading the link takes it out of the URL: the page's own clean-up,
      // which doesn't ask about the digest's change.
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails as an Organization admin?",
      });
      await waitFor(() => {
        expect(window.location.search).toBe("");
      });
      expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
      await userEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
      expect(
        await screen.findByText("Needs attention as an Organization admin turned off."),
      ).toBeInTheDocument();
      expect(sent).toEqual([{ routine: true, attention: false, claimRequests: true }]);
      expect(digestSent).toEqual([]);
      await waitFor(() => {
        expect(theBar()).toHaveTextContent("1 unsaved change");
      });
      expect(within(theForm()).getByRole("combobox", { name: /^How often/ })).toHaveValue("daily");
      expect(adminSwitch(await adminCard(), "Needs attention")).toHaveAccessibleName(
        "Needs attention as an Organization admin",
      );
    });

    it("waits for a save already under way, then saves its own change alone", async () => {
      const digestSave = held();
      const digestSent: unknown[] = [];
      usePage();
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/organization-digest", async ({ request }) => {
          digestSent.push(await request.json());
          await digestSave.gate;
          return HttpResponse.json({ ...weekly, cadence: "daily" });
        }),
      );
      const sent = useServerAdminEmail();
      // What the admin gets loads once the save has started.
      const mine = held();
      server.use(
        http.get("*/api/v1/orgs/:orgSlug/organization-admin-email/me", async () => {
          await mine.gate;
          return HttpResponse.json({ receives: allAdminEmail });
        }),
      );
      renderApp(stopLink("attention"));
      await userEvent.selectOptions(
        await screen.findByRole("combobox", { name: /^How often/ }),
        "daily",
      );
      await userEvent.click(saveButton());
      await waitFor(() => {
        expect(theBar()).toHaveTextContent("Saving 1 change…");
      });
      mine.release();
      const dialog = await screen.findByRole("dialog", {
        name: "Turn off Needs attention emails as an Organization admin?",
      });
      const turnOff = within(dialog).getByRole("button", { name: "Turn off" });
      await userEvent.click(turnOff);
      // Nothing of its own yet: the digest's save is still out, and the
      // dialog says it's turning off, with nothing else to press.
      expect(turnOff).toHaveTextContent("Turning off…");
      expect(within(dialog).getByRole("button", { name: "Keep getting them" })).toBeDisabled();
      await act(() => new Promise((r) => setTimeout(r, 50)));
      expect(sent).toEqual([]);
      digestSave.release();
      expect(
        await screen.findByText("Needs attention as an Organization admin turned off."),
      ).toBeInTheDocument();
      expect(sent).toEqual([{ routine: true, attention: false, claimRequests: true }]);
      expect(digestSent).toHaveLength(1);
      await waitFor(() => {
        expect(formStatus()).toHaveTextContent("Saved 1 change.");
      });
      const attention = adminSwitch(await adminCard(), "Needs attention");
      expect(attention).not.toBeChecked();
      expect(attention).toHaveAccessibleName("Needs attention as an Organization admin");
      expect(theForm().querySelector("[data-changed]")).toBeNull();
    });

    it("isn't a link with another as and no Team or group, so nothing says it can't be read", async () => {
      usePage();
      const sent = useServerAdminEmail();
      renderApp("/o/contoso/notifications?as=foo");
      const card = await adminCard();
      await screen.findByRole("list", { name: "Your Teams" });
      expect(screen.queryByText("Lookout can’t read that link")).toBeNull();
      expect(within(card).queryByRole("status")).toBeNull();
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(sent).toEqual([]);
    });

    it.each([
      ["a group Lookout doesn't have", stopLink("everything"), "Lookout can’t read that link"],
      ["a Team's group", stopLink("digest"), "Lookout can’t read that link"],
      ["a name every object has", stopLink("toString"), "Lookout can’t read that link"],
      [
        "no group",
        "/o/contoso/notifications?as=organization-admin",
        "Lookout can’t read that link",
      ],
      [
        "a group already off",
        stopLink("routine"),
        "You’ve already turned off Routine updates as an Organization admin",
      ],
    ])("says why it changes nothing for %s", async (_, path, title) => {
      usePage();
      const sent = useServerAdminEmail({ routine: false, attention: true, claimRequests: true });
      renderApp(path);
      const card = await adminCard();
      expect(await within(card).findByText(title)).toBeInTheDocument();
      expect(screen.queryByRole("dialog")).toBeNull();
      await waitFor(() => {
        expect(window.location.search).toBe("");
      });
      expect(sent).toEqual([]);
      // From your Teams says nothing of it, and the card works as without it.
      const teams = screen.getByRole("region", { name: "From your Teams" });
      expect(within(teams).queryByRole("status")).toBeNull();
      expect(adminSwitch(card, "Needs attention")).toBeChecked();
      expect(bar()).toBeNull();
    });

    it("tells a member who isn't an Organization admin, where the card would be, and changes nothing", async () => {
      usePage(fabrikam);
      const sent: unknown[] = [];
      server.use(
        http.put("*/api/v1/orgs/:orgSlug/organization-admin-email/me", ({ request }) => {
          sent.push(request.url);
          return HttpResponse.json({}, { status: 403 });
        }),
      );
      renderApp("/o/fabrikam/notifications?as=organization-admin&stop=attention");
      const note = await screen.findByText("You aren’t an Organization admin of Fabrikam");
      expect(note.closest('[role="status"]')).toHaveTextContent(
        "So no Organization admin email comes to you, and nothing was turned off.",
      );
      expect(theForm()).toContainElement(note);
      expect(screen.queryByRole("region", { name: "As an Organization admin" })).toBeNull();
      expect(screen.queryByRole("dialog")).toBeNull();
      await waitFor(() => {
        expect(window.location.search).toBe("");
      });
      // It stays once the link has left the URL.
      expect(screen.getByText("You aren’t an Organization admin of Fabrikam")).toBeInTheDocument();
      expect(sent).toEqual([]);
      expect(bar()).toBeNull();
    });
  });
});
