import type { AppRegistrationFilters } from "../../api/client";
import { managements } from "../../labels";
import { cutToMaxLength } from "../../search";

/**
 * The master list's filters and sort, as they live in the URL so a filtered
 * list can be shared. They're named as the API names them.
 */
export type MasterListSearch = AppRegistrationFilters;

const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const yesNoKeys = [
  "claimed",
  "managed",
  "hasUnmanagedClientSecrets",
  "hasExemptClientSecrets",
  "hasClientSecretsWithoutExpiryWarnings",
  "hasExpiredClientSecrets",
  "hasOrphanedClientSecrets",
  "hasExpiredUnmanagedClientSecrets",
  "hasOrphanedAttentionClientSecrets",
  "hasSupersededClientSecrets",
  "writeAccess",
] as const;

const numberKeys = {
  minClientSecrets: [0, 10000],
  maxClientSecrets: [0, 10000],
  expiringWithinDays: [1, 3650],
  unmanagedExpiringWithinDays: [1, 3650],
  rotatingWithinDays: [1, 3650],
} as const;

const sorts = new Set(["name", "nextExpiry", "clientSecretCount"]);

type BindingStateFilter = NonNullable<MasterListSearch["bindingState"]>;

/** The Rotation binding states the master list filters by. */
export const bindingStates: readonly BindingStateFilter[] = [
  "attention",
  "broken",
  "failing",
  "paused",
];

function asUUID(v: unknown): string | undefined {
  return typeof v === "string" && uuidPattern.test(v) ? v.toLowerCase() : undefined;
}

function asBoolean(v: unknown): boolean | undefined {
  if (v === true || v === "true") return true;
  if (v === false || v === "false") return false;
  return undefined;
}

function asInteger(v: unknown, min: number, max: number): number | undefined {
  const n = typeof v === "string" && v.trim() !== "" ? Number(v) : v;
  return typeof n === "number" && Number.isInteger(n) && n >= min && n <= max ? n : undefined;
}

/**
 * Keeps only the master list filters in a URL's search that the API would
 * accept, and drops the rest, so a mistyped link shows an unfiltered list
 * rather than an error.
 */
export function validateMasterListSearch(search: Record<string, unknown>): MasterListSearch {
  const out: MasterListSearch = {};
  const tenant = asUUID(search.entraTenantId);
  if (tenant) out.entraTenantId = tenant;
  const team = asUUID(search.teamId);
  if (team) out.teamId = team;
  if (typeof search.name === "string" || typeof search.name === "number") {
    // The one search's 200 characters, counted as the server counts them.
    const name = cutToMaxLength(String(search.name)).trim();
    if (name) out.name = name;
  }
  for (const key of yesNoKeys) {
    const v = asBoolean(search[key]);
    if (v !== undefined) out[key] = v;
  }
  for (const [key, [min, max]] of Object.entries(numberKeys) as [
    keyof typeof numberKeys,
    readonly [number, number],
  ][]) {
    const v = asInteger(search[key], min, max);
    if (v !== undefined) out[key] = v;
  }
  // One status, from a link such as ?management=partially_managed, or a
  // list of them; in the filter's order, once each.
  const wanted = Array.isArray(search.management) ? search.management : [search.management];
  const management = managements.filter((m) => wanted.includes(m));
  if (management.length > 0) out.management = management;
  const state = bindingStates.find((s) => s === search.bindingState);
  if (state) out.bindingState = state;
  // By name is the order with no sort, but for a search, which is then
  // best match first: so sort=name is kept only with one.
  if (
    typeof search.sort === "string" &&
    sorts.has(search.sort) &&
    (search.sort !== "name" || out.name !== undefined)
  ) {
    out.sort = search.sort as MasterListSearch["sort"];
  }
  if (search.order === "desc") out.order = "desc";
  return out;
}

/** Whether any filter is set, not counting the sort. */
export function isFiltered(s: MasterListSearch): boolean {
  return Object.keys(s).some((k) => k !== "sort" && k !== "order");
}
