import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type ReactNode } from "react";

import {
  ApiError,
  ValidationFailedError,
  type AppRegistration,
  type AppRegistrationDefault,
  type AppRegistrationDetail,
  type BindingOverrides,
  type EntraTenant,
  type ManagedClientSecret,
  type OrganizationDefaults,
  type RotationBinding,
} from "../api/client";
import {
  createRotationBinding,
  forceCleanup,
  forceRotation,
  orgDefaultsQuery,
  repairRotationBinding,
  setAppRegistrationDefault,
  updateRotationBinding,
} from "../api/queries";
import {
  defaultKeyVaultSecretName,
  keyVaultSecretNameProblem,
  parseRecipients,
  recipientsProblem,
  vaultUriProblem,
  whyNotRotatable,
} from "../bindings";
import { bindingStateLabel, describeCleanup, describeExpiry } from "../labels";
import { resolve, type Overrides, type TenantPolicy } from "../rotationPolicy";
import { NOTE_MAX_LENGTH, NoteEditor } from "./NoteEditor";
import { Badge, Button, ErrorAlert, Loading, Notice, Time, inputStyles } from "./ui";

/** The Entra tenant's passwordLifetime policy, as resolve takes it. */
function policyOf(tenant?: EntraTenant): TenantPolicy {
  const p = tenant?.passwordLifetime;
  return p?.status === "set" && p.days !== null
    ? { entraTenant: tenant?.displayName, maxPasswordLifetimeDays: p.days }
    : {};
}

/** After a change, reload what shows bindings. */
function useReload(orgSlug: string) {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
}

/**
 * An app registration's Rotation bindings, its app registration default,
 * and, for its Team owners and Organization admins, creating, editing,
 * forcing rotations and cleanups, and repairing Broken bindings.
 */
export function RotationBindings({
  orgSlug,
  detail,
  tenant,
}: {
  orgSlug: string;
  detail: AppRegistrationDetail;
  tenant?: EntraTenant;
}) {
  const { appRegistration: app, bindings, canManageBindings: canManage } = detail;
  const defaults = useQuery(orgDefaultsQuery(orgSlug));
  const [creating, setCreating] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const blocked = whyNotRotatable(app, tenant);
  const policy = policyOf(tenant);

  return (
    <section aria-labelledby="bindings-heading" className="mt-8">
      <h3 id="bindings-heading" className="text-base font-semibold text-stone-900">
        Rotation bindings
      </h3>
      <p className="mt-1 text-sm text-stone-600">
        Each rotates one of this app registration’s client secrets into a Key Vault secret before it
        expires. Lookout writes the new value to the vault and never keeps it.
      </p>
      {blocked && <p className="mt-2 text-sm text-stone-600">{blocked}</p>}
      {message && (
        <p role="status" className="mt-2 text-sm text-green-800">
          {message}
        </p>
      )}
      {canManage && !blocked && !creating && (
        <Button
          variant="primary"
          className="mt-3"
          onClick={() => {
            setMessage(null);
            setCreating(true);
          }}
        >
          Create a Rotation binding
        </Button>
      )}
      {creating && defaults.isPending && <Loading />}
      <ErrorAlert error={defaults.error} />
      {creating && defaults.data && (
        <BindingForm
          orgSlug={orgSlug}
          app={app}
          defaults={defaults.data}
          appDefault={detail.appRegistrationDefault}
          policy={policy}
          onDone={(text) => {
            setCreating(false);
            setMessage(text);
          }}
          onCancel={() => {
            setCreating(false);
          }}
        />
      )}
      {bindings.length === 0 ? (
        <p className="mt-3 text-sm text-stone-500">No Rotation bindings.</p>
      ) : (
        <ul className="mt-3 space-y-3">
          {bindings.map((b) => (
            <BindingCard
              key={b.id}
              orgSlug={orgSlug}
              app={app}
              binding={b}
              canManage={canManage && !blocked}
              canEditNotes={detail.canEditNotes}
              defaults={defaults.data}
              policy={policy}
            />
          ))}
        </ul>
      )}
      {canManage && (
        <AppDefaultEditor
          orgSlug={orgSlug}
          app={app}
          saved={detail.appRegistrationDefault}
          defaults={defaults.data}
          policy={policy}
        />
      )}
    </section>
  );
}

