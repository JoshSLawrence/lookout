import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Lock } from "lucide-react";
import { useState, type ReactNode } from "react";

import {
  ApiError,
  ValidationFailedError,
  type OrganizationDefaults,
  type SetTeamRotationDefaultsRequest,
  type TeamDefaultLocks,
  type TeamDefaultValues,
  type TeamKeyVaultList,
  type TeamRotationDefaults,
} from "../api/client";
import {
  orgDefaultsQuery,
  orgQuery,
  setTeamRotationDefaults,
  teamKeyVaultsQuery,
  teamRotationDefaultsQuery,
  teamRotationOverridesQuery,
} from "../api/queries";
import { vaultUriProblem } from "../bindings";
import { keptVault, vaultHost, type VaultChoice } from "../keyVaults";
import { describeOverride, plural } from "../labels";
import { validateTeamDefaults, type LifetimeDays } from "../rotationPolicy";
import { VaultPicker } from "./KeyVaults";
import { RotationValueList } from "./RotationValues";
import {
  Callout,
  Card,
  DaysSetting,
  ErrorAlert,
  Select,
  Setting,
  SettingsForm,
  Skeleton,
  Time,
  useSettingsForm,
} from "./ui";

/**
 * A Team's Defaults tab: what its Rotation bindings use unless one sets
 * its own. Its Team owners and Organization admins change them; its Team
 * members see what's in force and where each value comes from.
 */
export function TeamDefaultsPanel({
  orgSlug,
  teamId,
  teamName,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
}) {
  const team = useQuery(teamRotationDefaultsQuery(orgSlug, teamId));
  const org = useQuery(orgDefaultsQuery(orgSlug));
  // The vaults a Team owner may choose the default from.
  const vaults = useQuery({
    ...teamKeyVaultsQuery(orgSlug, teamId),
    enabled: team.data?.canManage === true,
  });
  // A reload that fails keeps what had loaded, so a form with unsaved
  // changes stays, under why.
  const errors = (
    <>
      <ErrorAlert error={team.error} />
      <ErrorAlert error={org.error} />
      <ErrorAlert error={vaults.error} />
    </>
  );
  if (!team.data || !org.data) return team.isError || org.isError ? errors : <PanelSkeleton />;
  if (!team.data.canManage) {
    return (
      <>
        {errors}
        <TeamDefaultsSummary defaults={team.data} />
      </>
    );
  }
  if (!vaults.data) return vaults.isError ? errors : <PanelSkeleton />;
  return (
    <>
      {errors}
      <TeamDefaultsForm
        key={teamId}
        orgSlug={orgSlug}
        teamId={teamId}
        teamName={teamName}
        saved={team.data}
        org={org.data}
        vaults={vaults.data}
      />
    </>
  );
}

const title = "Rotation bindings";
const intro =
  "What this Team’s Rotation bindings use unless one sets its own. A blank value follows the Organization default.";

function PanelSkeleton() {
  return (
    <Card title={title} description={intro}>
      <span className="sr-only">Loading the Team’s defaults…</span>
      {[0, 1, 2, 3].map((i) => (
        <div key={i} className="mt-4 first:mt-0">
          <Skeleton className="h-3 w-1/5" />
          <Skeleton className="mt-2 h-[34px] w-56" />
        </div>
      ))}
    </Card>
  );
}

/** For a Team member: what's in force, and where each value comes from. */
function TeamDefaultsSummary({ defaults }: { defaults: TeamRotationDefaults }) {
  return (
    <Card
      title={title}
      description="What this Team’s Rotation bindings use unless one sets its own."
      footer={
        <p className="text-sm text-fg-3">Team owners and Organization admins change these.</p>
      }
    >
      <RotationValueList
        values={defaults.effective}
        first={[
          { term: "Key Vault for new bindings", detail: <DefaultVaultValue defaults={defaults} /> },
        ]}
      />
    </Card>
  );
}

