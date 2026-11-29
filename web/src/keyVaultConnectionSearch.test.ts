import { describe, expect, it } from "vitest";

import { linkedConnection, validateKeyVaultConnectionSearch } from "./keyVaultConnectionSearch";

describe("validateKeyVaultConnectionSearch", () => {
  it("keeps a known tab, and leaves out the one the page opens on", () => {
    expect(validateKeyVaultConnectionSearch({ tab: "vaults" })).toEqual({ tab: "vaults" });
    expect(validateKeyVaultConnectionSearch({ tab: "activity" })).toEqual({ tab: "activity" });
    expect(validateKeyVaultConnectionSearch({ tab: "connection" })).toEqual({});
    expect(validateKeyVaultConnectionSearch({ tab: "nowhere" })).toEqual({});
    expect(validateKeyVaultConnectionSearch({})).toEqual({});
  });
});

describe("linkedConnection", () => {
  it("reads a connection's ID from an old link's fragment, and nothing else", () => {
    const id = "7c1d0000-0000-4000-8000-000000000004";
    expect(linkedConnection(id)).toBe(id);
    expect(linkedConnection(`#${id}`)).toBe(id);
    expect(linkedConnection("bindings")).toBeUndefined();
    expect(linkedConnection("")).toBeUndefined();
  });
});

describe("the Activity's filters", () => {
  it("are kept with its tab, with no object filter", () => {
    expect(
      validateKeyVaultConnectionSearch({
        tab: "activity",
        group: "connections",
        teamId: "7e7e7e7e-0000-4000-8000-000000000001",
      }),
    ).toEqual({ tab: "activity", group: "connections" });
    expect(validateKeyVaultConnectionSearch({ tab: "vaults", group: "connections" })).toEqual({
      tab: "vaults",
    });
  });
});
