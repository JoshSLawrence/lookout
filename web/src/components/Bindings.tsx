import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Pencil, Plus, Wrench } from "lucide-react";
import { useEffect, useId, useRef, useState, type ReactNode, type RefObject } from "react";

import {
  ApiError,
  ValidationFailedError,
  type AppRegistration,
  type AppRegistrationDetail,
  type BindingOverrides,
  type ManagedClientSecret,
  type OrganizationDefaults,
  type RotationBinding,
  type RotationValues,
  type TeamKeyVaultList,
  type TeamRotationDefaults,
} from "../api/client";
import {
  createRotationBinding,
  deleteRotationBinding,
  forceCleanup,
  forceRotation,
  orgQuery,
  repairRotationBinding,
  teamKeyVaultsQuery,
  teamRotationDefaultsQuery,
  updateRotationBinding,
  writeRotationNow,
} from "../api/queries";
import {
  currentIsGone,
  defaultKeyVaultSecretName,
  extraAddressCodes,
  interruptedRotationSentence,
  keyVaultSecretNameProblem,
  parseRecipients,
  recipientsProblem,
  secretName,
  secretTitle,
  vaultUriProblem,
} from "../bindings";
import { bindingLabel } from "../bindingNames";
import { blockedNote } from "../extraAddresses";
import { keptUnregistered, keptVault, startingVault, vaultHost, vaultRequest } from "../keyVaults";
import { describeExpiry, plural } from "../labels";
import { formatTimeOfDay, rotationPhase, waitAdjective, waitLabel, whyNotWait } from "../rotation";
import {
  layer,
  resolveTeam,
  type Overrides,
  type TeamDefaults,
  type TenantPolicy,
} from "../rotationPolicy";
import { BindingName } from "./BindingName";
import { NoVaultShared, VaultPicker } from "./KeyVaults";
import { useOpen, type OpenedBy } from "./openedBy";
import { NOTE_MAX_LENGTH } from "./NoteEditor";
import {
  Button,
  Callout,
  Checkbox,
  DefinitionList,
  Dialog,
  DialogClose,
  DialogFooter,
  ErrorAlert,
  Field,
  Input,
  Loading,
  Pill,
  Radio,
  Select,
  Textarea,
  Time,
  cx,
  dataLinkStyles,
  linkStyles,
  useToast,
  type ButtonSize,
  type ButtonVariant,
} from "./ui";

/** After a change, reload what shows bindings. */
function useReload(orgSlug: string) {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
}

/**
 * A dialog's form whose fields keep their own state, so it starts afresh
 * each time the dialog opens. Its buttons sit at its foot, as a Dialog's
 * footer does.
 */
function DialogForm({
  label,
  onSubmit,
  footer,
  children,
}: {
  label: string;
  onSubmit: () => void;
  footer: ReactNode;
  children: ReactNode;
}) {
  return (
    <form
      noValidate
      aria-label={label}
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit();
      }}
    >
      {children}
      {/* The Dialog pads its body; its footer has padding of its own. */}
      <div className="-mx-[18px] -mb-3">
        <DialogFooter>{footer}</DialogFooter>
      </div>
    </form>
  );
}

/** A dialog's Cancel. */
function Cancel() {
  return (
    <DialogClose>
      <Button>Cancel</Button>
    </DialogClose>
  );
}

/** What a dialog that needs the Organization defaults shows until they load. */
function WithDefaults({
  defaults,
  children,
}: {
  defaults: UseQueryResult<OrganizationDefaults>;
  children: (d: OrganizationDefaults) => ReactNode;
}) {
  if (defaults.data) return children(defaults.data);
  if (defaults.isError) return <ErrorAlert error={defaults.error} />;
  return <Loading label="Loading the Organization defaults…" />;
}

/**
 * What a binding's dialog shows until the vaults the Team may choose from,
 * and the Team's defaults, load. They're loaded as it opens, and what it
 * opened with stays: the list changing under it must not change what's
 * chosen. Without the list, there's no form, as it would be the form of a
 * Team with none; without the defaults, the form couldn't tell which values
 * are the binding's own.
 */
function WithVaults({
  orgSlug,
  app,
  children,
}: {
  orgSlug: string;
  app: AppRegistration;
  children: (team: TeamKeyVaultList, teamDefaults: TeamRotationDefaults) => ReactNode;
}) {
  const query = useQuery({
    ...teamKeyVaultsQuery(orgSlug, app.teamId ?? ""),
    refetchOnMount: "always",
  });
  const defaultsQuery = useQuery({
    ...teamRotationDefaultsQuery(orgSlug, app.teamId ?? ""),
    refetchOnMount: "always",
  });
  const [vaults, setVaults] = useState<TeamKeyVaultList>();
  if (vaults === undefined && query.isFetchedAfterMount && query.isSuccess) setVaults(query.data);
  const [teamDefaults, setTeamDefaults] = useState<TeamRotationDefaults>();
  if (teamDefaults === undefined && defaultsQuery.isFetchedAfterMount && defaultsQuery.isSuccess) {
    setTeamDefaults(defaultsQuery.data);
  }

  // The dialog opened before it had a field to focus, or the button that
  // loaded the list again had it, and has gone.
  const form = useRef<HTMLDivElement>(null);
  const loaded = vaults !== undefined && teamDefaults !== undefined;
  useEffect(() => {
    const dialog = form.current?.closest("[role=dialog]");
    const focused = document.activeElement;
    if (!loaded || !dialog || (focused !== dialog && focused !== document.body)) return;
    const first = form.current?.querySelector<HTMLElement>(
      "select:enabled, input:enabled:not([type=radio]), input[type=radio]:checked, textarea:enabled",
    );
    first?.focus();
  }, [loaded]);

  if (vaults && teamDefaults) return <div ref={form}>{children(vaults, teamDefaults)}</div>;
  if (defaultsQuery.isFetchedAfterMount && defaultsQuery.isError) {
    return (
      <Callout tone="danger" title={`Couldn’t load the defaults of ${app.teamName ?? "the Team"}`}>
        <p>{defaultsQuery.error.message}</p>
        <Button
          size="sm"
          className="mt-2"
          loading={defaultsQuery.isFetching}
          loadingLabel="Loading…"
          onClick={() => void defaultsQuery.refetch()}
        >
          Try again
        </Button>
      </Callout>
    );
  }
  if (query.isFetchedAfterMount && query.isError) {
    return (
      <Callout
        tone="danger"
        title={`Couldn’t load the Key Vaults shared with ${app.teamName ?? "the Team"}`}
      >
        <p>{query.error.message}</p>
        <Button
          size="sm"
          className="mt-2"
          loading={query.isFetching}
          loadingLabel="Loading…"
          onClick={() => void query.refetch()}
        >
          Try again
        </Button>
      </Callout>
    );
  }
  return <Loading label="Loading the Key Vaults…" />;
}

/** The header's primary while the Rotation bindings tab is open. */
export function CreateBindingDialog({
  orgSlug,
  detail,
  defaults,
  policy,
  isAdmin,
  onOpen,
  onDone,
}: {
  orgSlug: string;
  detail: AppRegistrationDetail;
  defaults: UseQueryResult<OrganizationDefaults>;
  policy: TenantPolicy;
  isAdmin: boolean;
  onOpen: () => void;
  onDone: (message: string) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) onOpen();
        setOpen(o);
      }}
      trigger={
        <Button variant="primary" icon={Plus}>
          Create a Rotation binding
        </Button>
      }
      title="Create a Rotation binding"
      description="It binds one of this app registration’s unmanaged client secrets, or a new one, to a Key Vault secret, which Lookout writes each new client secret’s value to."
    >
      <WithDefaults defaults={defaults}>
        {(d) => (
          <WithVaults orgSlug={orgSlug} app={detail.appRegistration}>
            {(team, teamDefaults) => (
              <BindingForm
                orgSlug={orgSlug}
                app={detail.appRegistration}
                team={team}
                teamDefaults={teamDefaults}
                isAdmin={isAdmin}
                defaults={d}
                policy={policy}
                waitSeconds={detail.rotationPropagationWaitSeconds}
                onDone={(text) => {
                  setOpen(false);
                  onDone(text);
                }}
              />
            )}
          </WithVaults>
        )}
      </WithDefaults>
    </Dialog>
  );
}