function BindingCard({
  orgSlug,
  app,
  binding: b,
  canManage,
  canEditNotes,
  defaults,
  policy,
}: {
  orgSlug: string;
  app: AppRegistration;
  binding: RotationBinding;
  canManage: boolean;
  canEditNotes: boolean;
  defaults?: OrganizationDefaults;
  policy: TenantPolicy;
}) {
  const reload = useReload(orgSlug);
  const [editing, setEditing] = useState(false);
  const [repairing, setRepairing] = useState(false);
  // The superseded client secret whose forced cleanup is being confirmed.
  const [cleaning, setCleaning] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const force = useMutation({
    mutationFn: () => forceRotation(orgSlug, app.id, b.id),
    onSuccess: async () => {
      setMessage("Rotation queued. Lookout rotates it within a minute; reload to see it.");
      await reload();
    },
  });
  const name = `${b.keyVaultSecretName} in ${b.vaultUri}`;
  const e = b.effective;

  return (
    <li
      aria-label={`Rotation binding ${b.keyVaultSecretName}`}
      className="rounded-md border border-stone-200 p-4 text-sm"
    >
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium text-stone-900">{b.keyVaultSecretName}</span>
        <code className="text-stone-600">{b.vaultUri}</code>
        <Badge>{bindingStateLabel[b.state]}</Badge>
        {b.rotationQueued && <Badge>Rotation queued</Badge>}
      </div>
      {b.state === "failing" && b.lastError && (
        <Notice>
          Rotation is failing ({b.consecutiveFailures} in a row
          {b.failingSince && (
            <>
              , since <Time at={b.failingSince} />
            </>
          )}
          ): {b.lastError}
        </Notice>
      )}
      {b.state === "broken" && (
        <Notice>
          Broken
          {b.brokenAt && (
            <>
              {" "}
              since <Time at={b.brokenAt} />
            </>
          )}
          : its current client secret no longer exists in Entra. Something outside Lookout removed
          it, so the value in {b.keyVaultSecretName} no longer works. Lookout doesn’t rotate it or
          clean up its superseded client secrets on schedule until a Team owner repairs it: rotate
          now, or adopt another client secret whose value the vault already holds.
        </Notice>
      )}
      {b.state === "paused" && (
        <Notice>
          Paused
          {b.pausedAt && (
            <>
              {" "}
              since <Time at={b.pausedAt} />
            </>
          )}
          : the app registration was deleted in Entra, so nothing rotates or is cleaned up. Restore
          it in Entra within 30 days of its deletion and the binding resumes; after that, Lookout
          drops it.
        </Notice>
      )}
      {b.state !== "failing" && b.lastError && (
        <p className="mt-2 text-amber-900">Last rotation failed: {b.lastError}</p>
      )}
      {b.invalidReason && <Notice>{b.invalidReason}</Notice>}
      {b.warning && <p className="mt-2 text-amber-900">{b.warning}</p>}

      <dl className="mt-3 grid gap-x-6 gap-y-1 sm:grid-cols-[max-content_1fr]">
        <dt className="text-stone-500">Current client secret</dt>
        <dd className="text-stone-900">
          {b.currentClientSecret ? <ClientSecretLine secret={b.currentClientSecret} /> : "None"}
        </dd>
        <dt className="text-stone-500">Superseded client secrets</dt>
        <dd className="text-stone-900">
          {b.supersededClientSecrets.length === 0 ? (
            "None"
          ) : (
            <ul
              aria-label={`Superseded client secrets of ${b.keyVaultSecretName}`}
              className="space-y-1"
            >
              {b.supersededClientSecrets.map((s) => (
                <li key={s.keyId}>
                  <ClientSecretLine secret={s} superseded />
                  {s.cleanupQueued && (
                    <>
                      {" "}
                      <Badge>Cleanup queued</Badge>
                    </>
                  )}
                  {s.cleanupError && (
                    <span className="block text-amber-900">
                      Last cleanup failed: {s.cleanupError}
                    </span>
                  )}
                  {canManage && cleaning !== s.keyId && (
                    <Button
                      variant="danger"
                      className="ml-2"
                      aria-label={`Clean up ${secretName(s)}`}
                      onClick={() => {
                        setMessage(null);
                        setCleaning(s.keyId);
                      }}
                    >
                      Clean up
                    </Button>
                  )}
                  {cleaning === s.keyId && (
                    <ForcedCleanupForm
                      orgSlug={orgSlug}
                      app={app}
                      binding={b}
                      secret={s}
                      onDone={(text) => {
                        setCleaning(null);
                        setMessage(text);
                      }}
                      onCancel={() => {
                        setCleaning(null);
                      }}
                    />
                  )}
                </li>
              ))}
            </ul>
          )}
        </dd>
        {e && (
          <>
            <dt className="text-stone-500">Rotation</dt>
            <dd className="text-stone-900">
              {e.rotationThresholdDays} days before expiry, to a client secret valid for{" "}
              {e.lifetimeDays} days. Heads-up {e.headsUpOffsetDays} days, Deletion warning{" "}
              {e.deletionWarningOffsetDays} days before expiry.
            </dd>
          </>
        )}
        <dt className="text-stone-500">Extra recipients</dt>
        <dd className="text-stone-900">
          {b.extraRecipients.length === 0 ? "None" : b.extraRecipients.join(", ")}
        </dd>
        <dt className="text-stone-500">Last rotated</dt>
        <dd className="text-stone-900">
          {b.lastRotatedAt ? <Time at={b.lastRotatedAt} /> : "Not yet"}
        </dd>
      </dl>

      {canManage && !editing && (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button
            aria-label={`Force rotation of ${b.keyVaultSecretName}`}
            disabled={force.isPending}
            onClick={() => {
              setMessage(null);
              force.mutate();
            }}
          >
            {force.isPending ? "Queuing…" : "Force rotation"}
          </Button>
          <Button
            aria-label={`Edit ${b.keyVaultSecretName}`}
            onClick={() => {
              setMessage(null);
              setEditing(true);
            }}
          >
            Edit
          </Button>
          {b.state === "broken" && !repairing && (
            <Button
              variant="primary"
              aria-label={`Repair ${b.keyVaultSecretName}`}
              onClick={() => {
                setMessage(null);
                setRepairing(true);
              }}
            >
              Repair
            </Button>
          )}
        </div>
      )}
      {repairing && b.state === "broken" && (
        <RepairForm
          orgSlug={orgSlug}
          app={app}
          binding={b}
          onDone={(text) => {
            setRepairing(false);
            setMessage(text);
          }}
          onCancel={() => {
            setRepairing(false);
          }}
        />
      )}
      {message && (
        <p role="status" className="mt-2 text-green-800">
          {message}
        </p>
      )}
      <ErrorAlert error={force.error} />
      {editing && defaults && (
        <BindingForm
          orgSlug={orgSlug}
          app={app}
          binding={b}
          defaults={defaults}
          policy={policy}
          onDone={(text) => {
            setEditing(false);
            setMessage(text);
          }}
          onCancel={() => {
            setEditing(false);
          }}
        />
      )}
      <div className="mt-3 border-t border-stone-100 pt-3">
        <NoteEditor
          orgSlug={orgSlug}
          appRegistrationId={app.id}
          bindingId={b.id}
          note={b.note}
          canEdit={canEditNotes}
          label={`Note on the Rotation binding ${name}`}
        />
      </div>
    </li>
  );
}

