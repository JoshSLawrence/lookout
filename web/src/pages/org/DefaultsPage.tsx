import { useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { useLocation } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import {
  ValidationFailedError,
  type EntraTenant,
  type OrganizationDefaults,
  type OrphanHandling,
} from "../../api/client";
import {
  entraTenantsQuery,
  orgDefaultsQuery,
  orgTimeZoneQuery,
  orphanHandlingQuery,
  rotationOverridesQuery,
  setOrgDefaults,
  setOrgTimeZone,
  setOrphanHandling,
} from "../../api/queries";
import { timeZoneOptions } from "../../timeZones";
import { LockClears, PolicyCapMessage, TeamsSetTheirOwn } from "../../components/DefaultsLists";
import { RotationSchedule, type SchedulePoint } from "../../components/RotationSchedule";
import {
  Card,
  ChangedMark,
  DaysSetting,
  ErrorAlert,
  Input,
  NotSavedText,
  PageHeader,
  Select,
  Setting,
  SettingsForm,
  Skeleton,
  daysBox,
  numberRow,
  pageWidth,
  useSettingsForm,
} from "../../components/ui";
import {
  ALLOWED_LIFETIMES_FIELD,
  LIFETIMES,
  MAX_OFFSET_DAYS,
  POLICY_CAP_RULES,
  UNMANAGED_OFFSETS_FIELD,
  policyCaps,
  sameLifetime,
  validateDefaults,
  type LifetimeDays,
  type PolicyCap,
  type TenantPolicy,
} from "../../rotationPolicy";
import { AdminGate } from "./AdminGate";
import { useOrg } from "../../useOrg";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The Organization defaults and their locks, the Organization's time zone
 * and its Orphan handling, for Organization admins. Anyone else is told so.
 */
export function DefaultsPage() {
  const orgSlug = useOrgSlug();
  return (
    <AdminGate
      title="Organization defaults"
      notice={(org) => (
        <p>
          Only Organization admins can see and change {org.name}’s defaults here. Ask an
          Organization admin to change one. An app registration’s page shows what each of its
          Rotation bindings uses.
        </p>
      )}
    >
      <Defaults orgSlug={orgSlug} />
    </AdminGate>
  );
}

/** The defaults: one form, with one save bar. */
function Defaults({ orgSlug }: { orgSlug: string }) {
  const defaults = useQuery(orgDefaultsQuery(orgSlug));
  const timeZone = useQuery(orgTimeZoneQuery(orgSlug));
  const orphanHandling = useQuery(orphanHandlingQuery(orgSlug));
  // For checking the Lifetimes as people type. If they don't load, the API
  // still checks them on save.
  const tenants = useQuery(entraTenantsQuery(orgSlug));

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Organization defaults"
        description="These apply to every Rotation binding that doesn’t set its own, where its Team doesn’t either. Lock one and every Rotation binding uses it. The Lifetime, and the Lifetimes a Rotation binding may choose, must meet the passwordLifetime policy of each of the Organization’s Entra tenants, where Lookout knows it."
      />
      {defaults.isPending && <FormSkeleton />}
      <ErrorAlert error={defaults.error} />
      {defaults.data && (
        <DefaultsForm
          key={orgSlug}
          orgSlug={orgSlug}
          saved={defaults.data}
          timeZone={timeZone}
          orphanHandling={orphanHandling}
          policies={policiesOf(tenants.data ?? [])}
        />
      )}
    </main>
  );
}

function FormSkeleton() {
  return (
    <div className="max-w-3xl rounded-lg border border-border bg-surface p-[18px] shadow-sm">
      <span className="sr-only">Loading the Organization defaults…</span>
      <Skeleton className="h-5 w-1/4" />
      {[0, 1, 2].map((i) => (
        <div key={i} className="mt-5">
          <Skeleton className="h-3 w-1/5" />
          <Skeleton className="mt-2 h-[34px] w-40" />
        </div>
      ))}
    </div>
  );
}

