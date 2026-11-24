import type { components } from "./api/schema.gen";
import type {
  RegisteredVault,
  RotationBinding,
  TeamKeyVault,
  TeamKeyVaultList,
} from "./api/client";

/** A Team a Registered vault is shared with. */
export type VaultTeam = components["schemas"]["RegisteredVaultTeam"];

/** Who a Registered vault is shared with, as its dialogs edit it. */
export interface SharingDraft {
  allTeams: boolean;
  teams: VaultTeam[];
}

/** A Registered vault's sharing, as a request takes it. */
export function sharingRequest(
  s: SharingDraft,
): components["schemas"]["SetRegisteredVaultSharing"] {
  return s.allTeams ? { allTeams: true } : { allTeams: false, teamIds: s.teams.map((t) => t.id) };
}

/** Whether a draft shares a vault with the same Teams as it's shared with now. */
export function sameSharing(draft: SharingDraft, vault: RegisteredVault): boolean {
  if (draft.allTeams || vault.sharing.allTeams) return draft.allTeams === vault.sharing.allTeams;
  const now = new Set(vault.sharing.teams.map((t) => t.id));
  return draft.teams.length === now.size && draft.teams.every((t) => now.has(t.id));
}

/** A vault URI's host, such as kv-contoso-pay.vault.azure.net. */
export function vaultHost(uri: string): string {
  return uri.replace(/^https:\/\//, "").replace(/\/$/, "");
}

/**
 * The vault a Rotation binding's dialog has chosen: a Registered vault, or
 * the one whose URI is typed, or none yet.
 */
export type VaultChoice = { kind: "registered"; id: string } | { kind: "uri" } | null;

/**
 * The Registered vault that a binding is on but that's no longer shared with
 * its Team, as the Team's vaults show it, or undefined. It may stay there.
 */
export function keptVault(
  vaults: TeamKeyVault[],
  binding: Pick<RotationBinding, "registeredVault" | "vaultUri"> | undefined,
): TeamKeyVault | undefined {
  const on = binding?.registeredVault;
  if (!on || vaults.some((v) => v.id === on.id)) return undefined;
  return { id: on.id, name: on.name, vaultUri: binding.vaultUri, allTeams: false };
}

/**
 * The URI of the unregistered vault that a binding is on, if its Team may no
 * longer use unregistered ones, or undefined. It may stay there.
 */
export function keptUnregistered(
  team: TeamKeyVaultList,
  binding: Pick<RotationBinding, "registeredVault" | "vaultUri"> | undefined,
): string | undefined {
  if (!binding || binding.registeredVault || team.unregisteredVaultsAllowed) return undefined;
  return binding.vaultUri;
}

/**
 * What a binding's dialog starts with: the vault the binding is on, or, for
 * a new one, the shared vault at the app registration default's URI, if it's
 * one's. With vaults to choose from and no default, nothing's chosen: the
 * person says where a client secret is written. A vault's URI is only a
 * choice for a new binding where unregistered vaults are allowed.
 */
export function startingVault(
  { vaults, unregisteredVaultsAllowed }: TeamKeyVaultList,
  binding: Pick<RotationBinding, "registeredVault" | "vaultUri"> | undefined,
  defaultUri: string | null | undefined,
): VaultChoice {
  if (binding) {
    return binding.registeredVault
      ? { kind: "registered", id: binding.registeredVault.id }
      : { kind: "uri" };
  }
  const byUri: VaultChoice = unregisteredVaultsAllowed ? { kind: "uri" } : null;
  if (vaults.length === 0) return byUri;
  if (!defaultUri) return null;
  const host = vaultHost(defaultUri.trim().toLowerCase());
  const match = vaults.find((v) => vaultHost(v.vaultUri) === host);
  return match ? { kind: "registered", id: match.id } : byUri;
}

/** A choice of vault, as a Rotation binding's request takes it: one or the other. */
export function vaultRequest(
  choice: VaultChoice,
  uri: string,
): { registeredVaultId: string } | { vaultUri: string } {
  if (choice === null) throw new Error("Choose a Key Vault before saving the Rotation binding.");
  return choice.kind === "registered" ? { registeredVaultId: choice.id } : { vaultUri: uri.trim() };
}
