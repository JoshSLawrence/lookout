import { describe, expect, it } from "vitest";

import { validateAppRegistrationSearch } from "./appRegistrationSearch";

const binding = "b1b1b1b1-0000-4000-8000-000000000001";

describe("validateAppRegistrationSearch", () => {
  it.each(["client-secrets", "certificates", "details", "activity"])("keeps the tab %s", (tab) => {
    expect(validateAppRegistrationSearch({ tab, other: "x" })).toEqual({ tab });
  });

  it.each([{}, { tab: "bindings" }, { tab: "notes" }, { tab: 3 }, { binding: "" }, { binding: 3 }])(
    "opens Rotation bindings for %j",
    (search) => {
      expect(validateAppRegistrationSearch(search)).toEqual({});
    },
  );

  it("keeps a client secret's key ID alone, which opens the Client secrets tab", () => {
    expect(
      validateAppRegistrationSearch({
        clientSecret: "k1",
        tab: "client-secrets",
        needsAttention: true,
      }),
    ).toEqual({ clientSecret: "k1" });
    // A binding's ID wins: it's on the first tab.
    expect(validateAppRegistrationSearch({ binding, clientSecret: "k1" })).toEqual({ binding });
    expect(validateAppRegistrationSearch({ clientSecret: "", tab: "details" })).toEqual({
      tab: "details",
    });
    expect(validateAppRegistrationSearch({ clientSecret: 3 })).toEqual({});
  });

  it("keeps a binding's ID, which opens its tab whatever the tab says", () => {
    expect(validateAppRegistrationSearch({ binding, tab: "details" })).toEqual({ binding });
  });
});

describe("each tab's own filters", () => {
  const team = "7e7e7e7e-0000-4000-8000-000000000001";
  const other = "8e8e8e8e-0000-4000-8000-000000000001";

  it("keeps the Activity's, with its tab only, and of the objects only the Team", () => {
    expect(
      validateAppRegistrationSearch({
        tab: "activity",
        group: "claims",
        teamId: team,
        appRegistrationId: other,
        entraTenantId: other,
      }),
    ).toEqual({ tab: "activity", group: "claims", teamId: team });
    expect(validateAppRegistrationSearch({ tab: "details", group: "claims" })).toEqual({
      tab: "details",
    });
  });

  it("keeps needs attention with Rotation bindings only", () => {
    expect(validateAppRegistrationSearch({ needsAttention: true })).toEqual({
      needsAttention: true,
    });
    expect(validateAppRegistrationSearch({ needsAttention: "true" })).toEqual({
      needsAttention: true,
    });
    expect(validateAppRegistrationSearch({ needsAttention: "yes" })).toEqual({});
    expect(validateAppRegistrationSearch({ tab: "details", needsAttention: true })).toEqual({
      tab: "details",
    });
    expect(validateAppRegistrationSearch({ binding, needsAttention: true })).toEqual({ binding });
  });
});