/** A Team's default Key Vault, as its members see it. */
function DefaultVaultValue({ defaults }: { defaults: TeamRotationDefaults }) {
  const v = defaults.vault;
  if (!v) return <span className="text-fg-3">None: whoever creates a binding chooses.</span>;
  return (
    <span className="inline-flex flex-wrap items-center gap-x-2">
      <span className="text-fg [overflow-wrap:anywhere]">
        {v.registeredVault?.name ?? vaultHost(v.vaultUri)}
      </span>
      {defaults.vaultLocked ? (
        <span className="inline-flex items-center gap-1 text-fg-3">
          <Lock aria-hidden size={12} />
          Locked by this Team
        </span>
      ) : (
        <span className="text-fg-3">· Team default</span>
      )}
    </span>
  );
}

/**
 * The default Key Vault as chosen: none, a Registered vault, or the vault
 * whose URI is typed. The URI stays as typed while another is chosen.
 */
type VaultValue = { choice: VaultChoice; uri: string };

/**
 * The settings, as they're shown: what's saved, with the person's changes
 * laid over it. A value is text, blank to follow the Organization default,
 * and each Lock is a setting of its own.
 */
type Values = {
  lifetime: string;
  threshold: string;
  headsUp: string;
  deletionWarning: string;
  lifetimeLocked: boolean;
  thresholdLocked: boolean;
  headsUpLocked: boolean;
  deletionWarningLocked: boolean;
  vault: VaultValue;
  vaultLocked: boolean;
};

const fields = [
  { key: "lifetime", field: "lifetimeDays", lock: "lifetimeLocked" },
  { key: "threshold", field: "rotationThresholdDays", lock: "thresholdLocked" },
  { key: "headsUp", field: "headsUpOffsetDays", lock: "headsUpLocked" },
  { key: "deletionWarning", field: "deletionWarningOffsetDays", lock: "deletionWarningLocked" },
] as const;

type Value = (typeof fields)[number];

/** Every setting, which the Team's defaults save together. */
const KEYS = [
  ...fields.flatMap(({ key, lock }) => [key, lock]),
  "vault",
  "vaultLocked",
] as const satisfies readonly (keyof Values)[];

function valuesOf(
  d: Pick<TeamRotationDefaults, "own" | "locked" | "vault" | "vaultLocked">,
): Values {
  const text = (n: number | null | undefined) => (n === null || n === undefined ? "" : String(n));
  const r = d.vault?.registeredVault;
  return {
    lifetime: text(d.own.lifetimeDays),
    threshold: text(d.own.rotationThresholdDays),
    headsUp: text(d.own.headsUpOffsetDays),
    deletionWarning: text(d.own.deletionWarningOffsetDays),
    lifetimeLocked: d.locked.lifetimeDays,
    thresholdLocked: d.locked.rotationThresholdDays,
    headsUpLocked: d.locked.headsUpOffsetDays,
    deletionWarningLocked: d.locked.deletionWarningOffsetDays,
    vault: {
      choice: r ? { kind: "registered", id: r.id } : d.vault ? { kind: "uri" } : null,
      uri: d.vault && !r ? d.vault.vaultUri : "",
    },
    vaultLocked: d.vaultLocked,
  };
}

/** Each Organization default, by the form's name for it. */
function orgValues(d: OrganizationDefaults) {
  return {
    lifetime: d.lifetime,
    threshold: d.rotationThreshold,
    headsUp: d.headsUpOffset,
    deletionWarning: d.deletionWarningOffset,
  };
}

const wholeDays = /^\d{1,4}$/;

/** Whether two values typed as text are the same, such as "030" and "30", or "" and " ". */
function sameDays(a: string, b: string): boolean {
  const [x, y] = [a.trim(), b.trim()];
  return x === y || (wholeDays.test(x) && wholeDays.test(y) && Number(x) === Number(y));
}

/** Whether two choices of the default Key Vault are the same vault. */
function sameVault(a: VaultValue, b: VaultValue): boolean {
  if (a.choice === null || b.choice === null) return a.choice === b.choice;
  if (a.choice.kind === "registered" || b.choice.kind === "registered") {
    return JSON.stringify(a.choice) === JSON.stringify(b.choice);
  }
  return a.uri.trim().toLowerCase() === b.uri.trim().toLowerCase();
}

const notANumber =
  "Enter a whole number of days, or leave it blank to follow the Organization default.";

/**
 * The Team's own values and Locks, from the values, or a message per field
 * that isn't a number. One the Organization Locks is never sent, nor a Lock
 * of it: the Team can't set it.
 */