/** The passwordLifetime policies Lookout knows of the Entra tenants. */
function policiesOf(tenants: EntraTenant[]): TenantPolicy[] {
  return tenants.flatMap(({ displayName, passwordLifetime: p }) =>
    p.status === "set" && p.days !== null
      ? [{ entraTenant: displayName, maxPasswordLifetimeDays: p.days }]
      : [],
  );
}

/** What the person has typed. Numbers stay text until they're checked. */
type Draft = {
  lifetimeDays: LifetimeDays;
  lifetimeLocked: boolean;
  allowedDays: LifetimeDays[];
  threshold: string;
  thresholdLocked: boolean;
  headsUp: string;
  headsUpLocked: boolean;
  deletionWarning: string;
  deletionWarningLocked: boolean;
  /** A box for each Expiry warning: an empty one is none. */
  offsets: string[];
  syncInterval: string;
  listSyncInterval: string;
};

/** The fewest boxes for Expiry warnings. More were saved: a box for each. */
const EXPIRY_WARNING_BOXES = 3;

function draftOf(d: OrganizationDefaults): Draft {
  const offsets = d.unmanagedExpiryWarningOffsets.days.map(String);
  while (offsets.length < EXPIRY_WARNING_BOXES) offsets.push("");
  return {
    lifetimeDays: d.lifetime.days,
    lifetimeLocked: d.lifetime.locked,
    allowedDays: d.lifetime.allowedDays,
    threshold: String(d.rotationThreshold.days),
    thresholdLocked: d.rotationThreshold.locked,
    headsUp: String(d.headsUpOffset.days),
    headsUpLocked: d.headsUpOffset.locked,
    deletionWarning: String(d.deletionWarningOffset.days),
    deletionWarningLocked: d.deletionWarningOffset.locked,
    offsets,
    syncInterval: String(d.syncIntervalSeconds),
    listSyncInterval: String(d.listSyncIntervalSeconds),
  };
}

/** The sync interval's bounds, in seconds, as the API enforces them. */
const MIN_SYNC_INTERVAL_SECONDS = 30;
const MAX_SYNC_INTERVAL_SECONDS = 3600;
const SYNC_INTERVAL_FIELD = "syncIntervalSeconds";
const syncIntervalRange = `Enter a whole number of seconds from ${String(MIN_SYNC_INTERVAL_SECONDS)} to ${String(MAX_SYNC_INTERVAL_SECONDS)}.`;

/**
 * The list sync interval's bounds, in seconds, as the API enforces them: 5
 * minutes to an hour, whatever the sync interval.
 */
const MIN_LIST_SYNC_INTERVAL_SECONDS = 300;
const MAX_LIST_SYNC_INTERVAL_SECONDS = 3600;
const LIST_SYNC_INTERVAL_FIELD = "listSyncIntervalSeconds";
const listSyncIntervalRange = `Enter a whole number of seconds from ${String(MIN_LIST_SYNC_INTERVAL_SECONDS)} to ${String(MAX_LIST_SYNC_INTERVAL_SECONDS)} (5 minutes to an hour).`;

const wholeNumber = /^\d{1,6}$/;

/** Whether two numbers typed as text are the same number, such as "030" and "30". */
function sameNumber(a: string, b: string): boolean {
  const [x, y] = [a.trim(), b.trim()];
  return wholeNumber.test(x) && wholeNumber.test(y) && Number(x) === Number(y);
}

/** What's typed in the boxes that aren't empty. */
function filled(boxes: readonly string[]): string[] {
  return boxes.map((s) => s.trim()).filter((s) => s !== "");
}

/** Whether two rows of boxes have the same numbers, whichever of them are empty. */
function sameNumbers(a: readonly string[], b: readonly string[]): boolean {
  const [xs, ys] = [filled(a), filled(b)];
  return xs.length === ys.length && xs.every((x, i) => sameNumber(x, ys[i] ?? ""));
}

const notANumber = "Enter a whole number of days.";

/**
 * Turns a draft into Organization defaults, or into a message per field
 * that isn't a number yet.
 */