/** How a managed client secret is named: its display name, or its key ID. */
function secretName(s: ManagedClientSecret): string {
  return s.displayName ?? s.keyId;
}

/**
 * Confirms the forced cleanup of a superseded client secret: it shows what
 * will be deleted from Entra, and the person types the app registration's
 * name before Lookout queues it.
 */
function ForcedCleanupForm({
  orgSlug,
  app,
  binding: b,
  secret: s,
  onDone,
  onCancel,
}: {
  orgSlug: string;
  app: AppRegistration;
  binding: RotationBinding;
  secret: ManagedClientSecret;
  onDone: (message: string) => void;
  onCancel: () => void;
}) {
  const reload = useReload(orgSlug);
  const [typed, setTyped] = useState("");
  const id = useId();
  const clean = useMutation({
    mutationFn: () => forceCleanup(orgSlug, app.id, b.id, s.keyId, typed),
    onSuccess: async () => {
      await reload();
      onDone(
        `Cleanup queued. Lookout deletes ${secretName(s)} from Entra within a minute; reload to see it.`,
      );
    },
  });
  return (
    <form
      aria-label={`Delete the superseded client secret ${secretName(s)}`}
      className="mt-2 space-y-3 rounded-md border border-red-200 bg-red-50 p-4"
      onSubmit={(ev) => {
        ev.preventDefault();
        if (typed === app.displayName) clean.mutate();
      }}
    >
      <p className="text-stone-800">
        Delete this superseded client secret from {app.displayName} in Entra now, before it expires?
        Anything still signing in with it stops working at once. This can’t be undone.
      </p>
      <dl className="grid gap-x-6 gap-y-1 sm:grid-cols-[max-content_1fr]">
        <dt className="text-stone-500">Display name</dt>
        <dd className="text-stone-900">{s.displayName ?? "None"}</dd>
        <dt className="text-stone-500">Key ID</dt>
        <dd className="text-stone-900">
          <code>{s.keyId}</code>
        </dd>
        <dt className="text-stone-500">Hint</dt>
        <dd className="text-stone-900">{s.hint ? <code>{s.hint}…</code> : "None"}</dd>
        <dt className="text-stone-500">Expiry</dt>
        <dd className="text-stone-900">
          {s.endAt ? <Time at={s.endAt} /> : "No expiry"} ({describeExpiry(s.endAt)})
        </dd>
      </dl>
      <div>
        <label htmlFor={id} className="block font-medium text-stone-800">
          App registration name
        </label>
        <p id={`${id}-help`} className="text-stone-600">
          Type {app.displayName} to confirm.
        </p>
        <input
          id={id}
          aria-describedby={`${id}-help`}
          value={typed}
          autoComplete="off"
          className={`${inputStyles} mt-1 w-full`}
          onChange={(ev) => {
            setTyped(ev.target.value);
          }}
        />
      </div>
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          variant="danger"
          disabled={typed !== app.displayName || clean.isPending}
        >
          {clean.isPending ? "Queuing…" : "Delete from Entra"}
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
      <ErrorAlert error={clean.error} />
    </form>
  );
}

