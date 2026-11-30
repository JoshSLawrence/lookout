import type { AppRegistration, ClientSecret, ClientSecretCleanup, EntraTenant } from "./api/client";
import { isConnection, writeModeLabel } from "./labels";

// Which of an app registration's client secrets Clean up expired may delete,
// and why it can't, for its Client secrets tab (#400). The server decides
// again, with Entra's own dates (bindings.CleanUpExpired).

/**
 * How long ago a client secret must have expired, by Entra's date, for
 * Lookout to clean it up, allowing for clocks: the server's
 * bindings.ExpiredCleanupMargin.
 */
export const EXPIRED_CLEANUP_MARGIN_MS = 5 * 60 * 1000;

/** An unmanaged client secret that has expired, by now: not superseded, orphaned or pending. */
function expiredUnmanaged(s: ClientSecret, now: number): boolean {
  return (
    !s.managed &&
    !s.superseded &&
    !s.orphaned &&
    s.endAt !== null &&
    new Date(s.endAt).getTime() <= now - EXPIRED_CLEANUP_MARGIN_MS
  );
}

/**
 * The app registration's Expired client secrets that Clean up expired may
 * delete, as of now (#400, D15-D17): unmanaged, expired at least
 * EXPIRED_CLEANUP_MARGIN_MS ago, and not exempt, nor already queued for
 * cleanup. Whether the person may, and Lookout can write, is the page's to
 * say.
 */
export function cleanableExpired(
  app: AppRegistration,
  cleanups: ClientSecretCleanup[],
  now = Date.now(),
): ClientSecret[] {
  const queued = new Set(cleanups.filter((c) => c.cleanupQueued).map((c) => c.keyId));
  return app.clientSecrets.filter(
    (s) => expiredUnmanaged(s, now) && s.exemption === null && !queued.has(s.keyId),
  );
}

/** How many of its expired, unmanaged client secrets are exempt, so stay (D16). */
export function exemptExpiredCount(app: AppRegistration, now = Date.now()): number {
  return app.clientSecrets.filter((s) => expiredUnmanaged(s, now) && s.exemption !== null).length;
}

/**
 * Why Lookout can't clean up the app registration's expired client secrets,
 * for the Client secrets tab to say in one line, or undefined if it can or
 * there's nothing to say: claim it first (D18), or Lookout can't write in
 * its Entra tenant (D19). A connection's, and one deleted in Entra, the page
 * already explains.
 */
export function whyNoExpiredCleanup(
  app: AppRegistration,
  tenant?: EntraTenant,
): string | undefined {
  if (isConnection(app) || app.deletedInEntraAt) return undefined;
  if (!app.teamId) {
    return "Lookout cleans up expired client secrets once a Team has claimed the app registration. Claim it first.";
  }
  if (app.writeAccess) return undefined;
  const name = tenant?.displayName ?? "this Entra tenant";
  const mode = tenant?.writeMode.mode;
  switch (mode) {
    case "owned_only":
      return `Lookout can’t delete these: it isn’t one of the app registration’s Entra owners in ${name} (${writeModeLabel[mode]}). Delete them in Entra.`;
    case "read_only":
      return `Lookout can’t delete these: it can only read ${name} (${writeModeLabel[mode]}). Delete them in Entra.`;
    case "insufficient":
      return `Lookout can’t delete these: its connection to ${name} lacks the Microsoft Graph permissions it needs (${writeModeLabel[mode]}). Delete them in Entra.`;
    default:
      return `Lookout can’t delete these yet: it hasn’t detected how it may write to ${name}. Delete them in Entra, or ask an Organization admin to test the Entra connection.`;
  }
}

/** A client secret's name where it's listed. */
export function expiredName(s: ClientSecret): string {
  return s.displayName ?? "Unnamed client secret";
}