function parse(d: Draft): { defaults?: OrganizationDefaults; errors: Record<string, string[]> } {
  const errors: Record<string, string[]> = {};
  const days = (field: string, text: string) => {
    if (wholeNumber.test(text.trim())) return Number(text.trim());
    errors[field] = [notANumber];
    return 0;
  };
  const threshold = days("rotationThreshold.days", d.threshold);
  const headsUp = days("headsUpOffset.days", d.headsUp);
  const deletionWarning = days("deletionWarningOffset.days", d.deletionWarning);
  const offsets = filled(d.offsets);
  const syncInterval = d.syncInterval.trim();
  if (!wholeNumber.test(syncInterval)) errors[SYNC_INTERVAL_FIELD] = [syncIntervalRange];
  const listSyncInterval = d.listSyncInterval.trim();
  if (!wholeNumber.test(listSyncInterval)) {
    errors[LIST_SYNC_INTERVAL_FIELD] = [listSyncIntervalRange];
  }
  if (!offsets.every((s) => wholeNumber.test(s))) {
    errors[UNMANAGED_OFFSETS_FIELD] = [
      "Enter a whole number of days in each box, or leave it empty.",
    ];
  }
  if (Object.keys(errors).length > 0) return { errors };
  return {
    errors,
    defaults: {
      lifetime: { days: d.lifetimeDays, locked: d.lifetimeLocked, allowedDays: d.allowedDays },
      rotationThreshold: { days: threshold, locked: d.thresholdLocked },
      headsUpOffset: { days: headsUp, locked: d.headsUpLocked },
      deletionWarningOffset: { days: deletionWarning, locked: d.deletionWarningLocked },
      unmanagedExpiryWarningOffsets: { days: offsets.map(Number) },
      syncIntervalSeconds: Number(syncInterval),
      listSyncIntervalSeconds: Number(listSyncInterval),
    },
  };
}

/** The settings the form saves, as they're shown: what's saved, with the changes over it. */
type Values = Draft & {
  /** The Organization's time zone, saved with the defaults. Unset until it loads. */
  timeZone: string | undefined;
  /** The Organization's Orphan handling, saved with the defaults too. */
  orphanHandling: OrphanHandling | undefined;
};

const DEFAULTS_KEYS = [
  "lifetimeDays",
  "lifetimeLocked",
  "allowedDays",
  "threshold",
  "thresholdLocked",
  "headsUp",
  "headsUpLocked",
  "deletionWarning",
  "deletionWarningLocked",
  "offsets",
  "syncInterval",
  "listSyncInterval",
] as const satisfies readonly (keyof Draft)[];

/**
 * The same rules the API applies, checked as people type: the defaults
 * the values make, if they make some, the reasons each setting can't be
 * saved, by the API's field, and the warnings that don't block saving.
 * The Entra tenants' passwordLifetime limits are said once for each limit,
 * not once for each tenant (policyCaps), and caps has each, by its message.
 */
function check(values: Values, saved: OrganizationDefaults, policies: TenantPolicy[]) {
  const { defaults, errors } = parse(values);
  // Saved Lifetimes that an Entra tenant's policy has since tightened below
  // don't block saving: the API checks the policies only when the Lifetime
  // changes, and holds each Rotation binding to its own Entra tenant's.
  const lifetimeWarnings: PolicyCap[] = [];
  const caps = new Map<string, PolicyCap>();
  // What validateDefaults, as the API, says of each Entra tenant's limit,
  // which the page says once for all of them instead.
  const perTenant = new Set<string>();
  if (defaults) {
    const lifetimeUnchanged = sameLifetime(defaults.lifetime, saved.lifetime);
    for (const v of validateDefaults(defaults, policies)) {
      // One for each Entra tenant: said for each limit, below.
      if (POLICY_CAP_RULES.includes(v.rule)) {
        perTenant.add(v.message);
        continue;
      }
      (errors[v.field] ??= []).push(v.message);
    }
    for (const cap of policyCaps(defaults, policies)) {
      if (lifetimeUnchanged) {
        lifetimeWarnings.push(cap);
      } else {
        caps.set(cap.message, cap);
        (errors[cap.field] ??= []).push(cap.message);
      }
    }
    const seconds = defaults.syncIntervalSeconds;
    if (seconds < MIN_SYNC_INTERVAL_SECONDS || seconds > MAX_SYNC_INTERVAL_SECONDS) {
      errors[SYNC_INTERVAL_FIELD] = [syncIntervalRange];
    }
    const listSeconds = defaults.listSyncIntervalSeconds;
    if (
      listSeconds < MIN_LIST_SYNC_INTERVAL_SECONDS ||
      listSeconds > MAX_LIST_SYNC_INTERVAL_SECONDS
    ) {
      errors[LIST_SYNC_INTERVAL_FIELD] = [listSyncIntervalRange];
    }
  }
  return { defaults, errors, lifetimeWarnings, caps, perTenant };
}

