import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { OrganizationDigest, Team, TeamDigest } from "../../api/client";
import { builtinDefaults } from "../../rotationPolicy";
import { describeDigest } from "../../labels";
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

const weeklyDefault: TeamDigest = {
  cadence: "weekly",
  time: "08:00",
  weekday: "monday",
  timeZone: "Europe/London",
  nextDigestAt: "2026-11-23T08:00:00Z",
  canManage: true,
};

function useTeam(digest: TeamDigest, team: Team = payments) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.team(team),
    handlers.teamMembers({ members: [] }),
    handlers.members({ members: [] }),
    handlers.teamDigest(digest),
    handlers.teamSubscriptions({ subscriptions: [] }),
    handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
  );
}

async function openDigestTab() {
  await userEvent.click(await screen.findByRole("tab", { name: "Digest" }));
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
  };

  it("opts in from Account settings, for the chosen Organization", async () => {
    const sent: { slug: string | undefined; body: unknown }[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.myInvitations(),
      handlers.organizationDigest(off),
      handlers.setOrganizationDigest(
        { ...off, cadence: "weekly", weekday: "tuesday", time: "07:30", timeZone: "Asia/Tokyo" },
        (r, params) => {
          void r.json().then((body: unknown) => sent.push({ slug: params.orgSlug, body }));
        },
      ),
    );
    renderApp("/account");
    await userEvent.selectOptions(
      await screen.findByRole("combobox", { name: "Digest of" }),
      "fabrikam",
    );
    const form = await screen.findByRole("form", { name: "Organization digest" });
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
    );
    renderApp("/o/contoso/defaults");
    // It saves with the defaults, from the page's one save bar.
    const form = await screen.findByRole("form", { name: "Organization defaults" });
    const select = await within(form).findByRole("combobox", { name: "Organization time zone" });
    expect(select).toHaveValue("UTC");
    const save = within(form).getByRole("button", { name: "Save defaults" });
    expect(save).toBeDisabled();
    await userEvent.selectOptions(select, "America/New_York");
    await userEvent.click(save);
    await waitFor(() => {
      expect(sent).toEqual([{ timeZone: "America/New_York" }]);
    });
    expect(await screen.findByRole("status")).toHaveTextContent("Saved.");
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
