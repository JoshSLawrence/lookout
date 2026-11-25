import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { KeyRound, Pencil, Plus, Wrench } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";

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
  type TeamKeyVaultList,
} from "../api/client";
import {
  createRotationBinding,
  forceCleanup,
  forceRotation,
  orgDefaultsQuery,
  orgQuery,
  repairRotationBinding,
  setAppRegistrationDefault,
  teamKeyVaultsQuery,
  updateRotationBinding,
  writeRotationNow,
} from "../api/queries";
import {
  defaultKeyVaultSecretName,
  extraAddressCodes,
  keyVaultSecretNameProblem,
  parseRecipients,
  recipientsProblem,
  vaultUriProblem,
  whyNotRotatable,
} from "../bindings";
import { blockedNote } from "../extraAddresses";
import { keptUnregistered, keptVault, startingVault, vaultRequest } from "../keyVaults";
import {
  bindingStateLabel,
  bindingStateTone,
  describeCleanup,
  describeExpiry,
  nextRotation,
} from "../labels";
import {
  formatTimeOfDay,
  rotationPhase,
  waitAdjective,
  waitLabel,
  whyNotWait,
  type RotationPhase,
} from "../rotation";
import { resolve, type Overrides, type TenantPolicy } from "../rotationPolicy";
import { ExpiryPill } from "./AppRegistrationParts";
import { NoVaultShared, VaultPicker } from "./KeyVaults";
import { NOTE_MAX_LENGTH, NoteEditor } from "./NoteEditor";
import {
  Button,
  Callout,
  Card,
  Checkbox,
  DefinitionList,
  Dialog,
  DialogClose,
  DialogFooter,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  Loading,
  Pill,
  Section,
  Select,
  Textarea,
  Time,
  dataLinkStyles,
  linkStyles,
} from "./ui";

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