function DefaultsForm({
  orgSlug,
  saved,
  timeZone,
  orphanHandling,
  policies,
}: {
  orgSlug: string;
  saved: OrganizationDefaults;
  /** The Organization's time zone, saved with the defaults. */
  timeZone: UseQueryResult<string>;
  /** The Organization's Orphan handling, saved with the defaults too. */
  orphanHandling: UseQueryResult<OrphanHandling>;
  policies: TenantPolicy[];
}) {
  // A link to one of its cards, such as the Notifications page's to the
  // Rotation schedule, has to wait for the form to load to find it.
  const { hash } = useLocation();
  useEffect(() => {
    if (hash) document.getElementById(hash)?.scrollIntoView({ block: "start" });
  }, [hash]);
  const queryClient = useQueryClient();
  // What locking a default would clear, which only Organization admins may
  // read. If they don't load, the page can't say, but saving still works.
  const org = useOrg();
  const overrides = useQuery({
    ...rotationOverridesQuery(orgSlug),
    enabled: org.role === "admin",
  });

  // The defaults, the time zone and the Orphan handling save separately, so
  // any can fail alone. A part that saved is saved; the others stay changed.
  const form = useSettingsForm<Values>({
    saved: { ...draftOf(saved), timeZone: timeZone.data, orphanHandling: orphanHandling.data },
    parts: [
      {
        name: "defaults",
        keys: DEFAULTS_KEYS,
        queryKey: orgDefaultsQuery(orgSlug).queryKey,
        save: (values) => {
          const { defaults } = parse(values);
          if (!defaults) throw new Error("Fix the settings marked, then save again.");
          return setOrgDefaults(orgSlug, defaults);
        },
      },
      {
        name: "time zone",
        keys: ["timeZone"],
        queryKey: orgTimeZoneQuery(orgSlug).queryKey,
        save: ({ timeZone: tz }) =>
          tz === undefined ? Promise.resolve(undefined) : setOrgTimeZone(orgSlug, tz),
      },
      {
        name: "Orphan handling",
        keys: ["orphanHandling"],
        queryKey: orphanHandlingQuery(orgSlug).queryKey,
        save: ({ orphanHandling: h }) =>
          h === undefined ? Promise.resolve(undefined) : setOrphanHandling(orgSlug, h),
      },
    ],
    invalid: (values) => Object.keys(check(values, saved, policies).errors).length > 0,
    // What's typed as text is compared as the numbers it is.
    sameValue: {
      threshold: sameNumber,
      headsUp: sameNumber,
      deletionWarning: sameNumber,
      syncInterval: sameNumber,
      listSyncInterval: sameNumber,
      offsets: sameNumbers,
    },
    refusal: (error) =>
      error instanceof ValidationFailedError ? error.violations.map((v) => v.message) : null,
    // Once, after the last request: a Lock cleared the overrides of it, and
    // Team digests' next send times move with the time zone.
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: rotationOverridesQuery(orgSlug).queryKey }),
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] }),
      ]),
  });
  const draft = form.values;
  const changed = form.isChanged;

  const { errors, lifetimeWarnings, caps, perTenant } = check(draft, saved, policies);
  /** An error, with any count of Entra tenants in it that opens their names. */
  const rich = (message: string) => {
    const cap = caps.get(message);
    return cap ? <PolicyCapMessage cap={cap} /> : message;
  };
  // The API has the last word, in case it knows a rule this page doesn't.
  const refused = form.errorOf("defaults");
  if (refused instanceof ValidationFailedError) {
    for (const v of refused.violations) {
      // The API says a policy's limit once for each Entra tenant; the page
      // already says it once for all of those it knows. Another tenant's,
      // which it doesn't know yet, stays.
      if (perTenant.has(v.message)) continue;
      const list = (errors[v.field] ??= []);
      if (!list.includes(v.message)) list.push(v.message);
    }
  }
  // While a number is being typed, the schedule's line keeps its scale.
  const [typing, setTyping] = useState(false);
  const typeDays = (key: "headsUp" | "threshold" | "deletionWarning", days: string) => {
    setTyping(true);
    form.set(key, days);
  };
  /** A value's point on the schedule's line, from what's typed in its row. */
  const point = (text: string, locked: boolean, field: string): SchedulePoint => ({
    days: wholeNumber.test(text.trim()) ? Number(text.trim()) : null,
    locked,
    invalid: errors[field] !== undefined,
  });
  // Locking a default clears every override of it, so say which before
  // they're gone.
  const locking = new Set<string>();
  if (draft.lifetimeLocked && !saved.lifetime.locked) locking.add("lifetimeDays");
  if (draft.thresholdLocked && !saved.rotationThreshold.locked)
    locking.add("rotationThresholdDays");
  if (draft.headsUpLocked && !saved.headsUpOffset.locked) locking.add("headsUpOffsetDays");
  if (draft.deletionWarningLocked && !saved.deletionWarningOffset.locked) {
    locking.add("deletionWarningOffsetDays");
  }
  const clearing = (overrides.data?.overrides ?? []).filter((o) => locking.has(o.field));
  const clearingTeams = (overrides.data?.teamDefaults ?? []).filter((t) => locking.has(t.field));
  // Each unlocked default names the Teams that set their own value of it,
  // beside its value as saved.
  const savedDays: Record<string, number> = {
    lifetimeDays: saved.lifetime.days,
    rotationThresholdDays: saved.rotationThreshold.days,
    headsUpOffsetDays: saved.headsUpOffset.days,
    deletionWarningOffsetDays: saved.deletionWarningOffset.days,
  };
  const teamsOwn = (field: string, locked: boolean) =>
    !locked && (
      <TeamsSetTheirOwn
        orgSlug={orgSlug}
        field={field}
        defaultDays={savedDays[field] ?? 0}
        teams={(overrides.data?.teamDefaults ?? []).filter((t) => t.field === field)}
      />
    );

  return (
    <SettingsForm form={form} label="Organization defaults" className="max-w-3xl">
      <div className="flex flex-col gap-4">
        {/* The Notifications page links here, for Organization admins. */}
        <div
          id="notification-timing"
          className="scroll-mt-16"
          onBlur={() => {
            setTyping(false);
          }}
        >
          <Card
            title="Rotation schedule"
            description="The life of one managed client secret, from the day it’s created to the day it’s deleted."
            bodyClassName="@container/settings"
          >
            <RotationSchedule
              lifetime={{
                days: draft.lifetimeDays,
                locked: draft.lifetimeLocked,
                invalid: errors["lifetime.days"] !== undefined,
              }}
              headsUp={point(draft.headsUp, draft.headsUpLocked, "headsUpOffset.days")}
              rotation={point(draft.threshold, draft.thresholdLocked, "rotationThreshold.days")}
              deletionWarning={point(
                draft.deletionWarning,
                draft.deletionWarningLocked,
                "deletionWarningOffset.days",
              )}
              // A save from the keyboard finishes a number too, with focus still in its box.
              typing={typing && !form.saving}
            />
            <Setting
              label="Lifetime"
              help="How long a new client secret stays valid, from the day it’s created."
              changed={changed("lifetimeDays")}
              errors={[
                ...(errors["lifetime.days"] ?? []),
                ...(errors[ALLOWED_LIFETIMES_FIELD] ?? []),
              ].map(rich)}
              warnings={lifetimeWarnings.map((cap) => (
                <PolicyCapMessage
                  key={cap.message}
                  cap={cap}
                  after={`Until then, Rotation bindings in ${cap.entraTenants.length === 1 ? "that Entra tenant" : "those Entra tenants"} can’t use the longer Lifetimes.`}
                />
              ))}
              lock={{
                locked: draft.lifetimeLocked,
                label: "Lock the Lifetime",
                changed: changed("lifetimeLocked"),
                onChange: (lifetimeLocked) => {
                  form.set("lifetimeLocked", lifetimeLocked);
                },
              }}
              input={(props) => (
                <Select
                  {...props}
                  className="max-w-40"
                  value={draft.lifetimeDays}
                  onChange={(e) => {
                    form.set("lifetimeDays", Number(e.target.value) as LifetimeDays);
                  }}
                >
                  {LIFETIMES.map((days) => (
                    <option key={days} value={days}>
                      {days} days
                    </option>
                  ))}
                </Select>
              )}
            >
              {teamsOwn("lifetimeDays", draft.lifetimeLocked)}
              <fieldset className="mt-2 rounded-md bg-surface-2 px-3 py-2.5">
                <legend className="float-left w-full text-xs font-medium text-fg-2">
                  <ChangedMark changed={changed("allowedDays")} />
                  Lifetimes a Rotation binding may choose
                  <NotSavedText changed={changed("allowedDays")} />
                </legend>
                <p className="clear-left pt-0.5 text-xs text-fg-3">
                  {draft.lifetimeLocked
                    ? "Ignored while the Lifetime is Locked: every Rotation binding uses the default."
                    : "Include the default. Lock the Lifetime instead to allow only the default."}
                </p>
                <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1.5">
                  {LIFETIMES.map((days) => (
                    <label
                      key={days}
                      className="flex cursor-pointer items-center gap-1.5 text-[13.5px] text-fg"
                    >
                      <input
                        type="checkbox"
                        className="size-4 cursor-pointer accent-accent"
                        checked={draft.allowedDays.includes(days)}
                        onChange={(e) => {
                          form.set(
                            "allowedDays",
                            e.target.checked
                              ? [...draft.allowedDays, days].sort((a, b) => a - b)
                              : draft.allowedDays.filter((x) => x !== days),
                          );
                        }}
                      />
                      {days} days
                    </label>
                  ))}
                </div>
              </fieldset>
            </Setting>
            <DaysSetting
              label="Heads-up email"
              unit="days before expiry"
              help="Tells the Team that a rotation is coming."
              value={draft.headsUp}
              changed={changed("headsUp")}
              errors={errors["headsUpOffset.days"]}
              onChange={(days) => {
                typeDays("headsUp", days);
              }}
              lock={{
                locked: draft.headsUpLocked,
                label: "Lock the Heads-up email",
                changed: changed("headsUpLocked"),
                onChange: (locked) => {
                  form.set("headsUpLocked", locked);
                },
              }}
            >
              {teamsOwn("headsUpOffsetDays", draft.headsUpLocked)}
            </DaysSetting>
            <DaysSetting
              label="Rotation"
              unit="days before expiry"
              help="Lookout creates a new client secret and writes it to Key Vault. The one it replaces is now superseded, and keeps working until it expires."
              value={draft.threshold}
              changed={changed("threshold")}
              errors={errors["rotationThreshold.days"]}
              onChange={(days) => {
                typeDays("threshold", days);
              }}
              lock={{
                locked: draft.thresholdLocked,
                label: "Lock the rotation",
                changed: changed("thresholdLocked"),
                onChange: (locked) => {
                  form.set("thresholdLocked", locked);
                },
              }}
            >
              {teamsOwn("rotationThresholdDays", draft.thresholdLocked)}
            </DaysSetting>
            <DaysSetting
              label="Deletion warning email"
              unit="days before expiry"
              help="Says the superseded client secret is about to expire and be deleted."
              value={draft.deletionWarning}
              changed={changed("deletionWarning")}
              errors={errors["deletionWarningOffset.days"]}
              onChange={(days) => {
                typeDays("deletionWarning", days);
              }}
              lock={{
                locked: draft.deletionWarningLocked,
                label: "Lock the Deletion warning email",
                changed: changed("deletionWarningLocked"),
                onChange: (locked) => {
                  form.set("deletionWarningLocked", locked);
                },
              }}
            >
              {teamsOwn("deletionWarningOffsetDays", draft.deletionWarningLocked)}
            </DaysSetting>
          </Card>
        </div>

        <Card
          title="Unmanaged client secrets"
          description="Client secrets Lookout doesn’t rotate. It only emails before they expire. These apply to the whole Organization."
          bodyClassName="@container/settings"
        >
          <ExpiryWarningsSetting
            values={draft.offsets}
            changed={changed("offsets")}
            errors={errors[UNMANAGED_OFFSETS_FIELD]}
            onChange={(offsets) => {
              form.set("offsets", offsets);
            }}
          />
        </Card>

        <Card title="Sync and schedule" description="These apply to the whole Organization.">
          <DaysSetting
            label="Sync interval (seconds)"
            help={`How often Lookout checks each Entra tenant that has delta queries for changes: ${String(MIN_SYNC_INTERVAL_SECONDS)} to ${String(MAX_SYNC_INTERVAL_SECONDS)} seconds. A tenant without them follows the list sync interval. A full sync still runs nightly. It applies to the whole Organization, so it has no lock.`}
            value={draft.syncInterval}
            changed={changed("syncInterval")}
            errors={errors[SYNC_INTERVAL_FIELD]}
            onChange={(syncInterval) => {
              form.set("syncInterval", syncInterval);
            }}
          />
          <DaysSetting
            label="List sync interval (seconds)"
            help={`How often Lookout reads every app registration of an Entra tenant that has no delta queries: ${String(MIN_LIST_SYNC_INTERVAL_SECONDS)} to ${String(MAX_LIST_SYNC_INTERVAL_SECONDS)} seconds (5 minutes to an hour). It’s apart from the sync interval, which doesn’t limit it.`}
            value={draft.listSyncInterval}
            changed={changed("listSyncInterval")}
            errors={errors[LIST_SYNC_INTERVAL_FIELD]}
            onChange={(listSyncInterval) => {
              form.set("listSyncInterval", listSyncInterval);
            }}
          />
          <TimeZoneSetting
            query={timeZone}
            value={draft.timeZone}
            changed={changed("timeZone")}
            error={form.errorOf("time zone")}
            onChange={(tz) => {
              form.set("timeZone", tz);
            }}
          />
        </Card>

        <Card
          title="Orphaned client secrets"
          description="Client secrets Lookout created but no longer has the value of, such as when Microsoft Graph’s answer was lost, so no Key Vault secret or Lookout connection holds them."
        >
          <OrphanHandlingSetting
            query={orphanHandling}
            value={draft.orphanHandling}
            changed={changed("orphanHandling")}
            error={form.errorOf("Orphan handling")}
            onChange={(h) => {
              form.set("orphanHandling", h);
            }}
          />
        </Card>
      </div>

      <LockClears orgSlug={orgSlug} teamDefaults={clearingTeams} overrides={clearing} />
    </SettingsForm>
  );
}

