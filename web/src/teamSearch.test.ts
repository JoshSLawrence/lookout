import { describe, expect, it } from "vitest";

import { activityFilters, validateTeamSearch } from "./teamSearch";

describe("validateTeamSearch", () => {
  it("keeps a known tab, and the Activity's filters with the Activity tab, as the audit log's", () => {
    expect(
      validateTeamSearch({
        tab: "activity",
        action: "rotation_binding.rotated",
        since: "2026-11-16T08:00:00Z",
        until: "2026-11-23T08:00:00Z",
        from: "2026-02-31",
        cursor: "5",
      }),
    ).toEqual({
      tab: "activity",
      action: "rotation_binding.rotated",
      since: "2026-11-16T08:00:00.000Z",
      until: "2026-11-23T08:00:00.000Z",
    });
  });

  it("drops the Team filter, which the Team's Activity fixes and offers no way to clear", () => {
    expect(
      validateTeamSearch({
        tab: "activity",
        teamId: "7e7e7e7e-0000-4000-8000-000000000001",
        group: "rotation",
      }),
    ).toEqual({ tab: "activity", group: "rotation" });
    expect(
      activityFilters({ tab: "activity", teamId: "7e7e7e7e-0000-4000-8000-000000000001" }),
    ).toEqual({});
  });

  it("opens the Notifications tab for a link to the Digest tab it replaced", () => {
    expect(validateTeamSearch({ tab: "digest" })).toEqual({ tab: "notifications" });
    expect(validateTeamSearch({ tab: "notifications" })).toEqual({ tab: "notifications" });
  });

  it("drops a tab named after an object's own properties, such as constructor", () => {
    for (const tab of ["constructor", "toString", "__proto__", "hasOwnProperty"]) {
      expect(validateTeamSearch({ tab })).toEqual({});
    }
  });

  it("keeps the Members tab's search with that tab only, trimmed (#391)", () => {
    expect(validateTeamSearch({ q: "  dana  " })).toEqual({ q: "dana" });
    expect(validateTeamSearch({ tab: "members", q: "dana" })).toEqual({
      tab: "members",
      q: "dana",
    });
    // A search of digits only comes back from the URL as a number.
    expect(validateTeamSearch({ q: 42 })).toEqual({ q: "42" });
    expect(validateTeamSearch({ q: "   " })).toEqual({});
    expect(validateTeamSearch({ q: "x".repeat(250) })).toEqual({ q: "x".repeat(200) });
    expect(validateTeamSearch({ tab: "activity", q: "dana" })).toEqual({ tab: "activity" });
    expect(validateTeamSearch({ tab: "notifications", q: "dana" })).toEqual({
      tab: "notifications",
    });
    expect(validateTeamSearch({ tab: "nope", q: "dana" })).toEqual({});
  });

  it("drops filters with another tab, and everything with an unknown one", () => {
    expect(validateTeamSearch({ tab: "members", group: "rotation" })).toEqual({ tab: "members" });
    expect(validateTeamSearch({ tab: "nope", group: "rotation" })).toEqual({});
    expect(validateTeamSearch({ group: "rotation" })).toEqual({});
  });
});

describe("activityFilters", () => {
  it("is the search's filters, without the tab", () => {
    expect(activityFilters({ tab: "activity", group: "rotation" })).toEqual({ group: "rotation" });
    expect(activityFilters({ tab: "members" })).toEqual({});
  });
});
