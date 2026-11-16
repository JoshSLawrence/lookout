import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type ReactNode } from "react";

import { ValidationFailedError, type OrganizationDefaults } from "../../api/client";
import { orgDefaultsQuery, setOrgDefaults } from "../../api/queries";
import { Button, ErrorAlert, Loading, inputStyles } from "../../components/ui";
import {
  ALLOWED_LIFETIMES_FIELD,
  LIFETIMES,
  validateDefaults,
  type LifetimeDays,
} from "../../rotationPolicy";
import { useOrgSlug } from "./useOrgSlug";

/** The Organization defaults and their locks, for Organization admins. */
export function DefaultsPage() {
  const orgSlug = useOrgSlug();
  const defaults = useQuery(orgDefaultsQuery(orgSlug));

  return (
    <main className="mx-auto max-w-4xl px-6 py-8">
      <h2 className="text-lg font-semibold text-stone-900">Organization defaults</h2>
      <p className="mt-1 text-sm text-stone-600">
        These apply to every Rotation binding that doesn’t set its own. Lock one so that nobody can
        override it. Lookout also checks each Lifetime against the Entra tenant’s passwordLifetime
        policy when a Rotation binding uses it.
      </p>
      {defaults.isPending && <Loading />}
      <ErrorAlert error={defaults.error} />
      {defaults.data && <DefaultsForm key={orgSlug} orgSlug={orgSlug} saved={defaults.data} />}
    </main>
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
  offsetsLocked: boolean;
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
    offsetsLocked: d.unmanagedExpiryWarningOffsets.locked,
  };
}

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
      unmanagedExpiryWarningOffsets: { days: parts.map(Number), locked: d.offsetsLocked },
    },
  };
}