function parse(values: Values, org: OrganizationDefaults) {
  const o = orgValues(org);
  const own: TeamDefaultValues = {};
  const locked = {} as TeamDefaultLocks;
  const errors: Record<string, string[]> = {};
  for (const { key, field, lock } of fields) {
    const text = values[key].trim();
    locked[field] = o[key].locked ? false : values[lock];
    if (o[key].locked || text === "") {
      own[field] = null;
      continue;
    }
    if (!wholeDays.test(text)) {
      errors[field] = [notANumber];
      continue;
    }
    own[field] = Number(text);
  }
  const { choice, uri } = values.vault;
  if (choice?.kind === "uri") {
    const problem = vaultUriProblem(uri);
    if (problem) errors.vaultUri = [problem];
  }
  if (values.vaultLocked && choice === null) {
    errors.vault = [
      "Choose a Key Vault to Lock it, or leave it unlocked for whoever creates a binding to choose.",
    ];
  }
  const vault: SetTeamRotationDefaultsRequest["vault"] =
    choice === null
      ? null
      : choice.kind === "registered"
        ? { registeredVaultId: choice.id }
        : { vaultUri: uri.trim() };
  return { own, locked, vault, vaultLocked: values.vaultLocked, errors };
}

/**
 * The same rules the API applies, checked as people type: the change the
 * values make, and the reasons each setting can't be saved, by the API's
 * field.
 */
function check(values: Values, org: OrganizationDefaults) {
  const parsed = parse(values, org);
  const { own, locked, errors } = parsed;
  if (Object.keys(errors).length === 0) {
    const team = Object.fromEntries(Object.entries(own).filter(([, v]) => v !== null));
    for (const v of validateTeamDefaults(org, { ...team, locked }).violations) {
      (errors[v.field] ??= []).push(v.message);
    }
  }
  return parsed;
}

/** The error codes about the default Key Vault, which its row shows. */
const vaultErrorCodes = [
  "vault_not_available",
  "unregistered_vaults_not_allowed",
  "invalid_vault_uri",
  "invalid_vault",
];

/** What the API refused about the settings, as the page shows it under each, or null. */
function refusalOf(error: Error): string[] | null {
  if (error instanceof ValidationFailedError) return error.violations.map((v) => v.message);
  if (error instanceof ApiError && vaultErrorCodes.includes(error.code)) return [error.message];
  return null;
}

/** The part's name, in the bar's "The Team defaults didn’t save: …". */
const PART = "Team defaults";

