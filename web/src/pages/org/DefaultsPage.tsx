import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { useLocation } from "@tanstack/react-router";
import { useEffect, useId, useState, type ReactNode } from "react";

import {
  ValidationFailedError,
  type EntraTenant,
  type OrganizationDefaults,
  type OrphanHandling,
} from "../../api/client";
import {
  entraTenantsQuery,
  orgDefaultsQuery,
  orgQuery,
  orgTimeZoneQuery,
  orphanHandlingQuery,
  rotationOverridesQuery,
  setOrgDefaults,
  setOrgTimeZone,
  setOrphanHandling,
} from "../../api/queries";
import { describeOverride, plural } from "../../labels";
import { timeZoneOptions } from "../../timeZones";
import {
  Button,
  Callout,
  Card,
  ErrorAlert,
  Input,
  Loading,
  PageHeader,
  Select,
  Skeleton,
  pageWidth,
} from "../../components/ui";
import {
  ALLOWED_LIFETIMES_FIELD,
  LIFETIMES,
  POLICY_CAP_RULES,
  sameLifetime,
  validateDefaults,
  type LifetimeDays,
  type TenantPolicy,
} from "../../rotationPolicy";
import { AdminsOnly } from "./MembersPage";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The Organization defaults and their locks, the Organization's time zone
 * and its Orphan handling, for Organization admins. Anyone else is told so.
 */
export function DefaultsPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  // Nothing for admins only until the role is known.
  if (!org.data) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title="Organization defaults" />
        <ErrorAlert error={org.error} />
        {!org.isError && <Loading />}
      </main>
    );
  }
  if (org.data.role !== "admin") {
    return (
      <AdminsOnly title="Organization defaults">
        <p>
          Only Organization admins can see and change {org.data.name}’s defaults here. Ask an
          Organization admin to change one. An app registration’s page shows what each of its
          Rotation bindings uses.
        </p>
      </AdminsOnly>
    );
  }
  return <Defaults orgSlug={orgSlug} />;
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
        description="These apply to every Rotation binding that doesn’t set its own. Lock one and every Rotation binding uses it. The Lifetime, and the Lifetimes a Rotation binding may choose, must meet the passwordLifetime policy of each of the Organization’s Entra tenants, where Lookout knows it."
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
interface Draft {
  lifetimeDays: LifetimeDays;
  lifetimeLocked: boolean;
  allowedDays: LifetimeDays[];
  threshold: string;
  thresholdLocked: boolean;
  headsUp: string;
  headsUpLocked: boolean;
  deletionWarning: string;
  deletionWarningLocked: boolean;
  offsets: string;
  syncInterval: string;
  listSyncInterval: string;
}

