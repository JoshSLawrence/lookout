import { describe, expect, it } from "vitest";

import { bindingLabel, bindingVaultName } from "./bindingNames";

// A Rotation binding's name where its vault isn't in view: vault first, as
// four bindings in four vaults can all be test-secret (#398).
describe("bindingLabel", () => {
  it("names a binding on a Registered vault by the vault's name, then the secret's", () => {
    expect(
      bindingLabel({
        registeredVault: { name: "contoso-prod" },
        vaultUri: "https://kv-prod.vault.azure.net/",
        keyVaultSecretName: "test-secret",
      }),
    ).toBe("contoso-prod / test-secret");
  });

  it("names one on an unregistered vault by its host", () => {
    expect(
      bindingLabel({
        registeredVault: null,
        vaultUri: "https://kv-prod.vault.azure.net/",
        keyVaultSecretName: "test-secret",
      }),
    ).toBe("kv-prod.vault.azure.net / test-secret");
  });

  it("names one whose vault isn't known by the secret's name alone", () => {
    expect(
      bindingLabel({ registeredVault: null, vaultUri: "", keyVaultSecretName: "test-secret" }),
    ).toBe("test-secret");
    expect(bindingVaultName({ registeredVault: null, vaultUri: "" })).toBe("");
  });

  it("tells four bindings with one name apart", () => {
    const labels = ["contoso-dev", "contoso-test", "contoso-staging", "contoso-prod"].map((name) =>
      bindingLabel({
        registeredVault: { name },
        vaultUri: `https://${name}.vault.azure.net/`,
        keyVaultSecretName: "test-secret",
      }),
    );
    expect(new Set(labels).size).toBe(4);
  });
});