function TeamDefaultsForm({
  orgSlug,
  teamId,
  teamName,
  saved,
  org,
  vaults,
}: {
  orgSlug: string;
  teamId: string;
  teamName: string;
  saved: TeamRotationDefaults;
  org: OrganizationDefaults;
  /** The vaults the Team may choose its default from. */
  vaults: TeamKeyVaultList;
}) {
  const queryClient = useQueryClient();
  // What locking a value would clear. If it doesn't load, the tab can't
  // say, but saving still works.
  const overrides = useQuery(teamRotationOverridesQuery(orgSlug, teamId));
  const orgName = useQuery(orgQuery(orgSlug)).data?.name ?? "This Organization";
  const savedValues = valuesOf(saved);
  // The version the person's changes started from, from their first change
  // until nothing is unsaved: a save sends it, so one that someone else's
  // save has overtaken is refused, even after a reload has brought theirs,
  // until they're discarded. Lookout doesn't merge two people's settings.
  const [base, setBase] = useState<number | null>(null);
  // The values a Lock filled in, as it was ticked on a blank one, each with
  // what it showed before, until they're typed over: unticking it puts
  // that back.
  const [filledByLock, setFilledByLock] = useState<ReadonlyMap<string, string>>(() => new Map());
  const unfill = (key: string) => {
    setFilledByLock((was) => {
      if (!was.has(key)) return was;
      const next = new Map(was);
      next.delete(key);
      return next;
    });
  };
  const [versionSeen, setVersionSeen] = useState(saved.version);
  if (versionSeen !== saved.version) {
    setVersionSeen(saved.version);
    if (filledByLock.size > 0) setFilledByLock(new Map());
  }

  // One resource, with a version: someone else's save since it loaded is
  // a conflict, which the bar says, offering theirs.
  const form = useSettingsForm<Values>({
    saved: savedValues,
    parts: [
      {
        name: PART,
        keys: KEYS,
        queryKey: teamRotationDefaultsQuery(orgSlug, teamId).queryKey,
        save: (values) => {
          const { own, locked, vault, vaultLocked, errors } = parse(values, org);
          if (Object.keys(errors).length > 0) {
            throw new Error("Fix the settings marked, then save again.");
          }
          return setTeamRotationDefaults(
            orgSlug,
            teamId,
            { own, locked, vault, vaultLocked },
            base ?? saved.version,
          );
        },
        conflict: (error) =>
          error instanceof ApiError && error.code === "version_conflict" ? (
            <TheirChange orgSlug={orgSlug} teamId={teamId} opened={base ?? saved.version} />
          ) : null,
      },
    ],
    invalid: (values) => Object.keys(check(values, org).errors).length > 0,
    refusal: refusalOf,
    sameValue: {
      threshold: sameDays,
      headsUp: sameDays,
      deletionWarning: sameDays,
      vault: sameVault,
    },
    // Once, after the save: every binding of the Team that follows a value
    // changed with it, and a Lock cleared the overrides of it.
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] }),
        queryClient.invalidateQueries({
          queryKey: teamRotationOverridesQuery(orgSlug, teamId).queryKey,
        }),
        queryClient.invalidateQueries({ queryKey: teamKeyVaultsQuery(orgSlug, teamId).queryKey }),
      ]),
  });
  // Nothing unsaved, after Discard, a save, or Discard mine and show
  // theirs: the next change starts from what's saved then.
  if (form.count === 0 && (base !== null || filledByLock.size > 0)) {
    setBase(null);
    setFilledByLock(new Map());
  } else if (form.count > 0 && base === null) {
    setBase(saved.version);
  }
  const values = form.values;
  const changed = form.isChanged;

  const o = orgValues(org);
  const { locked, vault, errors } = check(values, org);
  // The API has the last word, in case it knows a rule this page doesn't,
  // such as the passwordLifetime policies of the Team's Entra tenants.
  const refused = form.errorOf(PART);
  if (refused instanceof ValidationFailedError) {
    for (const v of refused.violations) {
      const list = (errors[v.field] ??= []);
      if (!list.includes(v.message)) list.push(v.message);
    }
  }
  // What the API says about the default Key Vault goes under its row, until
  // it changes. It can be tried again as it is.
  if (refused instanceof ApiError && vaultErrorCodes.includes(refused.code)) {
    const list = (errors[values.vault.choice?.kind === "uri" ? "vaultUri" : "vault"] ??= []);
    if (!list.includes(refused.message)) list.push(refused.message);
  }
  // What the Locks ticked since the last save clear.
  const locking = new Set<string>(
    fields.flatMap(({ field }) => (locked[field] && !saved.locked[field] ? [field] : [])),
  );
  const clearing = (overrides.data?.overrides ?? []).filter((x) => locking.has(x.field));
  // What a Lock of the default Key Vault leaves where it is: the bindings
  // on other vaults.
  const { choice, uri } = values.vault;
  const chosenId = choice?.kind === "registered" ? choice.id : undefined;
  const chosen = vaults.vaults.find((v) => v.id === chosenId);
  const onChosen = (v: { registeredVaultId: string | null; vaultUri: string }) =>
    chosenId !== undefined
      ? v.registeredVaultId === chosenId
      : vaultHost(v.vaultUri) === vaultHost(uri.trim().toLowerCase());
  const lockingVault =
    values.vaultLocked &&
    choice !== null &&
    (!saved.vaultLocked || JSON.stringify(vault) !== JSON.stringify(parse(savedValues, org).vault));
  const elsewhere = lockingVault
    ? (overrides.data?.bindingVaults ?? [])
        .filter((v) => !onChosen(v))
        .reduce((n, v) => n + v.bindings, 0)
    : 0;

  /**
   * A value's Lock, unless the Organization Locks it. Ticking it on a blank
   * value fills in the one in force, the Organization's, so the Lock has a
   * value to hold.
   */
  const lock = ({ key, lock: lockKey }: Value, name: string) =>
    o[key].locked
      ? undefined
      : {
          locked: values[lockKey],
          label: `Lock the ${name}`,
          changed: changed(lockKey),
          onChange: (on: boolean) => {
            form.set(lockKey, on);
            const inForce = String(o[key].days);
            const before = filledByLock.get(key);
            if (on && values[key].trim() === "") {
              form.set(key, inForce);
              setFilledByLock((was) => new Map(was).set(key, values[key]));
            } else if (!on && before !== undefined && values[key] === inForce) {
              // Unticked, it puts back what it filled in over.
              form.set(key, before);
            }
            if (!on) unfill(key);
          },
        };

  /** The help of a value the Organization Locks, which the Team can't change. */
  const lockedHelp = (days: number): ReactNode => (
    <span className="inline-flex items-center gap-1">
      <Lock aria-hidden size={12} />
      Locked by the Organization defaults. Every Team uses {days} days.
    </span>
  );
  const days = (
    value: Value & { key: "threshold" | "headsUp" | "deletionWarning" },
    label: string,
    help: string,
  ) => {
    const { key, field } = value;
    const inOrg = o[key];
    return (
      <DaysSetting
        label={label}
        help={
          inOrg.locked
            ? lockedHelp(inOrg.days)
            : `${help} Organization default: ${String(inOrg.days)}.`
        }
        value={inOrg.locked ? String(inOrg.days) : values[key]}
        disabled={inOrg.locked}
        placeholder={`Organization default: ${String(inOrg.days)}`}
        width="max-w-56"
        changed={changed(key)}
        errors={errors[field]}
        lock={lock(value, label.replace(/ \(days\)$/, "").toLowerCase())}
        onChange={(text) => {
          unfill(key);
          form.set(key, text);
        }}
      />
    );
  };
  const [lifetime, threshold, headsUp, deletionWarning] = fields;

  return (
    <SettingsForm
      form={form}
      label={`Team defaults of ${teamName}`}
      place={`the ${teamName} Team’s Defaults tab`}
    >
      <Card
        title={title}
        description={intro}
        footer={<FormStatus changed={form.count > 0} defaults={saved} />}
      >
        <Setting
          label="Key Vault for new Rotation bindings"
          group
          changed={changed("vault")}
          help={`The Registered vaults shared with ${teamName}.${
            vaults.unregisteredVaultsAllowed
              ? ""
              : ` ${orgName} only allows Registered vaults, so there’s no vault URI to enter.`
          } A binding already elsewhere stays there.`}
          errors={errors.vault}
          lock={{
            locked: values.vaultLocked,
            label: "Lock the Key Vault",
            changed: changed("vaultLocked"),
            onChange: (on) => {
              form.set("vaultLocked", on);
            },
          }}
          input={(props) => (
            <VaultPicker
              teamName={teamName}
              vaults={vaults.vaults}
              kept={keptVault(
                vaults.vaults,
                saved.vault?.registeredVault
                  ? { registeredVault: saved.vault.registeredVault, vaultUri: saved.vault.vaultUri }
                  : undefined,
              )}
              anotherAllowed={vaults.unregisteredVaultsAllowed}
              none={{ label: "No default", help: "Whoever creates a binding chooses." }}
              choice={choice}
              onChoose={(c) => {
                form.set("vault", { choice: c, uri });
              }}
              uri={uri}
              onUriChange={(u) => {
                form.set("vault", { choice, uri: u });
              }}
              error={errors.vault?.[0]}
              uriError={errors.vaultUri?.[0]}
              help=""
              id={props.id}
              labelledBy={props["aria-labelledby"]}
              describedBy={props["aria-describedby"]}
            />
          )}
        >
          {elsewhere > 0 && (
            <Callout
              tone="info"
              className="mt-2"
              title={`${plural(elsewhere, "Rotation binding")} ${elsewhere === 1 ? "writes" : "write"} to another vault.`}
            >
              <p>
                A Lock on the Key Vault leaves{" "}
                {elsewhere === 1 ? "it where it is" : "them where they are"}. Moving one will need{" "}
                {chosen?.name ?? vaultHost(uri.trim().toLowerCase())}.
              </p>
            </Callout>
          )}
        </Setting>
        <Setting
          label="Lifetime"
          help={
            o.lifetime.locked
              ? lockedHelp(o.lifetime.days)
              : "How long each new client secret stays valid."
          }
          changed={changed("lifetime")}
          errors={errors.lifetimeDays}
          lock={lock(lifetime, "Lifetime")}
          input={(props) => (
            <Select
              {...props}
              className="max-w-56"
              disabled={o.lifetime.locked}
              value={o.lifetime.locked ? String(o.lifetime.days) : values.lifetime}
              onChange={(e) => {
                unfill("lifetime");
                form.set("lifetime", e.target.value);
              }}
            >
              {o.lifetime.locked ? (
                <option value={o.lifetime.days}>{o.lifetime.days} days</option>
              ) : (
                <>
                  <option value="">{`Organization default (${String(o.lifetime.days)} days)`}</option>
                  {lifetimeChoices(org, values.lifetime).map((d) => (
                    <option key={d} value={d}>
                      {d} days
                    </option>
                  ))}
                </>
              )}
            </Select>
          )}
        />
        {days(
          threshold,
          "Rotation threshold (days)",
          "How many days before the current client secret expires Lookout rotates it.",
        )}
        {days(
          headsUp,
          "Heads-up offset (days)",
          "How many days before a managed client secret expires the Heads-up goes out.",
        )}
        {days(
          deletionWarning,
          "Deletion-warning offset (days)",
          "How many days before a superseded client secret expires the Deletion warning goes out.",
        )}
        {clearing.length > 0 && (
          <Callout
            tone="warning"
            className="mt-4"
            title={`Locking clears ${plural(clearing.length, "override")}:`}
          >
            <ul aria-label="Overrides the Lock clears" className="list-disc pl-4">
              {clearing.map((x) => (
                <li key={`${x.id} ${x.field}`}>{describeOverride(x, x.days)}</li>
              ))}
            </ul>
            <p className="mt-1">
              Every Rotation binding of {teamName} then uses the Locked value. The audit log records
              each override, so it can be set again after unlocking.
            </p>
          </Callout>
        )}
      </Card>
    </SettingsForm>
  );
}

