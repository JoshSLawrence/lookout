import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { KeyRound } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";

import {
  type AppRegistration,
  type AppRegistrationDetail,
  type EntraTenant,
  type ManagedClientSecret,
  type RotationBinding,
  type VaultHealth,
  isNotFound,
  loadFailed,
} from "../../api/client";
import {
  appRegistrationQuery,
  entraTenantsQuery,
  orgDefaultsQuery,
  orgQuery,
  registeredVaultQuery,
  rotationBindingQuery,
  teamKeyVaultsQuery,
} from "../../api/queries";
import {
  currentIsGone,
  lastRotationFailed,
  policyOf,
  secretTitle,
  stillWorks,
  whyNotRotatable,
} from "../../bindings";
import { bindingLabel } from "../../bindingNames";
import { ExpiryMoment, ExpiryPill } from "../../components/AppRegistrationParts";
import { BindingStatePills } from "../../components/BindingState";
import {
  BindingProblems,
  BindingVault,
  CleanupDialog,
  DeleteBindingDialog,
  EditBindingDialog,
  ExtraAddressList,
  ForceRotationDialog,
  InterruptedRotationLine,
  InterruptedRotationPill,
  RepairDialog,
  RotationProgress,
  WriteNowDialog,
} from "../../components/Bindings";
import { NoteCard } from "../../components/NoteEditor";
import { RotationSchedule } from "../../components/RotationSchedule";
import { HealthPill } from "../../components/VaultHealth";
import {
  Callout,
  Card,
  Cell,
  DefinitionList,
  EmptyState,
  ErrorAlert,
  Loading,
  Name,
  PageHeader,
  Pill,
  Section,
  Table,
  Time,
  dataLinkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  type Column,
} from "../../components/ui";
import { describeCleanup, nextRotation } from "../../labels";
import { rotationPhase, rotationRefetchMs } from "../../rotation";
import { datesOf } from "../../rotationSchedule";
import { useRotationNews } from "../../useRotationNews";
import { useWidth } from "../../useWidth";
import { useOrgSlug } from "./useOrgSlug";
import { ValueSource } from "../../components/RotationValues";
import { rotationValueNames } from "../../rotationValues";

/**
 * One Rotation binding: what's wrong with it, its rotation and its client
 * secrets, beside a rail of its details and its Note, with everything that
 * can be done to it in the header. It updates itself while it rotates.
 */
export function BindingPage() {
  const orgSlug = useOrgSlug();
  const { appRegistrationId, bindingId } = useParams({ strict: false });
  if (appRegistrationId === undefined || bindingId === undefined) {
    throw new Error(
      "BindingPage is only for /o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId",
    );
  }
  // Only the binding is reloaded while it rotates, not its app registration.
  const binding = useQuery({
    ...rotationBindingQuery(orgSlug, appRegistrationId, bindingId),
    // Not while the tab is hidden: that's refetchInterval's default.
    // Nor once it's gone, such as with its app registration's release: what
    // last loaded may be rotating still.
    refetchInterval: ({ state }) =>
      state.data && !isNotFound(state.error) ? rotationRefetchMs([state.data]) : false,
  });
  const detail = useQuery(appRegistrationQuery(orgSlug, appRegistrationId));
  const tenants = useQuery(entraTenantsQuery(orgSlug));

  // A reload that fails for a moment, as one of many while a rotation runs may,
  // leaves the page, and any dialog open on it, as it was.
  const failed = [binding, detail].find(loadFailed);
  if (failed) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader
          title={
            isNotFound(failed.error)
              ? "Rotation binding not found"
              : "Couldn’t load the Rotation binding"
          }
        />
        <ErrorAlert error={failed.error} />
      </main>
    );
  }
  if (!binding.data || !detail.data) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading label="Loading the Rotation binding…" />
      </main>
    );
  }
  const { entraTenantId } = detail.data.appRegistration;
  return (
    <BindingView
      key={bindingId}
      orgSlug={orgSlug}
      binding={binding.data}
      detail={detail.data}
      tenant={tenants.data?.find((t) => t.tenantId === entraTenantId)}
      error={binding.error ?? detail.error}
    />
  );
}

