import { useMutation, useQueryClient } from "@tanstack/react-query";

import { ApiError, type EntraTenant, type SignInApproval } from "./api/client";
import { activitySearch } from "./activitySearch";
import { testEntraConnection } from "./api/queries";
import type { AuditFilters } from "./auditFilters";
import { useToast, type PillTone } from "./components/ui";
import { formatLag } from "./labels";
import { rankedByName } from "./rankedByName";

/** An Entra tenant page's tabs. Connection, its Entra connection, is the one it opens on. */
export const entraTenantTabs = ["connection", "app-registrations", "details", "activity"] as const;

/** A tab of an Entra tenant's page. */
export type EntraTenantTab = (typeof entraTenantTabs)[number];

/**
 * An Entra tenant page's search: the open tab, such as ?tab=details, unless
 * it's Connection, the default, so /o/<slug>/entra-tenants/<tenant ID> opens
 * its Entra connection; and with the Activity tab, its filters, named as the
 * audit log's are.
 */
export interface EntraTenantSearch extends AuditFilters {
  tab?: Exclude<EntraTenantTab, "connection">;
}

/** Keeps a known tab, and the Activity's filters with its tab, from a URL's search. */
export function validateEntraTenantSearch(search: Record<string, unknown>): EntraTenantSearch {
  const tab = entraTenantTabs.find((t) => t === search.tab);
  if (tab === undefined || tab === "connection") return {};
  return tab === "activity" ? { tab, ...entraTenantActivityFilters(search) } : { tab };
}

/**
 * The Activity's filters in an Entra tenant page's search. It offers the
 * Team and the app registration, and fixes the Entra tenant.
 */
export function entraTenantActivityFilters(search: Record<string, unknown>): AuditFilters {
  return activitySearch(search, ["teamId", "appRegistrationId"]);
}

/**
 * The Entra tenants page's search: ?cantSync=true shows only those that
 * can't sync.
 */
export interface EntraTenantsSearch {
  cantSync?: true;
}

export function validateEntraTenantsSearch(search: Record<string, unknown>): EntraTenantsSearch {
  return search.cantSync === true || search.cantSync === "true" ? { cantSync: true } : {};
}

/**
 * Where an Entra tenant's sync is: stopped, while its write mode is
 * Insufficient, which stops each sync until its permissions are granted (a
 * sync it stops keeps its error and counts no failure, and failingSince stays
 * as it was, often set, as a sync that lost consent fails before the next
 * permission check finds Insufficient); failing,
 * once the worker counts its syncs as failing (`failingSince`), as the
 * Overview and the Entra connection's emails do; first, while its first sync
 * runs; never, until one succeeds; and synced once one has, even while the
 * next runs. A sync that failed once isn't failing: lastSyncFailed says that.
 */
export type SyncState = "stopped" | "failing" | "first" | "never" | "synced";

export function syncState(t: EntraTenant): SyncState {
  const s = t.sync;
  if (t.writeMode.mode === "insufficient") return "stopped";
  // Left out, as by an older API, it isn't failing.
  if (s.failingSince != null) return "failing";
  if (s.lastSucceededAt === null) return s.inProgress ? "first" : "never";
  return "synced";
}

/**
 * Whether its last sync failed though its syncs aren't failing yet: after
 * one failure, for less than 10 minutes of what may pass, or with a client
 * secret saved minutes ago. Lookout tries again; nothing counts it.
 */
export function lastSyncFailed(t: EntraTenant): boolean {
  const state = syncState(t);
  return t.sync.lastError !== null && state !== "failing" && state !== "stopped";
}

/**
 * Whether Lookout can't sync the Entra tenant: its syncs are failing, or its
 * write mode is Insufficient, which stops them (ADR-0005). It's the
 * Overview's rule for an Entra connection's sync_failed and
 * write_insufficient.
 */
export function cantSync(t: EntraTenant): boolean {
  const state = syncState(t);
  return state === "failing" || state === "stopped";
}

/**
 * Whether a page should keep reloading after error: not once the API has
 * refused it (4xx), such as an Entra tenant that isn't there; through
 * anything that may pass, a timeout (408) and too many requests (429) among
 * them.
 */
export function keepsReloading(error: Error | null): boolean {
  if (!(error instanceof ApiError)) return true;
  return error.status < 400 || error.status >= 500 || error.status === 408 || error.status === 429;
}

/** Whether the Entra tenant has never synced, whether or not its first sync runs now. */
export function neverSynced(t: EntraTenant): boolean {
  const state = syncState(t);
  return state === "never" || state === "first";
}

/**
 * The Entra tenants table's order: those that can't sync first, then those
 * never synced, then the rest, each by name.
 */
export function sortTenants(tenants: readonly EntraTenant[]): EntraTenant[] {
  return rankedByName(
    tenants,
    (t) => (cantSync(t) ? 0 : neverSynced(t) ? 1 : 2),
    (t) => t.displayName,
  );
}