/**
 * Repairs a Broken binding: rotate now, writing a new client secret to the
 * vault, or adopt another client secret whose value the vault already
 * holds.
 */
function RepairForm({
  orgSlug,
  app,
  binding: b,
  onDone,
  onCancel,
}: {
  orgSlug: string;
  app: AppRegistration;
  binding: RotationBinding;
  onDone: (message: string) => void;
  onCancel: () => void;
}) {
  const reload = useReload(orgSlug);
  // Only unmanaged client secrets: never one a binding tracks, or one a
  // rotation has created and may yet remove.
  const candidates = app.clientSecrets.filter((s) => !s.managed);
  const [clientSecretId, setClientSecretId] = useState(candidates.at(0)?.id ?? "");
  const id = useId();
  const rotate = useMutation({
    mutationFn: () => forceRotation(orgSlug, app.id, b.id),
    onSuccess: async () => {
      await reload();
      onDone(
        "Rotation queued. Once Lookout has written a new client secret to the vault, within a minute, the binding is no longer broken.",
      );
    },
  });
  const adopt = useMutation({
    mutationFn: () => repairRotationBinding(orgSlug, app.id, b.id, clientSecretId),
    onSuccess: async () => {
      await reload();
      onDone(`Repaired ${b.keyVaultSecretName}.`);
    },
  });
  return (
    <form
      aria-label={`Repair ${b.keyVaultSecretName}`}
      className="mt-3 space-y-4 rounded-md border border-stone-200 bg-stone-50 p-4"
      onSubmit={(ev) => {
        ev.preventDefault();
        if (clientSecretId) adopt.mutate();
      }}
    >
      <div>
        <p className="font-medium text-stone-800">Rotate now</p>
        <p className="text-stone-600">
          Lookout creates a new client secret and writes it to {b.keyVaultSecretName}.
        </p>
        <Button
          className="mt-1"
          disabled={rotate.isPending}
          onClick={() => {
            rotate.mutate();
          }}
        >
          {rotate.isPending ? "Queuing…" : "Rotate now"}
        </Button>
        <ErrorAlert error={rotate.error} />
      </div>
      <div>
        <label htmlFor={id} className="block font-medium text-stone-800">
          Or adopt an existing client secret
        </label>
        <p id={`${id}-help`} className="text-stone-600">
          Only if {b.keyVaultSecretName} already holds its value: Lookout can’t check.
        </p>
        {candidates.length === 0 ? (
          <p className="text-stone-600">No unmanaged client secret to adopt.</p>
        ) : (
          <div className="mt-1 flex flex-wrap gap-2">
            <select
              id={id}
              aria-describedby={`${id}-help`}
              value={clientSecretId}
              className={`${inputStyles} min-w-0 flex-1`}
              onChange={(ev) => {
                setClientSecretId(ev.target.value);
              }}
            >
              {candidates.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.displayName ?? s.keyId} · {describeExpiry(s.endAt)}
                </option>
              ))}
            </select>
            <Button type="submit" variant="primary" disabled={!clientSecretId || adopt.isPending}>
              {adopt.isPending ? "Adopting…" : "Adopt as current"}
            </Button>
          </div>
        )}
        <ErrorAlert error={adopt.error} />
      </div>
      <Button onClick={onCancel}>Cancel</Button>
    </form>
  );
}

/**
 * A binding's client secret in one line. A superseded one says when it's
 * cleaned up, which is when it expires, rather than warning that it expires.
 */
function ClientSecretLine({
  secret: s,
  superseded = false,
}: {
  secret: ManagedClientSecret;
  superseded?: boolean;
}) {
  return (
    <span>
      {s.displayName ?? "A client secret Lookout hasn’t synced yet"}{" "}
      <span className="text-stone-500">
        (key ID <code>{s.keyId}</code>
        {s.hint && (
          <>
            , <code>{s.hint}…</code>
          </>
        )}
        ) · {superseded ? describeCleanup(s.endAt) : describeExpiry(s.endAt)}
      </span>
    </span>
  );
}

/** The four values a binding may override, in days, as people type them. */
interface Days {
  lifetime: string;
  threshold: string;
  headsUp: string;
  deletionWarning: string;
}

const dayFields = [
  ["lifetime", "lifetimeDays"],
  ["threshold", "rotationThresholdDays"],
  ["headsUp", "headsUpOffsetDays"],
  ["deletionWarning", "deletionWarningOffsetDays"],
] as const;

/** The Organization default of each value, and whether it's Locked. */
function orgValues(d: OrganizationDefaults) {
  return {
    lifetime: d.lifetime,
    threshold: d.rotationThreshold,
    headsUp: d.headsUpOffset,
    deletionWarning: d.deletionWarningOffset,
  };
}

/**
 * The overrides a binding sends: a value differs from its Organization
 * default, or it's Locked (so the API can say it is). A value equal to an
 * unlocked default follows the default.
 */