function BindingView({
  orgSlug,
  binding: b,
  detail,
  tenant,
  error,
}: {
  orgSlug: string;
  binding: RotationBinding;
  detail: AppRegistrationDetail;
  tenant?: EntraTenant;
  /** Why it can't be reloaded: what's shown is what last loaded. */
  error: Error | null;
}) {
  const app = detail.appRegistration;
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  // Only Organization admins see what Lookout's checks of a vault find.
  const vault = useQuery({
    ...registeredVaultQuery(orgSlug, b.registeredVault?.id ?? ""),
    enabled: isAdmin && b.registeredVault !== null,
  }).data?.vault;
  const defaults = useQuery(orgDefaultsQuery(orgSlug));
  const teamId = app.teamId ?? "";
  // Only the Team's members and Organization admins may list them.
  const vaults = useQuery({
    ...teamKeyVaultsQuery(orgSlug, teamId),
    enabled: teamId !== "" && (detail.canManageBindings || detail.canSeeActivity),
  });
  // An Organization that doesn't use Registered vaults has no use for the
  // word.
  const usesRegisteredVaults =
    vaults.data !== undefined &&
    (vaults.data.vaults.length > 0 || !vaults.data.unregisteredVaultsAllowed);
  const blocked = whyNotRotatable(app, tenant);
  const canManage = detail.canManageBindings && !blocked;
  // Deleting asks nothing of Entra, so it's there whatever blocks the rest.
  const canDelete = detail.canManageBindings;
  const [message, setMessage] = useState<string | null>(null);
  // What a rotation's own message says is over once the rotation is.
  const [rotationMessage, setRotationMessage] = useState<string | null>(null);
  const clear = () => {
    setMessage(null);
    setRotationMessage(null);
  };
  const announcement = useRotationNews(orgSlug, b, () => {
    setRotationMessage(null);
  });
  // Where focus goes when Write now, which had it, has gone.
  const forceButton = useRef<HTMLButtonElement>(null);
  const done = rotationMessage ?? message;
  const action = { orgSlug, app, binding: b, size: "md", onOpen: clear } as const;

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        // Vault first: a Key Vault secret's name is unique only in its vault.
        above={
          <>
            Key Vault{" "}
            <BindingVault
              orgSlug={orgSlug}
              binding={b}
              isAdmin={isAdmin}
              usesRegisteredVaults={usesRegisteredVaults}
            />
          </>
        }
        title={b.keyVaultSecretName}
        identifier
        pills={
          <>
            <BindingStatePills binding={b} />
            {b.awaitingFirstClientSecret && (
              <Pill tone="outline" className="shrink-0">
                No client secret yet
              </Pill>
            )}
            {lastRotationFailed(b) && (
              <Pill tone="warning" dot className="shrink-0">
                Last rotation failed
              </Pill>
            )}
            {vault?.health === "failing" && (
              <Pill tone="warning" dot className="shrink-0">
                Vault failing
              </Pill>
            )}
          </>
        }
        description={
          <span className="[overflow-wrap:anywhere]">
            Rotation binding on <AppLink orgSlug={orgSlug} app={app} />
          </span>
        }
        actions={
          canDelete ? (
            <>
              {canManage && (
                <>
                  {/* One primary at a time, first: Write now while it's there. */}
                  <WriteNowDialog
                    {...action}
                    variant="primary"
                    returnFocus={forceButton}
                    onDone={setRotationMessage}
                  />
                  {b.state === "broken" && (
                    <RepairDialog
                      {...action}
                      variant={rotationPhase(b) === "waiting" ? "secondary" : "primary"}
                      onDone={setMessage}
                    />
                  )}
                  <ForceRotationDialog
                    {...action}
                    waitSeconds={detail.rotationPropagationWaitSeconds}
                    buttonRef={forceButton}
                    onDone={setRotationMessage}
                  />
                  <EditBindingDialog
                    {...action}
                    defaults={defaults}
                    policy={policyOf(tenant)}
                    isAdmin={isAdmin}
                    onDone={setMessage}
                  />
                </>
              )}
              {/* Last: what removes the binding. */}
              <DeleteBindingDialog orgSlug={orgSlug} app={app} binding={b} onOpen={clear} />
            </>
          ) : undefined
        }
      />
      {/* The page updates itself, so it says what changed. */}
      <p aria-live="polite" className="sr-only">
        {announcement}
      </p>
      {done && (
        <Callout tone="success" role="status" className="mb-3">
          <p>{done}</p>
        </Callout>
      )}
      <ErrorAlert error={error} />

      <div className="mt-5 grid items-start gap-6 min-[1024px]:grid-cols-[minmax(0,1fr)_300px]">
        <div className="min-w-0">
          {/* A paused one says the app registration was deleted itself. */}
          {blocked && b.state !== "paused" && (
            <Callout className="mb-3">
              <p>{blocked}</p>
            </Callout>
          )}
          {b.awaitingFirstClientSecret && !b.rotation && (
            <Callout className="mb-3">
              <p>
                This Rotation binding has no client secret yet.
                {b.lastError &&
                  (canManage
                    ? " Force a rotation once the cause below is fixed."
                    : " Its Team owners and Organization admins can force a rotation once the cause is fixed.")}
              </p>
            </Callout>
          )}
          <BindingProblems binding={b} />
          {vault?.health === "failing" && (
            <Callout tone="warning" className="mb-3">
              <p>
                Lookout’s checks of{" "}
                <Link
                  to="/o/$orgSlug/key-vaults/$vaultId"
                  params={{ orgSlug, vaultId: vault.id }}
                  className={dataLinkStyles}
                >
                  {vault.name}
                </Link>{" "}
                have been failing
                {vault.failingSince && (
                  <>
                    {" "}
                    since <Time at={vault.failingSince} />
                  </>
                )}
                . Rotations into this vault fail until one passes.
              </p>
            </Callout>
          )}
          <RotationCard binding={b} app={app} waitSeconds={detail.rotationPropagationWaitSeconds} />
          <ClientSecretsSection
            orgSlug={orgSlug}
            app={app}
            binding={b}
            canManage={canManage}
            onOpen={clear}
            onDone={setMessage}
          />
        </div>

        <aside
          aria-label={`About ${bindingLabel(b)}`}
          className="grid min-w-0 items-start gap-4 min-[640px]:max-[1024px]:grid-cols-2 min-[1024px]:sticky min-[1024px]:top-16"
        >
          <DetailsCard orgSlug={orgSlug} binding={b} detail={detail} health={vault?.health} />
          <NoteCard
            orgSlug={orgSlug}
            appRegistrationId={app.id}
            bindingId={b.id}
            note={b.note}
            canEdit={detail.canEditNotes}
            label={`Note on the Rotation binding ${bindingLabel(b)}`}
          />
        </aside>
      </div>
    </main>
  );
}

