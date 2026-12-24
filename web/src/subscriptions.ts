import type { Management, SubscriptionEventKind, SubscriptionRule } from "./api/client";
import type { MasterListSearch } from "./pages/org/masterListSearch";

/** The event kinds a Subscription can choose, in the order the UI lists them. */
export const subscriptionEventKinds: {
  kind: SubscriptionEventKind;
  label: string;
  /** Whether it's about a managed client secret, rather than an unmanaged one. */
  managed: boolean;
}[] = [
  { kind: "heads_up", label: "Heads-up", managed: true },
  { kind: "rotated", label: "Rotated", managed: true },
  { kind: "rotation_failed", label: "Rotation failed", managed: true },
  { kind: "deletion_warning", label: "Deletion warning", managed: true },
  { kind: "deleted", label: "Deleted", managed: true },
  { kind: "broken_binding", label: "Broken binding", managed: true },
  { kind: "deleted_in_entra", label: "Deleted in Entra", managed: true },
  { kind: "expiry_warning", label: "Expiry warning", managed: false },
  { kind: "expired", label: "Expired", managed: false },
];

export const allEventKinds = subscriptionEventKinds.map((k) => k.kind);

export const eventKindName = Object.fromEntries(
  subscriptionEventKinds.map((k) => [k.kind, k.label]),
) as Record<SubscriptionEventKind, string>;

/** The longest patterns the API takes. */
export const MAX_TEAM_NAME_PATTERN = 100;
export const MAX_APP_REGISTRATION_NAME_PATTERN = 200;

/**
 * A new Subscription to pre-fill, as the Subscriptions page's URL carries
 * it: the Subscribe shortcuts and "Subscribe to this filter" link there
 * with one.
 */
export interface SubscriptionDraft {
  /** Opens the form for a new Subscription, even with an empty rule. */
  subscribe?: true;
  entraTenantIds?: string[];
  teamIds?: string[];
  teamNamePattern?: string;
  appRegistrationIds?: string[];
  appRegistrationNamePattern?: string;
  managed?: boolean;
  clientSecretAppRegistrationId?: string;
  clientSecretKeyId?: string;
  eventKinds?: SubscriptionEventKind[];
  /** The master list filters that a rule can't express, to explain. */
  unmapped?: UnmappedFilter[];
}

/** A master list filter that a Subscription's rule can't express. */
export type UnmappedFilter =
  | "hasUnmanagedClientSecrets"
  | "hasExemptClientSecrets"
  | "hasClientSecretsWithoutExpiryWarnings"
  | "minClientSecrets"
  | "maxClientSecrets"
  | "expiringWithinDays"
  | "hasExpiredClientSecrets"
  | "hasExpiredUnmanagedClientSecrets"
  | "unmanagedExpiringWithinDays"
  | "hasOrphanedAttentionClientSecrets"
  | "hasSupersededClientSecrets"
  | "rotatingWithinDays"
  | "bindingState"
  | "writeAccess"
  | "claimed"
  | "management"
  | "nameSearch"
  | "nameWildcard";

/** Why each unmappable master list filter isn't part of the rule. */
export const unmappedFilterReason: Record<UnmappedFilter, string> = {
  hasUnmanagedClientSecrets:
    "“Unmanaged client secrets” describes an app registration as it is right now. To hear about unmanaged client secrets, keep the Expiry warning and Expired events, which are only about them.",
  hasExemptClientSecrets:
    "“Exempt client secrets” describes an app registration as it is right now, and an exemption can be set or removed at any time, so a rule can’t follow it.",
  hasClientSecretsWithoutExpiryWarnings:
    "“Client secrets without expiry warnings” describes an app registration as it is right now, and an exemption’s expiry warnings can be turned on or off at any time, so a rule can’t follow it.",
  minClientSecrets:
    "“Client secrets, at least” counts client secrets as they are right now, and the count changes as they come and go, so a rule can’t follow it.",
  maxClientSecrets:
    "“Client secrets, at most” counts client secrets as they are right now, and the count changes as they come and go, so a rule can’t follow it.",
  expiringWithinDays:
    "“Expiring within” is a window from today. A Subscription chooses events instead: Expiry warnings arrive on the days your Organization sets before each unmanaged client secret expires, and Heads-ups before each managed one is rotated.",
  hasExpiredClientSecrets:
    "“Expired client secrets” describes an app registration as it is right now. Keep the Expired event to hear as each client secret expires.",
  hasExpiredUnmanagedClientSecrets:
    "“Expired unmanaged client secrets” describes an app registration as it is right now. Keep the Expired event to hear as each unmanaged client secret expires.",
  unmanagedExpiringWithinDays:
    "“Unmanaged expiring within” is a window from today. A Subscription chooses events instead: Expiry warnings arrive on the days your Organization sets before each unmanaged client secret expires.",
  hasOrphanedAttentionClientSecrets:
    "“Orphaned client secrets needing attention” describes an app registration as it is right now, and a Subscription has no event for orphaned client secrets.",
  hasSupersededClientSecrets:
    "“Superseded client secrets still working” describes an app registration as it is right now. Keep the Rotated and Deletion warning events to hear as each client secret is superseded, and before it stops working.",
  rotatingWithinDays:
    "“Rotating within” is a window from today. A Subscription chooses events instead: Heads-ups arrive before each managed client secret is rotated.",
  bindingState:
    "“Rotation bindings” describes a binding’s state right now. Keep the Broken binding, Rotation failed and Deleted in Entra events to hear as a binding needs attention.",
  writeAccess:
    "“Write access” depends on the Entra connection’s permissions, which a rule can’t choose by.",
  claimed:
    "“Team: claimed by any Team” or “Unclaimed” disagreed with the “Management” filter, so the rule keeps “Management”.",
  management:
    "“Management” tells Managed from Partially managed by an app registration’s client secrets as they are right now, which a rule can’t follow. The rule chooses only by whether a Team claims it, where the filter says.",
  nameSearch:
    "The master list’s search becomes a pattern for the name, which matches its words only in the order typed. The pattern ignores the application (client) ID, and doesn’t ignore accents.",
  nameWildcard:
    "The master list’s search matches * as itself, but in a Subscription’s pattern * matches anything.",
};

