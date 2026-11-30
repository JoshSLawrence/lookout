import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { OrganizationDigest, Team, TeamDigest, TeamEmail } from "../../api/client";
import { builtinDefaults } from "../../rotationPolicy";
import { describeDigest } from "../../labels";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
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

const weeklyDefault: TeamDigest = {
  cadence: "weekly",
  time: "08:00",
  weekday: "monday",
  timeZone: "Europe/London",
  nextDigestAt: "2026-11-23T08:00:00Z",
  canManage: true,
  canSendToSelf: true,
  // Four Team members Lookout can email, one of whom turned it off.
  recipients: 3,
  members: 4,
  membersReceiving: 3,
  extraAddresses: 0,
  sendsToRecipientsLeft: 3,
};

/** When the server built a digest sent now, and the toast's time for it. */
const builtAt = "2026-11-21T14:05:00Z";
const compiledAt = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  timeZoneName: "short",
});
/** The browser's zone's short name, which the toast names, as the email does. */
const zone = compiledAt
  .formatToParts(new Date(builtAt))
  .find((p) => p.type === "timeZoneName")?.value;
const compiled = `Compiled at ${compiledAt.format(new Date(builtAt))}. It can take a minute or two to arrive.`;

/** Four Team members Lookout can email, one of whom turned the Team digest off. */
const fourMembers: TeamEmail = {
  members: 4,
  receiving: { digest: 3, routine: 4, attention: 4 },
  canManage: true,
  choices: [
    {
      account: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
      role: "owner",
      receives: { digest: true, routine: true, attention: true },
      locked: ["attention"],
    },
  ],
};

function useTeam(digest: TeamDigest, team: Team = payments, email: TeamEmail = fourMembers) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.team(team),
    handlers.teamMembers({ members: [] }),
    handlers.members({ members: [] }),
    handlers.teamDigest(digest),
    handlers.teamEmail(email),
    handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    // What the Team page counts of them: nothing.
    handlers.emptySummary(),
  );
}

async function openDigestTab() {
  await userEvent.click(await screen.findByRole("tab", { name: "Notifications" }));
  return screen.findByRole("form", { name: "Team digest" });
}