function overridesOf(days: Days, d: OrganizationDefaults, blankIsDefault: boolean) {
  const org = orgValues(d);
  const overrides: Overrides & BindingOverrides = {};
  const errors: Record<string, string[]> = {};
  for (const [key, field] of dayFields) {
    const text = days[key].trim();
    if (text === "" && blankIsDefault) continue;
    if (!/^\d{1,4}$/.test(text)) {
      errors[field] = ["Enter a whole number of days."];
      continue;
    }
    const n = Number(text);
    if (n !== org[key].days || org[key].locked) overrides[field] = n;
  }
  return { overrides, errors };
}

/** The violations the API, or resolve, found, by field. */
function addViolations(
  errors: Record<string, string[]>,
  violations: { field: string; message: string }[],
) {
  for (const v of violations) {
    const list = (errors[v.field] ??= []);
    if (!list.includes(v.message)) list.push(v.message);
  }
}

function BindingForm({
  orgSlug,
  app,
  binding,
  defaults,
  appDefault,
  policy,
  onDone,
  onCancel,
}: {
  orgSlug: string;
  app: AppRegistration;
  /** The binding to edit; without one, the form creates one. */
  binding?: RotationBinding;
  defaults: OrganizationDefaults;
  appDefault?: AppRegistrationDefault;
  policy: TenantPolicy;
  onDone: (message: string) => void;
  onCancel: () => void;
}) {
  const reload = useReload(orgSlug);
  const org = orgValues(defaults);
  const unmanaged = app.clientSecrets.filter((s) => !s.managed);
  const start = (key: keyof Days, field: (typeof dayFields)[number][1]): string => {
    if (org[key].locked) return String(org[key].days);
    const own = binding ? binding.overrides[field] : appDefault?.overrides[field];
    return String(own ?? org[key].days);
  };
  const [clientSecretId, setClientSecretId] = useState(unmanaged.at(0)?.id ?? "");
  const [vaultUri, setVaultUri] = useState(binding?.vaultUri ?? appDefault?.vaultUri ?? "");
  const [name, setName] = useState(
    binding?.keyVaultSecretName ?? defaultKeyVaultSecretName(app.displayName),
  );
  const [days, setDays] = useState<Days>({
    lifetime: start("lifetime", "lifetimeDays"),
    threshold: start("threshold", "rotationThresholdDays"),
    headsUp: start("headsUp", "headsUpOffsetDays"),
    deletionWarning: start("deletionWarning", "deletionWarningOffsetDays"),
  });
  const [recipients, setRecipients] = useState(
    (binding?.extraRecipients ?? appDefault?.extraRecipients ?? []).join(", "),
  );
  const [note, setNote] = useState("");
  const [adopt, setAdopt] = useState(false);
  // Set once the API says the Key Vault secret exists and Lookout didn't
  // write it: the person must confirm it may be overwritten.
  const [overwrite, setOverwrite] = useState(false);

  const save = useMutation({
    mutationFn: async () => {
      const body = {
        vaultUri: vaultUri.trim(),
        keyVaultSecretName: name.trim(),
        overrides,
        extraRecipients: parseRecipients(recipients),
        ...(overwrite ? { overwriteExisting: true } : {}),
      };
      if (binding) {
        await updateRotationBinding(orgSlug, app.id, binding.id, body);
        return;
      }
      await createRotationBinding(orgSlug, app.id, {
        ...body,
        clientSecretId,
        adoptCurrentValue: adopt,
        ...(note.trim() ? { note } : {}),
      });
    },
    onSuccess: async () => {
      await reload();
      onDone(
        binding
          ? `Saved ${name.trim()}.`
          : adopt
            ? `Created ${name.trim()}, adopting the client secret as current.`
            : `Created ${name.trim()}. Lookout rotates its client secret into the vault within a minute.`,
      );
    },
  });

  // Inline validation: the API's rules, as people type. The API checks
  // again, and has the last word.
  const { overrides, errors } = overridesOf(days, defaults, false);
  if (Object.keys(errors).length === 0) {
    addViolations(errors, resolve(defaults, overrides, policy).violations);
  }
  const vaultProblem = vaultUriProblem(vaultUri);
  if (vaultProblem) errors.vaultUri = [vaultProblem];
  const nameProblem = keyVaultSecretNameProblem(name);
  if (nameProblem) errors.keyVaultSecretName = [nameProblem];
  const recipientProblem = recipientsProblem(parseRecipients(recipients));
  if (recipientProblem) errors.extraRecipients = [recipientProblem];
  if (!binding && !clientSecretId)
    errors.clientSecretId = ["Choose the client secret to start from."];
  if (note.length > NOTE_MAX_LENGTH)
    errors.note = [`Notes are up to ${String(NOTE_MAX_LENGTH)} characters.`];
  if (save.error instanceof ValidationFailedError) addViolations(errors, save.error.violations);
  const invalid = Object.keys(errors).length > 0;
  const secretExists =
    save.error instanceof ApiError && save.error.code === "key_vault_secret_exists";
  const label = binding ? `Edit ${binding.keyVaultSecretName}` : "Create a Rotation binding";

  const lockNote = (key: keyof Days) =>
    org[key].locked ? "Locked by the Organization defaults." : undefined;

  return (
    <form
      noValidate
      aria-label={label}
      className="mt-3 space-y-4 rounded-md border border-stone-200 bg-stone-50 p-4 text-sm"
      onSubmit={(ev) => {
        ev.preventDefault();
        if (!invalid) save.mutate();
      }}
    >
      {!binding && (
        <Field
          label="Client secret"
          errors={errors.clientSecretId}
          help="The client secret it starts from. Only unmanaged ones can be bound."
        >
          {(props) =>
            unmanaged.length === 0 ? (
              <p className="text-stone-600">
                Every client secret already belongs to a Rotation binding.
              </p>
            ) : (
              <select
                {...props}
                value={clientSecretId}
                onChange={(ev) => {
                  setClientSecretId(ev.target.value);
                }}
                className={`${inputStyles} w-full`}
              >
                {unmanaged.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.displayName ?? s.keyId} · {describeExpiry(s.endAt)}
                  </option>
                ))}
              </select>
            )
          }
        </Field>
      )}
      <Field
        label="Vault URI"
        errors={errors.vaultUri}
        help="The Key Vault, such as https://contoso-prod.vault.azure.net/. Lookout checks it can reach the vault and write to it before saving."
      >
        {(props) => (
          <input
            {...props}
            value={vaultUri}
            className={`${inputStyles} w-full`}
            onChange={(ev) => {
              setVaultUri(ev.target.value);
              // A confirmation was for the Key Vault secret as it was.
              setOverwrite(false);
              save.reset();
            }}
          />
        )}
      </Field>
      <Field
        label="Key Vault secret name"
        errors={errors.keyVaultSecretName}
        help="The Key Vault secret Lookout writes each new client secret's value to."
      >
        {(props) => (
          <input
            {...props}
            value={name}
            className={`${inputStyles} w-full`}
            onChange={(ev) => {
              setName(ev.target.value);
              setOverwrite(false);
              save.reset();
            }}
          />
        )}
      </Field>
      <Field
        label="Lifetime"
        errors={errors.lifetimeDays}
        help={lockNote("lifetime") ?? "How long each new client secret stays valid."}
      >
        {(props) => (
          <select
            {...props}
            value={days.lifetime}
            disabled={org.lifetime.locked}
            className={`${inputStyles} w-40`}
            onChange={(ev) => {
              setDays({ ...days, lifetime: ev.target.value });
            }}
          >
            {(org.lifetime.locked ? [org.lifetime.days] : defaults.lifetime.allowedDays).map(
              (d) => (
                <option key={d} value={String(d)}>
                  {d} days
                </option>
              ),
            )}
          </select>
        )}
      </Field>
      <DaysField
        label="Rotation threshold (days)"
        value={days.threshold}
        errors={errors.rotationThresholdDays}
        locked={org.threshold.locked}
        help="How many days before the current client secret expires Lookout rotates it."
        onChange={(threshold) => {
          setDays({ ...days, threshold });
        }}
      />
      <DaysField
        label="Heads-up offset (days)"
        value={days.headsUp}
        errors={errors.headsUpOffsetDays}
        locked={org.headsUp.locked}
        help="How many days before expiry the Heads-up goes out."
        onChange={(headsUp) => {
          setDays({ ...days, headsUp });
        }}
      />
      <DaysField
        label="Deletion-warning offset (days)"
        value={days.deletionWarning}
        errors={errors.deletionWarningOffsetDays}
        locked={org.deletionWarning.locked}
        help="How many days before a superseded client secret expires the Deletion warning goes out."
        onChange={(deletionWarning) => {
          setDays({ ...days, deletionWarning });
        }}
      />
      <Field
        label="Extra recipients"
        errors={errors.extraRecipients}
        help="Addresses, besides the Team’s members, that hear when it rotates or fails. Separate them with commas."
      >
        {(props) => (
          <textarea
            {...props}
            rows={2}
            value={recipients}
            className={`${inputStyles} w-full`}
            onChange={(ev) => {
              setRecipients(ev.target.value);
            }}
          />
        )}
      </Field>
      {!binding && (
        <>
          <Field label="Note" errors={errors.note} help="Markdown, for whoever looks after it.">
            {(props) => (
              <textarea
                {...props}
                rows={2}
                value={note}
                className={`${inputStyles} w-full`}
                onChange={(ev) => {
                  setNote(ev.target.value);
                }}
              />
            )}
          </Field>
          <label className="flex items-start gap-2 text-stone-700">
            <input
              type="checkbox"
              className="mt-1"
              checked={adopt}
              onChange={(ev) => {
                setAdopt(ev.target.checked);
              }}
            />
            <span>
              This vault already holds the current value
              <span className="block text-stone-500">
                Adopt the selected client secret as current, and write nothing. Otherwise Lookout
                rotates at once: it creates a new client secret, writes it to the vault, and the
                selected one is superseded, valid until it expires.
              </span>
              {adopt && (
                <span className="block text-amber-900">
                  Lookout checks it can reach and read the vault before saving, but write permission
                  is verified only at the first rotation.
                </span>
              )}
            </span>
          </label>
        </>
      )}
      {(secretExists || overwrite) && (
        <div className="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-amber-900">
          <p>
            The Key Vault secret {name.trim()} already exists in this vault, and Lookout didn’t
            write it. Every rotation will overwrite it with this app registration’s new client
            secret, so whatever reads it now will get that instead.
          </p>
          <label className="mt-2 flex items-start gap-2">
            <input
              type="checkbox"
              className="mt-1"
              checked={overwrite}
              onChange={(ev) => {
                setOverwrite(ev.target.checked);
              }}
            />
            <span>Overwrite the existing Key Vault secret</span>
          </label>
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          variant="primary"
          disabled={invalid || save.isPending || (secretExists && !overwrite)}
        >
          {save.isPending ? "Saving…" : binding ? "Save" : adopt ? "Create" : "Create and rotate"}
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
      {!(save.error instanceof ValidationFailedError) && !secretExists && (
        <ErrorAlert error={save.error} />
      )}
    </form>
  );
}