/**
 * A binding's extra addresses, one a line, each outside the Allowed
 * domains marked Blocked: it stays on the binding and gets nothing.
 */
export function ExtraAddressList({ binding: b }: { binding: RotationBinding }) {
  const blocked = (a: string) => b.blockedExtraRecipients.includes(a);
  return (
    <>
      <ul aria-label={`Extra addresses of ${bindingLabel(b)}`} className="flex flex-col gap-1">
        {b.extraRecipients.map((a) => (
          <li key={a} aria-label={a} className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="[overflow-wrap:anywhere]">{a}</span>
            {blocked(a) && <Pill tone="danger">Blocked: domain not allowed</Pill>}
          </li>
        ))}
      </ul>
      {b.extraRecipients.some(blocked) && <p className="mt-1 text-xs text-fg-2">{blockedNote}</p>}
    </>
  );
}

/** Why a binding isn't rotating as it should, if it isn't. */
export function BindingProblems({ binding: b }: { binding: RotationBinding }) {
  const problems: ReactNode[] = [];
  if (b.state === "failing" && b.lastError) {
    problems.push(
      <Callout key="failing" tone="danger" role="none">
        <p>
          Rotation is failing ({b.consecutiveFailures} in a row
          {b.failingSince && (
            <>
              , since <Time at={b.failingSince} />
            </>
          )}
          ): {b.lastError}
        </p>
      </Callout>,
    );
  }
  if (b.state === "broken") {
    problems.push(
      <Callout key="broken" tone="danger" role="none">
        <p>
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
        </p>
      </Callout>,
    );
  }
  if (b.state === "paused") {
    problems.push(
      <Callout key="paused" tone="warning">
        <p>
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
        </p>
      </Callout>,
    );
  }
  if (b.state !== "failing" && b.lastError) {
    problems.push(
      <Callout key="last-error" tone="warning">
        <p>Last rotation failed: {b.lastError}</p>
      </Callout>,
    );
  }
  for (const [key, text] of [
    ["invalid", b.invalidReason],
    ["warning", b.warning],
  ] as const) {
    if (text) {
      problems.push(
        <Callout key={key} tone="warning">
          <p>{text}</p>
        </Callout>,
      );
    }
  }
  if (problems.length === 0) return null;
  return <div className="mb-3 flex flex-col gap-2">{problems}</div>;
}

/** What a rotation in progress has done, and what it does next, and when. */
export function RotationProgress({
  binding: b,
  waitSeconds,
}: {
  binding: RotationBinding;
  waitSeconds: number;
}) {
  const r = b.rotation;
  if (!r) return null;
  const asked = r.writeNow && (
    <>
      , as {r.writeNow.by?.displayName ?? "someone"} asked at <Time at={r.writeNow.at} timeOnly />.
    </>
  );
  if (r.createdAt === null) {
    return (
      <>
        Started at <Time at={r.startedAt} />. Creating the new client secret
        {asked ? <>; writes it to Key Vault at once{asked}</> : "."}
      </>
    );
  }
  const created = (
    <>
      Created the new client secret at <Time at={r.createdAt} />.{" "}
    </>
  );
  if (asked) {
    return (
      <>
        {created}Writing it to Key Vault now{asked}
      </>
    );
  }
  if (r.writesAt !== null) {
    return (
      <>
        {created}Writes it to Key Vault at about <Time at={r.writesAt} timeOnly />, once Entra has
        had time to accept it everywhere.
      </>
    );
  }
  const why = whyNotWait(b, waitSeconds, new Date(r.createdAt).getTime());
  if (why === null) return <>{created}Writing it to Key Vault now.</>;
  return (
    <>
      Writing the new client secret to Key Vault now: the current one{" "}
      {why === "broken"
        ? "is gone from Entra"
        : why === "expired"
          ? "has expired"
          : `expires in ${minutesUntil(b.currentClientSecret?.endAt)}`}
      , so waiting would be worse.
    </>
  );
}

/** How long until at, in minutes, at least one. */
function minutesUntil(at: string | null | undefined): string {
  const minutes = at ? Math.max(1, Math.round((new Date(at).getTime() - Date.now()) / 60_000)) : 1;
  return `${String(minutes)} min`;
}

/** What each binding action's dialog takes. */
interface ActionProps {
  orgSlug: string;
  app: AppRegistration;
  binding: RotationBinding;
  onOpen: () => void;
  onDone: (message: string) => void;
  /** The size of the button that opens it: small in a table row, medium in a page's header. */
  size?: ButtonSize;
}

/**
 * What skipping the rest of the delay before writing to Key Vault may do, for
 * the two places that offer it, after saying which delay.
 */
const duringThatTime =
  "Entra may refuse the new client secret for some sign-ins during that time. Applications that still have the current client secret keep working.";

/**
 * Queues a rotation of a binding now, once confirmed. While one is in progress
 * its button, if it has one, says so, and does nothing.
 */
export function ForceRotationDialog({
  orgSlug,
  app,
  binding: b,
  waitSeconds,
  buttonRef,
  size = "sm",
  openedBy,
  onOpen,
  onDone,
}: ActionProps & {
  waitSeconds: number;
  /** The button that opens it, unless something else did. */
  buttonRef?: RefObject<HTMLButtonElement | null>;
  openedBy?: OpenedBy;
}) {
  const reload = useReload(orgSlug);
  const { open, setOpen, onCloseAutoFocus } = useOpen(openedBy);
  const [writeNow, setWriteNow] = useState(false);
  const rotating = b.rotation !== null;
  const waits = waitSeconds > 0 && whyNotWait(b, waitSeconds) === null && !writeNow;
  const force = useMutation({
    mutationFn: () => forceRotation(orgSlug, app.id, b.id, writeNow),
    onSuccess: async () => {
      setOpen(false);
      onDone(
        waits
          ? `Rotation queued. Lookout creates the client secret, waits about ${waitLabel(waitSeconds)} for Entra to accept it everywhere, then writes it to Key Vault.`
          : "Rotation queued. Lookout creates the client secret and writes it to Key Vault immediately.",
      );
      await reload();
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) {
          if (rotating) return;
          force.reset();
          setWriteNow(false);
          onOpen();
        }
        setOpen(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      trigger={
        openedBy ? undefined : (
          <Button
            ref={buttonRef}
            size={size}
            aria-label={
              rotating ? `Rotating ${bindingLabel(b)}` : `Force rotation of ${bindingLabel(b)}`
            }
            loading={rotating}
            loadingLabel="Rotating…"
            keepFocus
          >
            Force rotation
          </Button>
        )
      }
      title="Force a rotation"
      subject={<BindingName binding={b} form="inline" />}
      description={`Lookout creates a new client secret on ${app.displayName} now, writes its value to ${bindingLabel(b)}, and supersedes the current one, which stays valid until it expires.`}
      footer={
        <>
          <Cancel />
          <Button
            variant="primary"
            loading={force.isPending}
            loadingLabel="Queuing…"
            onClick={() => {
              force.mutate();
            }}
          >
            Force rotation
          </Button>
        </>
      }
    >
      {waitSeconds > 0 || force.error ? (
        <>
          {waitSeconds > 0 && (
            <Checkbox
              label="Write to Key Vault immediately"
              help={`Skips the ${waitAdjective(waitSeconds)} delay before writing to Key Vault. ${duringThatTime}`}
              checked={writeNow}
              onChange={(ev) => {
                setWriteNow(ev.target.checked);
              }}
            />
          )}
          <ErrorAlert error={force.error} />
        </>
      ) : undefined}
    </Dialog>
  );
}

/**
 * Has a rotation that's waiting for Entra write to Key Vault now, once
 * confirmed. Its button is there only while one waits. But it never goes while
 * it has focus, or its dialog is open, as the page updates itself: focus would
 * be lost to the page, and the dialog closed unread.
 */
export function WriteNowDialog({
  orgSlug,
  app,
  binding: b,
  returnFocus,
  size = "sm",
  variant,
  onOpen,
  onDone,
}: ActionProps & {
  /** What stays beside it, where focus goes once its button has gone. */
  returnFocus: RefObject<HTMLButtonElement | null>;
  variant?: ButtonVariant;
}) {
  const reload = useReload(orgSlug);
  const [open, setOpen] = useState(false);
  const [focused, setFocused] = useState(false);
  const waiting = rotationPhase(b) === "waiting";
  // What it waits until, as it was when the dialog opened.
  const [until, setUntil] = useState("");
  // Whether Lookout has been asked, so the button goes as the dialog closes.
  const asked = useRef(false);
  const write = useMutation({
    mutationFn: () => writeRotationNow(orgSlug, app.id, b.id),
    onSuccess: async () => {
      asked.current = true;
      await reload();
      setOpen(false);
      onDone("Writing now. Lookout writes it to Key Vault within a few seconds.");
    },
    // Someone else may have asked, or the rotation may be over: show it.
    onError: () => reload(),
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) {
          if (!waiting) return;
          write.reset();
          asked.current = false;
          setUntil(formatTimeOfDay(b.rotation?.writesAt ?? ""));
          onOpen();
        }
        setOpen(o);
      }}
      onCloseAutoFocus={(event) => {
        if (waiting && !asked.current) return;
        // Its button goes now, and what's beside it stays.
        event.preventDefault();
        returnFocus.current?.focus();
      }}
      trigger={
        waiting || open || focused ? (
          <Button
            size={size}
            variant={waiting ? variant : undefined}
            aria-label={`Write now to ${bindingLabel(b)}`}
            aria-disabled={waiting ? undefined : true}
            onFocus={() => {
              setFocused(true);
            }}
            onBlur={() => {
              setFocused(false);
            }}
          >
            Write now
          </Button>
        ) : undefined
      }
      title="Write the new client secret to Key Vault now?"
      description={`Lookout is waiting until about ${until}, so that Entra accepts the new client secret everywhere, before it writes it to Key Vault. Writing it now skips the rest of that delay. ${duringThatTime}`}
      footer={
        <>
          <Cancel />
          <Button
            variant="primary"
            loading={write.isPending}
            loadingLabel="Asking…"
            onClick={() => {
              write.mutate();
            }}
          >
            Write now
          </Button>
        </>
      }
    >
      {write.error ? <ErrorAlert error={write.error} /> : undefined}
    </Dialog>
  );
}

