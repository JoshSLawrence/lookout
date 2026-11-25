import { describe, expect, it } from "vitest";

import {
  attentionCount,
  defaultKeyVaultSecretName,
  expiredUnmanagedCount,
  keyVaultSecretNameProblem,
  lastRotationFailed,
  needAttention,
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

describe("needs attention", () => {
  it("is Broken, failing and paused, and nothing else", () => {
    const states = ["active", "broken", "failing", "paused", "active"] as const;
    expect(attentionCount(states.map((state) => ({ state })))).toBe(3);
    expect(attentionCount([])).toBe(0);
  });

  it("isn't a last rotation that failed, before it's failing", () => {
    const b = { state: "active" as const, consecutiveFailures: 4 };
    expect(lastRotationFailed(b)).toBe(true);
    expect(attentionCount([b])).toBe(0);
    expect(lastRotationFailed({ ...b, consecutiveFailures: 0, lastError: null })).toBe(false);
    expect(lastRotationFailed({ ...b, state: "failing", consecutiveFailures: 5 })).toBe(false);
  });

  it("is said of one and of several", () => {
    expect(needAttention(1)).toBe("1 needs attention");
    expect(needAttention(3)).toBe("3 need attention");
  });
});

describe("expiredUnmanagedCount", () => {
  it("leaves out managed ones, those to come and those that never expire", () => {
    const past = "2020-01-01T00:00:00Z";
    expect(
      expiredUnmanagedCount([
        { managed: false, endAt: past },
        { managed: true, endAt: past },
        { managed: false, endAt: "2999-01-01T00:00:00Z" },
        { managed: false, endAt: null },
      ]),
    ).toBe(1);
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

  it("reads extra addresses one per line or separated by commas", () => {
    const list = parseRecipients("a@contoso.example, b@contoso.example\nc@contoso.example");
    expect(list).toEqual(["a@contoso.example", "b@contoso.example", "c@contoso.example"]);
    expect(recipientsProblem(list)).toBeUndefined();
    expect(recipientsProblem(["not-an-address"])).toContain("isn’t an email address");
  });
});