describe("Team digest", () => {
  it("shows the default and lets a Team owner change it", async () => {
    const sent: unknown[] = [];
    useTeam(weeklyDefault);
    server.use(
      handlers.setTeamDigest(
        { ...weeklyDefault, cadence: "daily", time: "17:45", nextDigestAt: "2026-11-16T17:45:00Z" },
        (r) => {
          void r.json().then((b: unknown) => sent.push(b));
        },
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const form = await openDigestTab();
    expect(within(form).getByText("Europe/London")).toBeInTheDocument();
    const often = within(form).getByRole("combobox", { name: "How often" });
    expect(often).toHaveValue("weekly");
    expect(within(form).getByRole("combobox", { name: "Day" })).toHaveValue("monday");

    await userEvent.selectOptions(often, "daily");
    expect(within(form).queryByRole("combobox", { name: "Day" })).not.toBeInTheDocument();
    const time = within(form).getByLabelText("Time of day");
    await userEvent.clear(time);
    await userEvent.type(time, "17:45");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([{ cadence: "daily", time: "17:45", weekday: "monday" }]);
    });
  });

  it("says when a change isn't saved yet, until it is", async () => {
    useTeam(weeklyDefault);
    server.use(handlers.setTeamDigest({ ...weeklyDefault, cadence: "daily" }));
    renderApp(`/o/contoso/teams/${payments.id}`);
    const form = await openDigestTab();
    const save = within(form).getByRole("button", { name: "Save" });
    expect(within(form).queryByText("Not saved yet.")).toBeNull();
    expect(save).not.toHaveAccessibleDescription();

    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "How often" }),
      "daily",
    );
    expect(within(form).getByText("Not saved yet.")).toBeVisible();
    expect(save).toHaveAccessibleDescription("Not saved yet.");

    // Back as it was, there's nothing to save.
    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "How often" }),
      "weekly",
    );
    expect(within(form).queryByText("Not saved yet.")).toBeNull();

    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "How often" }),
      "daily",
    );
    await userEvent.click(save);
    await waitFor(() => {
      expect(screen.queryByText("Not saved yet.")).toBeNull();
    });
  });

  it("compares and saves only the fields its cadence shows", async () => {
    const daily: TeamDigest = { ...weeklyDefault, cadence: "daily" };
    const sent: unknown[] = [];
    useTeam(daily);
    server.use(
      handlers.setTeamDigest({ ...daily, time: "09:15" }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const form = await openDigestTab();
    const often = within(form).getByRole("combobox", { name: "How often" });
    const save = within(form).getByRole("button", { name: "Save" });

    // A Day picked, then hidden again: what shows is what's saved.
    await userEvent.selectOptions(often, "weekly");
    await userEvent.selectOptions(within(form).getByRole("combobox", { name: "Day" }), "friday");
    await userEvent.selectOptions(often, "daily");
    expect(within(form).queryByText("Not saved yet.")).toBeNull();
    expect(save).toBeDisabled();

    // Saving a change sends the saved Day, not the hidden one.
    const time = within(form).getByLabelText("Time of day");
    await userEvent.clear(time);
    await userEvent.type(time, "09:15");
    await userEvent.click(save);
    await waitFor(() => {
      expect(sent).toEqual([{ cadence: "daily", time: "09:15", weekday: "monday" }]);
    });
  });

  it("leaves the Team page's one primary to Add a member, on its Notifications tab", async () => {
    useTeam(weeklyDefault);
    renderApp(`/o/contoso/teams/${payments.id}`);
    const form = await openDigestTab();
    // The rest of the tab, loaded: who gets the Team's email.
    await screen.findAllByLabelText("Team members’ choices");
    expect(within(form).getByRole("button", { name: "Save" })).toHaveAttribute(
      "data-variant",
      "secondary",
    );
    const primaries = within(screen.getByRole("main"))
      .getAllByRole("button")
      .filter((b) => b.dataset.variant === "primary");
    expect(primaries).toEqual([screen.getByRole("button", { name: "Add a member" })]);
  });

  it("is read-only for those who can't manage the Team", async () => {
    useTeam(
      { ...weeklyDefault, canManage: false },
      { ...payments, myRole: null, canManage: false },
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const form = await openDigestTab();
    expect(within(form).getByRole("combobox", { name: "How often" })).toBeDisabled();
    expect(within(form).queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    expect(within(form).getByText(/Only Team owners and Organization admins/)).toBeInTheDocument();
  });

  it("is sent now from its card, to everyone who receives it or just you", async () => {
    const sent: unknown[] = [];
    useTeam(weeklyDefault);
    server.use(
      handlers.sendTeamDigest({ to: "recipients", recipients: 3, builtAt }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    await userEvent.click(await within(card).findByRole("button", { name: "Send now" }));
    let dialog = await screen.findByRole("dialog", { name: "Send the Team digest now" });
    const all = within(dialog).getByRole("radio", { name: "Everyone who receives it" });
    const me = within(dialog).getByRole("radio", { name: "Just me" });
    // Just me first, and to start, so sending never emails everyone by
    // default; it names your address.
    expect(within(dialog).getAllByRole("radio")).toEqual([me, all]);
    expect(me).toBeChecked();
    expect(all).not.toBeChecked();
    await waitFor(() => {
      expect(me).toHaveAccessibleDescription("avery@contoso.example");
    });
    // The server's count, which leaves out who turned the Team digest off.
    expect(all).toHaveAccessibleDescription(
      "3 of the 4 Team members. 1 turned the Team digest off.",
    );
    expect(dialog).not.toHaveTextContent("This emails");
    await userEvent.click(all);
    // Before sending to all, it warns how many it emails, and how many
    // more sends to everyone the hour allows.
    expect(dialog).toHaveTextContent(
      "This emails 3 recipients. 3 more sends to everyone are allowed this hour.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Send to 3 recipients" }));
    await waitFor(() => {
      expect(sent).toEqual([{ to: "recipients" }]);
    });
    expect(await screen.findByText("Sent the Team digest to 3 recipients.")).toBeInTheDocument();
    // It says when it was compiled.
    expect(screen.getByText(compiled)).toBeInTheDocument();
    // In a time zone, so it reads against the email's "As of".
    expect(zone).toBeTruthy();
    expect(compiled).toContain(` ${zone ?? ""}.`);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    server.use(
      handlers.sendTeamDigest({ to: "self", recipients: 1, builtAt }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    await userEvent.click(within(card).getByRole("button", { name: "Send now" }));
    dialog = await screen.findByRole("dialog", { name: "Send the Team digest now" });
    // Back to Just me, and Enter sends it to me alone.
    expect(within(dialog).getByRole("radio", { name: "Just me" })).toBeChecked();
    await userEvent.keyboard("{Enter}");
    await waitFor(() => {
      expect(sent).toEqual([{ to: "recipients" }, { to: "self" }]);
    });
    expect(await screen.findByText("Sent the Team digest to you.")).toBeInTheDocument();
  });

  it("says when nobody would get it, and can only be sent to you", async () => {
    useTeam({ ...weeklyDefault, recipients: 0, membersReceiving: 0 }, payments, {
      ...fourMembers,
      receiving: { ...fourMembers.receiving, digest: 0 },
    });
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    await userEvent.click(await within(card).findByRole("button", { name: "Send now" }));
    const dialog = await screen.findByRole("dialog", { name: "Send the Team digest now" });
    const all = within(dialog).getByRole("radio", { name: "Everyone who receives it" });
    expect(all).toBeDisabled();
    expect(all).toHaveAccessibleDescription(
      "Nobody receives this digest. Send it to yourself instead.",
    );
  });

  it("says when every Team member would get it", async () => {
    useTeam({ ...weeklyDefault, recipients: 4, membersReceiving: 4 }, payments, {
      ...fourMembers,
      receiving: { ...fourMembers.receiving, digest: 4 },
    });
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    await userEvent.click(await within(card).findByRole("button", { name: "Send now" }));
    const dialog = await screen.findByRole("dialog", { name: "Send the Team digest now" });
    const all = within(dialog).getByRole("radio", { name: "Everyone who receives it" });
    await waitFor(() => {
      expect(all).toHaveAccessibleDescription("All 4 Team members.");
    });
    await userEvent.click(all);
    expect(
      within(dialog).getByRole("button", { name: "Send to 4 recipients" }),
    ).toBeInTheDocument();
  });

  it("counts the extra addresses that get it, as recipients", async () => {
    const extra = {
      ...weeklyDefault,
      members: 6,
      membersReceiving: 5,
      extraAddresses: 2,
      recipients: 7,
    };
    useTeam(extra);
    server.use(handlers.sendTeamDigest({ to: "recipients", recipients: 7, builtAt }));
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    expect(
      await within(card).findByText(/hasn’t turned it off, and 2 extra addresses\./),
    ).toBeInTheDocument();
    await userEvent.click(within(card).getByRole("button", { name: "Send now" }));
    const dialog = await screen.findByRole("dialog", { name: "Send the Team digest now" });
    const all = within(dialog).getByRole("radio", { name: "Everyone who receives it" });
    expect(all).toHaveAccessibleDescription(
      "5 of the 6 Team members and 2 extra addresses. 1 member turned the Team digest off.",
    );
    await userEvent.click(all);
    await userEvent.click(within(dialog).getByRole("button", { name: "Send to 7 recipients" }));
    expect(await screen.findByText("Sent the Team digest to 7 recipients.")).toBeInTheDocument();
  });

  it("goes to its extra addresses when every Team member turned it off", async () => {
    useTeam({
      ...weeklyDefault,
      members: 2,
      membersReceiving: 0,
      extraAddresses: 1,
      recipients: 1,
    });
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    await userEvent.click(await within(card).findByRole("button", { name: "Send now" }));
    const dialog = await screen.findByRole("dialog", { name: "Send the Team digest now" });
    const all = within(dialog).getByRole("radio", { name: "Everyone who receives it" });
    expect(all).toBeEnabled();
    expect(all).toHaveAccessibleDescription(
      "1 extra address. All 2 Team members turned the Team digest off.",
    );
  });

  it("says when the next one is due in its own time zone, as its schedule is", async () => {
    useTeam(weeklyDefault);
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    await within(card).findByText(/Mondays at 08:00, Europe\/London\./);
    const next = new Intl.DateTimeFormat(undefined, {
      dateStyle: "medium",
      timeStyle: "short",
      timeZone: "Europe/London",
    }).format(new Date(weeklyDefault.nextDigestAt ?? ""));
    expect(card).toHaveTextContent(`Next: ${next} GMT`);
    const form = await openDigestTab();
    expect(form).toHaveTextContent(`The next one is due ${next} GMT`);
  });

  it("can't be sent now by those who aren't on the Team", async () => {
    useTeam(
      { ...weeklyDefault, canManage: false, canSendToSelf: false, sendsToRecipientsLeft: null },
      { ...payments, myRole: null, canManage: false },
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    await within(card).findByText(/Mondays at 08:00/);
    expect(within(card).queryByRole("button", { name: "Send now" })).not.toBeInTheDocument();
  });

  it("is sent now by a Team member to themselves alone, with no choice", async () => {
    const sent: unknown[] = [];
    useTeam(
      { ...weeklyDefault, canManage: false, canSendToSelf: true, sendsToRecipientsLeft: null },
      { ...payments, myRole: "member", canManage: false },
    );
    server.use(
      handlers.sendTeamDigest({ to: "self", recipients: 1, builtAt }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    const sendNow = await within(card).findByRole("button", { name: "Send now" });
    // A Team member doesn't edit it. (Checked before the dialog opens,
    // which hides the card from role queries.)
    expect(within(card).queryByRole("button", { name: "Edit the Team digest" })).toBeNull();
    await userEvent.click(sendNow);
    const dialog = await screen.findByRole("dialog", { name: "Send yourself the Team digest" });
    expect(within(dialog).queryAllByRole("radio")).toHaveLength(0);
    // It says where it goes, and who else can send it to everyone.
    await waitFor(() => {
      expect(dialog).toHaveAccessibleDescription(
        "Lookout compiles it now and emails it to avery@contoso.example. It says what the next digest would say if it were due now. The schedule doesn’t change.",
      );
    });
    expect(dialog).toHaveTextContent(
      "Only you get it. Team owners and Organization admins can also send it to everyone who receives it.",
    );
    expect(dialog).not.toHaveTextContent("3 of the 4 Team members");
    await userEvent.click(within(dialog).getByRole("button", { name: "Send to me" }));
    await waitFor(() => {
      expect(sent).toEqual([{ to: "self" }]);
    });
    expect(await screen.findByText("Sent the Team digest to you.")).toBeInTheDocument();
    expect(screen.getByText(compiled)).toBeInTheDocument();
  });

  it("says when one more send to everyone is allowed this hour", async () => {
    useTeam({ ...weeklyDefault, sendsToRecipientsLeft: 1 });
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    await userEvent.click(await within(card).findByRole("button", { name: "Send now" }));
    const dialog = await screen.findByRole("dialog", { name: "Send the Team digest now" });
    await userEvent.click(within(dialog).getByRole("radio", { name: "Everyone who receives it" }));
    expect(dialog).toHaveTextContent(
      "This emails 3 recipients. 1 more send to everyone is allowed this hour.",
    );
    expect(within(dialog).getByRole("button", { name: "Send to 3 recipients" })).toBeEnabled();
  });

  it("can't be sent to everyone again once the hour's sends are used", async () => {
    const sent: unknown[] = [];
    useTeam({ ...weeklyDefault, sendsToRecipientsLeft: 0 });
    server.use(
      handlers.sendTeamDigest({ to: "self", recipients: 1, builtAt }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    await userEvent.click(await within(card).findByRole("button", { name: "Send now" }));
    const dialog = await screen.findByRole("dialog", { name: "Send the Team digest now" });
    await userEvent.click(within(dialog).getByRole("radio", { name: "Everyone who receives it" }));
    expect(dialog).toHaveTextContent(
      "This emails 3 recipients. No more sends to everyone are allowed this hour.",
    );
    expect(within(dialog).getByRole("button", { name: "Send to 3 recipients" })).toBeDisabled();
    // Just me still goes.
    await userEvent.click(within(dialog).getByRole("radio", { name: "Just me" }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Send to me" }));
    await waitFor(() => {
      expect(sent).toEqual([{ to: "self" }]);
    });
  });

  it("opens on the Notifications tab from a link to the Digest tab it replaced", async () => {
    useTeam(weeklyDefault);
    renderApp(`/o/contoso/teams/${payments.id}?tab=digest`);
    const tab = await screen.findByRole("tab", { name: "Notifications" });
    expect(tab).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByRole("form", { name: "Team digest" })).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "Digest" })).not.toBeInTheDocument();
  });

  it("is edited from its card, on the Notifications tab", async () => {
    useTeam(weeklyDefault);
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await screen.findByRole("region", { name: "Team digest" });
    await userEvent.click(
      await within(card).findByRole("button", { name: "Edit the Team digest" }),
    );
    expect(screen.getByRole("tab", { name: "Notifications" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(await screen.findByRole("form", { name: "Team digest" })).toBeInTheDocument();
  });

  it("says when it's off", async () => {
    useTeam({ ...weeklyDefault, cadence: "off", nextDigestAt: null });
    renderApp(`/o/contoso/teams/${payments.id}`);
    const form = await openDigestTab();
    expect(within(form).getByText("It’s off.")).toBeInTheDocument();
    expect(within(form).queryByLabelText("Time of day")).not.toBeInTheDocument();
  });
});

describe("Organization digest", () => {
  const off: OrganizationDigest = {
    cadence: "off",
    time: "08:00",
    weekday: "monday",
    timeZone: "UTC",
    nextDigestAt: null,
    recipients: null,
    extraAddresses: null,
    sendsToRecipientsLeft: null,
  };

  /** What the Notifications page loads, besides the digest. */
  function useNotificationsPage(org = contoso) {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(org),
      handlers.myTeams(),
      handlers.myTeamEmail({ timeZone: "UTC", teams: [] }),
      handlers.mySubscriptions({ subscriptions: [] }),
    );
  }

  it("opts in on the Organization's own Notifications page", async () => {
    const sent: { slug: string | undefined; body: unknown }[] = [];
    useNotificationsPage(fabrikam);
    server.use(
      handlers.organizationDigest(off),
      handlers.setOrganizationDigest(
        { ...off, cadence: "weekly", weekday: "tuesday", time: "07:30", timeZone: "Asia/Tokyo" },
        (r, params) => {
          void r.json().then((body: unknown) => sent.push({ slug: params.orgSlug, body }));
        },
      ),
    );
    renderApp("/o/fabrikam/notifications");
    const card = await screen.findByRole("region", { name: "Organization digest" });
    // Its intro is one line about what it is: the rest is in the form.
    expect(
      within(card).getByText("A summary email of all of Fabrikam, sent only to you."),
    ).toBeVisible();
    // No picker: the page is the Organization's.
    expect(within(card).queryByRole("combobox", { name: "Digest of" })).toBeNull();
    const form = await within(card).findByRole("form", { name: "Organization digest" });
    expect(within(form).getByText("It’s off.")).toBeInTheDocument();
    // Nothing to save until something changes.
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();
    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "How often" }),
      "weekly",
    );
    expect(within(form).getByRole("button", { name: "Save" })).toBeEnabled();
    await userEvent.selectOptions(within(form).getByRole("combobox", { name: "Day" }), "tuesday");
    const time = within(form).getByLabelText("Time of day");
    await userEvent.clear(time);
    await userEvent.type(time, "07:30");
    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "Time zone" }),
      "Asia/Tokyo",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          slug: "fabrikam",
          body: { cadence: "weekly", time: "07:30", weekday: "tuesday", timeZone: "Asia/Tokyo" },
        },
      ]);
    });
  });

  it("says when a change isn't saved yet, the time zone too, until it is", async () => {
    useNotificationsPage(fabrikam);
    server.use(
      handlers.organizationDigest(off),
      handlers.setOrganizationDigest({ ...off, cadence: "daily" }),
    );
    renderApp("/o/fabrikam/notifications");
    const form = await screen.findByRole("form", { name: "Organization digest" });
    const save = within(form).getByRole("button", { name: "Save" });
    // What's saved: it's off, with nothing to save.
    expect(form).toHaveTextContent(/^.*It’s off\.$/);
    expect(save).not.toHaveAccessibleDescription();

    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "How often" }),
      "daily",
    );
    // Beside what's saved, as the card's Pill still says it's off.
    expect(within(form).getByText("Not saved yet.")).toBeVisible();
    expect(form).toHaveTextContent("It’s off. Not saved yet.");
    expect(save).toHaveAccessibleDescription("Not saved yet.");

    await userEvent.selectOptions(within(form).getByRole("combobox", { name: "How often" }), "off");
    expect(within(form).queryByText("Not saved yet.")).toBeNull();
    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "How often" }),
      "daily",
    );
    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "Time zone" }),
      "Asia/Tokyo",
    );
    expect(within(form).getByText("Not saved yet.")).toBeVisible();

    await userEvent.click(save);
    await waitFor(() => {
      expect(screen.queryByText("Not saved yet.")).toBeNull();
    });
  });

  it("has nothing to save when what it shows is what's saved", async () => {
    useNotificationsPage(fabrikam);
    server.use(handlers.organizationDigest(off));
    renderApp("/o/fabrikam/notifications");
    const form = await screen.findByRole("form", { name: "Organization digest" });
    const often = within(form).getByRole("combobox", { name: "How often" });

    // A Day and a time zone picked, then hidden again by Off.
    await userEvent.selectOptions(often, "weekly");
    await userEvent.selectOptions(within(form).getByRole("combobox", { name: "Day" }), "friday");
    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "Time zone" }),
      "Asia/Tokyo",
    );
    await userEvent.selectOptions(often, "off");
    expect(within(form).queryByText("Not saved yet.")).toBeNull();
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("saves the saved value of a field its cadence hides", async () => {
    const sent: unknown[] = [];
    const weekly: OrganizationDigest = { ...off, cadence: "weekly" };
    useNotificationsPage(fabrikam);
    server.use(
      handlers.organizationDigest(weekly),
      handlers.setOrganizationDigest({ ...weekly, cadence: "daily" }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp("/o/fabrikam/notifications");
    const form = await screen.findByRole("form", { name: "Organization digest" });
    // A Day changed, then hidden by Daily.
    await userEvent.selectOptions(within(form).getByRole("combobox", { name: "Day" }), "friday");
    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "How often" }),
      "daily",
    );
    expect(within(form).getByText("Not saved yet.")).toBeVisible();
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([
        { cadence: "daily", time: "08:00", weekday: "monday", timeZone: "UTC" },
      ]);
    });
  });

  /** What an Organization admin gets: the counts, and the sends left. */
  const asAdmin = (recipients: number): OrganizationDigest => ({
    ...off,
    recipients,
    extraAddresses: 0,
    sendsToRecipientsLeft: 2,
  });

  async function openSendNow(title = "Send the Organization digest now") {
    renderApp("/o/contoso/notifications");
    const card = await screen.findByRole("region", { name: "Organization digest" });
    await userEvent.click(await within(card).findByRole("button", { name: "Send now" }));
    return screen.findByRole("dialog", { name: title });
  }

  it("is sent now to yourself by a member, who has no choice of whom", async () => {
    const sent: unknown[] = [];
    useNotificationsPage();
    server.use(
      handlers.organizationDigest(off),
      handlers.sendOrganizationDigest({ to: "self", recipients: 1, builtAt }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    const dialog = await openSendNow("Send yourself the Organization digest");
    // No radio group: there's nobody else to choose.
    expect(within(dialog).queryAllByRole("radio")).toHaveLength(0);
    // It names the address it goes to, and who can send it to everyone.
    await waitFor(() => {
      expect(dialog).toHaveAccessibleDescription(
        "Lookout compiles it now and emails it to avery@contoso.example. It says what the next digest would say if it were due now. The schedule doesn’t change.",
      );
    });
    expect(dialog).toHaveTextContent(
      "Only you get it. Organization admins can also send it to everyone who receives it.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Send to me" }));
    await waitFor(() => {
      expect(sent).toEqual([{ to: "self" }]);
    });
    expect(await screen.findByText("Sent the Organization digest to you.")).toBeInTheDocument();
    expect(screen.getByText(compiled)).toBeInTheDocument();
  });

  it("is sent now by an Organization admin to everyone who receives it", async () => {
    const sent: unknown[] = [];
    useNotificationsPage();
    server.use(
      handlers.organizationDigest(asAdmin(12)),
      handlers.sendOrganizationDigest({ to: "recipients", recipients: 12, builtAt }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    const dialog = await openSendNow();
    const me = within(dialog).getByRole("radio", { name: "Just me" });
    const all = within(dialog).getByRole("radio", { name: "Everyone who receives it" });
    // Just me first, and the default.
    expect(within(dialog).getAllByRole("radio")).toEqual([me, all]);
    expect(me).toBeChecked();
    // Everyone is the members who turned it on, each their own.
    expect(all).toHaveAccessibleDescription(
      "The 12 members who turned it on. Each member gets their own, for their own period.",
    );
    expect(dialog).not.toHaveTextContent("This emails");
    await userEvent.click(all);
    expect(dialog).toHaveTextContent(
      "This emails 12 people. 2 more sends to everyone are allowed this hour.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Send to 12 people" }));
    await waitFor(() => {
      expect(sent).toEqual([{ to: "recipients" }]);
    });
    expect(
      await screen.findByText("Sent the Organization digest to 12 people."),
    ).toBeInTheDocument();
  });

  it("names the one member who turned it on", async () => {
    useNotificationsPage();
    server.use(handlers.organizationDigest(asAdmin(1)));
    const dialog = await openSendNow();
    expect(
      within(dialog).getByRole("radio", { name: "Everyone who receives it" }),
    ).toHaveAccessibleDescription(
      "The member who turned it on. Each member gets their own, for their own period.",
    );
  });

  it("can't go to all its recipients while nobody receives it", async () => {
    useNotificationsPage();
    server.use(handlers.organizationDigest(asAdmin(0)));
    const dialog = await openSendNow();
    const all = within(dialog).getByRole("radio", { name: "Everyone who receives it" });
    expect(all).toBeDisabled();
    expect(all).toHaveAccessibleDescription("Nobody receives it yet.");
    expect(within(dialog).getByRole("radio", { name: "Just me" })).toBeChecked();
  });
});

