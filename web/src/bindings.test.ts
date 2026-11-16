import { describe, expect, it } from "vitest";

import {
  defaultKeyVaultSecretName,
  keyVaultSecretNameProblem,
  parseRecipients,
  recipientsProblem,
  vaultUriProblem,
} from "./bindings";

describe("defaultKeyVaultSecretName", () => {
  it("is <app-display-name>-client-secret, in the form Key Vault allows", () => {
    expect(defaultKeyVaultSecretName("Contoso Payroll API")).toBe(
      "contoso-payroll-api-client-secret",
    );
    expect(defaultKeyVaultSecretName("  HR_Portal (prod) / v2  ")).toBe(
      "hr-portal-prod-v2-client-secret",
    );
    expect(defaultKeyVaultSecretName("Ünïcode ✓ app")).toBe("n-code-app-client-secret");
    expect(defaultKeyVaultSecretName("!!!")).toBe("app-client-secret");
  });

  it("fits in 127 characters", () => {
    const name = defaultKeyVaultSecretName("a".repeat(300));
    expect(name).toHaveLength(127);
    expect(keyVaultSecretNameProblem(name)).toBeUndefined();
    expect(defaultKeyVaultSecretName(`${"a".repeat(112)} b`)).toBe(
      `${"a".repeat(112)}-client-secret`,
    );
  });
});

describe("checks", () => {
  it("refuses Key Vault secret names Key Vault doesn't allow", () => {
    expect(keyVaultSecretNameProblem("ok-name-1")).toBeUndefined();
    for (const bad of ["", "has_underscore", "has space", "x".repeat(128)]) {
      expect(keyVaultSecretNameProblem(bad)).toBeDefined();
    }
  });

  it("catches vault URIs that can't be right", () => {
    expect(vaultUriProblem("https://contoso-prod.vault.azure.net/")).toBeUndefined();
    expect(vaultUriProblem("https://contoso-prod.vault.azure.cn")).toBeUndefined();
    for (const bad of [
      "",
      "http://contoso.vault.azure.net/",
      "https://contoso.vault.azure.net/secrets/x",
      "https://contoso.vault.azure.net:443/",
    ]) {
      expect(vaultUriProblem(bad)).toBeDefined();
    }
  });

  it("reads extra recipients one per line or separated by commas", () => {
    const list = parseRecipients("a@contoso.example, b@contoso.example\nc@contoso.example");
    expect(list).toEqual(["a@contoso.example", "b@contoso.example", "c@contoso.example"]);
    expect(recipientsProblem(list)).toBeUndefined();
    expect(recipientsProblem(["not-an-address"])).toContain("isn’t an email address");
  });
});
