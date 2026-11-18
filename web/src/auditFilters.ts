import type { AuditQuery } from "./api/client";

/**
 * The audit log's filters, as they live in the URL so a filtered log can be
 * shared. from and to are days, YYYY-MM-DD in the browser's time zone, both
 * included, which the date pickers set. since and until are exact moments,
 * ISO 8601 timestamps, since included and until not, which links set, such
 * as a digest's to its period, whatever the reader's time zone: since wins
 * over from, and until over to. The rest are named as the API names them.
 * An action and an action group don't combine: the action wins.
 */
export interface AuditFilters {
  from?: string;
  to?: string;
  since?: string;
  until?: string;
  /** An Account's ID, or system. */
  actor?: string;
  group?: string;
  action?: string;
  teamId?: string;
  appRegistrationId?: string;
  entraTenantId?: string;
}

const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const dayPattern = /^(\d{4})-(\d{2})-(\d{2})$/;
const groupPattern = /^[a-z_]{1,64}$/;
const actionPattern = /^[a-z_.]{1,128}$/;

function asUUID(v: unknown): string | undefined {
  return typeof v === "string" && uuidPattern.test(v) ? v.toLowerCase() : undefined;
}

/** The start of a YYYY-MM-DD day in the browser's time zone, or undefined. */
function startOfDay(day: string): Date | undefined {
  const m = dayPattern.exec(day);
  if (!m) return undefined;
  const [y, mo, d] = [Number(m[1]), Number(m[2]), Number(m[3])];
  const date = new Date(y, mo - 1, d);
  // Rejects days that roll over, such as 2026-02-31.
  return date.getFullYear() === y && date.getMonth() === mo - 1 && date.getDate() === d
    ? date
    : undefined;
}

function asDay(v: unknown): string | undefined {
  return typeof v === "string" && startOfDay(v) ? v : undefined;
}

const momentPattern = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2}(\.\d{1,9})?)?(Z|[+-]\d{2}:\d{2})$/;

/** An ISO 8601 timestamp with its offset, as an exact UTC one, or undefined. */
function asMoment(v: unknown): string | undefined {
  if (typeof v !== "string" || !momentPattern.test(v)) return undefined;
  const ms = Date.parse(v);
  return Number.isNaN(ms) ? undefined : new Date(ms).toISOString();
}

/**
 * Keeps only the audit filters in a URL's search that the API would
 * accept, and drops the rest, so a mistyped link shows the whole log
 * rather than an error.
 */
export function validateAuditSearch(search: Record<string, unknown>): AuditFilters {
  const out: AuditFilters = {};
  const from = asDay(search.from);
  if (from) out.from = from;
  const to = asDay(search.to);
  if (to) out.to = to;
  const since = asMoment(search.since);
  if (since) out.since = since;
  const until = asMoment(search.until);
  if (until) out.until = until;
  if (search.actor === "system") out.actor = "system";
  else {
    const actor = asUUID(search.actor);
    if (actor) out.actor = actor;
  }
  if (typeof search.action === "string" && actionPattern.test(search.action)) {
    out.action = search.action;
  } else if (typeof search.group === "string" && groupPattern.test(search.group)) {
    out.group = search.group;
  }
  for (const key of ["teamId", "appRegistrationId", "entraTenantId"] as const) {
    const id = asUUID(search[key]);
    if (id) out[key] = id;
  }
  return out;
}

/** Whether any filter is set. */
export function isFiltered(f: AuditFilters): boolean {
  return Object.values(f).some((v) => v !== undefined);
}

/** Why the date range can't be asked for, if it can't. */
export function auditRangeError(f: AuditFilters): string | null {
  // The bounds the API is asked for, however they were set: a link's exact
  // moments, the date pickers' days, or one of each.
  const q = toAuditQuery(f);
  if (!q.from || !q.to || q.to > q.from) return null;
  return f.since || f.until
    ? "The period ends before it starts. Clear it, or choose dates."
    : "Choose a To date on or after the From date.";
}

/**
 * The first day the To picker may offer: the From date, or the day, in
 * the browser's time zone, that a link's since falls on.
 */
export function earliestToDay(f: AuditFilters): string | undefined {
  if (f.from) return f.from;
  if (!f.since) return undefined;
  const d = new Date(f.since);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${String(d.getFullYear())}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/**
 * The filters as GET .../audit takes them: from as the start of its day,
 * and to as the start of the day after, since the API's to is exclusive.
 */
export function toAuditQuery(f: AuditFilters): AuditQuery {
  const q: AuditQuery = {};
  const from = f.from ? startOfDay(f.from) : undefined;
  if (f.since) q.from = f.since;
  else if (from) q.from = from.toISOString();
  const to = f.to ? startOfDay(f.to) : undefined;
  if (f.until) q.to = f.until;
  else if (to) {
    to.setDate(to.getDate() + 1);
    q.to = to.toISOString();
  }
  if (f.actor) q.actor = f.actor;
  if (f.action) q.action = f.action;
  else if (f.group) q.group = f.group;
  if (f.teamId) q.teamId = f.teamId;
  if (f.appRegistrationId) q.appRegistrationId = f.appRegistrationId;
  if (f.entraTenantId) q.entraTenantId = f.entraTenantId;
  return q;
}
