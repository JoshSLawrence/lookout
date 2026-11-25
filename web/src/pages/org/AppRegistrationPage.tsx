import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { Bell, KeyRound, RefreshCw, ShieldCheck, Users } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";

import {
  ApiError,
  type AppRegistration,
  type AppRegistrationDetail,
  type ClientSecret,
  type EntraTenant,
  type ManagedClientSecret,
  type Note,
  type RotationBinding,
} from "../../api/client";
import { appRegistrationQuery, entraTenantsQuery, refreshAppRegistration } from "../../api/queries";
import {
  AppRegistrationBadges,
  ClientSecretBadge,
  ClientSecretExpiry,
  ExpiryPill,
  OrphanedPill,
} from "../../components/AppRegistrationParts";
import { AppRegistrationActivity } from "../../components/AppRegistrationActivity";
import { CleanupDialog, RotationBindings } from "../../components/Bindings";
import { ClaimActions, PendingClaimRequests } from "../../components/Claims";
import { NoteCard, NoteEditor } from "../../components/NoteEditor";
import { SelfRotationStatus } from "../../components/SelfRotation";
import {
  ActionGroup,
  Button,
  Callout,
  Card,
  Cell,
  DefinitionList,
  EmptyState,
  ErrorAlert,
  Loading,
  Notice,
  PageHeader,
  Pill,
  Section,
  Table,
  Time,
  buttonStyles,
  cx,
  dataLinkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  useToast,
  type Column,
} from "../../components/ui";
import { whyNotRotatable } from "../../bindings";
import {
  canBeClaimed,
  connectionKind,
  isConnection,
  writeAccessLabel,
  writeModeLabel,
} from "../../labels";
import { useWidth } from "../../useWidth";
import { rotationRefetchMs } from "../../rotation";
import { useOrgSlug } from "./useOrgSlug";

/**
 * One app registration: its Rotation bindings, client secrets, certificates
 * and Entra owners, beside a rail of its details, its Note and its pending
 * claim requests. Any member can refresh it from Entra.
 */
