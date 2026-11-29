import { describe, expect, it } from "vitest";

import { activitySearch } from "./activitySearch";

const team = "7e7e7e7e-0000-4000-8000-000000000001";
const app = "c1c1c1c1-0000-4000-8000-000000000001";
const tenant = "aaaaaaaa-1111-4111-8111-111111111111";

describe("activitySearch", () => {
  it("has none without the Activity tab", () => {
    expect(activitySearch({ group: "claims" }, ["teamId"])).toEqual({});
    expect(activitySearch({ tab: "details", group: "claims" }, ["teamId"])).toEqual({});
  });

  it("keeps the audit log's filters, checked as the audit log checks them", () => {
    expect(
      activitySearch(
        { tab: "activity", group: "claims", actor: "system", from: "2026-11-01", x: "1" },
        [],
      ),
    ).toEqual({ group: "claims", actor: "system", from: "2026-11-01" });
    expect(activitySearch({ tab: "activity", from: "2026-02-31" }, [])).toEqual({});
  });

  it("keeps only the object filters it offers", () => {
    const search = {
      tab: "activity",
      teamId: team,
      appRegistrationId: app,
      entraTenantId: tenant,
    };
    expect(activitySearch(search, [])).toEqual({});
    expect(activitySearch(search, ["teamId"])).toEqual({ teamId: team });
    expect(activitySearch(search, ["appRegistrationId", "entraTenantId"])).toEqual({
      appRegistrationId: app,
      entraTenantId: tenant,
    });
  });
});
