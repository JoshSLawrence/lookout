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