/**
 * When Lookout emails before an unmanaged client secret expires: a number
 * box for each Expiry warning, three unless more were saved.
 */
function ExpiryWarningsSetting({
  values,
  changed,
  errors,
  onChange,
}: {
  values: string[];
  changed: boolean;
  errors: string[] | undefined;
  onChange: (values: string[]) => void;
}) {
  const notNumber = (text: string) => text.trim() !== "" && !wholeNumber.test(text.trim());
  /**
   * Whether a box is one of those the errors are about: while one isn't a
   * number, that's all they say.
   */
  const wrong = (text: string, i: number) => {
    if (errors === undefined || text.trim() === "") return false;
    if (values.some(notNumber)) return notNumber(text);
    const days = Number(text);
    return (
      days < 1 ||
      days > MAX_OFFSET_DAYS ||
      values.slice(0, i).some((before) => sameNumber(before, text))
    );
  };
  return (
    <Setting
      label="Expiry warning emails"
      group
      help="One email for each, such as 30, 14 and 7 days before the client secret expires. Leave a box empty to send fewer."
      changed={changed}
      errors={errors}
      input={({ id, "aria-labelledby": labelledBy, "aria-describedby": describedBy }) => (
        <div role="group" aria-labelledby={labelledBy} className={numberRow}>
          {values.map((text, i) => (
            <Input
              // Each box is its place in the row.
              key={i}
              id={`${id}-${String(i)}`}
              aria-label={`Expiry warning email ${String(i + 1)}`}
              aria-describedby={`${id}-unit ${describedBy}`}
              aria-invalid={wrong(text, i)}
              type="text"
              inputMode="numeric"
              value={text}
              onChange={(e) => {
                onChange(values.map((was, j) => (j === i ? e.target.value : was)));
              }}
              className={daysBox}
            />
          ))}
          <span id={`${id}-unit`} className="text-sm text-fg-2">
            days before expiry
          </span>
        </div>
      )}
    />
  );
}