/** A labelled form field, with its help and errors described. */
function Field({
  label,
  help,
  errors = [],
  children,
}: {
  label: string;
  help?: string;
  errors?: string[];
  children: (props: {
    id: string;
    "aria-describedby": string;
    "aria-invalid": boolean;
  }) => ReactNode;
}) {
  const id = useId();
  return (
    <div>
      <label htmlFor={id} className="block font-medium text-stone-800">
        {label}
      </label>
      <div className="mt-1">
        {children({
          id,
          "aria-describedby": `${id}-help ${id}-errors`,
          "aria-invalid": errors.length > 0,
        })}
      </div>
      {help && (
        <p id={`${id}-help`} className="mt-1 text-stone-500">
          {help}
        </p>
      )}
      <div id={`${id}-errors`}>
        {errors.map((m) => (
          <p key={m} className="mt-1 text-red-700">
            {m}
          </p>
        ))}
      </div>
    </div>
  );
}

function DaysField({
  label,
  value,
  errors,
  locked,
  help,
  placeholder,
  onChange,
}: {
  label: string;
  value: string;
  errors?: string[];
  locked: boolean;
  help: string;
  placeholder?: string;
  onChange: (value: string) => void;
}) {
  return (
    <Field
      label={label}
      errors={errors}
      help={locked ? "Locked by the Organization defaults." : help}
    >
      {(props) => (
        <input
          {...props}
          inputMode="numeric"
          value={value}
          disabled={locked}
          placeholder={placeholder}
          className={`${inputStyles} w-28`}
          onChange={(ev) => {
            onChange(ev.target.value);
          }}
        />
      )}
    </Field>
  );
}