/**
 * Reloads the Entra tenants, and each one's own page with them, and the
 * audit log, as what changed them is recorded there: its Activity tab shows
 * it.
 */
export function useRefreshTenants(orgSlug: string) {
  const queryClient = useQueryClient();
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] }),
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "audit"] }),
    ]);
}

/** Tests an Entra tenant's connection, and reloads it, as its write mode may change. */
export function useTestConnection(orgSlug: string, tenantId: string) {
  const refresh = useRefreshTenants(orgSlug);
  return useMutation({
    mutationFn: () => testEntraConnection(orgSlug, tenantId),
    onSuccess: refresh,
  });
}

/**
 * The client secret lifetime limit of the Entra tenant's app management
 * policy, in words.
 */
export function passwordLifetime(t: EntraTenant): string {
  const p = t.passwordLifetime;
  switch (p.status) {
    case "set":
      return `${String(p.days)} days (app management policy)`;
    case "not_set":
      return "None set";
    case "unreadable":
      return "Unknown: grant the connection Policy.Read.ApplicationConfiguration to read it";
    case "unsupported":
      return "Not offered in this Entra tenant";
    default:
      return "Not checked yet";
  }
}

/**
 * How often, in words: "every 60 seconds", "every 5 minutes", "every hour".
 * Under two minutes, and anything not whole minutes, is in seconds, as the
 * Defaults page sets the sync interval.
 */
export function everyWords(seconds: number): string {
  const n = (count: number, unit: string) =>
    `every ${String(count)} ${unit}${count === 1 ? "" : "s"}`;
  if (seconds === 3600) return "every hour";
  if (seconds > 3600 && seconds % 3600 === 0) return n(seconds / 3600, "hour");
  if (seconds >= 120 && seconds % 60 === 0) return n(seconds / 60, "minute");
  return n(seconds, "second");
}

/**
 * How Lookout syncs the Entra tenant, and how often it really does: "Delta
 * query, every 60 seconds" or "List sync, every 5 minutes".
 */
export function syncModeWords(t: EntraTenant): string {
  const how = t.sync.mode === "list" ? "List sync" : "Delta query";
  return `${how}, ${everyWords(t.sync.intervalSeconds)}`;
}

/** Why an Entra tenant has list syncs, on its page. */
export const listSyncHelp =
  "This Entra tenant has no delta queries, so Lookout reads every app registration each time.";

/**
 * Where the Entra tenant's sync is, in a few words for a line under its
 * name, unless it's failing, whose line says since when: "synced 19 s ago",
 * "never synced", "synced 2 min ago · last sync failed".
 */
export function syncWords(t: EntraTenant): string {
  const ago = t.sync.lagSeconds === null ? null : `${formatLag(t.sync.lagSeconds)} ago`;
  const failed = lastSyncFailed(t) ? " · last sync failed" : "";
  switch (syncState(t)) {
    case "stopped":
      // When it last synced, if it did, still says how stale its copy is.
      return `stopped: write mode Insufficient${ago === null ? "" : ` · last synced ${ago}`}`;
    case "failing":
      return "failing";
    case "first":
      return `syncing for the first time${failed}`;
    case "never":
      return `never synced${failed}`;
    default:
      return `${ago === null ? "synced" : `synced ${ago}`}${failed}`;
  }
}

/** Each sign-in approval's pill: its tone and what it says. */
export const signInApprovalPill: Record<
  SignInApproval["status"],
  { tone: PillTone; label: string }
> = {
  approved: { tone: "success", label: "Sign-in approved" },
  not_approved: { tone: "warning", label: "Not yet approved" },
  unknown: { tone: "neutral", label: "Unknown" },
};

/** What each sign-in approval means, after the note every one shows. */
export const signInApprovalHelp: Record<SignInApproval["status"], string> = {
  approved: "This Entra tenant has approved it, so its people can sign in without asking an admin.",
  not_approved:
    "This Entra tenant hasn’t approved it yet. If its people see “Need admin approval” when they sign in, send one of its admins the admin-consent link.",
  unknown:
    "Lookout can’t tell whether this Entra tenant has approved it: the Entra connection can’t read its service principals, or Lookout hasn’t checked yet. If its people see “Need admin approval”, send one of its admins the admin-consent link.",
};

/** Copies an admin-consent link, and says whether it could. */
export function useCopyAdminConsentLink() {
  const toast = useToast();
  return async (url: string) => {
    try {
      await navigator.clipboard.writeText(url);
      toast.show({ title: "Copied the admin-consent link.", tone: "success" });
    } catch {
      toast.show({
        title: "Couldn’t copy the link.",
        description: "Select the link and copy it yourself.",
        tone: "warning",
      });
    }
  };
}