/**
 * The Organization's time zone, which Team digests are scheduled in. It
 * saves with the defaults, from the form's one save bar.
 */
function TimeZoneSetting({
  query,
  value,
  changed,
  error,
  onChange,
}: {
  query: UseQueryResult<string>;
  value: string | undefined;
  changed: boolean;
  error: Error | null;
  onChange: (tz: string) => void;
}) {
  return (
    <Setting
      label="Organization time zone"
      changed={changed}
      help="Team digests go out at their time of day in this time zone. Each member chooses their own for their Organization digest."
      errors={error ? [error.message] : query.error ? [query.error.message] : []}
      input={(props) =>
        value === undefined ? (
          query.isPending && <Skeleton className="h-[34px] w-64 max-w-full" />
        ) : (
          <Select
            {...props}
            className="max-w-64"
            value={value}
            onChange={(e) => {
              onChange(e.target.value);
            }}
          >
            {timeZoneOptions(value).map((tz) => (
              <option key={tz} value={tz}>
                {tz}
              </option>
            ))}
          </Select>
        )
      }
    />
  );
}

const orphanHandlingLabels: Record<OrphanHandling, string> = {
  delete: "Delete",
  report_only: "Report only",
};

/**
 * The Organization's Orphan handling: what Lookout does with an orphaned
 * client secret it finds, in a rotation, a self-rotation or a cleanup run.
 * It saves with the defaults.
 */
