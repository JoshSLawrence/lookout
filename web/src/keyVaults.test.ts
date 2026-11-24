import { describe, expect, it } from "vitest";

import type { TeamKeyVault } from "./api/client";
import { keptVault, startingVault, vaultRequest } from "./keyVaults";

const production: TeamKeyVault = {
  id: "aaaa0000-0000-4000-8000-000000000001",
  name: "Payments production",
  vaultUri: "https://kv-contoso-pay-prod.vault.azure.net/",
  allTeams: false,
};
const binding = {
  registeredVault: { id: production.id, name: production.name },
  vaultUri: production.vaultUri,
};

describe("the vault a binding keeps", () => {
  it("is the one it's on, if that's no longer shared with the Team", () => {
    expect(keptVault([production], binding)).toBeUndefined();
    expect(keptVault([], binding)).toEqual(production);
    expect(keptVault([], { ...binding, registeredVault: null })).toBeUndefined();
    expect(keptVault([], undefined)).toBeUndefined();
  });

  it("is told apart by its ID, not its name or URI", () => {
    // Its vault was removed and another registered under the same name, or
    // it was only renamed.
    const namesake = { ...production, id: "aaaa0000-0000-4000-8000-000000000009" };
    expect(keptVault([namesake], binding)).toEqual(production);
    expect(keptVault([{ ...production, name: "Payments prod" }], binding)).toBeUndefined();
  });
});

describe("the vault a binding's dialog starts with", () => {
  it("is nothing for a new one, without a default", () => {
    expect(startingVault([production], undefined, null)).toBeNull();
    expect(startingVault([], undefined, null)).toEqual({ kind: "uri" });
  });
});

describe("a vault as a request takes it", () => {
  it("is never two, or none", () => {
    expect(vaultRequest({ kind: "registered", id: production.id }, "https://x")).toEqual({
      registeredVaultId: production.id,
    });
    expect(vaultRequest({ kind: "uri" }, " https://x ")).toEqual({ vaultUri: "https://x" });
    expect(() => vaultRequest(null, "https://x")).toThrow("Choose a Key Vault");
  });
});
