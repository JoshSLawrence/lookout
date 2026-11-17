import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { Bell, RefreshCw } from "lucide-react";
import { useRef } from "react";

import {
  ApiError,
  type AppRegistration,
  type AppRegistrationDetail,
  type ClientSecret,
  type EntraTenant,
  type Note,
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
import { RotationBindings } from "../../components/Bindings";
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
  ErrorAlert,
  Loading,
  Notice,
  PageHeader,
  Section,
  Table,
  Time,
  buttonStyles,
  cx,
  linkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  useToast,
  type Column,
} from "../../components/ui";
import { writeAccessLabel, writeModeLabel } from "../../labels";
import { useWidth } from "../../useWidth";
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
  const detail = useQuery(appRegistrationQuery(orgSlug, appRegistrationId));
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
  if (detail.isError) {
    const notFound = detail.error instanceof ApiError && detail.error.status === 404;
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
  const connection = app.isEntraConnection || app.isMailConnection;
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
            <>
              This is the app registration of {app.isMailConnection ? "the Mail" : "an Entra"}{" "}
              connection. Lookout rotates its client secret itself, so no Team can claim it.
            </>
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
                to="/o/$orgSlug/subscriptions"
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
      {rateLimited ? <Notice>{rateLimited.message}</Notice> : <ErrorAlert error={refresh.error} />}
      {app.deletedInEntraAt && (
        <Notice>
          A sync found this app registration deleted in Entra on <Time at={app.deletedInEntraAt} />.
          If it’s restored in Entra within 30 days, Lookout picks it up again; otherwise Lookout
          drops it, with its Notes.
        </Notice>
      )}

      <div className="mt-5 grid items-start gap-6 min-[1024px]:grid-cols-[minmax(0,1fr)_300px]">
        {/* Each part of the main column is a Section, one after the other. */}
        <div className="min-w-0 [&>section:first-child]:mt-0">
          {connection ? (
            <SelfRotationSection app={app} />
          ) : (
            <RotationBindings orgSlug={orgSlug} detail={d} tenant={tenant} />
          )}
          <ClientSecretsSection orgSlug={orgSlug} detail={d} />
          <CertificatesSection app={app} />
          <EntraOwnersSection app={app} tenant={tenant} />
          {d.canSeeActivity && <AppRegistrationActivity orgSlug={orgSlug} app={app} />}
        </div>

        <aside
          aria-label={`About ${app.displayName}`}
          className="grid min-w-0 items-start gap-4 max-[1024px]:order-first min-[640px]:max-[1024px]:grid-cols-2 min-[1024px]:sticky min-[1024px]:top-16"
        >
          <DetailsCard orgSlug={orgSlug} app={app} tenant={tenant} />
          <NoteCard
            orgSlug={orgSlug}
            appRegistrationId={app.id}
            note={d.note}
            canEdit={d.canEditNotes}
            label={`Note on ${app.displayName}`}
          />
          <PendingClaimRequests orgSlug={orgSlug} requests={d.claimRequests} />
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
                  className={linkStyles}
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
  return (
    <Section
      title="Client secret rotation"
      description={`Lookout rotates this connection’s client secret itself and keeps it encrypted, so it can’t be bound to a Key Vault. Organization admins manage it on the ${app.isMailConnection ? "Mail connection" : "Entra tenants"} page.`}
    >
      {app.selfRotation && (
        <Card bodyClassName="[&>[role=group]]:mt-0">
          <SelfRotationStatus
            selfRotation={app.selfRotation}
            label={app.isMailConnection ? "the Mail connection" : "the Entra connection"}
          />
        </Card>
      )}
    </Section>
  );
}

const emptyNote: Note = { body: "", version: 0, updatedAt: null, updatedBy: null };

/** Below this width, the client secrets table puts each one's pills under its name. */
const COMPACT_WIDTH = 560;

/**
 * The pills about a client secret, one after another: when it expires, and
 * whether Lookout manages it.
 */
function SecretPills({ secret, app }: { secret: ClientSecret; app: AppRegistration }) {
  return (
    <div className="flex flex-wrap gap-1.5">
      <ClientSecretBadge secret={secret} app={app} />
      <OrphanedPill secret={secret} />
    </div>
  );
}

/** When a client secret expires: its pill, and the moment beneath it. */
function SecretExpiry({ secret }: { secret: ClientSecret }) {
  return (
    <>
      <ClientSecretExpiry secret={secret} className="inline-flex" />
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
 * ID, when it expires, whether Lookout manages it, its Note, and Subscribe.
 * Where there's no room for the Expires and Managed columns, as on a phone,
 * their pills go under the name.
 */
function ClientSecretsSection({
  orgSlug,
  detail,
}: {
  orgSlug: string;
  detail: AppRegistrationDetail;
}) {
  const { appRegistration: app, clientSecretNotes, canEditNotes } = detail;
  const notes = new Map(clientSecretNotes.map((n) => [n.clientSecretId, n.note]));
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const columns: Column[] = [
    "Client secret",
    ...(compact ? [] : ["Expires", "Managed"]),
    "Note",
    { label: "Subscribe", kind: "actions", hidden: true, className: stickyActionsHead },
  ];
  return (
    <Section title="Client secrets">
      <div ref={root}>
        {app.clientSecrets.length === 0 ? (
          <p className="text-sm text-fg-3">No client secrets.</p>
        ) : (
          <Table head={columns} label={`Client secrets of ${app.displayName}`}>
            {app.clientSecrets.map((s) => {
              const name = s.displayName ?? "Unnamed client secret";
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
                          {compact && (
                            <div className="mt-2 flex flex-col items-start gap-1.5">
                              <div>
                                <SecretExpiry secret={s} />
                              </div>
                              <SecretPills secret={s} app={app} />
                            </div>
                          )}
                        </Cell>
                        {!compact && (
                          <>
                            <Cell className="align-top">
                              <SecretExpiry secret={s} />
                            </Cell>
                            <Cell className="align-top">
                              <SecretPills secret={s} app={app} />
                            </Cell>
                          </>
                        )}
                        <Cell className="align-top">{view}</Cell>
                        <Cell actions className={cx("align-top", stickyActions)}>
                          <Link
                            to="/o/$orgSlug/subscriptions"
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
    <Section
      title="Certificates"
      description="Lookout shows when they expire but never changes them."
    >
      {app.certificates.length === 0 ? (
        <p className="text-sm text-fg-3">No certificates.</p>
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
    <Section
      title="Entra owners"
      description="Lookout shows their object IDs; look them up in the Entra admin center."
    >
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
        <p className="text-sm text-fg-3">No Entra owners.</p>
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