/**
 * Confirms the forced cleanup of a superseded client secret: it shows what
 * will be deleted from Entra, and the person types the app registration's
 * name before Lookout queues it. A binding's page offers it beside each
 * superseded client secret, and so does the app registration's Client
 * secrets table.
 */
export function CleanupDialog({
  orgSlug,
  app,
  binding: b,
  secret: s,
  onOpen,
  onDone,
  triggerLabel = `Clean up ${secretName(s)}`,
}: ActionProps & {
  secret: ManagedClientSecret;
  /**
   * The Clean up button's accessible name. Where the binding isn't plain
   * from what's around it, as in the Client secrets table, it names it too.
   */
  triggerLabel?: string;
}) {
  const reload = useReload(orgSlug);
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const clean = useMutation({
    mutationFn: () => forceCleanup(orgSlug, app.id, b.id, s.keyId, typed),
    onSuccess: async () => {
      await reload();
      setOpen(false);
      onDone(
        // A cleanup and a rotation of a binding never run at once.
        b.rotation
          ? `Cleanup queued. Lookout deletes ${secretName(s)} from Entra once the rotation in progress is done; reload to see it.`
          : `Cleanup queued. Lookout deletes ${secretName(s)} from Entra within a minute; reload to see it.`,
      );
    },
  });
  const label = `Delete the superseded client secret ${secretName(s)}`;
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) {
          setTyped("");
          clean.reset();
          onOpen();
        }
        setOpen(o);
      }}
      trigger={
        <Button variant="danger" size="xs" aria-label={triggerLabel}>
          Clean up
        </Button>
      }
      title={`${label}?`}
      description={`It’s deleted from ${app.displayName} in Entra now, before it expires. Anything still signing in with it stops working at once. This can’t be undone.`}
      form={{
        label,
        onSubmit: () => {
          if (typed === app.displayName) clean.mutate();
        },
      }}
      footer={
        <>
          <Cancel />
          <Button
            type="submit"
            variant="danger-solid"
            disabled={typed !== app.displayName}
            loading={clean.isPending}
            loadingLabel="Queuing…"
          >
            Delete from Entra
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        {/* Plain text, not a Callout: Lookout neither warns nor reassures. */}
        {s.interruptedRotation && (
          <p className="text-sm text-fg-2">{interruptedRotationSentence}</p>
        )}
        <DefinitionList
          items={[
            { term: "Display name", detail: s.displayName ?? "None" },
            { term: "Key ID", detail: <code>{s.keyId}</code> },
            { term: "Hint", detail: s.hint ? <code>{s.hint}…</code> : "None" },
            {
              term: "Expiry",
              detail: (
                <>
                  {s.endAt ? <Time at={s.endAt} /> : "No expiry"} ({describeExpiry(s.endAt)})
                </>
              ),
            },
          ]}
        />
        <Field label="App registration name" help={`Type ${app.displayName} to confirm.`}>
          <Input
            value={typed}
            autoComplete="off"
            onChange={(ev) => {
              setTyped(ev.target.value);
            }}
          />
        </Field>
        <ErrorAlert error={clean.error} />
      </div>
    </Dialog>
  );
}

/**
 * The pill of a superseded client secret that an interrupted rotation left,
 * beside Superseded: where it came from, not a state, so outline.
 */
export function InterruptedRotationPill() {
  return (
    <Pill tone="outline" className="shrink-0">
      Interrupted rotation
    </Pill>
  );
}

/**
 * The line under the key ID of a superseded client secret that an interrupted
 * rotation left. It stays for as long as the row does: where it came from
 * doesn't change.
 */
export function InterruptedRotationLine() {
  return <p className="mt-0.5 text-xs text-fg-2">{interruptedRotationSentence}</p>;
}

/**
 * Repairs a Broken binding: rotate now, writing a new client secret to the
 * vault, or adopt another client secret whose value the vault already
 * holds.
 */
export function RepairDialog({
  orgSlug,
  app,
  binding: b,
  onOpen,
  onDone,
  size = "sm",
  variant = "primary",
  openedBy,
}: ActionProps & { variant?: ButtonVariant; openedBy?: OpenedBy }) {
  const { open, setOpen, onCloseAutoFocus } = useOpen(openedBy);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) onOpen();
        setOpen(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      trigger={
        openedBy ? undefined : (
          <Button
            variant={variant}
            size={size}
            icon={Wrench}
            aria-label={`Repair ${bindingLabel(b)}`}
          >
            Repair
          </Button>
        )
      }
      title="Repair the Rotation binding"
      subject={<BindingName binding={b} form="inline" />}
      description="Its current client secret no longer exists in Entra. Rotate now, or adopt another client secret whose value the vault already holds."
    >
      <RepairForm
        orgSlug={orgSlug}
        app={app}
        binding={b}
        onDone={(text) => {
          setOpen(false);
          onDone(text);
        }}
      />
    </Dialog>
  );
}