/**
 * The app registration default, which pre-fills new Rotation bindings on
 * this app registration. Every value is optional; a blank one takes the
 * Organization default.
 */
function AppDefaultEditor({
  orgSlug,
  app,
  saved,
  defaults,
  policy,
}: {
  orgSlug: string;
  app: AppRegistration;
  saved: AppRegistrationDefault;
  defaults?: OrganizationDefaults;
  policy: TenantPolicy;
}) {
  const [open, setOpen] = useState(false);
  const summary = [
    saved.vaultUri && `vault ${saved.vaultUri}`,
    saved.overrides.lifetimeDays && `Lifetime ${String(saved.overrides.lifetimeDays)} days`,
    saved.overrides.rotationThresholdDays &&
      `rotation threshold ${String(saved.overrides.rotationThresholdDays)} days`,
    saved.overrides.headsUpOffsetDays &&
      `heads-up ${String(saved.overrides.headsUpOffsetDays)} days`,
    saved.overrides.deletionWarningOffsetDays &&
      `deletion warning ${String(saved.overrides.deletionWarningOffsetDays)} days`,
    saved.extraRecipients.length > 0 && `extra recipients ${saved.extraRecipients.join(", ")}`,
  ].filter(Boolean);
  return (
    <div className="mt-6 rounded-md border border-stone-200 p-4 text-sm">
      <h4 className="font-medium text-stone-900">App registration default</h4>
      <p className="mt-1 text-stone-600">
        {summary.length === 0
          ? "None: new Rotation bindings start from the Organization defaults."
          : `New Rotation bindings start with ${summary.join("; ")}.`}
      </p>
      {!open && (
        <Button
          className="mt-2"
          onClick={() => {
            setOpen(true);
          }}
        >
          Edit the app registration default
        </Button>
      )}
      {open && defaults && (
        <AppDefaultForm
          orgSlug={orgSlug}
          app={app}
          saved={saved}
          defaults={defaults}
          policy={policy}
          onClose={() => {
            setOpen(false);
          }}
        />
      )}
    </div>
  );
}