function OrphanHandlingSetting({
  query,
  value,
  changed,
  error,
  onChange,
}: {
  query: UseQueryResult<OrphanHandling>;
  value: OrphanHandling | undefined;
  changed: boolean;
  error: Error | null;
  onChange: (h: OrphanHandling) => void;
}) {
  return (
    <Setting
      label="Orphan handling"
      changed={changed}
      help={
        value === "report_only"
          ? "Report only leaves each orphaned client secret in Entra, marks it Orphaned, and emails its app registration’s Recipients about it once (Organization admins, for a connection’s). Digests list it. It applies to the whole Organization, so Teams can’t override it."
          : "Delete removes each orphaned client secret from Entra, by the next cleanup run, records it in the audit log and lists it in the next digests, emailing no one at the time. It applies to the whole Organization, so Teams can’t override it."
      }
      errors={error ? [error.message] : query.error ? [query.error.message] : []}
      input={(props) =>
        value === undefined ? (
          query.isPending && <Skeleton className="h-[34px] w-40 max-w-full" />
        ) : (
          <Select
            {...props}
            className="max-w-40"
            value={value}
            onChange={(e) => {
              onChange(e.target.value as OrphanHandling);
            }}
          >
            {(Object.keys(orphanHandlingLabels) as OrphanHandling[]).map((h) => (
              <option key={h} value={h}>
                {orphanHandlingLabels[h]}
              </option>
            ))}
          </Select>
        )
      }
    />
  );
}