function RepairForm({ orgSlug, app, binding: b, onDone }: Omit<ActionProps, "onOpen" | "size">) {
  const reload = useReload(orgSlug);
  // Only unmanaged client secrets: never one a binding tracks, or one a
  // rotation has created and may yet remove.
  const candidates = app.clientSecrets.filter((s) => !s.managed);
  const [clientSecretId, setClientSecretId] = useState(candidates.at(0)?.id ?? "");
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
      onDone(`Repaired ${bindingLabel(b)}.`);
    },
  });
  return (
    <DialogForm
      label={`Repair ${bindingLabel(b)}`}
      onSubmit={() => {
        if (clientSecretId) adopt.mutate();
      }}
      footer={
        <>
          <Cancel />
          <Button
            type="submit"
            variant="primary"
            disabled={!clientSecretId}
            loading={adopt.isPending}
            loadingLabel="Adopting…"
          >
            Adopt as current
          </Button>
        </>
      }
    >
      <div className="rounded-md border border-border bg-surface-2 px-3 py-2.5">
        <p className="font-medium">Rotate now</p>
        <p className="text-sm text-fg-2">
          Lookout creates a new client secret and writes it to{" "}
          <BindingName binding={b} form="inline" />.
        </p>
        <Button
          size="sm"
          className="mt-2"
          loading={rotate.isPending}
          loadingLabel="Queuing…"
          onClick={() => {
            rotate.mutate();
          }}
        >
          Rotate now
        </Button>
        <ErrorAlert error={rotate.error} />
      </div>
      {candidates.length === 0 ? (
        <p className="text-sm text-fg-2">There’s no unmanaged client secret to adopt instead.</p>
      ) : (
        <Field
          label="Or adopt an existing client secret"
          help={`Only if ${bindingLabel(b)} already holds its value: Lookout can’t check.${
            candidates.some((s) => s.exemption && !s.exemption.inherited)
              ? " Adopting one marked exempt ends its exemption."
              : ""
          }`}
        >
          <Select
            value={clientSecretId}
            onChange={(ev) => {
              setClientSecretId(ev.target.value);
            }}
          >
            {candidates.map((s) => (
              <option key={s.id} value={s.id}>
                {s.displayName ?? s.keyId} · {describeExpiry(s.endAt)}
                {s.exemption && " · exempt"}
              </option>
            ))}
          </Select>
        </Field>
      )}
      <ErrorAlert error={adopt.error} />
    </DialogForm>
  );
}

/** "a", "a and b", "a, b and c". */
function listOf(parts: string[]): string {
  return parts.length < 2
    ? parts.join("")
    : `${parts.slice(0, -1).join(", ")} and ${parts.at(-1) ?? ""}`;
}

/** How many of a binding's client secrets a delete leaves in Entra. */
function keptInEntra(b: RotationBinding): number {
  // The current one is there until the binding is Broken, as the server
  // counts it: a sync can miss it for a while.
  const current = b.currentClientSecret !== null && !currentIsGone(b) ? 1 : 0;
  const superseded = b.supersededClientSecrets.filter((s) => s.clientSecretId !== null).length;
  return current + superseded + b.interruptedClientSecrets;
}

/**
 * Deletes a Rotation binding, once confirmed: the last action in its page's
 * header, in every state. It says what happens to each of its client secrets,
 * to its Key Vault secret and to what Lookout holds, all of which depends on
 * the binding, and refuses while a rotation is in progress, as the API does.
 * Nothing changes in Entra or Key Vault, so no name is typed. Afterwards it
 * goes to the app registration's Rotation bindings, with a toast.
 */
export function DeleteBindingDialog({
  orgSlug,
  app,
  binding: b,
  onOpen,
  size = "md",
}: Omit<ActionProps, "onDone">) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const name = bindingLabel(b);
  const kept = keptInEntra(b);
  const exemption = app.exemption;
  const remove = useMutation({
    mutationFn: () => deleteRotationBinding(orgSlug, app.id, b.id),
    onSuccess: async (left) => {
      // Everything but the binding itself, which would only say it's gone
      // before the page goes.
      const own = ["orgs", orgSlug, "app-registrations", app.id, "bindings", b.id];
      await queryClient.invalidateQueries({
        queryKey: ["orgs", orgSlug, "app-registrations"],
        predicate: (q) => !own.every((part, i) => q.queryKey[i] === part),
      });
      // What the server kept, as the audit entry records it, which a sync
      // since the page last loaded may have changed.
      const how = left.exempt ? "exempt" : "unmanaged";
      toast.show({
        title: `Deleted the Rotation binding ${name}.`,
        description:
          left.leftInEntra === 0
            ? "It left nothing in Entra."
            : left.leftInEntra === 1
              ? `Its client secret stays in Entra, ${how}.`
              : `Its ${String(left.leftInEntra)} client secrets stay in Entra, ${how}.`,
      });
      await navigate({
        to: "/o/$orgSlug/app-registrations/$appRegistrationId",
        params: { orgSlug, appRegistrationId: app.id },
      });
      queryClient.removeQueries({ queryKey: own, exact: true });
    },
    // A rotation may have started since it opened: show it.
    onError: () =>
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] }),
  });
  const rotating = b.rotation !== null;
  const first = b.awaitingFirstClientSecret;
  // Whether Lookout has no record of writing the Key Vault secret, in its
  // vault and name.
  const noRecord = first || !b.keyVaultSecretWritten;
  const gone = currentIsGone(b);
  const current = b.currentClientSecret;
  const stays = exemption ? "stays in Entra" : "stays in Entra and becomes unmanaged";
  const stay = exemption ? "stay in Entra" : "stay in Entra and become unmanaged";
  const superseded = b.supersededClientSecrets.filter((s) => s.clientSecretId !== null);
  const earliest = superseded
    .map((s) => s.endAt)
    .filter((at): at is string => at !== null)
    .sort()
    .at(0);
  const inLookout = listOf([
    "settings",
    ...(b.note.body ? ["its Note"] : []),
    ...(b.extraRecipients.length > 0
      ? [
          b.extraRecipients.length === 1
            ? "its extra address"
            : `its ${String(b.extraRecipients.length)} extra addresses`,
        ]
      : []),
  ]);
  const items = [
    {
      term: "Current client secret",
      detail: first ? (
        b.interruptedClientSecrets > 0 ? (
          "None. Its first rotation was interrupted before Lookout recorded one."
        ) : (
          "None. Lookout hasn’t recorded one for this binding."
        )
      ) : gone || !current ? (
        "Already gone from Entra."
      ) : (
        <>
          It {stays}. Nothing replaces it before it expires.
          <small className="block text-xs text-fg-3 [overflow-wrap:anywhere]">
            <span className="font-mono">{secretTitle(current)}</span> ·{" "}
            {current.endAt ? (
              <>
                expires <Time at={current.endAt} />
              </>
            ) : (
              "no expiry"
            )}
          </small>
        </>
      ),
    },
    ...(superseded.length > 0
      ? [
          {
            term: plural(superseded.length, "superseded client secret"),
            detail: (
              <>
                {superseded.length === 1 ? `It ${stays}.` : `They ${stay}.`} Lookout no longer
                deletes {superseded.length === 1 ? "it when it expires" : "them when they expire"}
                {earliest && (
                  <>
                    , {superseded.length === 1 ? "on" : "the first on"} <Time at={earliest} />
                  </>
                )}
                .
                <small className="block text-xs text-fg-3">
                  To have Lookout delete {superseded.length === 1 ? "it" : "them"} first, cancel and
                  use Clean up.
                </small>
              </>
            ),
          },
        ]
      : []),
    ...(b.interruptedClientSecrets > 0
      ? [
          {
            term: `${plural(b.interruptedClientSecrets, "client secret")} from an interrupted rotation`,
            detail:
              b.interruptedClientSecrets === 1
                ? `It ${stays}. The rotation may have written its value to a Key Vault secret.`
                : `They ${stay}. A rotation may have written one of their values to a Key Vault secret.`,
          },
        ]
      : []),
    {
      term: "Key Vault secret",
      // Only what Lookout knows. With no recorded write to it, in its vault
      // and name, it knows nothing of the value: a rotation interrupted may
      // have written, here or, before a move, elsewhere. With one a rotation
      // left pending, it can't say whose value it is.
      detail: noRecord ? (
        "Keeps whatever it holds. Lookout has no record of writing to it."
      ) : b.pendingClientSecrets > 0 ? (
        "Keeps whatever it holds. A rotation was interrupted, so Lookout can’t say which client secret’s value that is, or whether it still works."
      ) : gone ? (
        "Keeps its value, which no longer works."
      ) : b.state === "paused" ? (
        `Keeps its value, which works only if ${app.displayName} is restored in Entra.`
      ) : current?.endAt ? (
        <>
          Keeps its value. Whatever reads it works until <Time at={current.endAt} />.
        </>
      ) : (
        "Keeps its value."
      ),
    },
    {
      term: "In Lookout",
      detail: `The binding’s ${inLookout} are deleted. Its history stays in Activity.`,
    },
  ];
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Not while deleting, whose answer, such as an error, it shows.
        if (remove.isPending) return;
        if (o) {
          remove.reset();
          onOpen();
        }
        setOpen(o);
      }}
      trigger={
        // Its words are its name, as axe's label-in-name asks: the page it's
        // on is the binding's.
        <Button variant="danger" size={size}>
          Delete Rotation binding…
        </Button>
      }
      title="Delete the Rotation binding"
      subject={<BindingName binding={b} form="inline" />}
      description={
        <>
          {first
            ? `Lookout stops trying to create ${app.displayName}’s client secret for this Key Vault secret.`
            : `Lookout stops rotating ${app.displayName}’s client secret into this Key Vault secret.`}{" "}
          Nothing changes in Entra or Key Vault.
          {b.state === "paused" &&
            ` ${app.displayName} was deleted in Entra. If it’s restored, its client secrets come back ${exemption ? "exempt" : "unmanaged"}.`}
        </>
      }
      footer={
        <>
          <DialogClose>
            <Button disabled={remove.isPending}>Cancel</Button>
          </DialogClose>
          <Button
            variant="danger-solid"
            disabled={rotating}
            loading={remove.isPending}
            loadingLabel="Deleting…"
            onClick={() => {
              remove.mutate();
            }}
          >
            Delete Rotation binding
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        {rotating ? (
          <Callout tone="warning" role="status">
            <p>
              {rotationPhase(b) === "waiting" && b.rotation?.writesAt
                ? `Lookout is rotating this binding’s client secret, so it can’t be deleted yet. It writes the new one to Key Vault at about ${formatTimeOfDay(b.rotation.writesAt)}. Delete the binding after that. Write now ends the wait, and writes the new client secret to Key Vault.`
                : "Lookout is rotating this binding’s client secret, so it can’t be deleted yet. Try again in a minute."}
            </p>
          </Callout>
        ) : (
          <>
            {exemption && kept > 0 && (
              <Callout tone={exemption.expiryWarnings ? "info" : "warning"}>
                <p>
                  {kept === 1
                    ? `${app.displayName} is exempt, so this client secret will be Exempt, not Unmanaged.`
                    : `${app.displayName} is exempt, so these client secrets will be Exempt, not Unmanaged.`}
                  {!exemption.expiryWarnings &&
                    (kept === 1
                      ? " Its exemption turns expiry warnings off, so Lookout won’t say when it’s about to expire."
                      : " Its exemption turns expiry warnings off, so Lookout won’t say when they’re about to expire.")}
                </p>
              </Callout>
            )}
            <DefinitionList items={items} />
            {/* Only where the vault is known to hold the current client
                secret's value, and that client secret can be chosen. */}
            {!noRecord && !gone && b.pendingClientSecrets === 0 && b.state !== "paused" && (
              <p className="text-xs text-fg-3">
                To rotate it again later, create a Rotation binding from the same client secret and
                tick “This vault already holds its value”.
              </p>
            )}
          </>
        )}
        <ErrorAlert error={remove.error} />
      </div>
    </Dialog>
  );
}