export function AppRegistrationPage() {
  const orgSlug = useOrgSlug();
  const { appRegistrationId } = useParams({ strict: false });
  if (appRegistrationId === undefined) {
    throw new Error(
      "AppRegistrationPage is only for /o/$orgSlug/app-registrations/$appRegistrationId",
    );
  }
  const queryClient = useQueryClient();
  const toast = useToast();
  const detail = useQuery({
    ...appRegistrationQuery(orgSlug, appRegistrationId),
    // Not while the tab is hidden: that's refetchInterval's default.
    refetchInterval: (query) => rotationRefetchMs(query.state.data?.bindings ?? []),
  });
  const tenants = useQuery(entraTenantsQuery(orgSlug));
  const refresh = useMutation({
    mutationFn: () => refreshAppRegistration(orgSlug, appRegistrationId),
    onSuccess: async (fresh) => {
      queryClient.setQueryData(appRegistrationQuery(orgSlug, appRegistrationId).queryKey, fresh);
      toast.show({ title: "Refreshed from Entra." });
      await queryClient.invalidateQueries({
        queryKey: ["orgs", orgSlug, "app-registrations", "list"],
      });
    },
  });

  if (detail.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading label="Loading the app registration…" />
      </main>
    );
  }
  const notFound = detail.error instanceof ApiError && detail.error.status === 404;
  // A reload that fails for a moment, as one of many while a rotation runs may,
  // leaves the page, and any dialog open on it, as it was.
  if (detail.isError && (detail.data === undefined || notFound)) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader
          title={notFound ? "App registration not found" : "Couldn’t load the app registration"}
        />
        <ErrorAlert error={detail.error} />
      </main>
    );
  }

  const d = detail.data;
  const app = d.appRegistration;
  const tenant = tenants.data?.find((t) => t.tenantId === app.entraTenantId);
  const connection = isConnection(app);
  // Refreshing too soon isn't a failure: say when to try again.
  const rateLimited =
    refresh.error instanceof ApiError && refresh.error.status === 429 ? refresh.error : null;

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={app.displayName}
        pills={
          <>
            <AppRegistrationBadges app={app} />
            {app.nextExpiryAt && <ExpiryPill endAt={app.nextExpiryAt} />}
          </>
        }
        description={
          connection ? (
            app.isKeyVaultConnection ? (
              "This is the app registration of a Key Vault connection, which Lookout reaches vaults with, so no Team can claim it."
            ) : (
              <>
                This is the app registration of {app.isMailConnection ? "the Mail" : "an Entra"}{" "}
                connection. Lookout rotates its client secret itself, so no Team can claim it.
              </>
            )
          ) : tenant ? (
            <TenantLine tenant={tenant} />
          ) : undefined
        }
        actions={
          <>
            {/* Empty when the Account can neither claim nor release it. */}
            <div className="peer flex empty:hidden">
              <ClaimActions
                orgSlug={orgSlug}
                app={app}
                bindings={d.bindings.map((b) => ({
                  id: b.id,
                  name: `${b.keyVaultSecretName} in ${b.vaultUri}`,
                }))}
              />
            </div>
            <span
              aria-hidden
              className="h-5 w-px bg-border-strong peer-empty:hidden max-[860px]:hidden"
            />
            <ActionGroup>
              <Link
                to="/o/$orgSlug/notifications"
                params={{ orgSlug }}
                search={{ subscribe: true, appRegistrationIds: [app.id] }}
                aria-label={`Subscribe to ${app.displayName}`}
                className={buttonStyles("ghost")}
              >
                <Bell aria-hidden size={15} className="shrink-0" />
                Subscribe
              </Link>
              <Button
                variant="ghost"
                icon={RefreshCw}
                loading={refresh.isPending}
                loadingLabel="Refreshing…"
                onClick={() => {
                  refresh.mutate();
                }}
              >
                Refresh from Entra
              </Button>
            </ActionGroup>
          </>
        }
      />
      {/* A reload that keeps failing: what's shown is what last loaded. */}
      <ErrorAlert error={detail.error} />
      {rateLimited ? <Notice>{rateLimited.message}</Notice> : <ErrorAlert error={refresh.error} />}
      {app.deletedInEntraAt && (
        <Notice>
          A sync found this app registration deleted in Entra on <Time at={app.deletedInEntraAt} />.
          If it’s restored in Entra within 30 days, Lookout picks it up again; otherwise Lookout
          drops it, with its Notes.
        </Notice>
      )}

      <div className="mt-5 empty:hidden">
        <PendingClaimRequests orgSlug={orgSlug} requests={d.claimRequests} />
      </div>

      <div className="mt-5 grid items-start gap-6 min-[1024px]:grid-cols-[minmax(0,1fr)_300px]">
        {/* Each part of the main column is a Section, one after the other. */}
        <div className="min-w-0 [&>section:first-child]:mt-0">
          {connection ? (
            <SelfRotationSection app={app} />
          ) : (
            <RotationBindings orgSlug={orgSlug} detail={d} tenant={tenant} />
          )}
          <ClientSecretsSection orgSlug={orgSlug} detail={d} tenant={tenant} />
          <CertificatesSection app={app} />
          <EntraOwnersSection app={app} tenant={tenant} />
          {d.canSeeActivity && <AppRegistrationActivity orgSlug={orgSlug} app={app} />}
        </div>

        <aside
          aria-label={`About ${app.displayName}`}
          className="grid min-w-0 items-start gap-4 min-[640px]:max-[1024px]:grid-cols-2 min-[1024px]:sticky min-[1024px]:top-16"
        >
          <DetailsCard orgSlug={orgSlug} app={app} tenant={tenant} />
          <NoteCard
            orgSlug={orgSlug}
            appRegistrationId={app.id}
            note={d.note}
            canEdit={d.canEditNotes}
            label={`Note on ${app.displayName}`}
          />
        </aside>
      </div>
    </main>
  );
}

/** Which Entra tenant it's in, and how Lookout writes there. */
function TenantLine({ tenant }: { tenant: EntraTenant }) {
  const mode = tenant.writeMode.mode;
  return (
    <span className="[overflow-wrap:anywhere]">
      {tenant.displayName}
      {mode && <> · {writeModeLabel[mode]}</>}
    </span>
  );
}