const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function uuids(v: unknown, max: number): string[] | undefined {
  const list = (Array.isArray(v) ? v : [v]).filter(
    (x): x is string => typeof x === "string" && uuidPattern.test(x),
  );
  const out = [...new Set(list.map((x) => x.toLowerCase()))].slice(0, max);
  return out.length > 0 ? out : undefined;
}

function pattern(v: unknown, max: number): string | undefined {
  if (typeof v !== "string" && typeof v !== "number") return undefined;
  const p = String(v).trim().slice(0, max);
  return p === "" ? undefined : p;
}

const unmappedKeys = new Set<string>(Object.keys(unmappedFilterReason));

/**
 * Keeps only what a URL's search can pre-fill of a new Subscription, and
 * drops the rest, so a mistyped link opens a form rather than an error.
 */
export function validateSubscriptionDraft(search: Record<string, unknown>): SubscriptionDraft {
  const out: SubscriptionDraft = {};
  if (search.subscribe === true || search.subscribe === "true") out.subscribe = true;
  const tenants = uuids(search.entraTenantIds, 50);
  if (tenants) out.entraTenantIds = tenants;
  const teams = uuids(search.teamIds, 50);
  const teamPattern = pattern(search.teamNamePattern, MAX_TEAM_NAME_PATTERN);
  if (teams) out.teamIds = teams;
  else if (teamPattern) out.teamNamePattern = teamPattern;
  const apps = uuids(search.appRegistrationIds, 100);
  const appPattern = pattern(search.appRegistrationNamePattern, MAX_APP_REGISTRATION_NAME_PATTERN);
  if (apps) out.appRegistrationIds = apps;
  else if (appPattern) out.appRegistrationNamePattern = appPattern;
  if (search.managed === true || search.managed === "true") out.managed = true;
  if (search.managed === false || search.managed === "false") out.managed = false;
  const csApp = uuids(search.clientSecretAppRegistrationId, 1);
  const csKey = uuids(search.clientSecretKeyId, 1);
  if (csApp && csKey) {
    out.clientSecretAppRegistrationId = csApp[0];
    out.clientSecretKeyId = csKey[0];
  }
  if (Array.isArray(search.eventKinds)) {
    const kinds = allEventKinds.filter((k) => (search.eventKinds as unknown[]).includes(k));
    if (kinds.length > 0) out.eventKinds = kinds;
  }
  if (Array.isArray(search.unmapped)) {
    const unmapped = (search.unmapped as unknown[]).filter(
      (k): k is UnmappedFilter => typeof k === "string" && unmappedKeys.has(k),
    );
    if (unmapped.length > 0) out.unmapped = [...new Set(unmapped)];
  }
  return out;
}

/** Whether a draft asks for a new Subscription. */
export function isDraft(d: SubscriptionDraft): boolean {
  return Object.keys(d).length > 0;
}

/** The rule a draft pre-fills. */
export function ruleFromDraft(d: SubscriptionDraft): SubscriptionRule {
  const rule: SubscriptionRule = {};
  if (d.entraTenantIds) rule.entraTenantIds = d.entraTenantIds;
  if (d.teamIds) rule.teamIds = d.teamIds;
  if (d.teamNamePattern) rule.teamNamePattern = d.teamNamePattern;
  if (d.appRegistrationIds) rule.appRegistrationIds = d.appRegistrationIds;
  if (d.appRegistrationNamePattern) rule.appRegistrationNamePattern = d.appRegistrationNamePattern;
  if (d.managed !== undefined) rule.managed = d.managed;
  if (d.clientSecretAppRegistrationId && d.clientSecretKeyId) {
    rule.clientSecret = {
      appRegistrationId: d.clientSecretAppRegistrationId,
      keyId: d.clientSecretKeyId,
    };
  }
  return rule;
}

