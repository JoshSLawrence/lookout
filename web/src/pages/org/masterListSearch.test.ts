import { describe, expect, it } from "vitest";

import { isFiltered, validateMasterListSearch } from "./masterListSearch";

describe("validateMasterListSearch", () => {
  it("keeps the filters that open what the Overview counts", () => {
    expect(
      validateMasterListSearch({
        hasExpiredUnmanagedClientSecrets: "true",
        unmanagedExpiringWithinDays: "30",
        bindingState: "attention",
      }),
    ).toEqual({
      hasExpiredUnmanagedClientSecrets: true,
      unmanagedExpiringWithinDays: 30,
      bindingState: "attention",
    });
    expect(validateMasterListSearch({ hasExpiredUnmanagedClientSecrets: false })).toEqual({
      hasExpiredUnmanagedClientSecrets: false,
    });
    expect(validateMasterListSearch({ hasOrphanedAttentionClientSecrets: "true" })).toEqual({
      hasOrphanedAttentionClientSecrets: true,
    });
    expect(validateMasterListSearch({ hasOrphanedAttentionClientSecrets: "yes" })).toEqual({});
    expect(
      validateMasterListSearch({ hasSupersededClientSecrets: "true", rotatingWithinDays: "30" }),
    ).toEqual({ hasSupersededClientSecrets: true, rotatingWithinDays: 30 });
    // What a digest's "Not counted here" line links to, and the Team page's
    // exempt count.
    expect(
      validateMasterListSearch({
        hasClientSecretsWithoutExpiryWarnings: "true",
        hasExemptClientSecrets: false,
      }),
    ).toEqual({ hasClientSecretsWithoutExpiryWarnings: true, hasExemptClientSecrets: false });
    expect(validateMasterListSearch({ rotatingWithinDays: 0 })).toEqual({});
    for (const state of ["broken", "failing", "paused"]) {
      expect(validateMasterListSearch({ bindingState: state })).toEqual({ bindingState: state });
    }
  });

  it("keeps the management statuses the API accepts, in order, once each", () => {
    expect(validateMasterListSearch({ management: "partially_managed" })).toEqual({
      management: ["partially_managed"],
    });
    expect(
      validateMasterListSearch({
        management: ["unmanaged", "exempt", "managed", "unmanaged", 1, "Managed"],
      }),
    ).toEqual({ management: ["managed", "exempt", "unmanaged"] });
    for (const v of ["ignored", "", [], ["Managed"], true, 1]) {
      expect(validateMasterListSearch({ management: v })).toEqual({});
    }
  });

  it("keeps the days the API accepts, 1 to 3650, and drops the rest", () => {
    expect(validateMasterListSearch({ unmanagedExpiringWithinDays: 1 })).toEqual({
      unmanagedExpiringWithinDays: 1,
    });
    expect(validateMasterListSearch({ unmanagedExpiringWithinDays: "3650" })).toEqual({
      unmanagedExpiringWithinDays: 3650,
    });
    for (const days of [0, "0", 3651, "1.5", "", "soon", -1]) {
      expect(validateMasterListSearch({ unmanagedExpiringWithinDays: days })).toEqual({});
    }
  });

  it("drops a binding state or yes-or-no the API wouldn't accept", () => {
    for (const state of ["active", "Broken", "", 1, true]) {
      expect(validateMasterListSearch({ bindingState: state })).toEqual({});
    }
    expect(validateMasterListSearch({ hasExpiredUnmanagedClientSecrets: "maybe" })).toEqual({});
  });

  it("counts them as filters", () => {
    expect(isFiltered({ bindingState: "paused" })).toBe(true);
    expect(isFiltered({ unmanagedExpiringWithinDays: 7, sort: "nextExpiry" })).toBe(true);
    expect(isFiltered({ sort: "nextExpiry", order: "desc" })).toBe(false);
  });
  it("keeps sort=name only with a search, which is otherwise best match first", () => {
    expect(validateMasterListSearch({ sort: "name" })).toEqual({});
    expect(validateMasterListSearch({ sort: "name", name: "pay" })).toEqual({
      sort: "name",
      name: "pay",
    });
    expect(validateMasterListSearch({ sort: "nextExpiry" })).toEqual({ sort: "nextExpiry" });
  });

  it("cuts the search to 200 characters, never inside one", () => {
    const emoji = "😀".repeat(201);
    expect(validateMasterListSearch({ name: emoji }).name).toBe("😀".repeat(200));
  });
});
