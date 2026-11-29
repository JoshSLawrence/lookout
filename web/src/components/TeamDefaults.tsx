import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Lock } from "lucide-react";
import { useId, useState, type ReactNode } from "react";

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
  Button,
  Callout,
  Card,
  DaysSetting,
  ErrorAlert,
  Select,
  Setting,
  Skeleton,
  Time,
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
  if (team.isError || org.isError || vaults.isError) {
    return (
      <>
        <ErrorAlert error={team.error} />
        <ErrorAlert error={org.error} />
        <ErrorAlert error={vaults.error} />
      </>
    );
  }
  if (!team.data || !org.data) return <PanelSkeleton />;
  if (!team.data.canManage) return <TeamDefaultsSummary defaults={team.data} />;
  if (!vaults.data) return <PanelSkeleton />;
  return (
    <TeamDefaultsForm
      key={teamId}
      orgSlug={orgSlug}
      teamId={teamId}
      teamName={teamName}
      saved={team.data}
      org={org.data}
      vaults={vaults.data}
    />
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
 * What the person has typed, blank to follow the Organization default, and
 * which values they Lock.
 */
interface Draft {
  lifetime: string;
  threshold: string;
  headsUp: string;
  deletionWarning: string;
  locked: TeamDefaultLocks;
  /** The default Key Vault: null for none, and for a vault URI, vaultUri. */
  vault: VaultChoice;
  vaultUri: string;
  vaultLocked: boolean;
}

const fields = [
  ["lifetime", "lifetimeDays"],
  ["threshold", "rotationThresholdDays"],
  ["headsUp", "headsUpOffsetDays"],
  ["deletionWarning", "deletionWarningOffsetDays"],
] as const;

function draftOf(d: Pick<TeamRotationDefaults, "own" | "locked" | "vault" | "vaultLocked">): Draft {
  const text = (n: number | null | undefined) => (n === null || n === undefined ? "" : String(n));
  const r = d.vault?.registeredVault;
  return {
    lifetime: text(d.own.lifetimeDays),
    threshold: text(d.own.rotationThresholdDays),
    headsUp: text(d.own.headsUpOffsetDays),
    deletionWarning: text(d.own.deletionWarningOffsetDays),
    locked: { ...d.locked },
    vault: r ? { kind: "registered", id: r.id } : d.vault ? { kind: "uri" } : null,
    vaultUri: d.vault && !r ? d.vault.vaultUri : "",
    vaultLocked: d.vaultLocked,
  };
}

/** Each Organization default, by the draft's name for it. */
function orgValues(d: OrganizationDefaults) {
  return {
    lifetime: d.lifetime,
    threshold: d.rotationThreshold,
    headsUp: d.headsUpOffset,
    deletionWarning: d.deletionWarningOffset,
  };
}

const notANumber =
  "Enter a whole number of days, or leave it blank to follow the Organization default.";

/**
 * The Team's own values and Locks, from the draft, or a message per field
 * that isn't a number. One the Organization Locks is never sent, nor a Lock
 * of it: the Team can't set it.
 */
function parse(draft: Draft, org: OrganizationDefaults) {
  const o = orgValues(org);
  const own: TeamDefaultValues = {};
  const locked: TeamDefaultLocks = { ...draft.locked };
  const errors: Record<string, string[]> = {};
  for (const [key, field] of fields) {
    const text = draft[key].trim();
    if (o[key].locked) locked[field] = false;
    if (o[key].locked || text === "") {
      own[field] = null;
      continue;
    }
    if (!/^\d{1,4}$/.test(text)) {
      errors[field] = [notANumber];
      continue;
    }
    own[field] = Number(text);
  }
  if (draft.vault?.kind === "uri") {
    const problem = vaultUriProblem(draft.vaultUri);
    if (problem) errors.vaultUri = [problem];
  }
  if (draft.vaultLocked && draft.vault === null) {
    errors.vault = [
      "Choose a Key Vault to Lock it, or leave it unlocked for whoever creates a binding to choose.",
    ];
  }
  const vault: SetTeamRotationDefaultsRequest["vault"] =
    draft.vault === null
      ? null
      : draft.vault.kind === "registered"
        ? { registeredVaultId: draft.vault.id }
        : { vaultUri: draft.vaultUri.trim() };
  return { own, locked, vault, vaultLocked: draft.vaultLocked, errors };
}

/** The error codes about the default Key Vault, which its row shows. */
const vaultErrorCodes = [
  "vault_not_available",
  "unregistered_vaults_not_allowed",
  "invalid_vault_uri",
  "invalid_vault",
];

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
  const unsavedId = useId();
  const [draft, setDraft] = useState(() => draftOf(saved));
  const [savedNow, setSavedNow] = useState(false);
  // What locking a value would clear. If it doesn't load, the tab can't
  // say, but saving still works.
  const overrides = useQuery(teamRotationOverridesQuery(orgSlug, teamId));
  const orgName = useQuery(orgQuery(orgSlug)).data?.name ?? "This Organization";
  const save = useMutation({
    mutationFn: (change: Omit<SetTeamRotationDefaultsRequest, "version">) =>
      setTeamRotationDefaults(orgSlug, teamId, change, saved.version),
    onSuccess: async (d) => {
      setDraft(draftOf(d));
      queryClient.setQueryData(teamRotationDefaultsQuery(orgSlug, teamId).queryKey, d);
      // Every binding of the Team that follows a value changed with it, and
      // a Lock cleared the overrides of it.
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] }),
        queryClient.invalidateQueries({
          queryKey: teamRotationOverridesQuery(orgSlug, teamId).queryKey,
        }),
        queryClient.invalidateQueries({ queryKey: teamKeyVaultsQuery(orgSlug, teamId).queryKey }),
      ]);
    },
  });
  const update = (change: Partial<Draft>) => {
    setDraft((d) => ({ ...d, ...change }));
    setSavedNow(false);
    save.reset();
  };

  const o = orgValues(org);
  const { own, locked, vault, vaultLocked, errors } = parse(draft, org);
  if (Object.keys(errors).length === 0) {
    const team = Object.fromEntries(Object.entries(own).filter(([, v]) => v !== null));
    for (const v of validateTeamDefaults(org, { ...team, locked }).violations) {
      (errors[v.field] ??= []).push(v.message);
    }
  }
  // The API has the last word, in case it knows a rule this page doesn't,
  // such as the passwordLifetime policies of the Team's Entra tenants.
  if (save.error instanceof ValidationFailedError) {
    for (const v of save.error.violations) {
      const list = (errors[v.field] ??= []);
      if (!list.includes(v.message)) list.push(v.message);
    }
  }
  // What the API says about the default Key Vault goes under its row, until
  // it changes. It can be tried again as it is.
  const vaultRefused = save.error instanceof ApiError && vaultErrorCodes.includes(save.error.code);
  const invalid = Object.keys(errors).length > 0;
  if (vaultRefused && save.error) {
    (errors[draft.vault?.kind === "uri" ? "vaultUri" : "vault"] ??= []).push(save.error.message);
  }
  const changed = JSON.stringify(draft) !== JSON.stringify(draftOf(saved));
  // What the Locks ticked since the last save clear.
  const locking = new Set<string>(
    fields.flatMap(([, field]) => (locked[field] && !saved.locked[field] ? [field] : [])),
  );
  const clearing = (overrides.data?.overrides ?? []).filter((x) => locking.has(x.field));
  // What a Lock of the default Key Vault leaves where it is: the bindings
  // on other vaults.
  const chosenId = draft.vault?.kind === "registered" ? draft.vault.id : undefined;
  const chosen = vaults.vaults.find((v) => v.id === chosenId);
  const onChosen = (v: { registeredVaultId: string | null; vaultUri: string }) =>
    chosenId !== undefined
      ? v.registeredVaultId === chosenId
      : vaultHost(v.vaultUri) === vaultHost(draft.vaultUri.trim().toLowerCase());
  const lockingVault =
    draft.vaultLocked &&
    draft.vault !== null &&
    (!saved.vaultLocked ||
      JSON.stringify(vault) !== JSON.stringify(parse(draftOf(saved), org).vault));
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
  const lock = (
    key: (typeof fields)[number][0],
    field: (typeof fields)[number][1],
    name: string,
  ) =>
    o[key].locked
      ? undefined
      : {
          locked: draft.locked[field],
          label: `Lock the ${name}`,
          onChange: (on: boolean) => {
            update({
              locked: { ...draft.locked, [field]: on },
              ...(on && draft[key].trim() === "" ? { [key]: String(o[key].days) } : {}),
            });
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
    key: "threshold" | "headsUp" | "deletionWarning",
    field: (typeof fields)[number][1],
    label: string,
    help: string,
  ) => {
    const value = o[key];
    return (
      <DaysSetting
        label={label}
        help={
          value.locked
            ? lockedHelp(value.days)
            : `${help} Organization default: ${String(value.days)}.`
        }
        value={value.locked ? String(value.days) : draft[key]}
        disabled={value.locked}
        placeholder={`Organization default: ${String(value.days)}`}
        width="max-w-56"
        errors={errors[field]}
        lock={lock(key, field, label.replace(/ \(days\)$/, "").toLowerCase())}
        onChange={(text) => {
          update({ [key]: text });
        }}
      />
    );
  };

  return (
    <form
      noValidate
      aria-label={`Team defaults of ${teamName}`}
      onSubmit={(e) => {
        e.preventDefault();
        if (invalid || !changed) return;
        save.mutate(
          { own, locked, vault, vaultLocked },
          {
            onSuccess: () => {
              setSavedNow(true);
            },
          },
        );
      }}
    >
      <Card
        title={title}
        description={intro}
        footer={
          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <Button
                type="submit"
                variant="primary"
                disabled={invalid || !changed}
                loading={save.isPending}
                loadingLabel="Saving…"
                aria-describedby={changed ? unsavedId : undefined}
              >
                Save Team defaults
              </Button>
              <FormStatus
                changed={changed}
                savedNow={savedNow}
                defaults={saved}
                unsavedId={unsavedId}
              />
            </div>
            {!(save.error instanceof ValidationFailedError) && !vaultRefused && (
              <ErrorAlert error={save.error} />
            )}
          </div>
        }
      >
        <Setting
          label="Key Vault for new Rotation bindings"
          group
          help={`The Registered vaults shared with ${teamName}.${
            vaults.unregisteredVaultsAllowed
              ? ""
              : ` ${orgName} only allows Registered vaults, so there’s no vault URI to enter.`
          } A binding already elsewhere stays there.`}
          errors={errors.vault}
          lock={{
            locked: draft.vaultLocked,
            label: "Lock the Key Vault",
            onChange: (on) => {
              update({ vaultLocked: on });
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
              choice={draft.vault}
              onChoose={(c) => {
                update({ vault: c });
              }}
              uri={draft.vaultUri}
              onUriChange={(uri) => {
                update({ vaultUri: uri });
              }}
              error={errors.vault?.[0]}
              uriError={errors.vaultUri?.[0]}
              help=""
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
                {chosen?.name ?? vaultHost(draft.vaultUri.trim().toLowerCase())}.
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
          errors={errors.lifetimeDays}
          lock={lock("lifetime", "lifetimeDays", "Lifetime")}
          input={(props) => (
            <Select
              {...props}
              className="max-w-56"
              disabled={o.lifetime.locked}
              value={o.lifetime.locked ? String(o.lifetime.days) : draft.lifetime}
              onChange={(e) => {
                update({ lifetime: e.target.value });
              }}
            >
              {o.lifetime.locked ? (
                <option value={o.lifetime.days}>{o.lifetime.days} days</option>
              ) : (
                <>
                  <option value="">{`Organization default (${String(o.lifetime.days)} days)`}</option>
                  {lifetimeChoices(org, draft.lifetime).map((d) => (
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
          "threshold",
          "rotationThresholdDays",
          "Rotation threshold (days)",
          "How many days before the current client secret expires Lookout rotates it.",
        )}
        {days(
          "headsUp",
          "headsUpOffsetDays",
          "Heads-up offset (days)",
          "How many days before a managed client secret expires the Heads-up goes out.",
        )}
        {days(
          "deletionWarning",
          "deletionWarningOffsetDays",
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
    </form>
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
 * Beside Save: what's saved, who last changed it and when, and while the
 * form differs from it, that it's not saved yet, in the element unsavedId
 * names, which describes Save. Once saved, that it is, and what follows.
 */
function FormStatus({
  changed,
  savedNow,
  defaults,
  unsavedId,
}: {
  changed: boolean;
  savedNow: boolean;
  defaults: TeamRotationDefaults;
  unsavedId: string;
}) {
  if (savedNow && !changed) {
    return (
      <p role="status" className="text-sm text-fg-2">
        Saved. Rotation bindings that follow a value use the new one from their next rotation.
      </p>
    );
  }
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
          <span id={unsavedId} className="font-medium text-fg">
            Not saved yet.
          </span>{" "}
          Rotation bindings that follow a value change with it.
        </>
      )}
    </p>
  );
}