/** The event kinds that fit whether a rule is on managed app registrations. */
export function defaultEventKinds(managed: boolean | undefined): SubscriptionEventKind[] {
  if (managed === undefined) return allEventKinds;
  return subscriptionEventKinds.filter((k) => k.managed === managed).map((k) => k.kind);
}

/** The management statuses of app registrations a Team claims. */
const claimedStatuses: readonly Management[] = ["managed", "partially_managed", "exempt"];

/**
 * Turns the master list's filters into a new Subscription: every filter a
 * rule can express becomes part of it, and the rest are listed in
 * unmapped, for the page to explain. The sort is no filter, so it's left
 * out.
 */
export function draftFromMasterList(s: MasterListSearch): SubscriptionDraft {
  const out: SubscriptionDraft = { subscribe: true };
  const unmapped: UnmappedFilter[] = [];
  if (s.entraTenantId) out.entraTenantIds = [s.entraTenantId];
  if (s.teamId) out.teamIds = [s.teamId];
  const name = s.name?.trim();
  if (name) {
    // Contains: a pattern with a * either side. The name is cut to fit
    // first, so a long one keeps its closing *. It's measured as the
    // form's field measures it, in UTF-16 code units, and never cut
    // inside a character.
    let fits = "";
    for (const ch of name) {
      if (fits.length + ch.length > MAX_APP_REGISTRATION_NAME_PATTERN - 2) break;
      fits += ch;
    }
    out.appRegistrationNamePattern = `*${fits}*`;
    // The search's rules aren't a pattern's: say so whenever one is carried over.
    unmapped.push("nameSearch");
    if (name.includes("*")) unmapped.push("nameWildcard");
  }
  // To a Subscription, a managed app registration is one a Team claims: it
  // never matches a connection's, which the list's Managed keeps too.
  // Unmanaged is unclaimed, and Managed, Partially managed and Exempt
  // together are claimed; anything else depends on client secrets and
  // exemptions right now.
  let managed = s.managed;
  if (managed === undefined && s.management !== undefined) {
    const ms = new Set(s.management);
    const claimed = claimedStatuses.filter((m) => ms.has(m)).length;
    if (!ms.has("unmanaged")) managed = true;
    else if (claimed === 0) managed = false;
    if (claimed > 0 && claimed < claimedStatuses.length) unmapped.push("management");
  } else if (s.management !== undefined) {
    unmapped.push("management");
  }
  if (managed !== undefined) {
    out.managed = managed;
    if (s.claimed !== undefined && s.claimed !== managed) unmapped.push("claimed");
  } else if (s.claimed !== undefined) {
    out.managed = s.claimed;
  }
  for (const key of [
    "hasUnmanagedClientSecrets",
    "hasExemptClientSecrets",
    "hasClientSecretsWithoutExpiryWarnings",
    "minClientSecrets",
    "maxClientSecrets",
    "expiringWithinDays",
    "hasExpiredClientSecrets",
    "hasExpiredUnmanagedClientSecrets",
    "unmanagedExpiringWithinDays",
    "hasOrphanedAttentionClientSecrets",
    "hasSupersededClientSecrets",
    "rotatingWithinDays",
    "bindingState",
    "writeAccess",
  ] as const) {
    if (s[key] !== undefined) unmapped.push(key);
  }
  out.eventKinds = defaultEventKinds(out.managed);
  if (unmapped.length > 0) out.unmapped = unmapped;
  return out;
}

/**
 * Describes a rule, one criterion per line, naming what it names by the
 * names given, or by ID for one that's gone.
 */
export function describeRule(rule: SubscriptionRule, names: Record<string, string>): string[] {
  const name = (id: string) => names[id] ?? `${id} (no longer here)`;
  const out: string[] = [];
  const tenants = rule.entraTenantIds ?? [];
  if (tenants.length > 0) out.push(`Entra tenant: ${tenants.map(name).join(", ")}`);
  const teams = rule.teamIds ?? [];
  if (teams.length > 0) out.push(`Team: ${teams.map(name).join(", ")}`);
  if (rule.teamNamePattern) out.push(`Team name matches “${rule.teamNamePattern}”`);
  const apps = rule.appRegistrationIds ?? [];
  if (apps.length > 0) out.push(`App registration: ${apps.map(name).join(", ")}`);
  if (rule.appRegistrationNamePattern) {
    out.push(`App registration name matches “${rule.appRegistrationNamePattern}”`);
  }
  if (rule.managed !== undefined) {
    out.push(rule.managed ? "Claimed app registrations" : "Unclaimed app registrations");
  }
  if (rule.clientSecret) {
    const cs = rule.clientSecret;
    const secret = names[cs.keyId] || cs.keyId;
    out.push(`Client secret ${secret} of ${name(cs.appRegistrationId)}`);
  }
  if (out.length === 0) out.push("Everything in this Organization");
  return out;
}

/** How many a rule matches, in words. */
export function describeMatches(count: number, unit: "appRegistrations" | "clientSecrets"): string {
  const noun =
    unit === "clientSecrets"
      ? count === 1
        ? "client secret"
        : "client secrets"
      : count === 1
        ? "app registration"
        : "app registrations";
  return `Matches ${String(count)} ${noun} now`;
}