function AppLink({ orgSlug, app }: { orgSlug: string; app: AppRegistration }) {
  return (
    <Link
      to="/o/$orgSlug/app-registrations/$appRegistrationId"
      params={{ orgSlug, appRegistrationId: app.id }}
      className={dataLinkStyles}
    >
      {app.displayName}
    </Link>
  );
}

/**
 * When it rotates, how far one in progress is, and who hears of it, under
 * the life of its current client secret as a line with its dates.
 */
function RotationCard({
  binding: b,
  app,
  waitSeconds,
}: {
  binding: RotationBinding;
  app: AppRegistration;
  waitSeconds: number;
}) {
  const { teamName } = app;
  const e = b.effective;
  const current = b.currentClientSecret;
  const values = e && {
    headsUp: e.headsUpOffsetDays,
    rotation: e.rotationThresholdDays,
    deletionWarning: e.deletionWarningOffsetDays,
    gracePeriod: e.gracePeriodDays,
  };
  // Only the app registration's own list says when it was created, and has
  // no client secret that's gone from Entra.
  const startAt = app.clientSecrets.find((s) => s.id === current?.clientSecretId)?.startAt;
  // Paused, it neither rotates nor deletes, so the line's dates would be wrong.
  const dates = b.state !== "paused" && values && datesOf(startAt, current?.endAt, values);
  const { at, label } = nextRotation(b);
  // A Blocked extra address gets nothing.
  const extra = b.extraRecipients.length - b.blockedExtraRecipients.length;
  return (
    <Card
      title="Rotation"
      description={dates ? `The current client secret of ${app.displayName}.` : undefined}
      className="@container"
    >
      {dates && (
        <RotationSchedule
          lifetime={{ days: dates.lifetime }}
          headsUp={{ days: values.headsUp }}
          rotation={{ days: values.rotation }}
          deletionWarning={{ days: values.deletionWarning }}
          gracePeriod={{ days: values.gracePeriod }}
          dates={dates}
        />
      )}
      <DefinitionList
        className="@max-[520px]:grid-cols-1 @max-[520px]:gap-y-0.5 @max-[520px]:[&>dd]:mb-2"
        items={[
          b.rotation && {
            term: "Status",
            detail: (
              <>
                <RotationProgress binding={b} waitSeconds={waitSeconds} />
                <Detail>This page updates itself.</Detail>
              </>
            ),
          },
          {
            term: "Next rotation",
            detail: (
              <>
                {at ? <Time at={at} /> : b.rotation && b.state !== "paused" ? "—" : label}
                {e && (
                  <Detail>
                    {e.rotationThresholdDays} days before expiry, to a client secret valid for{" "}
                    {e.lifetimeDays} days.
                  </Detail>
                )}
              </>
            ),
          },
          {
            term: "Last rotated",
            detail: b.lastRotatedAt ? (
              <Time at={b.lastRotatedAt} />
            ) : (
              <span className="text-fg-3">Not yet rotated</span>
            ),
          },
          e && {
            term: "Notifications",
            detail: (
              <>
                Heads-up {e.headsUpOffsetDays} days, Deletion warning {e.deletionWarningOffsetDays}{" "}
                days before expiry, to {teamName === null ? "its Team" : `the ${teamName} Team`}
                {extra > 0 && ` and ${String(extra)} extra address${extra === 1 ? "" : "es"}`}.
              </>
            ),
          },
        ]}
      />
    </Card>
  );
}

