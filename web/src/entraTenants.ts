import { useMutation, useQueryClient } from "@tanstack/react-query";

import type { EntraTenant, SignInApproval } from "./api/client";
import { testEntraConnection } from "./api/queries";
import { useToast, type PillTone } from "./components/ui";
import { formatLag } from "./labels";

/** An Entra tenant page's tabs. Connection, its Entra connection, is the one it opens on. */
export const entraTenantTabs = ["connection", "app-registrations", "details", "activity"] as const;

/** A tab of an Entra tenant's page. */
export type EntraTenantTab = (typeof entraTenantTabs)[number];

/**
 * An Entra tenant page's search: the open tab, such as ?tab=details, unless
 * it's Connection, the default. So /o/<slug>/entra-tenants/<tenant ID> opens
 * its Entra connection.
 */
export interface EntraTenantSearch {
  tab?: Exclude<EntraTenantTab, "connection">;
}

/** Keeps a known tab from a URL's search. */
export function validateEntraTenantSearch(search: Record<string, unknown>): EntraTenantSearch {
  const tab = entraTenantTabs.find((t) => t === search.tab);
  return tab === undefined || tab === "connection" ? {} : { tab };
}

/**
 * Where an Entra tenant's sync is: failing, while its last sync failed;
 * first, while its first sync runs; never, until one succeeds; and synced
 * once one has, even while the next runs.
 */
export type SyncState = "failing" | "first" | "never" | "synced";

export function syncState(t: EntraTenant): SyncState {
  const s = t.sync;
  if (s.lastError !== null) return "failing";
  if (s.lastSucceededAt === null) return s.inProgress ? "first" : "never";
  return "synced";
}

/**
 * Whether Lookout can't sync the Entra tenant: its syncs fail, or its write
 * mode is Insufficient, which stops them (ADR-0005). It's what the Overview
 * counts as a problem of its Entra connection.
 */
export function cantSync(t: EntraTenant): boolean {
  return syncState(t) === "failing" || t.writeMode.mode === "insufficient";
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
  const rank = (t: EntraTenant) => (cantSync(t) ? 0 : neverSynced(t) ? 1 : 2);
  return [...tenants].sort(
    (a, b) =>
      rank(a) - rank(b) ||
      a.displayName.localeCompare(b.displayName, undefined, { sensitivity: "base" }),
  );
}

/** Reloads the Entra tenants, and each one's own page with them. */
export function useRefreshTenants(orgSlug: string) {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] });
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
    default:
      return "Not checked yet";
  }
}

/**
 * Where the Entra tenant's sync is, in a few words for a line under its
 * name: "synced 19 s ago", "never synced", "failing, last synced 2 h ago".
 */
export function syncWords(t: EntraTenant): string {
  const ago = t.sync.lagSeconds === null ? null : `${formatLag(t.sync.lagSeconds)} ago`;
  switch (syncState(t)) {
    case "failing":
      return t.sync.lastSucceededAt === null
        ? "failing, never synced"
        : `failing, last synced ${ago ?? "before"}`;
    case "first":
      return "syncing for the first time";
    case "never":
      return "never synced";
    default:
      return ago === null ? "synced" : `synced ${ago}`;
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