function AppDefaultForm({
  orgSlug,
  app,
  saved,
  defaults,
  policy,
  onClose,
}: {
  orgSlug: string;
  app: AppRegistration;
  saved: AppRegistrationDefault;
  defaults: OrganizationDefaults;
  policy: TenantPolicy;
  onClose: () => void;
}) {
  const reload = useReload(orgSlug);
  const org = orgValues(defaults);
  const text = (n: number | null | undefined) => (n === null || n === undefined ? "" : String(n));
  const [vaultUri, setVaultUri] = useState(saved.vaultUri ?? "");
  const [days, setDays] = useState<Days>({
    lifetime: text(saved.overrides.lifetimeDays),
    threshold: text(saved.overrides.rotationThresholdDays),
    headsUp: text(saved.overrides.headsUpOffsetDays),
    deletionWarning: text(saved.overrides.deletionWarningOffsetDays),
  });
  const [recipients, setRecipients] = useState(saved.extraRecipients.join(", "));
  const save = useMutation({
    mutationFn: () =>
      setAppRegistrationDefault(orgSlug, app.id, {
        vaultUri: vaultUri.trim() || null,
        overrides,
        extraRecipients: parseRecipients(recipients),
      }),
    onSuccess: async () => {
      await reload();
      onClose();
    },
  });

  const { overrides, errors } = overridesOf(days, defaults, true);
  if (Object.keys(errors).length === 0) {
    addViolations(errors, resolve(defaults, overrides, policy).violations);
  }
  if (vaultUri.trim() !== "") {
    const problem = vaultUriProblem(vaultUri);
    if (problem) errors.vaultUri = [problem];
  }
  const recipientProblem = recipientsProblem(parseRecipients(recipients));
  if (recipientProblem) errors.extraRecipients = [recipientProblem];
  if (save.error instanceof ValidationFailedError) addViolations(errors, save.error.violations);
  const invalid = Object.keys(errors).length > 0;
  const blank = (key: keyof Days) => `Organization default: ${String(org[key].days)}`;

  return (
    <form
      noValidate
      aria-label="App registration default"
      className="mt-3 space-y-4"
      onSubmit={(ev) => {
        ev.preventDefault();
        if (!invalid) save.mutate();
      }}
    >
      <Field label="Default vault URI" errors={errors.vaultUri} help="Optional.">
        {(props) => (
          <input
            {...props}
            value={vaultUri}
            className={`${inputStyles} w-full`}
            onChange={(ev) => {
              setVaultUri(ev.target.value);
            }}
          />
        )}
      </Field>
      <Field
        label="Default Lifetime"
        errors={errors.lifetimeDays}
        help={org.lifetime.locked ? "Locked by the Organization defaults." : "Optional."}
      >
        {(props) => (
          <select
            {...props}
            value={days.lifetime}
            disabled={org.lifetime.locked}
            className={`${inputStyles} w-60`}
            onChange={(ev) => {
              setDays({ ...days, lifetime: ev.target.value });
            }}
          >
            <option value="">{`Organization default (${String(org.lifetime.days)} days)`}</option>
            {defaults.lifetime.allowedDays.map((d) => (
              <option key={d} value={String(d)}>
                {d} days
              </option>
            ))}
          </select>
        )}
      </Field>
      <DaysField
        label="Default rotation threshold (days)"
        value={days.threshold}
        errors={errors.rotationThresholdDays}
        locked={org.threshold.locked}
        help="Optional."
        placeholder={blank("threshold")}
        onChange={(threshold) => {
          setDays({ ...days, threshold });
        }}
      />
      <DaysField
        label="Default heads-up offset (days)"
        value={days.headsUp}
        errors={errors.headsUpOffsetDays}
        locked={org.headsUp.locked}
        help="Optional."
        placeholder={blank("headsUp")}
        onChange={(headsUp) => {
          setDays({ ...days, headsUp });
        }}
      />
      <DaysField
        label="Default deletion-warning offset (days)"
        value={days.deletionWarning}
        errors={errors.deletionWarningOffsetDays}
        locked={org.deletionWarning.locked}
        help="Optional."
        placeholder={blank("deletionWarning")}
        onChange={(deletionWarning) => {
          setDays({ ...days, deletionWarning });
        }}
      />
      <Field
        label="Default extra recipients"
        errors={errors.extraRecipients}
        help="Optional. Separate them with commas."
      >
        {(props) => (
          <textarea
            {...props}
            rows={2}
            value={recipients}
            className={`${inputStyles} w-full`}
            onChange={(ev) => {
              setRecipients(ev.target.value);
            }}
          />
        )}
      </Field>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" disabled={invalid || save.isPending}>
          {save.isPending ? "Saving…" : "Save the app registration default"}
        </Button>
        <Button onClick={onClose}>Cancel</Button>
      </div>
      {!(save.error instanceof ValidationFailedError) && save.error instanceof ApiError && (
        <ErrorAlert error={save.error} />
      )}
    </form>
  );
}
