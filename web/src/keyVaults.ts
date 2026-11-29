import type { components } from "./api/schema.gen";
import type {
  KeyVaultConnectionList,
  RegisteredVault,
  RotationBinding,
  TeamKeyVault,
  TeamKeyVaultList,
  VaultConnection,
  VaultConnectionRef,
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

/** A connection that may be chosen for a vault. */
export interface ConnectionOption extends VaultConnectionRef {
  name: string;
}

/** A connection as an option names it. */
export function connectionOption(c: Omit<VaultConnection, "entraTenantId">): ConnectionOption {
  return { kind: c.kind, id: c.id, name: c.displayName };
}

/** A connection, as a request names it. */
export function connectionRef({ kind, id }: VaultConnectionRef): VaultConnectionRef {
  return { kind, id };
}

/** The Organization's connections that may be chosen for a vault. */
export function connectionOptions(list: KeyVaultConnectionList): ConnectionOption[] {
  return [
    ...list.connections.map((c) => ({
      kind: "key_vault" as const,
      id: c.id,
      name: c.displayName,
    })),
    ...list.entraConnections.map((c) => ({
      kind: "entra" as const,
      id: c.entraTenantId,
      name: c.displayName,
    })),
  ];
}

/**
 * Which connection one is, whatever its kind. A Key Vault connection can be in
 * the same Entra tenant as an Entra connection, so an ID alone doesn't say.
 */
export function connectionKey({ kind, id }: VaultConnectionRef): string {
  return `${kind}:${id}`;
}

/** Whether two connections are the same one, or both none. */
export function sameConnection(
  a: VaultConnectionRef | null,
  b: VaultConnectionRef | null,
): boolean {
  if (a === null || b === null) return a === b;
  return connectionKey(a) === connectionKey(b);
}

/** What kind of connection it is. */
export const connectionKindLabel: Record<VaultConnectionRef["kind"], string> = {
  entra: "Entra connection",
  key_vault: "Key Vault connection",
};

/** A connection in a sentence: whose Entra connection, or which Key Vault connection. */
export function connectionInWords(c: ConnectionOption): string {
  return c.kind === "entra" ? `${c.name}’s Entra connection` : `the Key Vault connection ${c.name}`;
}

/**
 * The connections there are to choose, with those in keep, even while they
 * load, or if one has gone.
 */
export function withKept(
  options: ConnectionOption[] | undefined,
  ...keep: (ConnectionOption | null)[]
): ConnectionOption[] {
  const list = [...(options ?? [])];
  for (const c of keep) {
    if (c && !list.some((l) => connectionKey(l) === connectionKey(c))) list.push(c);
  }
  return list;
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
 * The vault URI a new binding's dialog starts from: the app registration
 * default's, if it names one, or else the Team's default Key Vault's.
 */
export function defaultVaultUri(
  team: Pick<TeamKeyVaultList, "defaultVault">,
  appDefaultUri: string | null | undefined,
): string | undefined {
  return appDefaultUri || team.defaultVault?.vaultUri || undefined;
}

/**
 * What a binding's dialog starts with: the vault the binding is on, or, for
 * a new one, the shared vault the app registration default's URI is, or
 * else the Team's default Key Vault. With vaults to choose from and no
 * default, nothing's chosen: the person says where a client secret is
 * written. A vault's URI is only a choice for a new binding where
 * unregistered vaults are allowed.
 */
export function startingVault(
  team: TeamKeyVaultList,
  binding: Pick<RotationBinding, "registeredVault" | "vaultUri"> | undefined,
  appDefaultUri: string | null | undefined,
): VaultChoice {
  if (binding) {
    return binding.registeredVault
      ? { kind: "registered", id: binding.registeredVault.id }
      : { kind: "uri" };
  }
  const { vaults, unregisteredVaultsAllowed } = team;
  const byUri: VaultChoice = unregisteredVaultsAllowed ? { kind: "uri" } : null;
  const registered = !appDefaultUri ? team.defaultVault?.registeredVault : null;
  if (registered && vaults.some((v) => v.id === registered.id)) {
    return { kind: "registered", id: registered.id };
  }
  if (vaults.length === 0) return byUri;
  const uri = defaultVaultUri(team, appDefaultUri);
  if (!uri) return null;
  const host = vaultHost(uri.trim().toLowerCase());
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
