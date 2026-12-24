import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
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
  monthDay: 1,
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

/** The Team's Notifications tab's one settings form, which has the Team digest's settings. */
const teamForm = () => screen.getByRole("form", { name: "Team notifications of Payments" });
const teamBar = () => within(teamForm()).queryByRole("region", { name: "Unsaved changes" });
const teamSave = () =>
  within(within(teamForm()).getByRole("region", { name: "Unsaved changes" })).getByRole("button", {
    name: "Save",
  });
/** A digest's field, by its name, saved or not. */
const digestField = (card: HTMLElement, name: string) =>
  within(card).getByRole("combobox", { name: new RegExp(`^${name}( not saved)?$`) });

/** Opens the Notifications tab: the Team digest's card, in the tab's form. */
async function openDigestTab() {
  await userEvent.click(await screen.findByRole("tab", { name: "Notifications" }));
  const form = await screen.findByRole("form", { name: "Team notifications of Payments" });
  const card = await within(form).findByRole("region", { name: "Team digest" });
  await within(card).findByText(/Times are in the Organization’s time zone/);
  return card;
}

describe("Team digest", () => {
  it("shows the default and lets a Team owner change it, with the tab's one Save", async () => {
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
    const card = await openDigestTab();
    expect(within(card).getByText("Europe/London")).toBeInTheDocument();
    const often = digestField(card, "How often");
    expect(often).toHaveValue("weekly");
    expect(digestField(card, "Day")).toHaveValue("monday");
    // Nothing to save until something changes: no Save at all.
    expect(within(card).queryByRole("button", { name: "Save" })).toBeNull();
    expect(teamBar()).toBeNull();

    await userEvent.selectOptions(often, "daily");
    expect(within(card).queryByRole("combobox", { name: /^Day/ })).not.toBeInTheDocument();
    const time = within(card).getByLabelText(/^Time of day/);
    await userEvent.clear(time);
    await userEvent.type(time, "17:45");
    expect(teamBar()).toHaveTextContent("2 unsaved changes");
    // Nothing is sent until Save.
    expect(sent).toEqual([]);
    await userEvent.click(teamSave());
    await waitFor(() => {
      expect(sent).toEqual([{ cadence: "daily", time: "17:45", weekday: "monday", monthDay: 1 }]);
    });
    await waitFor(() => {
      expect(teamBar()).toHaveTextContent("Saved 2 changes.");
    });
    // What's saved now shows, with nothing marked.
    expect(card.querySelector("[data-changed]")).toBeNull();
    expect(digestField(card, "How often")).toHaveValue("daily");
    expect(card).toHaveTextContent("The next one is due");
  });

  it("says when a change isn't saved yet, until it is", async () => {
    useTeam(weeklyDefault);
    server.use(handlers.setTeamDigest({ ...weeklyDefault, cadence: "daily" }));
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await openDigestTab();
    expect(within(card).queryByText("Not saved yet.")).toBeNull();

    await userEvent.selectOptions(digestField(card, "How often"), "daily");
    // Beside what's saved, and on the field.
    expect(within(card).getByText("Not saved yet.")).toBeVisible();
    expect(digestField(card, "How often")).toHaveAccessibleName("How often not saved");
    expect(teamSave()).toHaveAccessibleDescription("1 unsaved change");

    // Back as it was, there's nothing to save.
    await userEvent.selectOptions(digestField(card, "How often"), "weekly");
    expect(within(card).queryByText("Not saved yet.")).toBeNull();
    expect(teamBar()).toBeNull();

    await userEvent.selectOptions(digestField(card, "How often"), "daily");
    await userEvent.click(teamSave());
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
    const card = await openDigestTab();
    const often = digestField(card, "How often");

    // A Day picked, then hidden again: what shows is what's saved.
    await userEvent.selectOptions(often, "weekly");
    await userEvent.selectOptions(digestField(card, "Day"), "friday");
    expect(teamBar()).toHaveTextContent("2 unsaved changes");
    await userEvent.selectOptions(often, "daily");
    expect(within(card).queryByText("Not saved yet.")).toBeNull();
    expect(card.querySelector("[data-changed]")).toBeNull();
    expect(teamBar()).toBeNull();

    // Saving a change sends the saved Day, not the hidden one.
    const time = within(card).getByLabelText(/^Time of day/);
    await userEvent.clear(time);
    await userEvent.type(time, "09:15");
    await userEvent.click(teamSave());
    await waitFor(() => {
      expect(sent).toEqual([{ cadence: "daily", time: "09:15", weekday: "monday", monthDay: 1 }]);
    });
  });

  it("shows a Day of the month for a monthly digest, in place of the Day, and saves it", async () => {
    const sent: unknown[] = [];
    useTeam(weeklyDefault);
    server.use(
      handlers.setTeamDigest(
        {
          ...weeklyDefault,
          cadence: "monthly",
          monthDay: 31,
          nextDigestAt: "2026-11-30T08:00:00Z",
        },
        (r) => {
          void r.json().then((b: unknown) => sent.push(b));
        },
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await openDigestTab();
    expect(within(card).queryByRole("combobox", { name: /^Day of the month/ })).toBeNull();

    await userEvent.selectOptions(digestField(card, "How often"), "monthly");
    // The weekday hides; the day of the month starts at what's saved, the 1st.
    expect(within(card).queryByRole("combobox", { name: /^Day( not saved)?$/ })).toBeNull();
    const day = digestField(card, "Day of the month");
    expect(day).toHaveValue("1");
    const options = within(day).getAllByRole("option");
    expect(options).toHaveLength(31);
    expect(options[0]).toHaveTextContent("1st");
    expect(options[1]).toHaveTextContent("2nd");
    expect(options[22]).toHaveTextContent("23rd");
    expect(options[30]).toHaveTextContent("31st");
    await userEvent.selectOptions(day, "31");
    expect(teamBar()).toHaveTextContent("2 unsaved changes");

    // Hidden again, the day of the month goes back to what's saved.
    await userEvent.selectOptions(digestField(card, "How often"), "weekly");
    expect(teamBar()).toBeNull();
    await userEvent.selectOptions(digestField(card, "How often"), "monthly");
    expect(digestField(card, "Day of the month")).toHaveValue("1");
    await userEvent.selectOptions(digestField(card, "Day of the month"), "31");
    await userEvent.click(teamSave());
    await waitFor(() => {
      expect(sent).toEqual([
        { cadence: "monthly", time: "08:00", weekday: "monday", monthDay: 31 },
      ]);
    });
    await waitFor(() => {
      expect(teamBar()).toHaveTextContent("Saved 2 changes.");
    });
    expect(digestField(card, "Day of the month")).toHaveValue("31");
  });

  it("can't save without a time, and says so under it", async () => {
    const sent: unknown[] = [];
    const daily: TeamDigest = { ...weeklyDefault, cadence: "daily" };
    useTeam(daily);
    server.use(
      handlers.setTeamDigest({ ...daily, time: "09:15" }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await openDigestTab();
    const time = within(card).getByLabelText(/^Time of day/);
    await userEvent.clear(time);
    expect(time).toHaveAccessibleDescription("Enter a time as hours and minutes, such as 08:00.");
    await userEvent.click(teamSave());
    // Nothing is sent, and focus goes to it.
    expect(within(teamForm()).getByRole("alert")).toHaveTextContent(
      "1 setting needs fixing before this can save.",
    );
    expect(within(teamForm()).getByRole("link", { name: "Time of day" })).toBeInTheDocument();
    expect(time).toHaveFocus();
    expect(sent).toEqual([]);

    await userEvent.type(time, "09:15");
    await userEvent.click(teamSave());
    await waitFor(() => {
      expect(sent).toEqual([{ cadence: "daily", time: "09:15", weekday: "monday", monthDay: 1 }]);
    });
  });

  it("says why under it, and in the bar, when it doesn't save, and keeps the change", async () => {
    useTeam(weeklyDefault);
    server.use(
      http.put("*/api/v1/orgs/:orgSlug/teams/:teamId/digest", () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          { status: 503 },
        ),
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await openDigestTab();
    await userEvent.selectOptions(digestField(card, "How often"), "daily");
    await userEvent.click(teamSave());
    expect(
      await within(within(teamForm()).getByRole("region", { name: "Unsaved changes" })).findByRole(
        "alert",
      ),
    ).toHaveTextContent(
      "Nothing was saved.The Team digest didn’t save: Lookout couldn’t reach its database. Try again.",
    );
    expect(within(card).getByText(/couldn’t reach its database/)).toBeInTheDocument();
    expect(digestField(card, "How often")).toHaveValue("daily");
    expect(digestField(card, "How often")).toHaveAccessibleName("How often not saved");
  });

  it("puts the digest back on Discard, without asking, and sends nothing", async () => {
    const sent: unknown[] = [];
    useTeam(weeklyDefault);
    server.use(
      handlers.setTeamDigest(weeklyDefault, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await openDigestTab();
    await userEvent.selectOptions(digestField(card, "How often"), "off");
    expect(within(card).queryByLabelText(/^Time of day/)).toBeNull();
    await userEvent.click(
      within(within(teamForm()).getByRole("region", { name: "Unsaved changes" })).getByRole(
        "button",
        { name: "Discard" },
      ),
    );
    expect(teamBar()).toBeNull();
    expect(within(teamForm()).getByRole("status")).toHaveTextContent("Discarded 1 change.");
    expect(digestField(card, "How often")).toHaveValue("weekly");
    expect(digestField(card, "Day")).toHaveValue("monday");
    expect(sent).toEqual([]);
  });

  it("leaves the Team page's one primary to Add a member while nothing has changed", async () => {
    useTeam(weeklyDefault);
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await openDigestTab();
    // The rest of the tab, loaded: who gets the Team's email.
    await screen.findAllByLabelText("Team members’ choices");
    const primaries = () =>
      within(screen.getByRole("main"))
        .getAllByRole("button")
        .filter((b) => b.dataset.variant === "primary");
    expect(primaries()).toEqual([screen.getByRole("button", { name: "Add a member" })]);
    // The save bar's Save is the tab's primary while it shows (direction.md
    // §3, Saving settings), beside the header's.
    await userEvent.selectOptions(digestField(card, "How often"), "daily");
    expect(primaries()).toEqual([screen.getByRole("button", { name: "Add a member" }), teamSave()]);
  });

  it("is read-only for those who can't manage the Team", async () => {
    useTeam(
      { ...weeklyDefault, canManage: false },
      { ...payments, myRole: null, canManage: false },
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await openDigestTab();
    expect(within(card).getByRole("combobox", { name: "How often" })).toBeDisabled();
    expect(within(card).queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    expect(within(card).getByText(/Only Team owners and Organization admins/)).toBeInTheDocument();
    expect(teamBar()).toBeNull();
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
    const card = await openDigestTab();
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
    const card = await openDigestTab();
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
    const card = await openDigestTab();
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
    const card = await openDigestTab();
    expect(within(card).getByText("It also goes to 2 extra addresses.")).toBeInTheDocument();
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
    const card = await openDigestTab();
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
    const card = await openDigestTab();
    const next = new Intl.DateTimeFormat(undefined, {
      dateStyle: "medium",
      timeStyle: "short",
      timeZone: "Europe/London",
    }).format(new Date(weeklyDefault.nextDigestAt ?? ""));
    expect(card).toHaveTextContent(`The next one is due ${next} GMT`);
  });

  it("can't be sent now by those who aren't on the Team", async () => {
    useTeam(
      { ...weeklyDefault, canManage: false, canSendToSelf: false, sendsToRecipientsLeft: null },
      { ...payments, myRole: null, canManage: false },
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await openDigestTab();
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
    const card = await openDigestTab();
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
    const card = await openDigestTab();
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
    const card = await openDigestTab();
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
    expect(
      within(await screen.findByRole("form", { name: "Team notifications of Payments" })).getByRole(
        "region",
        { name: "Team digest" },
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "Digest" })).not.toBeInTheDocument();
  });

  it("is one card, on the Notifications tab, with its cadence beside its title and Send now under it", async () => {
    useTeam(weeklyDefault);
    renderApp(`/o/contoso/teams/${payments.id}`);
    // Not on the tab the page opens on: the page has no rail.
    await screen.findByRole("tab", { name: /^Members/ });
    expect(screen.queryByRole("region", { name: "Team digest" })).toBeNull();
    expect(screen.queryByRole("complementary")).toBeNull();
    const card = await openDigestTab();
    const title = within(card).getByRole("heading", { name: "Team digest" });
    // How often it goes out, as saved, beside its title.
    expect(title.nextElementSibling).toHaveTextContent("Weekly");
    await userEvent.selectOptions(digestField(card, "How often"), "daily");
    expect(title.nextElementSibling).toHaveTextContent("Weekly");
    // Its settings are here, so there's no Edit. Send now is its footer's:
    // after the fields and when the next one is due, the card's last button.
    expect(within(card).queryByRole("button", { name: "Edit the Team digest" })).toBeNull();
    const sendNow = within(card).getByRole("button", { name: "Send now" });
    for (const before of [
      digestField(card, "How often"),
      within(card).getByText(/^The next one is due/),
    ]) {
      expect(before.compareDocumentPosition(sendNow) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(
        Node.DOCUMENT_POSITION_FOLLOWING,
      );
    }
    expect(within(card).getAllByRole("button").at(-1)).toBe(sendNow);
  });

  it("says when it's off", async () => {
    useTeam({ ...weeklyDefault, cadence: "off", nextDigestAt: null });
    renderApp(`/o/contoso/teams/${payments.id}`);
    const card = await openDigestTab();
    expect(within(card).getByText("It’s off.")).toBeInTheDocument();
    expect(within(card).queryByLabelText("Time of day")).not.toBeInTheDocument();
  });
});

describe("Organization digest", () => {
  const off: OrganizationDigest = {
    cadence: "off",
    time: "08:00",
    weekday: "monday",
    monthDay: 1,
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
      // What an Organization admin gets as one, for the page's As an Organization admin.
      handlers.myOrganizationAdminEmail({
        receives: { routine: true, attention: true, claimRequests: true },
      }),
    );
  }

  /** The Notifications page's one settings form, which has the digest's settings. */
  const theForm = () => screen.getByRole("form", { name: "Notifications" });
  const bar = () => within(theForm()).queryByRole("region", { name: "Unsaved changes" });
  const saveButton = () =>
    within(within(theForm()).getByRole("region", { name: "Unsaved changes" })).getByRole("button", {
      name: "Save",
    });
  /** The digest's fields, by their names, saved or not. */
  const field = (card: HTMLElement, name: string) =>
    within(card).getByRole("combobox", { name: new RegExp(`^${name}( not saved)?$`) });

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
    // Its settings are in the page's one form.
    expect(theForm()).toContainElement(card);
    expect(await within(card).findByText("It’s off.")).toBeInTheDocument();
    // Nothing to save until something changes: no Save at all.
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    await userEvent.selectOptions(field(card, "How often"), "weekly");
    expect(bar()).toHaveTextContent("1 unsaved change");
    expect(field(card, "How often")).toHaveAccessibleName("How often not saved");
    await userEvent.selectOptions(field(card, "Day"), "tuesday");
    const time = within(card).getByLabelText(/^Time of day/);
    await userEvent.clear(time);
    await userEvent.type(time, "07:30");
    await userEvent.selectOptions(field(card, "Time zone"), "Asia/Tokyo");
    expect(bar()).toHaveTextContent("4 unsaved changes");
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(sent).toEqual([
        {
          slug: "fabrikam",
          body: {
            cadence: "weekly",
            time: "07:30",
            weekday: "tuesday",
            monthDay: 1,
            timeZone: "Asia/Tokyo",
          },
        },
      ]);
    });
    await waitFor(() => {
      expect(bar()).toHaveTextContent("Saved 4 changes.");
    });
    // What's saved now shows, with nothing marked.
    expect(card.querySelector("[data-changed]")).toBeNull();
    expect(within(card).getByText("Weekly", { selector: "span" })).toBeInTheDocument();
  });

  it("says when a change isn't saved yet, the time zone too, until it is", async () => {
    useNotificationsPage(fabrikam);
    server.use(
      handlers.organizationDigest(off),
      handlers.setOrganizationDigest({ ...off, cadence: "daily" }),
    );
    renderApp("/o/fabrikam/notifications");
    const card = await screen.findByRole("region", { name: "Organization digest" });
    // What's saved: it's off, with nothing to save.
    expect(await within(card).findByText("It’s off.")).toBeInTheDocument();
    expect(within(card).queryByText("Not saved yet.")).toBeNull();

    await userEvent.selectOptions(field(card, "How often"), "daily");
    // Beside what's saved, as the card's Pill still says it's off.
    expect(within(card).getByText("Not saved yet.")).toBeVisible();
    expect(card).toHaveTextContent("It’s off. Not saved yet.");
    expect(within(card).getByText("Off", { selector: "span" })).toBeInTheDocument();
    expect(saveButton()).toHaveAccessibleDescription("1 unsaved change");

    await userEvent.selectOptions(field(card, "How often"), "off");
    expect(within(card).queryByText("Not saved yet.")).toBeNull();
    expect(bar()).toBeNull();
    await userEvent.selectOptions(field(card, "How often"), "daily");
    await userEvent.selectOptions(field(card, "Time zone"), "Asia/Tokyo");
    expect(within(card).getByText("Not saved yet.")).toBeVisible();
    expect(field(card, "Time zone")).toHaveAccessibleName("Time zone not saved");
    expect(saveButton()).toHaveAccessibleDescription("2 unsaved changes");

    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(screen.queryByText("Not saved yet.")).toBeNull();
    });
  });

  it("has nothing to save when what it shows is what's saved", async () => {
    useNotificationsPage(fabrikam);
    server.use(handlers.organizationDigest(off));
    renderApp("/o/fabrikam/notifications");
    const card = await screen.findByRole("region", { name: "Organization digest" });
    await within(card).findByText("It’s off.");

    // A Day and a time zone picked, then hidden again by Off.
    await userEvent.selectOptions(field(card, "How often"), "weekly");
    await userEvent.selectOptions(field(card, "Day"), "friday");
    await userEvent.selectOptions(field(card, "Time zone"), "Asia/Tokyo");
    expect(bar()).toHaveTextContent("3 unsaved changes");
    await userEvent.selectOptions(field(card, "How often"), "off");
    expect(within(card).queryByText("Not saved yet.")).toBeNull();
    expect(card.querySelector("[data-changed]")).toBeNull();
    expect(bar()).toBeNull();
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
    const card = await screen.findByRole("region", { name: "Organization digest" });
    // A Day changed, then hidden by Daily: only the cadence is a change.
    await userEvent.selectOptions(
      await within(card).findByRole("combobox", { name: "Day" }),
      "friday",
    );
    await userEvent.selectOptions(field(card, "How often"), "daily");
    expect(within(card).getByText("Not saved yet.")).toBeVisible();
    expect(bar()).toHaveTextContent("1 unsaved change");
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(sent).toEqual([
        { cadence: "daily", time: "08:00", weekday: "monday", monthDay: 1, timeZone: "UTC" },
      ]);
    });
  });

  it("can't save without a time, and says so under it", async () => {
    const sent: unknown[] = [];
    useNotificationsPage(fabrikam);
    server.use(
      handlers.organizationDigest({ ...off, cadence: "daily" }),
      handlers.setOrganizationDigest({ ...off, cadence: "daily", time: "09:15" }, (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp("/o/fabrikam/notifications");
    const card = await screen.findByRole("region", { name: "Organization digest" });
    const time = await within(card).findByLabelText("Time of day");
    await userEvent.clear(time);
    expect(time).toHaveAccessibleDescription("Enter a time as hours and minutes, such as 08:00.");
    await userEvent.click(saveButton());
    // Nothing is sent, and focus goes to it.
    expect(within(theForm()).getByRole("alert")).toHaveTextContent(
      "1 setting needs fixing before this can save.",
    );
    expect(within(theForm()).getByRole("link", { name: "Time of day" })).toBeInTheDocument();
    expect(time).toHaveFocus();
    expect(sent).toEqual([]);

    await userEvent.type(time, "09:15");
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(sent).toEqual([
        { cadence: "daily", time: "09:15", weekday: "monday", monthDay: 1, timeZone: "UTC" },
      ]);
    });
  });

  it("says why under it, and in the bar, when it doesn't save", async () => {
    useNotificationsPage(fabrikam);
    server.use(
      handlers.organizationDigest(off),
      http.put("*/api/v1/orgs/:orgSlug/organization-digest", () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          { status: 503 },
        ),
      ),
    );
    renderApp("/o/fabrikam/notifications");
    const card = await screen.findByRole("region", { name: "Organization digest" });
    await within(card).findByText("It’s off.");
    await userEvent.selectOptions(field(card, "How often"), "daily");
    await userEvent.click(saveButton());
    expect(
      await within(within(theForm()).getByRole("region", { name: "Unsaved changes" })).findByRole(
        "alert",
      ),
    ).toHaveTextContent(
      "Nothing was saved.The Organization digest didn’t save: Lookout couldn’t reach its database. Try again.",
    );
    expect(within(card).getByText(/couldn’t reach its database/)).toBeInTheDocument();
    expect(field(card, "How often")).toHaveValue("daily");
    expect(field(card, "How often")).toHaveAccessibleName("How often not saved");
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
      handlers.teamDefaultOverrides(),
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
    expect(
      describeDigest({
        cadence: "monthly",
        minute: 480,
        weekday: 1,
        monthDay: 15,
        timeZone: "UTC",
      }),
    ).toBe("monthly on the 15th at 08:00 UTC");
    expect(describeDigest({ cadence: "monthly", minute: 480, weekday: 1, monthDay: 31 })).toBe(
      "monthly on the 31st, or the month’s last day, at 08:00",
    );
  });
});
