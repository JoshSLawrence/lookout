import { describe, expect, it } from "vitest";

import type { TeamKeyVault, TeamKeyVaultList } from "./api/client";
import {
  connectionInWords,
  connectionKey,
  keptUnregistered,
  keptVault,
  sameConnection,
  startingVault,
  vaultRequest,
} from "./keyVaults";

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

const team = (
  vaults: TeamKeyVault[],
  unregisteredVaultsAllowed = true,
  defaultVault: TeamKeyVaultList["defaultVault"] = null,
): TeamKeyVaultList => ({
  vaults,
  unregisteredVaultsAllowed,
  defaultVault,
  vaultLocked: false,
});

describe("a connection", () => {
  const entra = { kind: "entra" as const, id: "one" };
  const keyVault = { kind: "key_vault" as const, id: "one" };

  it("is told apart by its kind and its ID", () => {
    expect(connectionKey(entra)).not.toBe(connectionKey(keyVault));
    expect(sameConnection(entra, { ...entra })).toBe(true);
    expect(sameConnection(entra, keyVault)).toBe(false);
    expect(sameConnection(keyVault, { ...keyVault, id: "two" })).toBe(false);
    expect(sameConnection(null, null)).toBe(true);
    expect(sameConnection(entra, null)).toBe(false);
  });

  it("is named in a sentence by its kind", () => {
    expect(connectionInWords({ ...entra, name: "Contoso" })).toBe("Contoso’s Entra connection");
    expect(connectionInWords({ ...keyVault, name: "Vault writer" })).toBe(
      "the Key Vault connection Vault writer",
    );
  });
});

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
    expect(startingVault(team([production]), undefined, null)).toBeNull();
    expect(startingVault(team([]), undefined, null)).toEqual({ kind: "uri" });
  });

  it("is never a URI for a new one, where only Registered vaults are allowed", () => {
    expect(startingVault(team([], false), undefined, null)).toBeNull();
    expect(startingVault(team([], false), undefined, production.vaultUri)).toBeNull();
    expect(startingVault(team([production], false), undefined, null)).toBeNull();
    expect(
      startingVault(team([production], false), undefined, "https://kv-contoso-x.vault.azure.net/"),
    ).toBeNull();
    expect(startingVault(team([production], false), undefined, production.vaultUri)).toEqual({
      kind: "registered",
      id: production.id,
    });
    // One that's on a URI starts where it is.
    const unregistered = { ...binding, registeredVault: null };
    expect(startingVault(team([production], false), unregistered, null)).toEqual({ kind: "uri" });
  });
});

describe("the vault a new binding's dialog starts with, by the Team's default", () => {
  const other: TeamKeyVault = {
    ...production,
    id: "aaaa0000-0000-4000-8000-000000000002",
    name: "Other",
    vaultUri: "https://kv-contoso-other.vault.azure.net/",
  };
  const asDefault = {
    registeredVault: { id: production.id, name: production.name },
    vaultUri: production.vaultUri,
  };

  it("is the Team's default Key Vault", () => {
    expect(startingVault(team([other, production], true, asDefault), undefined, null)).toEqual({
      kind: "registered",
      id: production.id,
    });
    // Or its vault URI, where unregistered vaults are allowed.
    const byUri = { registeredVault: null, vaultUri: "https://kv-contoso-x.vault.azure.net/" };
    expect(startingVault(team([other], true, byUri), undefined, null)).toEqual({ kind: "uri" });
    expect(startingVault(team([other], false, byUri), undefined, null)).toBeNull();
  });

  it("gives way to the app registration default's vault, and never to a binding's own", () => {
    expect(
      startingVault(team([other, production], true, asDefault), undefined, other.vaultUri),
    ).toEqual({ kind: "registered", id: other.id });
    expect(
      startingVault(
        team([other, production], true, asDefault),
        { registeredVault: { id: other.id, name: other.name }, vaultUri: other.vaultUri },
        null,
      ),
    ).toEqual({ kind: "registered", id: other.id });
  });
});

describe("the unregistered vault a binding keeps", () => {
  it("is the one it's on, where only Registered vaults are allowed", () => {
    const unregistered = { ...binding, registeredVault: null };
    expect(keptUnregistered(team([], false), unregistered)).toBe(production.vaultUri);
    expect(keptUnregistered(team([], true), unregistered)).toBeUndefined();
    expect(keptUnregistered(team([], false), binding)).toBeUndefined();
    expect(keptUnregistered(team([], false), undefined)).toBeUndefined();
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