/** A success, said where it happened, after a dialog closes. */
function Done({ message }: { message: string | null }) {
  if (!message) return null;
  return (
    <p role="status" className="text-[13px] text-success-soft-fg">
      {message}
    </p>
  );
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

/**
 * An app registration's Rotation bindings, a card each, and its app
 * registration default. Its Team owners and Organization admins create and
 * edit them, force rotations and cleanups, and repair Broken bindings, each
 * in a dialog.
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
  const [message, setMessage] = useState<string | null>(null);
  const blocked = whyNotRotatable(app, tenant);
  const policy = policyOf(tenant);
  const org = useQuery(orgQuery(orgSlug));
  const teamId = app.teamId ?? "";
  // Only the Team's members and Organization admins may list them.
  const vaults = useQuery({
    ...teamKeyVaultsQuery(orgSlug, teamId),
    enabled: teamId !== "" && (canManage || detail.canSeeActivity),
  });
  // An Organization that doesn't use Registered vaults has no use for the
  // word.
  const usesRegisteredVaults =
    vaults.data !== undefined &&
    (vaults.data.vaults.length > 0 || !vaults.data.unregisteredVaultsAllowed);

  return (
    <Section
      title="Rotation bindings"
      description="Each rotates one of this app registration’s client secrets into a Key Vault secret before it expires. Lookout writes the new value to the vault and never keeps it."
      actions={
        canManage && !blocked ? (
          <CreateBindingDialog
            orgSlug={orgSlug}
            detail={detail}
            defaults={defaults}
            policy={policy}
            isAdmin={org.data?.role === "admin"}
            onOpen={() => {
              setMessage(null);
            }}
            onDone={setMessage}
          />
        ) : undefined
      }
    >
      {message && (
        <Callout tone="success" role="status" className="mb-3">
          <p>{message}</p>
        </Callout>
      )}
      {bindings.length === 0 ? (
        <EmptyState icon={KeyRound} title="No Rotation bindings yet">
          {blocked ??
            (canManage
              ? "Bind a client secret to a Key Vault secret, and Lookout rotates it before it expires."
              : "Its Team owners and Organization admins create them.")}
        </EmptyState>
      ) : (
        <>
          {blocked && (
            <Callout className="mb-3">
              <p>{blocked}</p>
            </Callout>
          )}
          <ul className="flex flex-col gap-3">
            {bindings.map((b) => (
              <BindingCard
                key={b.id}
                orgSlug={orgSlug}
                app={app}
                binding={b}
                canManage={canManage && !blocked}
                canEditNotes={detail.canEditNotes}
                isAdmin={org.data?.role === "admin"}
                usesRegisteredVaults={usesRegisteredVaults}
                waitSeconds={detail.rotationPropagationWaitSeconds}
                defaults={defaults}
                policy={policy}
              />
            ))}
          </ul>
        </>
      )}
      {canManage && (
        <AppDefaultRow
          orgSlug={orgSlug}
          app={app}
          saved={detail.appRegistrationDefault}
          defaults={defaults}
          policy={policy}
        />
      )}
    </Section>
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
 * What a binding's dialog shows until the vaults the Team may choose from
 * load. They're loaded as it opens, and what it opened with stays: the
 * list changing under it must not change what's chosen. Without the list,
 * there's no form, as it would be the form of a Team with none.
 */
function WithVaults({
  orgSlug,
  app,
  children,
}: {
  orgSlug: string;
  app: AppRegistration;
  children: (team: TeamKeyVaultList) => ReactNode;
}) {
  const query = useQuery({
    ...teamKeyVaultsQuery(orgSlug, app.teamId ?? ""),
    refetchOnMount: "always",
  });
  const [vaults, setVaults] = useState<TeamKeyVaultList>();
  if (vaults === undefined && query.isFetchedAfterMount && query.isSuccess) setVaults(query.data);

  // The dialog opened before it had a field to focus, or the button that
  // loaded the list again had it, and has gone.
  const form = useRef<HTMLDivElement>(null);
  const loaded = vaults !== undefined;
  useEffect(() => {
    const dialog = form.current?.closest("[role=dialog]");
    const focused = document.activeElement;
    if (!loaded || !dialog || (focused !== dialog && focused !== document.body)) return;
    const first = form.current?.querySelector<HTMLElement>(
      "select:enabled, input:enabled:not([type=radio]), input[type=radio]:checked, textarea:enabled",
    );
    first?.focus();
  }, [loaded]);

  if (vaults) return <div ref={form}>{children(vaults)}</div>;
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

function CreateBindingDialog({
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
        <Button variant="primary" size="sm" icon={Plus}>
          Create a Rotation binding
        </Button>
      }
      title="Create a Rotation binding"
      description="It binds one of this app registration’s unmanaged client secrets to a Key Vault secret, which Lookout writes each new client secret’s value to."
    >
      <WithDefaults defaults={defaults}>
        {(d) => (
          <WithVaults orgSlug={orgSlug} app={detail.appRegistration}>
            {(team) => (
              <BindingForm
                orgSlug={orgSlug}
                app={detail.appRegistration}
                team={team}
                isAdmin={isAdmin}
                defaults={d}
                appDefault={detail.appRegistrationDefault}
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

function BindingCard({
  orgSlug,
  app,
  binding: b,
  canManage,
  canEditNotes,
  isAdmin,
  usesRegisteredVaults,
  waitSeconds,
  defaults,
  policy,
}: {
  orgSlug: string;
  app: AppRegistration;
  binding: RotationBinding;
  canManage: boolean;
  canEditNotes: boolean;
  isAdmin: boolean;
  /** Whether the Team has a Registered vault to bind to, or needs one. */
  usesRegisteredVaults: boolean;
  /** How long a rotation waits before it writes to Key Vault. */
  waitSeconds: number;
  defaults: UseQueryResult<OrganizationDefaults>;
  policy: TenantPolicy;
}) {
  const [message, setMessage] = useState<string | null>(null);
  // What a rotation's own message says is over once the rotation is.
  const [rotationMessage, setRotationMessage] = useState<string | null>(null);
  const name = `${b.keyVaultSecretName} in ${b.vaultUri}`;
  const e = b.effective;
  const clear = () => {
    setMessage(null);
    setRotationMessage(null);
  };
  const announcement = useRotationNews(orgSlug, b, () => {
    setRotationMessage(null);
  });
  // Where focus goes when Write now, which had it, has gone.
  const forceButton = useRef<HTMLButtonElement>(null);

  return (
    <li aria-label={`Rotation binding ${b.keyVaultSecretName}`} className="@container">
      <Card
        title={<code className="text-[13px]">{b.keyVaultSecretName}</code>}
        pills={
          <>
            <Pill tone={bindingStateTone[b.state]} dot className="shrink-0">
              {bindingStateLabel[b.state]}
            </Pill>
            {(b.rotation ?? b.rotationQueued) && (
              <Pill tone="info" dot className="shrink-0">
                {b.rotation ? "Rotating" : "Rotation queued"}
              </Pill>
            )}
          </>
        }
        description={
          <>
            <BindingVault
              orgSlug={orgSlug}
              binding={b}
              isAdmin={isAdmin}
              usesRegisteredVaults={usesRegisteredVaults}
            />
            <span className="font-mono text-xs [overflow-wrap:anywhere]">{b.vaultUri}</span>
          </>
        }
        footer={
          canManage ? (
            <>
              <ForceRotationDialog
                orgSlug={orgSlug}
                app={app}
                binding={b}
                waitSeconds={waitSeconds}
                buttonRef={forceButton}
                onOpen={clear}
                onDone={setRotationMessage}
              />
              <WriteNowDialog
                orgSlug={orgSlug}
                app={app}
                binding={b}
                forceButton={forceButton}
                onOpen={clear}
                onDone={setRotationMessage}
              />
              <EditBindingDialog
                orgSlug={orgSlug}
                app={app}
                binding={b}
                defaults={defaults}
                policy={policy}
                isAdmin={isAdmin}
                onOpen={clear}
                onDone={setMessage}
              />
              {b.state === "broken" && (
                <RepairDialog
                  orgSlug={orgSlug}
                  app={app}
                  binding={b}
                  onOpen={clear}
                  onDone={setMessage}
                />
              )}
              <Done message={rotationMessage ?? message} />
            </>
          ) : undefined
        }
      >
        {/* The card updates itself, so it says what changed. */}
        <p aria-live="polite" className="sr-only">
          {announcement}
        </p>
        <BindingProblems binding={b} />
        <DefinitionList
          className="@max-[520px]:grid-cols-1 @max-[520px]:gap-y-0.5 @max-[520px]:[&>dd]:mb-2"
          items={[
            // Null rather than left out, so the dialogs in the rows below stay
            // mounted as a rotation starts and ends.
            b.rotation && {
              term: "Rotation",
              detail: <RotationProgress binding={b} waitSeconds={waitSeconds} />,
            },
            {
              term: "Current client secret",
              detail: b.currentClientSecret ? (
                <ClientSecretLine secret={b.currentClientSecret} />
              ) : (
                "None"
              ),
            },
            {
              term: "Superseded",
              detail:
                b.supersededClientSecrets.length === 0 ? (
                  "None"
                ) : (
                  <ul
                    aria-label={`Superseded client secrets of ${b.keyVaultSecretName}`}
                    className="flex flex-col gap-2"
                  >
                    {b.supersededClientSecrets.map((s) => (
                      <li key={s.keyId}>
                        <ClientSecretLine
                          secret={s}
                          superseded
                          worksUntil={stillWorks(b, s)}
                          restart={b.state === "active" && !b.rotationQueued && !b.rotation}
                          actions={
                            <>
                              {s.cleanupQueued && (
                                <Pill tone="info" dot>
                                  Cleanup queued
                                </Pill>
                              )}
                              {canManage && (
                                <CleanupDialog
                                  orgSlug={orgSlug}
                                  app={app}
                                  binding={b}
                                  secret={s}
                                  onOpen={clear}
                                  onDone={setMessage}
                                />
                              )}
                            </>
                          }
                        />
                        {s.cleanupError && (
                          <p className="mt-0.5 text-xs text-danger">
                            Last cleanup failed: {s.cleanupError}
                          </p>
                        )}
                      </li>
                    ))}
                  </ul>
                ),
            },
            {
              term: b.rotation ? "Schedule" : "Rotation",
              detail: (
                <>
                  <NextRotation binding={b} />
                  {e && (
                    <span className="mt-0.5 block text-xs text-fg-2">
                      {e.rotationThresholdDays} days before expiry, to a client secret valid for{" "}
                      {e.lifetimeDays} days. Heads-up {e.headsUpOffsetDays} days, Deletion warning{" "}
                      {e.deletionWarningOffsetDays} days before expiry.
                    </span>
                  )}
                </>
              ),
            },
            {
              term: "Extra addresses",
              detail:
                b.extraRecipients.length === 0 ? (
                  <span className="text-fg-3">None</span>
                ) : (
                  <ExtraAddressList binding={b} />
                ),
            },
            {
              term: "Note",
              detail: (
                <NoteEditor
                  orgSlug={orgSlug}
                  appRegistrationId={app.id}
                  bindingId={b.id}
                  note={b.note}
                  canEdit={canEditNotes}
                  label={`Note on the Rotation binding ${name}`}
                />
              ),
            },
          ]}
        />
      </Card>
    </li>
  );
}

/**
 * A binding's extra addresses, one a line, each outside the Allowed
 * domains marked Blocked: it stays on the binding and gets nothing.
 */
function ExtraAddressList({ binding: b }: { binding: RotationBinding }) {
  const blocked = (a: string) => b.blockedExtraRecipients.includes(a);
  return (
    <>
      <ul aria-label={`Extra addresses of ${b.keyVaultSecretName}`} className="flex flex-col gap-1">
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
function BindingProblems({ binding: b }: { binding: RotationBinding }) {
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

/** How a managed client secret is named: its display name, or its key ID. */
function secretName(s: ManagedClientSecret): string {
  return s.displayName ?? s.keyId;
}

/**
 * A binding's client secret: its name, hint and expiry, with its key ID
 * beneath. A superseded one says when it's cleaned up, which is when it
 * expires, rather than warning that it expires.
 */
function ClientSecretLine({
  secret: s,
  superseded = false,
  worksUntil = false,
  restart = false,
  actions,
}: {
  secret: ManagedClientSecret;
  superseded?: boolean;
  /** Whether to say until when it still works. */
  worksUntil?: boolean;
  /** Whether the vault holds its replacement, which apps get by restarting. */
  restart?: boolean;
  /** Beside its expiry, such as Clean up. */
  actions?: ReactNode;
}) {
  return (
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
      <span className="min-w-0">
        {s.displayName ?? "A client secret Lookout hasn’t synced yet"}
      </span>
      {s.hint && <code className="text-fg-2">{s.hint}…</code>}
      {superseded ? (
        <Pill tone="outline" className="shrink-0">
          {describeCleanup(s.endAt)}
        </Pill>
      ) : (
        <span className="inline-flex shrink-0">
          <ExpiryPill endAt={s.endAt} />
        </span>
      )}
      {actions}
      {worksUntil && s.endAt && (
        <span className="basis-full text-xs text-fg-2">
          Works until <Time at={s.endAt} />
          {restart && "; restart apps reading the vault at startup."}
        </span>
      )}
      <span className="basis-full text-xs text-fg-3">
        Key ID <code>{s.keyId}</code>
      </span>
    </span>
  );
}

/**
 * Whether a binding's superseded client secret still works, until a time
 * that's known: it's in Entra, on an app registration that is too, hasn't
 * expired, and isn't about to be cleaned up.
 */
function stillWorks(b: RotationBinding, s: ManagedClientSecret): boolean {
  return (
    b.state !== "paused" &&
    s.clientSecretId !== null &&
    !s.cleanupQueued &&
    s.endAt !== null &&
    new Date(s.endAt).getTime() > Date.now()
  );
}

/**
 * When a binding next rotates on schedule, or why it doesn't, and when it
 * last did.
 */
function NextRotation({ binding: b }: { binding: RotationBinding }) {
  const { at, label } = nextRotation(b);
  return (
    <>
      {at ? (
        <>
          Next <Time at={at} />
        </>
      ) : (
        label
      )}
      <span className="text-fg-2">
        {" · "}
        {b.lastRotatedAt ? (
          <>
            last <Time at={b.lastRotatedAt} />
          </>
        ) : (
          "not yet rotated"
        )}
      </span>
    </>
  );
}

/**
 * What's new of a binding's rotation, for a screen reader, as the card updates
 * itself: nothing until something changes. When a rotation ends, it reloads
 * what else shows it, and calls onEnd.
 */
function useRotationNews(orgSlug: string, b: RotationBinding, onEnd: () => void): string {
  const phase = rotationPhase(b);
  const [seen, setSeen] = useState({
    phase,
    queued: b.rotationQueued,
    rotatedAt: b.lastRotatedAt,
    failures: b.consecutiveFailures,
  });
  const [news, setNews] = useState("");
  const over = (seen.phase !== null || seen.queued) && phase === null && !b.rotationQueued;
  if (
    seen.phase !== phase ||
    seen.queued !== b.rotationQueued ||
    seen.rotatedAt !== b.lastRotatedAt ||
    seen.failures !== b.consecutiveFailures
  ) {
    setSeen({
      phase,
      queued: b.rotationQueued,
      rotatedAt: b.lastRotatedAt,
      failures: b.consecutiveFailures,
    });
    const said = rotationNews(b, phase, {
      rotated: seen.rotatedAt !== b.lastRotatedAt,
      failed: b.consecutiveFailures > seen.failures,
    });
    if (said !== null) setNews(`${b.keyVaultSecretName}: ${said}`);
    if (over) onEnd();
  }

  // The rest of the page, such as its Activity, says the rotation ended too.
  const queryClient = useQueryClient();
  const idle = phase === null && !b.rotationQueued;
  const wasIdle = useRef(idle);
  useEffect(() => {
    if (idle && !wasIdle.current) {
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
    }
    wasIdle.current = idle;
  }, [idle, orgSlug, queryClient]);
  return news;
}

/** What a screen reader hears of a binding's rotation, or null for nothing new. */
function rotationNews(
  b: RotationBinding,
  phase: RotationPhase | null,
  { rotated, failed }: { rotated: boolean; failed: boolean },
): string | null {
  if (phase === null) {
    if (failed) return `Rotation failed. ${b.lastError ?? ""}`.trim();
    return rotated ? "Rotated." : null;
  }
  switch (phase) {
    case "creating":
      return "Rotating. Creating the new client secret.";
    case "waiting":
      return `Created the new client secret. Writes it to Key Vault at about ${formatTimeOfDay(b.rotation?.writesAt ?? "")}.`;
    case "hurried":
    case "writing":
      return "Writing the new client secret to Key Vault now.";
  }
}

/** What a rotation in progress has done, and what it does next, and when. */
function RotationProgress({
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
}

/**
 * What skipping the rest of the delay before writing to Key Vault may do, for
 * the two places that offer it, after saying which delay.
 */
const duringThatTime =
  "Entra may refuse the new client secret for some sign-ins during that time. Applications that still have the current client secret keep working.";

/**
 * Queues a rotation of a binding now, once confirmed. While one is in progress
 * its button says so, and does nothing.
 */
function ForceRotationDialog({
  orgSlug,
  app,
  binding: b,
  waitSeconds,
  buttonRef,
  onOpen,
  onDone,
}: ActionProps & { waitSeconds: number; buttonRef: RefObject<HTMLButtonElement | null> }) {
  const reload = useReload(orgSlug);
  const [open, setOpen] = useState(false);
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
      trigger={
        <Button
          ref={buttonRef}
          size="sm"
          aria-label={
            rotating
              ? `Rotating ${b.keyVaultSecretName}`
              : `Force rotation of ${b.keyVaultSecretName}`
          }
          loading={rotating}
          loadingLabel="Rotating…"
          keepFocus
        >
          Force rotation
        </Button>
      }
      title={`Force a rotation of ${b.keyVaultSecretName}?`}
      description={`Lookout creates a new client secret on ${app.displayName} now, writes its value to ${b.keyVaultSecretName}, and supersedes the current one, which stays valid until it expires.`}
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
 * it has focus, or its dialog is open, as the card updates itself: focus would
 * be lost to the page, and the dialog closed unread.
 */
function WriteNowDialog({
  orgSlug,
  app,
  binding: b,
  forceButton,
  onOpen,
  onDone,
}: ActionProps & { forceButton: RefObject<HTMLButtonElement | null> }) {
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
        // Its button goes now, and the Force rotation button stays.
        event.preventDefault();
        forceButton.current?.focus();
      }}
      trigger={
        waiting || open || focused ? (
          <Button
            size="sm"
            aria-label={`Write ${b.keyVaultSecretName} to Key Vault now`}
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
 * name before Lookout queues it. A binding's card offers it beside each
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
 * Repairs a Broken binding: rotate now, writing a new client secret to the
 * vault, or adopt another client secret whose value the vault already
 * holds.
 */
function RepairDialog({ orgSlug, app, binding: b, onOpen, onDone }: ActionProps) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) onOpen();
        setOpen(o);
      }}
      trigger={
        <Button
          variant="primary"
          size="sm"
          icon={Wrench}
          aria-label={`Repair ${b.keyVaultSecretName}`}
        >
          Repair
        </Button>
      }
      title={`Repair ${b.keyVaultSecretName}`}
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

function RepairForm({ orgSlug, app, binding: b, onDone }: Omit<ActionProps, "onOpen">) {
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
      onDone(`Repaired ${b.keyVaultSecretName}.`);
    },
  });
  return (
    <DialogForm
      label={`Repair ${b.keyVaultSecretName}`}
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
          Lookout creates a new client secret and writes it to {b.keyVaultSecretName}.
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
          help={`Only if ${b.keyVaultSecretName} already holds its value: Lookout can’t check.`}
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
              </option>
            ))}
          </Select>
        </Field>
      )}
      <ErrorAlert error={adopt.error} />
    </DialogForm>
  );
}

function EditBindingDialog({
  orgSlug,
  app,
  binding: b,
  defaults,
  policy,
  isAdmin,
  onOpen,
  onDone,
}: ActionProps & {
  defaults: UseQueryResult<OrganizationDefaults>;
  policy: TenantPolicy;
  isAdmin: boolean;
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
        <Button size="sm" variant="ghost" icon={Pencil} aria-label={`Edit ${b.keyVaultSecretName}`}>
          Edit
        </Button>
      }
      title={`Edit ${b.keyVaultSecretName}`}
      description="Changes apply from its next rotation. Moving it to another vault or Key Vault secret writes there from then on, and leaves the old one as it is."
    >
      <WithDefaults defaults={defaults}>
        {(d) => (
          <WithVaults orgSlug={orgSlug} app={app}>
            {(team) => (
              <BindingForm
                orgSlug={orgSlug}
                app={app}
                team={team}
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
 * The overrides a binding, or an app registration default, sends: each
 * value that differs from its Organization default. A value equal to an
 * unlocked default follows the default, and a Locked one is never sent:
 * every binding uses it, whatever the form says.
 */
function overridesOf(days: Days, d: OrganizationDefaults, blankIsDefault: boolean) {
  const org = orgValues(d);
  const overrides: Overrides & BindingOverrides = {};
  const errors: Record<string, string[]> = {};
  for (const [key, field] of dayFields) {
    if (org[key].locked) continue;
    const text = days[key].trim();
    if (text === "" && blankIsDefault) continue;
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

/** Which vault a binding's card says it writes to, above its URI. */
function BindingVault({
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
      <span className="block text-fg [overflow-wrap:anywhere]">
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
  if (!usesRegisteredVaults) return null;
  return (
    <span className="mb-1 block">
      <Pill tone="outline">Unregistered vault</Pill>
    </span>
  );
}

/** The error codes about a binding's vault, which its field shows. */
const vaultErrorCodes = [
  "vault_not_available",
  "unregistered_vaults_not_allowed",
  "key_vault_wrong_tenant",
];

/** Those that mean what the Team may choose from changed since it loaded. */
const vaultsChangedCodes = ["vault_not_available", "unregistered_vaults_not_allowed"];

function BindingForm({
  orgSlug,
  app,
  team,
  isAdmin,
  binding: current,
  defaults,
  appDefault,
  policy,
  onDone,
}: {
  orgSlug: string;
  app: AppRegistration;
  /** The vaults that the Team that claims app may choose from, as the dialog opened. */
  team: TeamKeyVaultList;
  isAdmin: boolean;
  /** The binding to edit; without one, the form creates one. */
  binding?: RotationBinding;
  defaults: OrganizationDefaults;
  appDefault?: AppRegistrationDefault;
  policy: TenantPolicy;
  onDone: (message: string) => void;
}) {
  const reload = useReload(orgSlug);
  const queryClient = useQueryClient();
  // As the dialog opened: the card behind it may load a newer one.
  const [binding] = useState(current);
  const { vaults, unregisteredVaultsAllowed } = team;
  const teamName = app.teamName ?? "the Team";
  const orgName = useQuery(orgQuery(orgSlug)).data?.name ?? "This Organization";
  const kept = keptVault(vaults, binding);
  const keptUri = keptUnregistered(team, binding);
  // A new binding with no vault it may be created on.
  const nowhere = !binding && vaults.length === 0 && !unregisteredVaultsAllowed;
  const org = orgValues(defaults);
  const unmanaged = app.clientSecrets.filter((s) => !s.managed);
  const start = (key: keyof Days, field: (typeof dayFields)[number][1]): string => {
    if (org[key].locked) return String(org[key].days);
    const own = binding ? binding.overrides[field] : appDefault?.overrides[field];
    return String(own ?? org[key].days);
  };
  const [clientSecretId, setClientSecretId] = useState(unmanaged.at(0)?.id ?? "");
  const [choice, setChoice] = useState(() => startingVault(team, binding, appDefault?.vaultUri));
  // "Another vault…" starts empty beside a Registered vault: its URI would
  // mean that vault again.
  const [vaultUri, setVaultUri] = useState(
    choice?.kind === "uri" ? (binding?.vaultUri ?? appDefault?.vaultUri ?? "") : "",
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
            : `Created ${name.trim()}. Lookout rotates its client secret into the vault now; its card says when the value is written.`,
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
  const { overrides, errors } = overridesOf(days, defaults, false);
  if (Object.keys(errors).length === 0) {
    addViolations(errors, resolve(defaults, overrides, policy).violations);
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
  if (!binding && !clientSecretId)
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
  const label = binding ? `Edit ${binding.keyVaultSecretName}` : "Create a Rotation binding";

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
            {binding ? "Save" : adopt ? "Create" : "Create and rotate"}
          </Button>
        </>
      }
    >
      {!binding &&
        (unmanaged.length === 0 ? (
          <Callout tone="warning">
            <p>Every client secret already belongs to a Rotation binding.</p>
          </Callout>
        ) : (
          <Field
            label="Client secret"
            error={errorOf(errors.clientSecretId)}
            help="The client secret it starts from. Only unmanaged ones can be bound."
          >
            <Select
              value={clientSecretId}
              onChange={(ev) => {
                setClientSecretId(ev.target.value);
              }}
            >
              {unmanaged.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.displayName ?? s.keyId} · {describeExpiry(s.endAt)}
                </option>
              ))}
            </Select>
          </Field>
        ))}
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
          help={`The vaults shared with ${teamName}. ${
            unregisteredVaultsAllowed ? "" : `${orgName} only allows Registered vaults. `
          }Lookout checks it can reach ${binding ? "a new vault" : "the vault"} before saving.`}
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
          help={org.lifetime.locked ? lockedHelp : "How long each new client secret stays valid."}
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
          <Checkbox
            label="This vault already holds the current value"
            help="Adopt the selected client secret as current, and write nothing. Otherwise Lookout rotates at once: it creates a new client secret, writes it to the vault, and the selected one is superseded, valid until it expires."
            checked={adopt}
            onChange={(ev) => {
              setAdopt(ev.target.checked);
            }}
          />
          {adopt && (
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
          <p>
            The Key Vault secret {name.trim()} already exists in this vault, and Lookout didn’t
            write it. Every rotation will overwrite it with this app registration’s new client
            secret, so whatever reads it now will get that instead.
          </p>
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
    <Field label={label} error={errorOf(errors)} help={locked ? lockedHelp : help}>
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

/**
 * The app registration default, which pre-fills new Rotation bindings on
 * this app registration, as one row. Editing it opens a dialog, where every
 * value is optional; a blank one takes the Organization default.
 */
function AppDefaultRow({
  orgSlug,
  app,
  saved,
  defaults,
  policy,
}: {
  orgSlug: string;
  app: AppRegistration;
  saved: AppRegistrationDefault;
  defaults: UseQueryResult<OrganizationDefaults>;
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
    saved.extraRecipients.length > 0 && `extra addresses ${saved.extraRecipients.join(", ")}`,
  ].filter(Boolean);
  return (
    <div className="mt-3 flex items-start gap-3 rounded-md border border-border bg-surface px-3.5 py-2.5 text-[13px] shadow-sm">
      <p className="min-w-0 flex-1 text-fg-2 [overflow-wrap:anywhere]">
        <span className="font-medium text-fg">App registration default:</span>{" "}
        {summary.length === 0
          ? "none. New Rotation bindings start from the Organization defaults."
          : `new Rotation bindings start with ${summary.join("; ")}.`}
      </p>
      <Dialog
        open={open}
        onOpenChange={setOpen}
        trigger={
          <Button
            size="xs"
            variant="ghost"
            icon={Pencil}
            aria-label="Edit the app registration default"
          >
            Edit
          </Button>
        }
        title="App registration default"
        description="It pre-fills new Rotation bindings on this app registration. Every value is optional: a blank one takes the Organization default."
      >
        <WithDefaults defaults={defaults}>
          {(d) => (
            <AppDefaultForm
              orgSlug={orgSlug}
              app={app}
              saved={saved}
              defaults={d}
              policy={policy}
              onClose={() => {
                setOpen(false);
              }}
            />
          )}
        </WithDefaults>
      </Dialog>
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
  // A Locked value shows as it is, whatever was saved before it was
  // Locked, and isn't sent.
  const start = (key: keyof Days, field: (typeof dayFields)[number][1]): string => {
    if (org[key].locked) return String(org[key].days);
    const n = saved.overrides[field];
    return n === null || n === undefined ? "" : String(n);
  };
  const [vaultUri, setVaultUri] = useState(saved.vaultUri ?? "");
  const [days, setDays] = useState<Days>({
    lifetime: start("lifetime", "lifetimeDays"),
    threshold: start("threshold", "rotationThresholdDays"),
    headsUp: start("headsUp", "headsUpOffsetDays"),
    deletionWarning: start("deletionWarning", "deletionWarningOffsetDays"),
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
  const addressError =
    save.error instanceof ApiError && extraAddressCodes.includes(save.error.code)
      ? save.error.message
      : undefined;
  if (addressError && !errors.extraRecipients) errors.extraRecipients = [addressError];
  const invalid = Object.keys(errors).length > 0;
  const blank = (key: keyof Days) => `Organization default: ${String(org[key].days)}`;

  return (
    <DialogForm
      label="App registration default"
      onSubmit={() => {
        if (!invalid) save.mutate();
      }}
      footer={
        <>
          <Cancel />
          <Button
            type="submit"
            variant="primary"
            disabled={invalid}
            loading={save.isPending}
            loadingLabel="Saving…"
          >
            Save the app registration default
          </Button>
        </>
      }
    >
      <Field label="Default vault URI" error={errorOf(errors.vaultUri)} help="Optional.">
        <Input
          value={vaultUri}
          onChange={(ev) => {
            setVaultUri(ev.target.value);
          }}
        />
      </Field>
      <div className="grid gap-3 min-[480px]:grid-cols-2">
        <Field
          label="Default Lifetime"
          error={errorOf(errors.lifetimeDays)}
          help={org.lifetime.locked ? lockedHelp : "Optional."}
        >
          <Select
            value={days.lifetime}
            disabled={org.lifetime.locked}
            onChange={(ev) => {
              setDays({ ...days, lifetime: ev.target.value });
            }}
          >
            <option value="">{`Organization default (${String(org.lifetime.days)} days)`}</option>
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
      </div>
      <Field
        label="Default extra addresses"
        error={errorOf(errors.extraRecipients)}
        help="Optional. Each must be in one of the allowed domains. Separate them with commas."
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
      {!(save.error instanceof ValidationFailedError) &&
        save.error instanceof ApiError &&
        !addressError && <ErrorAlert error={save.error} />}
    </DialogForm>
  );
}
