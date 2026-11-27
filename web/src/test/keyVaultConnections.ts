import type {
  EntraVaultConnection,
  KeyVaultConnection,
  RegisteredVault,
  VaultConnectionUses,
} from "../api/client";
import { selfRotation } from "./handlers";

// Key Vault connections and what uses them, as the API returns them, for the
// Connections tab's tests and the connection page's.

export const id = (n: number) => `bbbbbbbb-0000-4000-8000-${String(n).padStart(12, "0")}`;

export const noUses: VaultConnectionUses = {
  vaults: [],
  vaultBindingCount: 0,
  unregisteredVaults: false,
  unregisteredBindingCount: 0,
};

/** Vault writer, a healthy Key Vault connection in a registered Entra tenant. */
export const writer = (over: Partial<KeyVaultConnection> = {}): KeyVaultConnection => ({
  id: id(1),
  version: 3,
  displayName: "Vault writer",
  tenantId: id(10),
  entraTenantName: "Contoso workforce",
  clientId: id(11),
  clientSecretSetAt: "2026-11-20T09:00:00Z",
  clientSecretUnreadable: null,
  selfRotation: selfRotation(),
  uses: noUses,
  health: "healthy",
  failingSince: null,
  lastTest: {
    ok: true,
    problem: null,
    message: "Lookout got a Key Vault token with it.",
    testedAt: "2026-11-23T09:12:00Z",
  },
  createdAt: "2026-11-20T09:00:00Z",
  ...over,
});

export const entra = (over: Partial<EntraVaultConnection> = {}): EntraVaultConnection => ({
  entraTenantId: id(10),
  displayName: "Contoso workforce",
  clientId: id(12),
  writeMode: "tenant_wide",
  uses: noUses,
  ...over,
});

export const payments = { id: id(21), name: "Payments production" };
export const shared = { id: id(22), name: "Shared platform" };
export const storefront = { id: id(23), name: "Storefront sign-in" };
export const vaults = [payments, shared, storefront];

/** A Registered vault reached with Vault writer, unless connection says otherwise. */
export const vault = (
  ref: { id: string; name: string },
  over: Partial<RegisteredVault> = {},
): RegisteredVault => ({
  id: ref.id,
  version: 1,
  name: ref.name,
  vaultUri: `https://kv-${ref.name.toLowerCase().replace(/\W+/g, "-")}.vault.azure.net/`,
  connection: {
    kind: "key_vault",
    id: id(1),
    entraTenantId: id(10),
    displayName: "Vault writer",
    clientId: id(11),
  },
  sharing: { allTeams: true, teams: [] },
  bindingCount: 4,
  failingBindingCount: 0,
  unregisteredBindingCount: 0,
  health: "healthy",
  failingSince: null,
  lastTest: {
    ok: true,
    problem: null,
    message: "Lookout reached the vault and may read it.",
    testedAt: "2026-11-23T09:12:00Z",
  },
  lastWrittenAt: null,
  createdAt: "2026-11-20T09:00:00Z",
  ...over,
});