/** The app registration's properties, for the rail. */
function DetailsCard({
  orgSlug,
  app,
  tenant,
}: {
  orgSlug: string;
  app: AppRegistration;
  tenant?: EntraTenant;
}) {
  const mode = tenant?.writeMode.mode;
  return (
    <Card title="Details">
      <DefinitionList
        layout="stack"
        items={[
          {
            term: "Entra tenant",
            detail: tenant ? (
              <>
                {tenant.displayName}
                {mode && <span className="text-fg-3"> ({writeModeLabel[mode]})</span>}
              </>
            ) : (
              <code>{app.entraTenantId}</code>
            ),
          },
          { term: "Application (client) ID", detail: <code>{app.appId}</code> },
          { term: "Object ID", detail: <code>{app.objectId}</code> },
          {
            term: "Team",
            detail: app.teamId ? (
              <>
                <Link
                  to="/o/$orgSlug/teams/$teamId"
                  params={{ orgSlug, teamId: app.teamId }}
                  className={dataLinkStyles}
                >
                  {app.teamName ?? "A Team"}
                </Link>
                {app.claimedAt && (
                  <span className="text-fg-3">
                    {" "}
                    · claimed <Time at={app.claimedAt} />
                  </span>
                )}
              </>
            ) : (
              <span className="text-fg-3">Unclaimed</span>
            ),
          },
          { term: "Write access", detail: writeAccessLabel(app, tenant) },
          ...(app.createdInEntraAt
            ? [{ term: "Created in Entra", detail: <Time at={app.createdInEntraAt} /> }]
            : []),
          { term: "Last synced", detail: <Time at={app.lastSyncedAt} /> },
          ...(app.refreshedAt
            ? [{ term: "Last refreshed", detail: <Time at={app.refreshedAt} /> }]
            : []),
        ]}
      />
    </Card>
  );
}

/**
 * How Lookout rotates a connection's own client secret, which is never bound
 * to a Key Vault.
 */
function SelfRotationSection({ app }: { app: AppRegistration }) {
  // Only Organization admins see a Key Vault connection's, on the app
  // registration in its own Entra tenant.
  if (app.isKeyVaultConnection && !app.selfRotation) {
    return (
      <Section
        title="Client secret rotation"
        description="Lookout keeps a client secret of this app registration for a Key Vault connection, so its client secrets can’t be bound to a Key Vault. Organization admins manage it on the Key Vaults page’s Connections tab."
      >
        {null}
      </Section>
    );
  }
  const managedOn = app.isMailConnection
    ? "Mail connection page"
    : app.isKeyVaultConnection
      ? "Key Vaults page’s Connections tab"
      : "Entra tenants page";
  return (
    <Section
      title="Client secret rotation"
      description={`Lookout rotates this connection’s client secret itself and keeps it encrypted, so it can’t be bound to a Key Vault. Organization admins manage it on the ${managedOn}.`}
    >
      {app.selfRotation && (
        <Card bodyClassName="[&>[role=group]]:mt-0">
          <SelfRotationStatus
            selfRotation={app.selfRotation}
            label={`the ${connectionKind(app)}`}
          />
        </Card>
      )}
    </Section>
  );
}

const emptyNote: Note = { body: "", version: 0, updatedAt: null, updatedBy: null };

/** Below this width, the client secrets table puts each one's pills under its name. */
const COMPACT_WIDTH = 560;

/** A client secret's place in one of the app registration's Rotation bindings. */
interface BindingRole {
  binding: RotationBinding;
  /** The binding's own record of it, with any cleanup queued or failed. */
  secret: ManagedClientSecret;
  superseded: boolean;
}

/** Each Rotation binding's current and superseded client secrets, by key ID. */
function bindingRoles(bindings: RotationBinding[]): Map<string, BindingRole> {
  const roles = new Map<string, BindingRole>();
  for (const b of bindings) {
    if (b.currentClientSecret) {
      roles.set(b.currentClientSecret.keyId, {
        binding: b,
        secret: b.currentClientSecret,
        superseded: false,
      });
    }
    for (const s of b.supersededClientSecrets) {
      roles.set(s.keyId, { binding: b, secret: s, superseded: true });
    }
  }
  return roles;
}

/**
 * The pills about a client secret, one after another: whether Lookout
 * manages it, and how. One that belongs to a Rotation binding says which:
 * Current of its Key Vault secret, or Superseded, whose Expires column says
 * when it's cleaned up. A superseded one has Clean up under it, as the
 * binding's card has beside it, and says when a cleanup is queued; why one
 * failed goes under the key ID (CleanupError).
 */
function SecretPills({
  secret,
  app,
  role,
  cleanup,
}: {
  secret: ClientSecret;
  app: AppRegistration;
  role?: BindingRole;
  /** Clean up, for a superseded one, if the person can. */
  cleanup?: ReactNode;
}) {
  if (!role) {
    return (
      <div className="flex flex-wrap gap-1.5">
        <ClientSecretBadge secret={secret} app={app} />
        <OrphanedPill secret={secret} />
      </div>
    );
  }
  const { binding: b, secret: managed, superseded } = role;
  // The column is as wide as the pills; the Key Vault secret's name under
  // them wraps to fit, at its hyphens, rather than widening it. Wider, or
  // under the key ID, it would wrap the client secret's name onto more
  // lines and make every row taller. Under the name, on a phone, it takes
  // the cell's width.
  const fit = "w-0 min-w-full text-xs [overflow-wrap:anywhere]";
  return (
    <div className="flex flex-col items-start gap-1 self-stretch">
      <div className="flex flex-wrap items-center gap-1.5">
        <Pill tone={superseded ? "warning" : "success"} className="shrink-0">
          {superseded ? "Superseded" : "Current"}
        </Pill>
        {managed.cleanupQueued && (
          <Pill tone="info" dot className="shrink-0">
            Cleanup queued
          </Pill>
        )}
        <OrphanedPill secret={secret} />
      </div>
      {superseded ? (
        cleanup
      ) : (
        <>
          {/* Keep this space: without it the row's text, which screen
              readers and tests read, runs together as "Currentof …". */}{" "}
          <span className={cx(fit, "text-fg-2")}>
            of <code>{b.keyVaultSecretName}</code>
          </span>
        </>
      )}
    </div>
  );
}