function DefaultsForm({ orgSlug, saved }: { orgSlug: string; saved: OrganizationDefaults }) {
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState(() => draftOf(saved));
  const [justSaved, setJustSaved] = useState(false);
  const save = useMutation({
    mutationFn: (d: OrganizationDefaults) => setOrgDefaults(orgSlug, d),
    onSuccess: (d) => {
      setDraft(draftOf(d));
      setJustSaved(true);
      queryClient.setQueryData(orgDefaultsQuery(orgSlug).queryKey, d);
    },
  });

  const update = (change: Partial<Draft>) => {
    setDraft((d) => ({ ...d, ...change }));
    setJustSaved(false);
    save.reset();
  };

  // Inline validation: the same rules the API applies, as people type.
  const { defaults, errors } = parse(draft);
  if (defaults) {
    for (const v of validateDefaults(defaults)) (errors[v.field] ??= []).push(v.message);
  }
  // The API has the last word, in case it knows a rule this page doesn't.
  if (save.error instanceof ValidationFailedError) {
    for (const v of save.error.violations) {
      const list = (errors[v.field] ??= []);
      if (!list.includes(v.message)) list.push(v.message);
    }
  }
  const invalid = Object.keys(errors).length > 0;
  const unchanged = JSON.stringify(draft) === JSON.stringify(draftOf(saved));

  return (
    <form
      noValidate
      className="mt-6 space-y-6"
      onSubmit={(e) => {
        e.preventDefault();
        if (defaults && !invalid) save.mutate(defaults);
      }}
    >
      <Setting
        label="Lifetime"
        help="How long a new client secret stays valid. Never more than 730 days (24 months)."
        errors={[...(errors["lifetime.days"] ?? []), ...(errors[ALLOWED_LIFETIMES_FIELD] ?? [])]}
        locked={draft.lifetimeLocked}
        lockLabel="Lock the Lifetime"
        onLock={(locked) => {
          // Unlocking allows every Lifetime again; only a lock narrows them.
          update(
            locked
              ? { lifetimeLocked: true }
              : { lifetimeLocked: false, allowedDays: [...LIFETIMES] },
          );
        }}
        input={(props) => (
          <select
            {...props}
            value={draft.lifetimeDays}
            onChange={(e) => {
              update({ lifetimeDays: Number(e.target.value) as LifetimeDays });
            }}
            className={`${inputStyles} w-40`}
          >
            {LIFETIMES.map((days) => (
              <option key={days} value={days}>
                {days} days
              </option>
            ))}
          </select>
        )}
      >
        {draft.lifetimeLocked && (
          <fieldset className="mt-3">
            <legend className="text-sm text-stone-700">
              Lifetimes a Rotation binding may choose
            </legend>
            <div className="mt-1 flex flex-wrap gap-4">
              {LIFETIMES.map((days) => (
                <label key={days} className="flex items-center gap-1.5 text-sm text-stone-700">
                  <input
                    type="checkbox"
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
        )}
      </Setting>

      <DaysSetting
        label="Rotation threshold (days)"
        help="How many days before a managed client secret expires its replacement is created. Less than the Lifetime."
        value={draft.threshold}
        errors={errors["rotationThreshold.days"]}
        onChange={(threshold) => {
          update({ threshold });
        }}
        locked={draft.thresholdLocked}
        lockLabel="Lock the rotation threshold"
        onLock={(thresholdLocked) => {
          update({ thresholdLocked });
        }}
      />
      <DaysSetting
        label="Heads-up offset (days)"
        help="How many days before a managed client secret expires the Heads-up goes out. More than the rotation threshold, and less than the Lifetime."
        value={draft.headsUp}
        errors={errors["headsUpOffset.days"]}
        onChange={(headsUp) => {
          update({ headsUp });
        }}
        locked={draft.headsUpLocked}
        lockLabel="Lock the heads-up offset"
        onLock={(headsUpLocked) => {
          update({ headsUpLocked });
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
        locked={draft.deletionWarningLocked}
        lockLabel="Lock the deletion-warning offset"
        onLock={(deletionWarningLocked) => {
          update({ deletionWarningLocked });
        }}
      />
      <DaysSetting
        label="Expiry warning offsets for unmanaged client secrets (days)"
        help="How many days before an unmanaged client secret expires each Expiry warning goes out, such as 30, 14, 7. Each 1 to 730 days, once."
        value={draft.offsets}
        inputMode="text"
        errors={errors["unmanagedExpiryWarningOffsets.days"]}
        onChange={(offsets) => {
          update({ offsets });
        }}
        locked={draft.offsetsLocked}
        lockLabel="Lock the Expiry warning offsets"
        onLock={(offsetsLocked) => {
          update({ offsetsLocked });
        }}
      />

      <div className="flex items-center gap-3">
        <Button type="submit" variant="primary" disabled={invalid || unchanged || save.isPending}>
          Save defaults
        </Button>
        {justSaved && (
          <p role="status" className="text-sm text-stone-600">
            Saved.
          </p>
        )}
      </div>
      {!(save.error instanceof ValidationFailedError) && <ErrorAlert error={save.error} />}
    </form>
  );
}

interface InputProps {
  id: string;
  "aria-describedby": string;
  "aria-invalid": boolean;
}

/** One Organization default: its input, its lock, help and any errors. */
function Setting({
  label,
  help,
  errors = [],
  locked,
  lockLabel,
  onLock,
  input,
  children,
}: {
  label: string;
  help: string;
  errors?: string[];
  locked: boolean;
  lockLabel: string;
  onLock: (locked: boolean) => void;
  input: (props: InputProps) => ReactNode;
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <div className="border-b border-stone-200 pb-6">
      <div className="flex flex-wrap items-end gap-6">
        <div className="flex flex-col gap-1">
          <label htmlFor={id} className="text-sm font-medium text-stone-900">
            {label}
          </label>
          {input({
            id,
            "aria-describedby": `${id}-help ${id}-errors`,
            "aria-invalid": errors.length > 0,
          })}
        </div>
        <label className="flex items-center gap-1.5 pb-1.5 text-sm text-stone-700">
          <input
            type="checkbox"
            checked={locked}
            aria-label={lockLabel}
            onChange={(e) => {
              onLock(e.target.checked);
            }}
          />
          Locked
        </label>
      </div>
      <p id={`${id}-help`} className="mt-1 text-sm text-stone-500">
        {help}
      </p>
      {children}
      <div id={`${id}-errors`}>
        {errors.map((message) => (
          <p key={message} className="mt-1 text-sm text-red-700">
            {message}
          </p>
        ))}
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
  locked: boolean;
  lockLabel: string;
  onLock: (locked: boolean) => void;
}) {
  return (
    <Setting
      {...setting}
      input={(props) => (
        <input
          {...props}
          type="text"
          inputMode={inputMode}
          value={value}
          onChange={(e) => {
            onChange(e.target.value);
          }}
          className={`${inputStyles} ${inputMode === "numeric" ? "w-40" : "w-64"}`}
        />
      )}
    />
  );
}