export function EditBindingDialog({
  orgSlug,
  app,
  binding: b,
  defaults,
  policy,
  isAdmin,
  onOpen,
  onDone,
  size = "sm",
  openedBy,
}: ActionProps & {
  defaults: UseQueryResult<OrganizationDefaults>;
  policy: TenantPolicy;
  isAdmin: boolean;
  openedBy?: OpenedBy;
}) {
  const { open, setOpen, onCloseAutoFocus } = useOpen(openedBy);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) onOpen();
        setOpen(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      trigger={
        openedBy ? undefined : (
          <Button size={size} variant="ghost" icon={Pencil} aria-label={`Edit ${bindingLabel(b)}`}>
            Edit
          </Button>
        )
      }
      title="Edit the Rotation binding"
      subject={<BindingName binding={b} form="inline" />}
      description="Changes apply from its next rotation. Moving it to another vault or Key Vault secret writes there from then on, and leaves the old one as it is."
    >
      <WithDefaults defaults={defaults}>
        {(d) => (
          <WithVaults orgSlug={orgSlug} app={app}>
            {(team, teamDefaults) => (
              <BindingForm
                orgSlug={orgSlug}
                app={app}
                team={team}
                teamDefaults={teamDefaults}
                isAdmin={isAdmin}
                binding={b}
                defaults={d}
                policy={policy}
                onDone={(text) => {
                  setOpen(false);
                  onDone(text);
                }}
              />
            )}
          </WithVaults>
        )}
      </WithDefaults>
    </Dialog>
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

/** A value a binding follows unless it sets its own, and whether it's Locked. */
interface Base {
  days: number;
  locked: boolean;
}

/**
 * What a binding of the Team uses for each value unless it sets its own:
 * its Team's default, or the Organization's, and whether either Locks it.
 */
function inheritedValues(v: RotationValues): Record<keyof Days, Base> {
  const base = (x: RotationValues[keyof RotationValues]) => ({
    days: x.days,
    locked: x.lockedBy !== null,
  });
  return {
    lifetime: base(v.lifetimeDays),
    threshold: base(v.rotationThresholdDays),
    headsUp: base(v.headsUpOffsetDays),
    deletionWarning: base(v.deletionWarningOffsetDays),
  };
}

/** A Team's own values and Locks, as the rules take them. */
function teamDefaultsOf(t: TeamRotationDefaults, name: string | null): TeamDefaults {
  const own: TeamDefaults = name ? { name } : {};
  for (const [, field] of dayFields) {
    const v = t.own[field];
    if (typeof v === "number") own[field] = v;
  }
  own.locked = { ...t.locked };
  return own;
}

/**
 * The overrides a binding sends: each
 * value that differs from what it would otherwise use, base. A value equal
 * to an unlocked base follows it, and a Locked one is never sent: every
 * binding uses it, whatever the form says.
 */
function overridesOf(days: Days, org: Record<keyof Days, Base>) {
  const overrides: Overrides & BindingOverrides = {};
  const errors: Record<string, string[]> = {};
  for (const [key, field] of dayFields) {
    if (org[key].locked) continue;
    const text = days[key].trim();
    if (!/^\d{1,4}$/.test(text)) {
      errors[field] = ["Enter a whole number of days."];
      continue;
    }
    const n = Number(text);
    if (n !== org[key].days) overrides[field] = n;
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

/** A field's errors, one to a line, as a Field shows them. */
function errorOf(list: string[] | undefined): ReactNode {
  if (!list || list.length === 0) return undefined;
  return list.map((m) => (
    <span key={m} className="block">
      {m}
    </span>
  ));
}

const lockedHelp = "Locked by the Organization defaults.";

/**
 * Which vault a binding writes to, as its page's header says it above the
 * title, whole: its Registered vault's name, or an unregistered vault's
 * host in mono, with an outline Pill "Unregistered vault" once its Team has
 * a Registered vault to bind to or needs one.
 */
export function BindingVault({
  orgSlug,
  binding: b,
  isAdmin,
  usesRegisteredVaults,
}: {
  orgSlug: string;
  binding: RotationBinding;
  isAdmin: boolean;
  usesRegisteredVaults: boolean;
}) {
  if (b.registeredVault) {
    const { id, name } = b.registeredVault;
    return (
      <span className="font-medium text-fg">
        {/* Only Organization admins may open its page. */}
        {isAdmin ? (
          <Link
            to="/o/$orgSlug/key-vaults/$vaultId"
            params={{ orgSlug, vaultId: id }}
            className={dataLinkStyles}
          >
            {name}
          </Link>
        ) : (
          name
        )}
      </span>
    );
  }
  return (
    <>
      <span className="font-mono text-fg">{vaultHost(b.vaultUri)}</span>
      {usesRegisteredVaults && (
        <>
          {" "}
          <Pill tone="outline" className="align-middle">
            Unregistered vault
          </Pill>
        </>
      )}
    </>
  );
}

/** The error codes about a binding's vault, which its field shows. */
const vaultErrorCodes = [
  "vault_not_available",
  "unregistered_vaults_not_allowed",
  "key_vault_wrong_tenant",
  "vault_locked_by_team",
];

/** Those that mean what the Team may choose from changed since it loaded. */
const vaultsChangedCodes = [
  "vault_not_available",
  "unregistered_vaults_not_allowed",
  "vault_locked_by_team",
];

function BindingForm({
  orgSlug,
  app,
  team,
  teamDefaults,
  isAdmin,
  binding: current,
  defaults,
  policy,
  waitSeconds = 0,
  onDone,
}: {
  orgSlug: string;
  app: AppRegistration;
  /** The vaults that the Team that claims app may choose from, as the dialog opened. */
  team: TeamKeyVaultList;
  /** The defaults of the Team that claims app, as the dialog opened. */
  teamDefaults: TeamRotationDefaults;
  isAdmin: boolean;
  /** The binding to edit; without one, the form creates one. */
  binding?: RotationBinding;
  defaults: OrganizationDefaults;
  policy: TenantPolicy;
  /** How long a rotation waits before it writes to a Key Vault secret that has a version. */
  waitSeconds?: number;
  onDone: (message: string) => void;
}) {
  const reload = useReload(orgSlug);
  const queryClient = useQueryClient();
  // As the dialog opened: the page behind it may load a newer one.
  const [binding] = useState(current);
  const teamName = app.teamName ?? "the Team";
  // The Team's default Key Vault, and its Lock: a Locked Registered vault
  // is the only one a new binding, or one that moves, may choose. One
  // already elsewhere may stay. A Locked vault URI, the API holds them to.
  const teamVault = team.defaultVault;
  const lockedTo = team.vaultLocked ? (teamVault?.registeredVault ?? null) : null;
  const vaults = lockedTo
    ? team.vaults.filter(
        (v) =>
          v.id === lockedTo.id || (binding?.registeredVault && v.id === binding.registeredVault.id),
      )
    : team.vaults;
  const unregisteredVaultsAllowed =
    team.unregisteredVaultsAllowed &&
    (!lockedTo || (binding !== undefined && !binding.registeredVault));
  const badges: Record<string, string> = {};
  if (binding?.registeredVault && lockedTo && binding.registeredVault.id !== lockedTo.id) {
    badges[binding.registeredVault.id] = "Where it is now";
  }
  if (teamVault?.registeredVault) badges[teamVault.registeredVault.id] = "Team default";
  const lockedHere =
    !!binding &&
    !!teamVault &&
    (teamVault.registeredVault
      ? binding.registeredVault?.id === teamVault.registeredVault.id
      : !binding.registeredVault && binding.vaultUri === teamVault.vaultUri);
  const lockHelp =
    team.vaultLocked && teamVault
      ? `Locked by the ${app.teamName ? `${app.teamName} ` : ""}Team’s defaults. ${
          binding && !lockedHere
            ? `It can stay, or move to ${teamVault.registeredVault?.name ?? vaultHost(teamVault.vaultUri)}.`
            : `Every new Rotation binding of ${teamName} writes here.`
        }`
      : undefined;
  const orgName = useQuery(orgQuery(orgSlug)).data?.name ?? "This Organization";
  const kept = keptVault(vaults, binding);
  const keptUri = keptUnregistered(team, binding);
  // A new binding with no vault it may be created on.
  const nowhere = !binding && vaults.length === 0 && !unregisteredVaultsAllowed;
  // What each value is unless the binding sets its own: the Team's
  // default, or the Organization's, by the rule the API applies.
  const teamOwn = teamDefaultsOf(teamDefaults, app.teamName);
  const inherited = layer(defaults, teamOwn, {});
  const org = inheritedValues(inherited);
  const unmanaged = app.clientSecrets.filter((s) => !s.managed);
  /**
   * A value's help: who Locks it; or that it's the binding's own, and what
   * it would otherwise be; or that it's the Team's default; or, following
   * the Organization default, what it is.
   */
  const sourceHelp = (
    key: keyof Days,
    field: (typeof dayFields)[number][1],
    help: string,
  ): ReactNode => {
    const v = inherited[field];
    if (v.lockedBy === "organization") return lockedHelp;
    if (v.lockedBy === "team") {
      const whose = `${app.teamName ? `${app.teamName} ` : ""}Team’s defaults`;
      // Those who may lift the Lock find it on the Team's Defaults tab.
      if (!teamDefaults.canManage || !app.teamId) return `Locked by the ${whose}.`;
      return (
        <>
          Locked by the{" "}
          <Link
            to="/o/$orgSlug/teams/$teamId"
            params={{ orgSlug, teamId: app.teamId }}
            search={{ tab: "defaults" }}
            className={linkStyles}
          >
            {whose}
          </Link>
          .
        </>
      );
    }
    const whose =
      v.source === "team"
        ? `${app.teamName ? `${app.teamName} ` : ""}Team default`
        : "Organization default";
    const text = days[key].trim();
    if (/^\d{1,4}$/.test(text) && Number(text) !== v.days) {
      return `This binding’s own. The ${whose} is ${String(v.days)} days.`;
    }
    return v.source === "team" ? `${whose}.` : help;
  };
  const start = (key: keyof Days, field: (typeof dayFields)[number][1]): string => {
    if (org[key].locked) return String(org[key].days);
    const own = binding?.overrides[field];
    return String(own ?? org[key].days);
  };
  const [clientSecretId, setClientSecretId] = useState(unmanaged.at(0)?.id ?? "");
  // What a new binding starts with: one of the unmanaged client secrets
  // while there is one, and otherwise a new one, which its first rotation
  // creates.
  const [startWith, setStartWith] = useState<Start>(unmanaged.length > 0 ? "existing" : "new");
  // With no unmanaged client secret left, as when the last one is bound
  // while the dialog is open, a new one is what the form shows, and sends.
  const fresh = !binding && (startWith === "new" || unmanaged.length === 0);
  const [choice, setChoice] = useState(() => startingVault(team, binding));
  // "Another vault…" starts empty beside a Registered vault: its URI would
  // mean that vault again.
  const [vaultUri, setVaultUri] = useState(
    choice?.kind === "uri" ? (binding?.vaultUri ?? team.defaultVault?.vaultUri ?? "") : "",
  );
  const [name, setName] = useState(
    binding?.keyVaultSecretName ?? defaultKeyVaultSecretName(app.displayName),
  );
  const [days, setDays] = useState<Days>({
    lifetime: start("lifetime", "lifetimeDays"),
    threshold: start("threshold", "rotationThresholdDays"),
    headsUp: start("headsUp", "headsUpOffsetDays"),
    deletionWarning: start("deletionWarning", "deletionWarningOffsetDays"),
  });
  const [recipients, setRecipients] = useState((binding?.extraRecipients ?? []).join(", "));
  const [note, setNote] = useState("");
  const [adopt, setAdopt] = useState(false);
  // Set once the API says the Key Vault secret exists and Lookout didn't
  // write it: the person must confirm it may be overwritten.
  const [overwrite, setOverwrite] = useState(false);

  const save = useMutation({
    mutationFn: async () => {
      const body = {
        ...vaultRequest(choice, vaultUri),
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
        ...(fresh
          ? { startFrom: "new" as const, adoptCurrentValue: false }
          : { clientSecretId, adoptCurrentValue: adopt }),
        ...(note.trim() ? { note } : {}),
      });
    },
    onSuccess: async () => {
      await reload();
      // Vault first, as it was saved: the vault chosen and the name typed.
      const chosen =
        choice?.kind === "registered"
          ? [...vaults, ...(kept ? [kept] : [])].find((v) => v.id === choice.id)
          : undefined;
      const named = bindingLabel({
        registeredVault: chosen ?? null,
        vaultUri: choice?.kind === "uri" ? vaultUri.trim() : "",
        keyVaultSecretName: name.trim(),
      });
      onDone(
        binding
          ? `Saved ${named}.`
          : fresh
            ? `Created ${named}. Lookout is creating its first client secret; its page says when the value is in the vault.`
            : adopt
              ? `Created ${named}, adopting the client secret as current.`
              : `Created ${named}. Lookout rotates its client secret into the vault now; its page says when the value is written.`,
      );
    },
    onError: (error) => {
      // The vaults shared with the Team may have changed since they loaded.
      if (error instanceof ApiError && vaultsChangedCodes.includes(error.code)) {
        void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
      }
    },
  });
  /** A confirmation, or a refusal, was for the vault and Key Vault secret as they were. */
  const moved = () => {
    setOverwrite(false);
    save.reset();
  };

  // Inline validation: the API's rules, as people type. The API checks
  // again, and has the last word.
  const { overrides, errors } = overridesOf(days, org);
  if (Object.keys(errors).length === 0) {
    addViolations(errors, resolveTeam(defaults, teamOwn, overrides, policy).violations);
  }
  if (choice === null) errors.vault = ["Choose a Key Vault."];
  if (choice?.kind === "uri" && keptUri === undefined) {
    const vaultProblem = vaultUriProblem(vaultUri);
    if (vaultProblem) errors.vaultUri = [vaultProblem];
  }
  const nameProblem = keyVaultSecretNameProblem(name);
  if (nameProblem) errors.keyVaultSecretName = [nameProblem];
  // Another name moves it, onto the Registered vault at its URI if that's
  // shared with the Team, and otherwise to a vault that isn't allowed.
  if (
    !nameProblem &&
    binding &&
    choice?.kind === "uri" &&
    keptUri !== undefined &&
    name.trim().toLowerCase() !== binding.keyVaultSecretName.toLowerCase() &&
    !vaults.some((v) => v.vaultUri === keptUri)
  ) {
    errors.keyVaultSecretName = [
      `Another name moves this Rotation binding, and ${orgName} only allows moving one to a Registered vault shared with ${teamName}. ` +
        (vaults.length > 0
          ? `Choose one, or keep ${binding.keyVaultSecretName}.`
          : `None is: keep ${binding.keyVaultSecretName} until an Organization admin shares one.`),
    ];
  }
  const recipientProblem = recipientsProblem(parseRecipients(recipients));
  if (recipientProblem) errors.extraRecipients = [recipientProblem];
  if (!binding && !fresh && !clientSecretId)
    errors.clientSecretId = ["Choose the client secret to start from."];
  if (note.length > NOTE_MAX_LENGTH)
    errors.note = [`Notes are up to ${String(NOTE_MAX_LENGTH)} characters.`];
  if (save.error instanceof ValidationFailedError) addViolations(errors, save.error.violations);
  // What the server says about the extra addresses goes under their field,
  // until they're changed.
  const addressError =
    save.error instanceof ApiError && extraAddressCodes.includes(save.error.code)
      ? save.error.message
      : undefined;
  if (addressError && !errors.extraRecipients) errors.extraRecipients = [addressError];
  const invalid = Object.keys(errors).length > 0;
  const secretExists =
    save.error instanceof ApiError && save.error.code === "key_vault_secret_exists";
  // So does what it says about the vault. It can be tried again as it is,
  // once an Organization admin has done something about it. Focus goes back
  // to the vault, which brings the refusal into view: Save is further down.
  const vaultRefused = save.error instanceof ApiError && vaultErrorCodes.includes(save.error.code);
  const picker = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!vaultRefused) return;
    const chosen =
      picker.current?.querySelector<HTMLElement>("input:not([type=radio])") ??
      picker.current?.querySelector<HTMLElement>("input:checked");
    chosen?.focus();
  }, [vaultRefused, save.error]);
  const vaultError = vaultRefused ? (
    <span role="alert" className="block">
      {save.error?.message}
      {isAdmin && (
        <>
          {" "}
          Organization admins register and share vaults under{" "}
          <Link to="/o/$orgSlug/key-vaults" params={{ orgSlug }} className={linkStyles}>
            Key Vaults
          </Link>
          .
        </>
      )}
    </span>
  ) : undefined;
  const label = binding ? `Edit ${bindingLabel(binding)}` : "Create a Rotation binding";

  if (nowhere) {
    return (
      <DialogForm
        label={label}
        onSubmit={() => undefined}
        footer={
          <>
            <Cancel />
            <Button type="submit" variant="primary" disabled>
              Create and rotate
            </Button>
          </>
        }
      >
        <NoVaultShared orgSlug={orgSlug} orgName={orgName} teamName={teamName} isAdmin={isAdmin} />
        <Field label="Key Vault secret name">
          <Input value={name} disabled readOnly />
        </Field>
      </DialogForm>
    );
  }

  return (
    <DialogForm
      label={label}
      onSubmit={() => {
        if (!invalid) save.mutate();
      }}
      footer={
        <>
          <Cancel />
          <Button
            type="submit"
            variant="primary"
            disabled={invalid || (secretExists && !overwrite)}
            loading={save.isPending}
            loadingLabel="Saving…"
          >
            {binding ? "Save" : fresh || adopt ? "Create" : "Create and rotate"}
          </Button>
        </>
      }
    >
      {!binding && (
        <ClientSecretChoice
          unmanaged={unmanaged}
          start={startWith}
          onStart={setStartWith}
          clientSecretId={clientSecretId}
          onClientSecretId={setClientSecretId}
          adopt={adopt}
          onAdopt={setAdopt}
          error={errorOf(errors.clientSecretId)}
        />
      )}
      <div ref={picker} className="flex min-w-0 flex-col gap-3">
        <VaultPicker
          teamName={teamName}
          vaults={vaults}
          kept={kept}
          anotherAllowed={unregisteredVaultsAllowed}
          keptUri={keptUri}
          choice={choice}
          onChoose={(c) => {
            setChoice(c);
            moved();
          }}
          uri={vaultUri}
          onUriChange={(uri) => {
            setVaultUri(uri);
            moved();
          }}
          error={
            errorOf(errors.vault) ??
            (choice?.kind === "registered" || keptUri !== undefined ? vaultError : undefined)
          }
          uriError={errorOf(errors.vaultUri) ?? (choice?.kind === "uri" ? vaultError : undefined)}
          badges={badges}
          anotherBadge={
            teamVault &&
            !teamVault.registeredVault &&
            vaultHost(vaultUri.trim().toLowerCase()) === vaultHost(teamVault.vaultUri)
              ? "Team default"
              : undefined
          }
          help={
            lockHelp ??
            `The vaults shared with ${teamName}. ${
              unregisteredVaultsAllowed ? "" : `${orgName} only allows Registered vaults. `
            }Lookout checks it can reach ${binding ? "a new vault" : "the vault"} before saving.`
          }
        />
      </div>
      <Field
        label="Key Vault secret name"
        error={errorOf(errors.keyVaultSecretName)}
        help="The Key Vault secret Lookout writes each new client secret's value to."
      >
        <Input
          value={name}
          onChange={(ev) => {
            setName(ev.target.value);
            moved();
          }}
        />
      </Field>
      <div className="grid gap-3 min-[480px]:grid-cols-2">
        <Field
          label="Lifetime"
          error={errorOf(errors.lifetimeDays)}
          help={sourceHelp(
            "lifetime",
            "lifetimeDays",
            "How long each new client secret stays valid.",
          )}
        >
          <Select
            value={days.lifetime}
            disabled={org.lifetime.locked}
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
          </Select>
        </Field>
        <DaysField
          label="Rotation threshold (days)"
          value={days.threshold}
          errors={errors.rotationThresholdDays}
          locked={org.threshold.locked}
          help={sourceHelp(
            "threshold",
            "rotationThresholdDays",
            "How many days before the current client secret expires Lookout rotates it.",
          )}
          onChange={(threshold) => {
            setDays({ ...days, threshold });
          }}
        />
        <DaysField
          label="Heads-up offset (days)"
          value={days.headsUp}
          errors={errors.headsUpOffsetDays}
          locked={org.headsUp.locked}
          help={sourceHelp(
            "headsUp",
            "headsUpOffsetDays",
            "How many days before expiry the Heads-up goes out.",
          )}
          onChange={(headsUp) => {
            setDays({ ...days, headsUp });
          }}
        />
        <DaysField
          label="Deletion-warning offset (days)"
          value={days.deletionWarning}
          errors={errors.deletionWarningOffsetDays}
          locked={org.deletionWarning.locked}
          help={sourceHelp(
            "deletionWarning",
            "deletionWarningOffsetDays",
            "How many days before a superseded client secret expires the Deletion warning goes out.",
          )}
          onChange={(deletionWarning) => {
            setDays({ ...days, deletionWarning });
          }}
        />
      </div>
      <Field
        label="Extra addresses"
        error={errorOf(errors.extraRecipients)}
        help="Mailboxes with no Lookout Account, such as a vendor’s distribution list, that hear when it rotates or fails, besides the Team’s members. Each must be in one of the allowed domains. Separate them with commas."
      >
        <Textarea
          rows={2}
          value={recipients}
          onChange={(ev) => {
            setRecipients(ev.target.value);
            if (addressError) save.reset();
          }}
        />
      </Field>
      {!binding && (
        <>
          <Field
            label="Note"
            error={errorOf(errors.note)}
            help="Markdown, for whoever looks after it."
          >
            <Textarea
              rows={2}
              value={note}
              onChange={(ev) => {
                setNote(ev.target.value);
              }}
            />
          </Field>
          {!fresh && adopt && (
            <Callout tone="warning">
              <p>
                Lookout checks it can reach and read the vault before saving, but write permission
                is verified only at the first rotation.
              </p>
            </Callout>
          )}
        </>
      )}
      {(secretExists || overwrite) && (
        <Callout tone="warning">
          {fresh ? (
            <p>
              The Key Vault secret {name.trim()} already exists in this vault, and Lookout didn’t
              write it. Lookout overwrites it once the new client secret is ready
              {waitSeconds > 0 && <>, about {waitLabel(waitSeconds)} after creating it,</>} and
              again at every rotation, so whatever reads it now will get that instead.
            </p>
          ) : (
            <p>
              The Key Vault secret {name.trim()} already exists in this vault, and Lookout didn’t
              write it. Every rotation will overwrite it with this app registration’s new client
              secret, so whatever reads it now will get that instead.
            </p>
          )}
          <Checkbox
            className="mt-2"
            label="Overwrite the existing Key Vault secret"
            checked={overwrite}
            onChange={(ev) => {
              setOverwrite(ev.target.checked);
            }}
          />
        </Callout>
      )}
      {!(save.error instanceof ValidationFailedError) &&
        !secretExists &&
        !addressError &&
        !vaultRefused && <ErrorAlert error={save.error} />}
    </DialogForm>
  );
}