/**
 * Why a binding's client secret's last cleanup failed, if it did, under its
 * key ID: the widest column, where a long error reads in a line or two.
 */
function CleanupError({ role }: { role?: BindingRole }) {
  const error = role?.secret.cleanupError;
  if (!error) return null;
  return <p className="mt-0.5 text-xs text-danger">Last cleanup failed: {error}</p>;
}

/**
 * When a client secret expires: its pill, and the moment beneath it. A
 * superseded one says when it's cleaned up, which is when it expires.
 */
function SecretExpiry({ secret, role }: { secret: ClientSecret; role?: BindingRole }) {
  const superseded = role ? role.superseded : secret.superseded;
  return (
    <>
      <ClientSecretExpiry secret={{ ...secret, superseded }} className="inline-flex" />
      {secret.endAt && (
        <div className="mt-0.5 text-xs whitespace-nowrap text-fg-3">
          <Time at={secret.endAt} />
        </div>
      )}
    </>
  );
}

/**
 * The app registration's client secrets, a row each: its name, hint and key
 * ID, when it expires, whether Lookout manages it, its Note, and
 * Subscribe. One that belongs to a Rotation binding says whether it's the
 * binding's current or a superseded client secret; a superseded one offers
 * Clean up to those who can manage the binding, as the binding's card does.
 * Where there's no room for the Expires and Managed columns, as on a phone,
 * their pills go under the name.
 */
function ClientSecretsSection({
  orgSlug,
  detail,
  tenant,
}: {
  orgSlug: string;
  detail: AppRegistrationDetail;
  tenant?: EntraTenant;
}) {
  const { appRegistration: app, clientSecretNotes, canEditNotes } = detail;
  const notes = new Map(clientSecretNotes.map((n) => [n.clientSecretId, n.note]));
  const roles = bindingRoles(detail.bindings);
  // Who can clean up from a binding's card can here too.
  const canManage = detail.canManageBindings && !whyNotRotatable(app, tenant);
  const [message, setMessage] = useState<string | null>(null);
  const clear = () => {
    setMessage(null);
  };
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const columns: Column[] = [
    "Client secret",
    ...(compact ? [] : ["Expires", "Managed"]),
    "Note",
    { label: "Subscribe", kind: "actions", className: stickyActionsHead },
  ];
  return (
    <Section title="Client secrets">
      {message && (
        <Callout tone="success" role="status" className="mb-3">
          <p>{message}</p>
        </Callout>
      )}
      <div ref={root}>
        {app.clientSecrets.length === 0 ? (
          <EmptyState icon={KeyRound} title="No client secrets">
            Once it has one in Entra, Lookout shows when it expires and whether it’s managed.
          </EmptyState>
        ) : (
          <Table head={columns} label={`Client secrets of ${app.displayName}`}>
            {app.clientSecrets.map((s) => {
              const name = s.displayName ?? "Unnamed client secret";
              const role = roles.get(s.keyId);
              const cleanup = canManage && role?.superseded && (
                <CleanupDialog
                  orgSlug={orgSlug}
                  app={app}
                  binding={role.binding}
                  secret={role.secret}
                  // The binding's card has a Clean up of its own for it.
                  triggerLabel={`Clean up ${role.secret.displayName ?? role.secret.keyId} of ${role.binding.keyVaultSecretName}`}
                  onOpen={clear}
                  onDone={setMessage}
                />
              );
              return (
                <NoteEditor
                  key={s.id}
                  orgSlug={orgSlug}
                  appRegistrationId={app.id}
                  clientSecretId={s.id}
                  note={notes.get(s.id) ?? emptyNote}
                  canEdit={canEditNotes}
                  label={`Note on the client secret ${name}`}
                >
                  {({ view, form }) => (
                    <>
                      <tr>
                        <Cell className={cx("align-top", compact ? "min-w-40" : "min-w-52")}>
                          <div className="flex flex-wrap items-baseline gap-x-2">
                            <span className="font-medium [overflow-wrap:anywhere]">{name}</span>
                            {s.hint && <code className="text-fg-3">{s.hint}…</code>}
                          </div>
                          <div className="mt-0.5 text-xs text-fg-3 [overflow-wrap:anywhere]">
                            Key ID <code>{s.keyId}</code>
                          </div>
                          <CleanupError role={role} />
                          {compact && (
                            <div className="mt-2 flex flex-col items-start gap-1.5">
                              <div>
                                <SecretExpiry secret={s} role={role} />
                              </div>
                              <SecretPills secret={s} app={app} role={role} cleanup={cleanup} />
                            </div>
                          )}
                        </Cell>
                        {!compact && (
                          <>
                            <Cell className="align-top">
                              <SecretExpiry secret={s} role={role} />
                            </Cell>
                            <Cell className="align-top">
                              <SecretPills secret={s} app={app} role={role} cleanup={cleanup} />
                            </Cell>
                          </>
                        )}
                        <Cell className="align-top">{view}</Cell>
                        <Cell actions className={cx("align-top", stickyActions)}>
                          <Link
                            to="/o/$orgSlug/notifications"
                            params={{ orgSlug }}
                            search={{
                              subscribe: true,
                              clientSecretAppRegistrationId: app.id,
                              clientSecretKeyId: s.keyId,
                            }}
                            aria-label={`Subscribe to the client secret ${name}`}
                            title="Subscribe"
                            className={buttonStyles("ghost", "xs", { iconOnly: true })}
                          >
                            <Bell aria-hidden size={14} className="shrink-0" />
                          </Link>
                        </Cell>
                      </tr>
                      {/* Editing the Note takes the row's full width, under it. */}
                      {form && (
                        <tr>
                          <Cell colSpan={columns.length} className="bg-surface-2/60 pt-3 pb-4">
                            {form}
                          </Cell>
                        </tr>
                      )}
                    </>
                  )}
                </NoteEditor>
              );
            })}
          </Table>
        )}
      </div>
    </Section>
  );
}

