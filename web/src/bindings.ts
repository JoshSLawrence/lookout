// Helpers for Rotation binding forms. The API checks everything again and
// is the authority: it alone knows the deployment's extra Key Vault DNS
// suffixes, so the vault URI check here only catches what can't be right.

import type {
  AppRegistration,
  ClientSecret,
  EntraTenant,
  ManagedClientSecret,
  RotationBinding,
} from "./api/client";
import { isConnection } from "./labels";
import type { TenantPolicy } from "./rotationPolicy";

/**
 * Why Lookout can't rotate the app registration's client secrets now, or
 * undefined if it can.
 */
export function whyNotRotatable(app: AppRegistration, tenant?: EntraTenant): string | undefined {
  if (app.isKeyVaultConnection) {
    return "Lookout keeps this connection’s client secret for itself, so it can’t be bound to a Key Vault.";
  }
  if (isConnection(app)) {
    return "Lookout rotates this connection’s client secret itself, so it can’t be bound to a Key Vault.";
  }
  if (!app.teamId) return "Claim it for a Team before binding its client secrets to a Key Vault.";
  if (app.deletedInEntraAt) {
    return "It was deleted in Entra, so Lookout can’t create client secrets on it.";
  }
  if (!app.writeAccess) {
    return tenant?.writeMode.mode === "owned_only"
      ? "This Entra tenant’s connection is Owned-only, and Lookout isn’t one of this app registration’s Entra owners. Add the Entra connection’s service principal as an owner in Entra, refresh it, and try again."
      : "This Entra tenant’s connection can’t create client secrets: grant it Application.ReadWrite.All or Application.ReadWrite.OwnedBy.";
  }
  return undefined;
}

/** The longest a Key Vault secret name may be. */
export const KEY_VAULT_SECRET_NAME_MAX = 127;

const suffix = "-client-secret";

/**
 * The Key Vault secret name a new binding starts with:
 * `<app-display-name>-client-secret`, lowercase, with each run of anything
 * Key Vault doesn't allow in a name turned into one hyphen, and cut to fit.
 */
export function defaultKeyVaultSecretName(appDisplayName: string): string {
  let base = appDisplayName
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  base = base.slice(0, KEY_VAULT_SECRET_NAME_MAX - suffix.length).replace(/-+$/, "");
  return (base || "app") + suffix;
}

/** Why a Key Vault secret name won't do, or undefined if it will. */
export function keyVaultSecretNameProblem(name: string): string | undefined {
  if (/^[0-9A-Za-z-]{1,127}$/.test(name.trim())) return undefined;
  return "Use 1 to 127 letters, digits and hyphens: Key Vault allows nothing else in a secret’s name.";
}