describe("Organization time zone", () => {
  it("is changed on the Defaults page", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.orgDefaults(builtinDefaults()),
      handlers.entraTenants({ entraTenants: [] }),
      handlers.orgTimeZone("UTC"),
      handlers.setOrgTimeZone((b) => sent.push(b)),
      // The rest of the Defaults page.
      handlers.orphanHandling("delete"),
      handlers.rotationOverrides(),
    );
    renderApp("/o/contoso/defaults");
    // It saves with the defaults, from the page's one save bar.
    const form = await screen.findByRole("form", { name: "Organization defaults" });
    const select = await within(form).findByRole("combobox", { name: "Organization time zone" });
    expect(select).toHaveValue("UTC");
    // No Save until something changes.
    expect(within(form).queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    await userEvent.selectOptions(select, "America/New_York");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([{ timeZone: "America/New_York" }]);
    });
    await waitFor(() => {
      expect(within(form).getByRole("status")).toHaveTextContent("Saved 1 change.");
    });
  });
});

describe("describeDigest", () => {
  it("describes digest settings as the audit log records them", () => {
    expect(describeDigest({ cadence: "off", minute: 480, weekday: 1 })).toBe("off");
    expect(describeDigest({ cadence: "daily", minute: 17 * 60 + 5, weekday: 1 })).toBe(
      "daily at 17:05",
    );
    expect(
      describeDigest({ cadence: "weekly", minute: 480, weekday: 1, timeZone: "Europe/London" }),
    ).toBe("weekly on Monday at 08:00 Europe/London");
  });
});