/** A second line of a definition list's row. */
function Detail({ children }: { children: ReactNode }) {
  return <span className="mt-0.5 block text-xs text-fg-2">{children}</span>;
}

/** Below this width, the table puts each client secret's pills under its name. */
const COMPACT_WIDTH = 520;

/**
 * Its current client secret, then the superseded ones, newest first, a row
 * each. Those who manage it can clean up a superseded one.
 */
function ClientSecretsSection({
  orgSlug,
  app,
  binding: b,
  canManage,
  onOpen,
  onDone,
}: {
  orgSlug: string;
  app: AppRegistration;
  binding: RotationBinding;
  canManage: boolean;
  onOpen: () => void;
  onDone: (message: string) => void;
}) {
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const secrets = [
    ...(b.currentClientSecret ? [b.currentClientSecret] : []),
    ...b.supersededClientSecrets,
  ];
  const actions = canManage && b.supersededClientSecrets.length > 0;
  const columns: Column[] = [
    "Client secret",
    ...(compact ? [] : ["Role", "Expires"]),
    ...(actions
      ? [
          {
            label: "Actions",
            kind: "actions" as const,
            className: stickyActionsHead,
          },
        ]
      : []),
  ];
  return (
    <Section title="Client secrets of this binding">
      <div ref={root}>
        {secrets.length === 0 ? (
          <EmptyState
            icon={KeyRound}
            title={
              b.awaitingFirstClientSecret ? "No client secret yet" : "No current client secret"
            }
          >
            {b.awaitingFirstClientSecret
              ? b.lastError && !b.rotation
                ? "Its first rotation failed. Lookout tries again."
                : "Its first client secret is on its way."
              : b.state === "broken"
                ? canManage
                  ? "Repair the binding to give it one."
                  : "Its Team owners and Organization admins can repair the binding to give it one."
                : undefined}
          </EmptyState>
        ) : (
          <Table head={columns} label={`Client secrets of ${bindingLabel(b)}`}>
            {secrets.map((s) => {
              const superseded = s !== b.currentClientSecret;
              const props = { secret: s, superseded, gone: !superseded && currentIsGone(b) };
              return (
                <tr key={s.keyId}>
                  <Cell className="min-w-40 align-top">
                    <SecretName binding={b} {...props} />
                    {compact && (
                      <div className="mt-2 flex flex-col items-start gap-1.5">
                        <SecretRole {...props} />
                        <div>
                          <SecretExpiry {...props} />
                        </div>
                      </div>
                    )}
                  </Cell>
                  {!compact && (
                    <>
                      <Cell className="align-top">
                        <SecretRole {...props} />
                      </Cell>
                      <Cell className="align-top">
                        <SecretExpiry {...props} />
                      </Cell>
                    </>
                  )}
                  {actions && (
                    <Cell actions className={`align-top ${stickyActions}`}>
                      {superseded && (
                        <CleanupDialog
                          orgSlug={orgSlug}
                          app={app}
                          binding={b}
                          secret={s}
                          onOpen={onOpen}
                          onDone={onDone}
                        />
                      )}
                    </Cell>
                  )}
                </tr>
              );
            })}
          </Table>
        )}
      </div>
    </Section>
  );
}

interface SecretProps {
  secret: ManagedClientSecret;
  superseded: boolean;
  /** Whether it's gone from Entra, so it has no expiry to speak of. */
  gone: boolean;
}