/**
 * Who changed the Team's defaults after this form opened them, once the
 * reload after the conflict has brought theirs, for the bar's warning.
 */
function TheirChange({
  orgSlug,
  teamId,
  opened,
}: {
  orgSlug: string;
  teamId: string;
  /** The version the form had when its save was refused. */
  opened: number;
}) {
  const theirs = useQuery(teamRotationDefaultsQuery(orgSlug, teamId)).data;
  if (!theirs || theirs.version <= opened || !theirs.updatedAt) {
    return <>Someone changed the Team defaults after you opened them.</>;
  }
  return (
    <>
      {theirs.updatedBy?.displayName ?? "Someone"} changed the Team defaults at{" "}
      <Time at={theirs.updatedAt} timeOnly />, after you opened them.
    </>
  );
}

/**
 * The Lifetimes the Team may choose: the Organization's allowed ones, and
 * one it chose before that the Organization no longer allows, so the form
 * shows what's saved, and says why it can't stay.
 */
function lifetimeChoices(org: OrganizationDefaults, chosen: string): LifetimeDays[] {
  const allowed = [...org.lifetime.allowedDays];
  const n = Number(chosen) as LifetimeDays;
  if (chosen !== "" && !allowed.includes(n)) allowed.push(n);
  return allowed.sort((a, b) => a - b);
}

/**
 * The card's footer: what's saved, who last changed it and when, and while
 * the form differs from it, that it's not saved yet, and what follows.
 */
function FormStatus({ changed, defaults }: { changed: boolean; defaults: TeamRotationDefaults }) {
  return (
    <p className="text-sm text-fg-2">
      {defaults.updatedAt ? (
        <>
          Last changed{defaults.updatedBy ? ` by ${defaults.updatedBy.displayName}` : ""},{" "}
          <Time at={defaults.updatedAt} />.
        </>
      ) : (
        "Every value follows the Organization default."
      )}
      {changed && (
        <>
          {" "}
          <span className="font-medium text-fg">Not saved yet.</span> Rotation bindings that follow
          a value change with it.
        </>
      )}
    </p>
  );
}