/** What a new Rotation binding starts with: one of the unmanaged client secrets, or a new one. */
type Start = "existing" | "new";

/**
 * The Create form's choice of client secret: an existing one, with which
 * to start from and whether to adopt it inside its row, or a new one. A
 * radiogroup, as the Key Vault picker is.
 */
function ClientSecretChoice({
  unmanaged,
  start,
  onStart,
  clientSecretId,
  onClientSecretId,
  adopt,
  onAdopt,
  error,
}: {
  unmanaged: AppRegistration["clientSecrets"];
  start: Start;
  onStart: (start: Start) => void;
  clientSecretId: string;
  onClientSecretId: (id: string) => void;
  adopt: boolean;
  onAdopt: (adopt: boolean) => void;
  error?: ReactNode;
}) {
  const id = useId();
  const none = unmanaged.length === 0;
  const existing = start === "existing";
  // --fg-3 has too little contrast on the chosen row's --accent-soft, so its
  // help is --fg-2 there; an error stays --danger.
  const chosen = "bg-accent-soft [&_.text-fg-3]:text-fg-2";
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <span id={`${id}-label`} className="text-xs font-medium text-fg-2">
        Client secret
      </span>
      <div
        role="radiogroup"
        aria-labelledby={`${id}-label`}
        className={cx(
          "rounded-sm border bg-surface",
          error === undefined ? "border-border-strong" : "border-danger",
        )}
        onKeyDown={(ev) => {
          // Enter would save the binding with what's chosen so far.
          if (ev.key === "Enter" && ev.target instanceof HTMLInputElement) ev.preventDefault();
        }}
      >
        <div className={cx(existing && !none && chosen)}>
          <Radio
            className={none ? "px-2.5 pt-2" : "px-2.5 py-2"}
            name={id}
            label={<span className="font-medium">An existing client secret</span>}
            // Why it can't be chosen is under the row, which a disabled row
            // dims, so it stays legible.
            {...(none ? { "aria-describedby": `${id}-none` } : {})}
            help={
              none
                ? undefined
                : !existing
                  ? `One of its ${String(unmanaged.length)} unmanaged client secret${unmanaged.length === 1 ? "" : "s"}.`
                  : adopt
                    ? "The selected one becomes current as it is, and Lookout writes nothing until it next rotates."
                    : "Lookout rotates at once: it creates a new client secret and writes it to the vault. The selected one is superseded: it stays valid until it expires, and Lookout then deletes it."
            }
            checked={existing && !none}
            disabled={none}
            onChange={() => {
              onStart("existing");
            }}
          />
          {none && (
            <p id={`${id}-none`} className="pr-2.5 pb-2 pl-8.5 text-xs text-fg-3">
              This app registration has no unmanaged client secret.
            </p>
          )}
          {existing && !none && (
            <div className="flex min-w-0 flex-col gap-2.5 pr-2.5 pb-2.5 pl-8.5">
              <Field
                label="The client secret to start from"
                error={error}
                help={
                  unmanaged.some((s) => s.exemption && !s.exemption.inherited)
                    ? "Only unmanaged ones can be bound. Choosing one marked exempt ends its exemption."
                    : "Only unmanaged ones can be bound."
                }
              >
                <Select
                  value={clientSecretId}
                  onChange={(ev) => {
                    onClientSecretId(ev.target.value);
                  }}
                >
                  {unmanaged.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.displayName ?? s.keyId} · {describeExpiry(s.endAt)}
                      {s.exemption && " · exempt"}
                    </option>
                  ))}
                </Select>
              </Field>
              <Checkbox
                label="This vault already holds its value"
                help="Adopt the selected client secret as current, and write nothing."
                checked={adopt}
                onChange={(ev) => {
                  onAdopt(ev.target.checked);
                }}
              />
            </div>
          )}
        </div>
        <Radio
          className={cx("border-t border-border px-2.5 py-2", !existing && chosen)}
          name={id}
          label={<span className="font-medium">A new client secret</span>}
          help={
            none
              ? "Lookout creates a client secret and writes its value to the vault."
              : "Lookout creates a client secret and writes its value to the vault. The client secrets on the app registration now aren’t changed, and stay unmanaged."
          }
          checked={start === "new" || none}
          onChange={() => {
            onStart("new");
          }}
        />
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
  help: ReactNode;
  placeholder?: string;
  onChange: (value: string) => void;
}) {
  return (
    <Field label={label} error={errorOf(errors)} help={help}>
      <Input
        inputMode="numeric"
        value={value}
        disabled={locked}
        placeholder={placeholder}
        className="tabular-nums"
        onChange={(ev) => {
          onChange(ev.target.value);
        }}
      />
    </Field>
  );
}