function SecretName({
  binding: b,
  secret: s,
  superseded,
  gone,
}: SecretProps & { binding: RotationBinding }) {
  return (
    <>
      <div className="flex flex-wrap items-baseline gap-x-2">
        <span className="font-medium [overflow-wrap:anywhere]">
          {gone ? "Its current client secret" : secretTitle(s)}
        </span>
        {s.hint && <code className="text-fg-3">{s.hint}…</code>}
      </div>
      <div className="mt-0.5 text-xs text-fg-3 [overflow-wrap:anywhere]">
        Key ID <code>{s.keyId}</code>
      </div>
      {s.interruptedRotation && <InterruptedRotationLine />}
      {/* Lookout found no sign it reached Key Vault, so no app should have
          read it from there: it gets no restart hint, and without that "Works
          until" only repeats Expires. */}
      {superseded && !s.interruptedRotation && s.endAt && stillWorks(b, s) && (
        <div className="mt-0.5 text-xs text-fg-2">
          Works until <Time at={s.endAt} />
          {b.state === "active" &&
            !b.rotationQueued &&
            !b.rotation &&
            "; restart apps reading the vault at startup."}
        </div>
      )}
      {/* At most two lines, as a failed rotation's error is: the whole of it
          is in its title. */}
      {s.cleanupError && (
        <p
          title={`Last cleanup failed: ${s.cleanupError}`}
          className="mt-0.5 line-clamp-2 text-xs [overflow-wrap:anywhere] text-danger"
        >
          Last cleanup failed: {s.cleanupError}
        </p>
      )}
    </>
  );
}

function SecretRole({ secret: s, superseded, gone }: SecretProps) {
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {gone ? (
        <Pill tone="danger" className="shrink-0">
          Gone from Entra
        </Pill>
      ) : (
        <Pill tone={superseded ? "warning" : "success"} className="shrink-0">
          {superseded ? "Superseded" : "Current"}
        </Pill>
      )}
      {s.interruptedRotation && <InterruptedRotationPill />}
      {s.cleanupQueued && (
        <Pill tone="info" dot className="shrink-0">
          Cleanup queued
        </Pill>
      )}
    </div>
  );
}

/** When it expires. A superseded one's pill says when it's cleaned up. */
function SecretExpiry({ secret: s, superseded, gone }: SecretProps) {
  if (gone) return <span className="text-fg-3">—</span>;
  return (
    <>
      {superseded ? (
        <Pill tone="outline">{describeCleanup(s.cleanupAt)}</Pill>
      ) : (
        <ExpiryPill endAt={s.endAt} />
      )}
      <ExpiryMoment secret={s} />
    </>
  );
}

/**
 * Where it writes, and what it belongs to, for the rail. Its vault's name
 * and its own are in the header, so the rail starts with the vault's URI.
 */
function DetailsCard({
  orgSlug,
  binding: b,
  detail,
  health,
}: {
  orgSlug: string;
  binding: RotationBinding;
  detail: AppRegistrationDetail;
  /** How its Registered vault is doing, for those who may see it. */
  health?: VaultHealth;
}) {
  const app = detail.appRegistration;
  return (
    <Card title="Details">
      <DefinitionList
        layout="stack"
        items={[
          {
            term: "Vault URI",
            detail: (
              <>
                <span className="font-mono text-xs">{b.vaultUri}</span>
                {health && (
                  <>
                    {" "}
                    <HealthPill health={health} />
                  </>
                )}
              </>
            ),
          },
          {
            term: "App registration",
            detail: (
              <Name>
                <AppLink orgSlug={orgSlug} app={app} />
              </Name>
            ),
          },
          app.teamId !== null && app.teamName !== null
            ? {
                term: "Team",
                detail: (
                  <Name>
                    <Link
                      to="/o/$orgSlug/teams/$teamId"
                      params={{ orgSlug, teamId: app.teamId }}
                      className={dataLinkStyles}
                    >
                      {app.teamName}
                    </Link>
                  </Name>
                ),
              }
            : null,
          // Where each of its values comes from: the Organization, its
          // Team or itself.
          ...rotationValueNames.map(([field, name]) => ({
            term: name,
            detail: (
              <ValueSource values={b.sources} field={field} teamName={app.teamName ?? undefined} />
            ),
          })),
          {
            term: "Extra addresses",
            detail:
              b.extraRecipients.length === 0 ? (
                <span className="text-fg-3">None</span>
              ) : (
                <ExtraAddressList binding={b} />
              ),
          },
          { term: "Created", detail: <Time at={b.createdAt} /> },
        ]}
      />
    </Card>
  );
}