function draftOf(d: OrganizationDefaults): Draft {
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
    offsets: d.unmanagedExpiryWarningOffsets.days.join(", "),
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
  const parts = d.offsets
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter((s) => s !== "");
  const syncInterval = d.syncInterval.trim();
  if (!wholeNumber.test(syncInterval)) errors[SYNC_INTERVAL_FIELD] = [syncIntervalRange];
  const listSyncInterval = d.listSyncInterval.trim();
  if (!wholeNumber.test(listSyncInterval)) {
    errors[LIST_SYNC_INTERVAL_FIELD] = [listSyncIntervalRange];
  }
  if (!parts.every((p) => wholeNumber.test(p))) {
    errors["unmanagedExpiryWarningOffsets.days"] = [
      "Enter whole numbers of days, separated by commas, such as 30, 14, 7. Leave it empty for no Expiry warnings.",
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
      unmanagedExpiryWarningOffsets: { days: parts.map(Number) },
      syncIntervalSeconds: Number(syncInterval),
      listSyncIntervalSeconds: Number(listSyncInterval),
    },
  };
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
  // A link to one of its cards, such as the Notifications page's to
  // Notification timing, has to wait for the form to load to find it.
  const { hash } = useLocation();
  useEffect(() => {
    if (hash) document.getElementById(hash)?.scrollIntoView({ block: "start" });
  }, [hash]);
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState(() => draftOf(saved));
  // Unset until the person chooses one; until then it's the saved one.
  const [timeZoneDraft, setTimeZoneDraft] = useState<string>();
  const [orphanDraft, setOrphanDraft] = useState<OrphanHandling>();
  // What the last save did, part by part, until the next change.
  const [outcome, setOutcome] = useState<SavePart[] | null>(null);
  const saveDefaults = useMutation({
    mutationFn: (d: OrganizationDefaults) => setOrgDefaults(orgSlug, d),
    onSuccess: async (d) => {
      setDraft(draftOf(d));
      queryClient.setQueryData(orgDefaultsQuery(orgSlug).queryKey, d);
      // A Lock cleared the overrides of it.
      await queryClient.invalidateQueries({ queryKey: rotationOverridesQuery(orgSlug).queryKey });
    },
  });
  // What locking a default would clear, which only Organization admins may
  // read. If they don't load, the page can't say, but saving still works.
  const org = useQuery(orgQuery(orgSlug));
  const overrides = useQuery({
    ...rotationOverridesQuery(orgSlug),
    enabled: org.data?.role === "admin",
  });
  const saveTimeZone = useMutation({
    mutationFn: (tz: string) => setOrgTimeZone(orgSlug, tz),
    onSuccess: async (tz) => {
      setTimeZoneDraft(undefined);
      queryClient.setQueryData(orgTimeZoneQuery(orgSlug).queryKey, tz);
      // Team digests' next send times move with it.
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
    },
  });
  const saveOrphanHandling = useMutation({
    mutationFn: (h: OrphanHandling) => setOrphanHandling(orgSlug, h),
    onSuccess: (h) => {
      setOrphanDraft(undefined);
      queryClient.setQueryData(orphanHandlingQuery(orgSlug).queryKey, h);
    },
  });
  const saving = saveDefaults.isPending || saveTimeZone.isPending || saveOrphanHandling.isPending;

  const update = (change: Partial<Draft>) => {
    setDraft((d) => ({ ...d, ...change }));
    setOutcome(null);
    saveDefaults.reset();
  };

  // Inline validation: the same rules the API applies, as people type.
  const { defaults, errors } = parse(draft);
  // Saved Lifetimes that an Entra tenant's policy has since tightened below
  // don't block saving: the API checks the policies only when the Lifetime
  // changes, and holds each Rotation binding to its own Entra tenant's.
  const lifetimeWarnings: string[] = [];
  if (defaults) {
    const lifetimeUnchanged = sameLifetime(defaults.lifetime, saved.lifetime);
    for (const v of validateDefaults(defaults, policies)) {
      if (lifetimeUnchanged && POLICY_CAP_RULES.includes(v.rule)) lifetimeWarnings.push(v.message);
      else (errors[v.field] ??= []).push(v.message);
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
  // The API has the last word, in case it knows a rule this page doesn't.
  if (saveDefaults.error instanceof ValidationFailedError) {
    for (const v of saveDefaults.error.violations) {
      const list = (errors[v.field] ??= []);
      if (!list.includes(v.message)) list.push(v.message);
    }
  }
  const invalid = Object.keys(errors).length > 0;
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
  const clearing = (overrides.data ?? []).filter((o) => locking.has(o.field));
  const defaultsChanged = JSON.stringify(draft) !== JSON.stringify(draftOf(saved));
  const timeZoneChanged = timeZoneDraft !== undefined && timeZoneDraft !== timeZone.data;
  const orphanChanged = orphanDraft !== undefined && orphanDraft !== orphanHandling.data;
  const changed = defaultsChanged || timeZoneChanged || orphanChanged;

  // The defaults, the time zone and the Orphan handling save separately, so
  // any can fail alone. A part that saved resets its draft; the others stay
  // unsaved.
  const submit = async () => {
    if (invalid || !changed) return;
    const parts: [SavePart["name"], Promise<unknown>][] = [];
    if (defaultsChanged && defaults) parts.push(["defaults", saveDefaults.mutateAsync(defaults)]);
    if (timeZoneChanged) parts.push(["time zone", saveTimeZone.mutateAsync(timeZoneDraft)]);
    if (orphanChanged) parts.push(["Orphan handling", saveOrphanHandling.mutateAsync(orphanDraft)]);
    const results = await Promise.allSettled(parts.map(([, saving]) => saving));
    setOutcome(
      parts.map(([name], i) => {
        const r = results[i];
        return {
          name,
          error:
            r?.status === "rejected"
              ? r.reason instanceof Error
                ? r.reason
                : new Error(String(r.reason))
              : null,
        };
      }),
    );
  };

  return (
    <form
      noValidate
      aria-label="Organization defaults"
      className="max-w-3xl"
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      <div className="flex flex-col gap-4">
        <Card
          title="Client secrets"
          description="How long a new client secret lasts, and when Lookout replaces it."
        >
          <Setting
            label="Lifetime"
            help="How long a new client secret stays valid. Never more than 730 days (24 months)."
            errors={[
              ...(errors["lifetime.days"] ?? []),
              ...(errors[ALLOWED_LIFETIMES_FIELD] ?? []),
            ]}
            warnings={lifetimeWarnings}
            lock={{
              locked: draft.lifetimeLocked,
              label: "Lock the Lifetime",
              onChange: (lifetimeLocked) => {
                update({ lifetimeLocked });
              },
            }}
            input={(props) => (
              <Select
                {...props}
                className="max-w-40"
                value={draft.lifetimeDays}
                onChange={(e) => {
                  update({ lifetimeDays: Number(e.target.value) as LifetimeDays });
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
            <fieldset className="mt-2 rounded-md bg-surface-2 px-3 py-2.5">
              <legend className="float-left w-full text-xs font-medium text-fg-2">
                Lifetimes a Rotation binding may choose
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
                        update({
                          allowedDays: e.target.checked
                            ? [...draft.allowedDays, days].sort((a, b) => a - b)
                            : draft.allowedDays.filter((x) => x !== days),
                        });
                      }}
                    />
                    {days} days
                  </label>
                ))}
              </div>
            </fieldset>
          </Setting>
          <DaysSetting
            label="Rotation threshold (days)"
            help="How many days before a managed client secret expires its replacement is created. Less than the Lifetime."
            value={draft.threshold}
            errors={errors["rotationThreshold.days"]}
            onChange={(threshold) => {
              update({ threshold });
            }}
            lock={{
              locked: draft.thresholdLocked,
              label: "Lock the rotation threshold",
              onChange: (thresholdLocked) => {
                update({ thresholdLocked });
              },
            }}
          />
        </Card>

        {/* The Notifications page links here, for Organization admins. */}
        <div id="notification-timing" className="scroll-mt-16">
          <Card
            title="Notification timing"
            description="When Lookout emails about a client secret before it expires."
          >
            <DaysSetting
              label="Heads-up offset (days)"
              help="How many days before a managed client secret expires the Heads-up goes out. More than the rotation threshold, and less than the Lifetime."
              value={draft.headsUp}
              errors={errors["headsUpOffset.days"]}
              onChange={(headsUp) => {
                update({ headsUp });
              }}
              lock={{
                locked: draft.headsUpLocked,
                label: "Lock the heads-up offset",
                onChange: (headsUpLocked) => {
                  update({ headsUpLocked });
                },
              }}
            />
            <DaysSetting
              label="Deletion-warning offset (days)"
              help="How many days before a superseded client secret expires, and is deleted, the Deletion warning goes out. Less than the rotation threshold."
              value={draft.deletionWarning}
              errors={errors["deletionWarningOffset.days"]}
              onChange={(deletionWarning) => {
                update({ deletionWarning });
              }}
              lock={{
                locked: draft.deletionWarningLocked,
                label: "Lock the deletion-warning offset",
                onChange: (deletionWarningLocked) => {
                  update({ deletionWarningLocked });
                },
              }}
            />
            <DaysSetting
              label="Expiry warning offsets for unmanaged client secrets (days)"
              help="How many days before an unmanaged client secret expires each Expiry warning goes out, such as 30, 14, 7. Each 1 to 730 days, once. They apply to the whole Organization, so they have no lock."
              value={draft.offsets}
              inputMode="text"
              errors={errors["unmanagedExpiryWarningOffsets.days"]}
              onChange={(offsets) => {
                update({ offsets });
              }}
            />
          </Card>
        </div>

        <Card title="Sync and schedule" description="These apply to the whole Organization.">
          <DaysSetting
            label="Sync interval (seconds)"
            help={`How often Lookout checks each Entra tenant that has delta queries for changes: ${String(MIN_SYNC_INTERVAL_SECONDS)} to ${String(MAX_SYNC_INTERVAL_SECONDS)} seconds. A tenant without them follows the list sync interval. A full sync still runs nightly. It applies to the whole Organization, so it has no lock.`}
            value={draft.syncInterval}
            errors={errors[SYNC_INTERVAL_FIELD]}
            onChange={(syncInterval) => {
              update({ syncInterval });
            }}
          />
          <DaysSetting
            label="List sync interval (seconds)"
            help={`How often Lookout reads every app registration of an Entra tenant that has no delta queries: ${String(MIN_LIST_SYNC_INTERVAL_SECONDS)} to ${String(MAX_LIST_SYNC_INTERVAL_SECONDS)} seconds (5 minutes to an hour). It’s apart from the sync interval, which doesn’t limit it.`}
            value={draft.listSyncInterval}
            errors={errors[LIST_SYNC_INTERVAL_FIELD]}
            onChange={(listSyncInterval) => {
              update({ listSyncInterval });
            }}
          />
          <TimeZoneSetting
            query={timeZone}
            value={timeZoneDraft ?? timeZone.data}
            disabled={saving}
            error={saveTimeZone.error}
            onChange={(tz) => {
              setTimeZoneDraft(tz);
              setOutcome(null);
              saveTimeZone.reset();
            }}
          />
        </Card>

        <Card
          title="Orphaned client secrets"
          description="Client secrets Lookout created but never received the value of, such as when Microsoft Graph’s answer was lost, so no Key Vault secret or Lookout connection holds them."
        >
          <OrphanHandlingSetting
            query={orphanHandling}
            value={orphanDraft ?? orphanHandling.data}
            disabled={saving}
            error={saveOrphanHandling.error}
            onChange={(h) => {
              setOrphanDraft(h);
              setOutcome(null);
              saveOrphanHandling.reset();
            }}
          />
        </Card>
      </div>

      {clearing.length > 0 && (
        <Callout
          tone="warning"
          className="mt-5"
          title={`Locking clears ${plural(clearing.length, "override")}:`}
        >
          <ul aria-label="Overrides the Lock clears" className="list-disc pl-4">
            {clearing.map((o) => (
              <li key={`${o.kind} ${o.id} ${o.field}`}>{describeOverride(o, o.days)}</li>
            ))}
          </ul>
          <p className="mt-1">
            Every Rotation binding then uses the Locked value. The audit log records each override
            and its value, so it can be set again after unlocking.
          </p>
        </Callout>
      )}
      <SaveBar changed={changed} invalid={invalid} saving={saving} outcome={outcome} />
    </form>
  );
}

/** One of the things the save bar saves, and why it failed, if it did. */
interface SavePart {
  name: "defaults" | "time zone" | "Orphan handling";
  error: Error | null;
}

/**
 * What a save that failed, in whole or in part, did: which parts saved and
 * why the others didn't. Nothing when all of it saved, or when only the
 * defaults were saved and the API refused them, as its reasons are shown
 * against their settings.
 */
function describeFailure(outcome: SavePart[]): string | null {
  const failed = outcome.filter((h) => h.error);
  const [only] = outcome;
  if (failed.length === 0) return null;
  if (outcome.length === 1 && only?.error instanceof ValidationFailedError) return null;
  const why = (h: SavePart) =>
    `the ${h.name} didn’t save: ${
      h.error instanceof ValidationFailedError
        ? "fix the settings marked above."
        : (h.error?.message ?? "")
    }`;
  const saved = outcome.filter((h) => !h.error).map((h) => h.name);
  if (saved.length > 0) {
    return `${capitalize(saved.join(" and "))} saved; ${failed.map(why).join("; ")}`;
  }
  return failed.map((h) => capitalize(why(h))).join(" ");
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/**
 * The page's one save bar. It sticks to the bottom of the window, so Save
 * defaults is in reach from every setting, and says whether anything is
 * waiting to be saved, and what the last save did. On a phone it's the end
 * of the form instead, where it covers none of the settings.
 */
function SaveBar({
  changed,
  invalid,
  saving,
  outcome,
}: {
  changed: boolean;
  invalid: boolean;
  saving: boolean;
  outcome: SavePart[] | null;
}) {
  const saved = outcome !== null && outcome.every((h) => !h.error);
  const failure = outcome && describeFailure(outcome);
  return (
    <div className="mt-5 rounded-lg border border-border bg-surface px-4 py-3 shadow-sm sm:sticky sm:bottom-4 sm:z-20 sm:shadow-md">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <Button
          type="submit"
          variant="primary"
          disabled={invalid || !changed}
          loading={saving}
          loadingLabel="Saving…"
          className="max-[480px]:flex-1"
        >
          Save defaults
        </Button>
        {saved ? (
          <p role="status" className="text-sm text-fg-2">
            Saved.
          </p>
        ) : (
          <p className="text-sm text-fg-3">
            {!changed
              ? "No unsaved changes."
              : invalid
                ? "Fix the settings marked above to save."
                : "You have unsaved changes."}
          </p>
        )}
      </div>
      {failure && (
        <Callout tone="danger" className="mt-3">
          <p>{failure}</p>
        </Callout>
      )}
    </div>
  );
}

/** A default's lock. Without one, the default has no lock. */
interface Lock {
  locked: boolean;
  label: string;
  onChange: (locked: boolean) => void;
}

interface InputProps {
  id: string;
  "aria-describedby": string;
  "aria-invalid": boolean;
}

/**
 * One setting: its input, its lock, help, any errors and any warnings,
 * which don't block saving. Every lock sits in one column at the right of
 * its card, so they line up whether or not a setting has one.
 */
function Setting({
  label,
  help,
  errors = [],
  warnings = [],
  lock,
  input,
  children,
}: {
  label: string;
  help: ReactNode;
  errors?: string[];
  warnings?: string[];
  lock?: Lock;
  input: (props: InputProps) => ReactNode;
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_76px] gap-x-4 border-t border-border py-4 first:border-t-0 first:pt-0 last:pb-0">
      <div className="flex min-w-0 flex-col gap-1">
        <label htmlFor={id} className="text-xs font-medium text-fg-2">
          {label}
        </label>
        {input({
          id,
          "aria-describedby": `${id}-help ${id}-errors`,
          "aria-invalid": errors.length > 0,
        })}
        <p id={`${id}-help`} className="text-xs text-fg-3">
          {help}
        </p>
        {children}
        <div id={`${id}-errors`}>
          {errors.map((message) => (
            <p key={message} className="mt-1 text-xs text-danger">
              {message}
            </p>
          ))}
          {warnings.map((message) => (
            <p
              key={message}
              className="mt-1.5 rounded-sm bg-warning-soft px-2 py-1.5 text-xs text-warning-soft-fg"
            >
              Warning: {message} Until then, Rotation bindings in that Entra tenant can’t use the
              longer Lifetimes.
            </p>
          ))}
        </div>
      </div>
      {/* Level with the input: under the label's 16px line and 4px gap. */}
      <div className="mt-5 flex h-[34px] items-center self-start">
        {lock && (
          <label className="flex cursor-pointer items-center gap-1.5 text-[13px] text-fg-2">
            <input
              type="checkbox"
              className="size-4 cursor-pointer accent-accent"
              checked={lock.locked}
              aria-label={lock.label}
              onChange={(e) => {
                lock.onChange(e.target.checked);
              }}
            />
            Locked
          </label>
        )}
      </div>
    </div>
  );
}

function DaysSetting({
  value,
  onChange,
  inputMode = "numeric",
  ...setting
}: {
  label: string;
  help: string;
  value: string;
  inputMode?: "numeric" | "text";
  errors?: string[];
  onChange: (value: string) => void;
  lock?: Lock;
}) {
  return (
    <Setting
      {...setting}
      input={(props) => (
        <Input
          {...props}
          type="text"
          inputMode={inputMode}
          value={value}
          onChange={(e) => {
            onChange(e.target.value);
          }}
          className={inputMode === "numeric" ? "max-w-40" : "max-w-64"}
        />
      )}
    />
  );
}

/**
 * The Organization's time zone, which Team digests are scheduled in. It
 * saves with the defaults.
 */
function TimeZoneSetting({
  query,
  value,
  disabled,
  error,
  onChange,
}: {
  query: UseQueryResult<string>;
  value: string | undefined;
  disabled: boolean;
  error: Error | null;
  onChange: (tz: string) => void;
}) {
  return (
    <Setting
      label="Organization time zone"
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
            disabled={disabled}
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
  disabled,
  error,
  onChange,
}: {
  query: UseQueryResult<OrphanHandling>;
  value: OrphanHandling | undefined;
  disabled: boolean;
  error: Error | null;
  onChange: (h: OrphanHandling) => void;
}) {
  return (
    <Setting
      label="Orphan handling"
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
            disabled={disabled}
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