/** The app registration's certificates, which Lookout never changes. */
function CertificatesSection({ app }: { app: AppRegistration }) {
  return (
    <Section title="Certificates">
      {app.certificates.length === 0 ? (
        <EmptyState icon={ShieldCheck} title="No certificates">
          Lookout shows when a certificate expires but never changes it.
        </EmptyState>
      ) : (
        <Table head={["Certificate", "Expires"]} label={`Certificates of ${app.displayName}`}>
          {app.certificates.map((c) => (
            <tr key={c.id}>
              <Cell className="min-w-40 align-top">
                <div className="font-medium [overflow-wrap:anywhere]">
                  {c.displayName ?? <span className="font-normal text-fg-3">Unnamed</span>}
                </div>
                <div className="mt-0.5 text-xs text-fg-3 [overflow-wrap:anywhere]">
                  Key ID <code>{c.keyId}</code>
                </div>
              </Cell>
              <Cell className="align-top">
                <ExpiryPill endAt={c.endAt} />
              </Cell>
            </tr>
          ))}
        </Table>
      )}
    </Section>
  );
}

/**
 * The app registration's Entra owners, by object ID. With an Owned-only
 * Entra connection, Lookout can rotate only where it's one of them, so it
 * says whether it is.
 */
function EntraOwnersSection({ app, tenant }: { app: AppRegistration; tenant?: EntraTenant }) {
  const ownedOnly = tenant?.writeMode.mode === "owned_only";
  return (
    <Section title="Entra owners">
      {ownedOnly &&
        (app.lookoutIsOwner ? (
          <Callout tone="success" className="mb-2.5">
            <p>Lookout’s Entra connection is one of them, so it can rotate client secrets here.</p>
          </Callout>
        ) : (
          <Callout tone="warning" className="mb-2.5">
            <p>
              Lookout’s Entra connection isn’t one of them, so it can’t rotate client secrets here.
            </p>
          </Callout>
        ))}
      {app.ownerObjectIds.length === 0 ? (
        <EmptyState icon={Users} title="No Entra owners">
          {canBeClaimed(app)
            ? "Add one in the Entra admin center: a Team owner who’s an Entra owner can claim it directly."
            : "Entra listed none when Lookout last synced it."}
        </EmptyState>
      ) : (
        <ul className="flex flex-col gap-1 text-[13px] [overflow-wrap:anywhere]">
          {app.ownerObjectIds.map((id) => (
            <li key={id}>
              <code>{id}</code>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}