/** Why a vault URI can't be right, or undefined if it may be. */
export function vaultUriProblem(uri: string): string | undefined {
  const u = uri.trim();
  if (u === "") return "Enter the vault’s URI, such as https://contoso-prod.vault.azure.net/.";
  if (!/^https:\/\//i.test(u)) return "The vault URI starts with https://.";
  if (!/^https:\/\/[a-z][a-z0-9-]{1,22}[a-z0-9](\.[a-z0-9-]+)+\/?$/i.test(u)) {
    return "Give only the vault’s address, such as https://contoso-prod.vault.azure.net/, with no port, path or query.";
  }
  return undefined;
}

/**
 * Splits what people type as extra addresses, one per line or separated
 * by commas, into addresses.
 */
export function parseRecipients(text: string): string[] {
  return text
    .split(/[\s,;]+/)
    .map((s) => s.trim())
    .filter((s) => s !== "");
}

/** The error codes about a binding's extra addresses, which their field shows. */
export const extraAddressCodes = [
  "invalid_extra_recipients",
  "domain_not_allowed",
  "is_organization_member",
  "no_allowed_domains",
];

/** Why the extra addresses won't do, or undefined if they will. */
export function recipientsProblem(addresses: string[]): string | undefined {
  const bad = addresses.find((a) => !/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(a));
  if (bad !== undefined) return `“${bad}” isn’t an email address, such as someone@contoso.example.`;
  if (addresses.length > 20) return "Name at most 20 extra addresses.";
  return undefined;
}

/** The Entra tenant's passwordLifetime policy, as resolve takes it. */
export function policyOf(tenant?: EntraTenant): TenantPolicy {
  const p = tenant?.passwordLifetime;
  return p?.status === "set" && p.days !== null
    ? { entraTenant: tenant?.displayName, maxPasswordLifetimeDays: p.days }
    : {};
}

/**
 * Whether a binding needs attention, as the Overview and the Digest count it
 * (GLOSSARY): it's Broken, failing or paused. One on a vault that's failing
 * its checks isn't counted, as its rotations may still succeed.
 */
export function needsAttention(b: Pick<RotationBinding, "state">): boolean {
  return b.state === "broken" || b.state === "failing" || b.state === "paused";
}

/**
 * Whether its last rotation failed, though not so often that it's failing:
 * Lookout is trying again, so it doesn't need attention for that.
 */
export function lastRotationFailed(
  b: Pick<RotationBinding, "state" | "consecutiveFailures"> &
    Partial<Pick<RotationBinding, "lastError">>,
): boolean {
  return b.state !== "failing" && (b.consecutiveFailures > 0 || Boolean(b.lastError));
}

/** How many of them need attention: the number, wherever a page says it. */
export function attentionCount(bindings: Pick<RotationBinding, "state">[]): number {
  return bindings.filter(needsAttention).length;
}

/**
 * Whether an app registration's row in a list has a line about its
 * Rotation bindings (BindingsHint): not one that's unclaimed and has none.
 */
export function hasBindingsHint(
  app: Pick<AppRegistration, "rotationBindings" | "teamId">,
): boolean {
  return app.rotationBindings.total > 0 || !!app.teamId;
}

/** "3 need attention", or "1 needs attention". */
export function needAttention(count: number): string {
  return `${String(count)} ${count === 1 ? "needs" : "need"} attention`;
}

/** How many client secrets Lookout doesn't manage have expired. */
export function expiredUnmanagedCount(secrets: Pick<ClientSecret, "managed" | "endAt">[]): number {
  return secrets.filter(
    (s) => !s.managed && s.endAt !== null && new Date(s.endAt).getTime() <= Date.now(),
  ).length;
}

/**
 * What's said of a superseded client secret that an interrupted rotation left
 * (interruptedRotation), the same wherever it shows. It says what Lookout
 * found, never that it's safe to delete: a late write can't be ruled out.
 */
export const interruptedRotationSentence =
  "Left by an interrupted rotation: Lookout found no sign it reached Key Vault.";

/** How a managed client secret is named: its display name, or its key ID. */
export function secretName(s: ManagedClientSecret): string {
  return s.displayName ?? s.keyId;
}

/**
 * Whether a binding's superseded client secret still works, until a time
 * that's known: it's in Entra, on an app registration that is too, hasn't
 * expired, and isn't about to be cleaned up.
 */
export function stillWorks(b: RotationBinding, s: ManagedClientSecret): boolean {
  return (
    b.state !== "paused" &&
    s.clientSecretId !== null &&
    !s.cleanupQueued &&
    s.endAt !== null &&
    new Date(s.endAt).getTime() > Date.now()
  );
}

/**
 * Whether a binding's current client secret is gone from Entra, which is what
 * Broken means: Lookout has its key ID and when it would have expired, and
 * nothing else of it. A binding that's paused since, as its app registration
 * was deleted too, is Broken still, whatever its state says first.
 */
export function currentIsGone(b: RotationBinding): boolean {
  return b.brokenAt !== null && b.currentClientSecret?.clientSecretId === null;
}

/**
 * What to call a client secret where its name goes. Lookout may not have synced
 * one it lacks yet, or it may have been deleted in Entra.
 */
export function secretTitle(s: ManagedClientSecret): string {
  if (s.displayName !== null) return s.displayName;
  return s.clientSecretId === null
    ? "A client secret not in Lookout’s latest sync from Entra"
    : "Unnamed client secret";
}
