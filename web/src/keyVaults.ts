import type { components } from "./api/schema.gen";
import type { RegisteredVault } from "./api/client";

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
