import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearch } from "@tanstack/react-router";
import { Bell, Ellipsis, ExternalLink, KeyRound, RefreshCw, ShieldCheck } from "lucide-react";
import { Fragment, useEffect, useEffectEvent, useRef, useState, type ReactNode } from "react";

import {
  ApiError,
  type AppRegistration,
  type AppRegistrationDetail,
  type ClientSecret,
  type EntraTenant,
  type ManagedClientSecret,
  type Note,
  type RotationBinding,
  type TransferRequest,
  isNotFound,
  loadFailed,
} from "../../api/client";
import {
  appRegistrationQuery,
  patchListedAppRegistration,
  entraTenantsQuery,
  keyVaultConnectionsQuery,
  refreshAppRegistration,
} from "../../api/queries";
import {
  AppRegistrationBadges,
  ClientSecretBadge,
  ClientSecretExpiry,
  ExpiryPill,
  OrphanedPill,
} from "../../components/AppRegistrationParts";
import { AppRegistrationActivity } from "../../components/AppRegistrationActivity";
import { BindingName } from "../../components/BindingName";
import { bindingLabel } from "../../bindingNames";
import {
  CleanupDialog,
  InterruptedRotationLine,
  InterruptedRotationPill,
} from "../../components/Bindings";
import { ExpiredCleanupDialog } from "../../components/ExpiredCleanup";
import { cleanableExpired, exemptExpiredCount, whyNoExpiredCleanup } from "../../expiredCleanup";
import { ClaimActions, PendingClaimRequests } from "../../components/Claims";
import {
  AppExemptionCallout,
  AppExemptionDialogs,
  ClientSecretExemptionMenu,
  ExemptionLine,
} from "../../components/Exemptions";
import { useExemptionDialogs } from "../../exemptions";
import { NoteCard, NoteEditor } from "../../components/NoteEditor";
import {
  RotationBindings,
  RotationNews,
  type BindingMessage,
  type MarkedBinding,
} from "../../components/RotationBindings";
import { SelfRotationStatus } from "../../components/SelfRotation";
import { PageAction, TabbedPage } from "../../components/TabbedPage";
import {
  ActionGroup,
  Button,
  Callout,
  Card,
  Cell,
  DefinitionList,
  DropdownMenu,
  DropdownMenuItem,
  DropdownMenuSeparator,
  EmptyState,
  ErrorAlert,
  ListStatus,
  Loading,
  Notice,
  PageHeader,
  Pill,
  Table,
  Time,
  buttonStyles,
  cx,
  dataLinkStyles,
  linkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  useToast,
  type Column,
  type Tab,
} from "../../components/ui";
import {
  validateAppRegistrationSearch,
  type AppRegistrationTab,
} from "../../appRegistrationSearch";
import {
  attentionCount,
  expiredUnmanagedCount,
  needAttention,
  whyNotRotatable,
} from "../../bindings";
import {
  canBeClaimed,
  connectionKind,
  isConnection,
  writeAccessLabel,
  writeModeLabel,
} from "../../labels";
import { azurePortalAppRegistrationUrl } from "../../azurePortal";
import { useUrlTab } from "../../useUrlTab";
import { useWidth } from "../../useWidth";
import { rotationRefetchMs } from "../../rotation";
import { useOrg } from "../../useOrg";
import { useOrgSlug } from "./useOrgSlug";

/**
 * One app registration, in tabs: its Rotation bindings, or how Lookout rotates
 * a connection's own client secret; its client secrets and certificates; its
 * details and Note; and its Activity. Any member can refresh it from Entra.
 */
export function AppRegistrationPage() {
  const orgSlug = useOrgSlug();
  const { appRegistrationId } = useParams({ strict: false });
  if (appRegistrationId === undefined) {
    throw new Error(
      "AppRegistrationPage is only for /o/$orgSlug/app-registrations/$appRegistrationId",
    );
  }
  const detail = useQuery({
    ...appRegistrationQuery(orgSlug, appRegistrationId),
    // Not while the tab is hidden: that's refetchInterval's default.
    refetchInterval: (query) => rotationRefetchMs(query.state.data?.bindings ?? []),
  });
  const tenants = useQuery(entraTenantsQuery(orgSlug));
  // Whatever changes it here is in the list Back returns to: as it's
  // loaded afresh, not from a cache that may be older than the list's.
  const queryClient = useQueryClient();
  const loadedApp =
    detail.isFetchedAfterMount && !detail.isRefetchError ? detail.data?.appRegistration : undefined;
  useEffect(() => {
    if (loadedApp) patchListedAppRegistration(queryClient, orgSlug, loadedApp, { own: false });
  }, [queryClient, orgSlug, loadedApp]);

  if (detail.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading label="Loading the app registration…" />
      </main>
    );
  }
  // A reload that fails for a moment, as one of many while a rotation runs may,
  // leaves the page, and any dialog open on it, as it was.
  if (loadFailed(detail) || detail.data === undefined) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader
          title={
            isNotFound(detail.error)
              ? "App registration not found"
              : "Couldn’t load the app registration"
          }
        />
        <ErrorAlert error={detail.error} />
      </main>
    );
  }
  const { entraTenantId } = detail.data.appRegistration;
  return (
    <AppRegistrationView
      key={appRegistrationId}
      orgSlug={orgSlug}
      detail={detail.data}
      tenant={tenants.data?.find((t) => t.tenantId === entraTenantId)}
      error={detail.error}
    />
  );
}

function AppRegistrationView({
  orgSlug,
  detail: d,
  tenant,
  error,
}: {
  orgSlug: string;
  detail: AppRegistrationDetail;
  tenant?: EntraTenant;
  /** Why it can't be reloaded: what's shown is what last loaded. */
  error: Error | null;
}) {
  const app = d.appRegistration;
  const connection = isConnection(app);
  const { tab, openTab, marked, markedSecret } = useOpenTab(d.canSeeActivity);
  // The Activity loads once it's first opened, and then keeps its filters.
  const [activityOpened, setActivityOpened] = useState(tab === "activity");
  if (tab === "activity" && !activityOpened) setActivityOpened(true);
  const [message, setMessage] = useState<BindingMessage | null>(null);
  const queryClient = useQueryClient();
  const toast = useToast();
  const refresh = useMutation({
    mutationFn: () => refreshAppRegistration(orgSlug, app.id),
    onSuccess: async (fresh) => {
      queryClient.setQueryData(appRegistrationQuery(orgSlug, app.id).queryKey, fresh);
      toast.show({ title: "Refreshed from Entra." });
      await queryClient.invalidateQueries({
        queryKey: ["orgs", orgSlug, "app-registrations", "list"],
      });
    },
  });
  // Refreshing too soon isn't a failure: say when to try again.
  const rateLimited =
    refresh.error instanceof ApiError && refresh.error.status === 429 ? refresh.error : null;
  const attention = attentionCount(d.bindings);
  const {
    mode: exemptionMode,
    setMode: setExemptionMode,
    trigger: moreTrigger,
    returnFocus: returnFocusToMore,
  } = useExemptionDialogs();

  const tabs: (Tab & { value: AppRegistrationTab })[] = [
    connection
      ? {
          value: "bindings",
          label: "Client secret rotation",
          content: <ConnectionRotation orgSlug={orgSlug} app={app} />,
        }
      : {
          value: "bindings",
          label: "Rotation bindings",
          count: d.bindings.length,
          content: (
            <RotationBindings
              orgSlug={orgSlug}
              detail={d}
              tenant={tenant}
              marked={marked}
              message={message}
              onMessage={setMessage}
            />
          ),
        },
    {
      value: "client-secrets",
      label: "Client secrets",
      count: app.clientSecrets.length,
      content: <ClientSecrets orgSlug={orgSlug} detail={d} tenant={tenant} marked={markedSecret} />,
    },
    {
      value: "certificates",
      label: "Certificates",
      count: app.certificates.length,
      content: <Certificates app={app} />,
    },
    {
      value: "details",
      label: "Details",
      content: (
        <div className="grid gap-4">
          <DetailsCard orgSlug={orgSlug} app={app} tenant={tenant} />
          <NoteCard
            orgSlug={orgSlug}
            appRegistrationId={app.id}
            note={d.note}
            canEdit={d.canEditNotes}
            label={`Note on ${app.displayName}`}
          />
        </div>
      ),
    },
  ];
  if (d.canSeeActivity) {
    tabs.push({
      value: "activity",
      label: "Activity",
      content: activityOpened && <AppRegistrationActivity orgSlug={orgSlug} app={app} />,
    });
  }

  return (
    <TabbedPage
      title={app.displayName}
      pills={
        <>
          <AppRegistrationBadges app={app} />
          {attention > 0 && (
            <Pill tone="danger" dot>
              {needAttention(attention)}
            </Pill>
          )}
          {app.nextExpiryAt && <ExpiryPill endAt={app.nextExpiryAt} />}
          {d.pendingTransfer && (
            <Pill tone="accent" dot>
              Transfer pending
            </Pill>
          )}
        </>
      }
      description={
        connection ? (
          <>
            {`The app registration of ${app.isKeyVaultConnection ? "a Key Vault" : app.isMailConnection ? "the Mail" : "an Entra"} connection, so no Team can claim it.`}
            <AzurePortalLink app={app} />
          </>
        ) : (
          <TenantAndTeam orgSlug={orgSlug} app={app} tenant={tenant} />
        )
      }
      actions={
        <>
          <ClaimActions
            orgSlug={orgSlug}
            app={app}
            transfer
            pendingTransfer={d.pendingTransfer}
            bindings={d.bindings.map((b) => ({
              id: b.id,
              binding: b,
            }))}
          />
          <DropdownMenu
            align="end"
            label={`More actions for ${app.displayName}`}
            trigger={
              <Button
                ref={moreTrigger}
                variant="ghost"
                icon={Ellipsis}
                aria-label={`More actions for ${app.displayName}`}
                loading={refresh.isPending}
                // Focus comes back to it as the menu closes and the refresh
                // starts, so it mustn't go disabled then.
                keepFocus
              />
            }
          >
            <DropdownMenuItem asChild>
              <Link
                to="/o/$orgSlug/notifications"
                params={{ orgSlug }}
                search={{ subscribe: true, appRegistrationIds: [app.id] }}
                aria-label={`Subscribe to ${app.displayName}`}
              >
                <Bell aria-hidden size={15} className="text-fg-3" />
                Subscribe
              </Link>
            </DropdownMenuItem>
            <DropdownMenuItem
              icon={RefreshCw}
              disabled={refresh.isPending}
              onSelect={() => {
                refresh.mutate();
              }}
            >
              {refresh.isPending ? "Refreshing…" : "Refresh from Entra"}
            </DropdownMenuItem>
            {d.canExempt && (
              <>
                <DropdownMenuSeparator />
                {app.exemption ? (
                  <>
                    <DropdownMenuItem
                      onSelect={() => {
                        setExemptionMode("exempt");
                      }}
                    >
                      Edit exemption…
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      onSelect={() => {
                        setExemptionMode("remove");
                      }}
                    >
                      Remove exemption…
                    </DropdownMenuItem>
                  </>
                ) : (
                  <DropdownMenuItem
                    onSelect={() => {
                      setExemptionMode("exempt");
                    }}
                  >
                    Exempt this app registration…
                  </DropdownMenuItem>
                )}
              </>
            )}
          </DropdownMenu>
          <AppExemptionDialogs
            orgSlug={orgSlug}
            app={app}
            mode={exemptionMode}
            onModeChange={setExemptionMode}
            onCloseAutoFocus={returnFocusToMore}
          />
        </>
      }
      notices={
        <>
          {/* A reload that keeps failing: what's shown is what last loaded. */}
          <ErrorAlert error={error} />
          {rateLimited ? (
            <Notice>{rateLimited.message}</Notice>
          ) : (
            <ErrorAlert error={refresh.error} />
          )}
          {app.exemption && <AppExemptionCallout exemption={app.exemption} />}
          {d.pendingTransfer && (
            <PendingTransferCallout orgSlug={orgSlug} request={d.pendingTransfer} />
          )}
          {app.deletedInEntraAt && (
            <Notice>
              A sync found this app registration deleted in Entra on{" "}
              <Time at={app.deletedInEntraAt} />. If it’s restored in Entra within 30 days, Lookout
              picks it up again; otherwise Lookout drops it, with its Notes.
            </Notice>
          )}
          <div className="mt-5 empty:hidden">
            <PendingClaimRequests orgSlug={orgSlug} requests={d.claimRequests} />
          </div>
          {/* The page updates itself, so it says what changed, whichever tab is open. */}
          {d.bindings.map((b) => (
            <RotationNews
              key={b.id}
              orgSlug={orgSlug}
              binding={b}
              onEnd={() => {
                setMessage((m) => (m?.rotationOf === b.id ? null : m));
              }}
            />
          ))}
        </>
      }
      tabs={tabs}
      open={tab}
      onOpen={(value) => {
        const next = tabs.find((t) => t.value === value);
        if (next) openTab(next.value);
      }}
    />
  );
}

/**
 * The open tab, which lives in the URL, and the Rotation binding that a link
 * named, ?binding=…, or the client secret, ?clientSecret=… (by key ID),
 * which opens the Client secrets tab. Once read, the link leaves the URL, in
 * place of its entry, so Back and Forward don't mark it again; the row
 * stays marked.
 */
function useOpenTab(canSeeActivity: boolean) {
  const search = validateAppRegistrationSearch(useSearch({ strict: false }));
  // It doesn't scroll, so a marked row, just scrolled to, stays.
  const [tab, openTab] = useUrlTab(
    search.clientSecret !== undefined ? "client-secrets" : search.tab,
    "bindings",
  );
  const [read, setRead] = useState<string>();
  const [marked, setMarked] = useState<MarkedBinding>();
  if (search.binding !== read) {
    setRead(search.binding);
    if (search.binding !== undefined) {
      setMarked({ id: search.binding, links: (marked?.links ?? 0) + 1 });
    }
  }
  // Once read, the link leaves the URL, which opens no entry.
  const linkRead = useEffectEvent(() => {
    openTab("bindings", { replace: true });
  });
  useEffect(() => {
    if (search.binding !== undefined) linkRead();
  }, [search.binding]);
  const [readSecret, setReadSecret] = useState<string>();
  const [markedSecret, setMarkedSecret] = useState<MarkedBinding>();
  if (search.clientSecret !== readSecret) {
    setReadSecret(search.clientSecret);
    if (search.clientSecret !== undefined) {
      setMarkedSecret({ id: search.clientSecret, links: (markedSecret?.links ?? 0) + 1 });
    }
  }
  const secretLinkRead = useEffectEvent(() => {
    openTab("client-secrets", { replace: true });
  });
  useEffect(() => {
    if (search.clientSecret !== undefined) secretLinkRead();
  }, [search.clientSecret]);

  // A linked tab this person can't see opens the first one instead, for good:
  // being let see it later mustn't change tabs under them.
  const refused = search.tab === "activity" && !canSeeActivity;
  const refuse = useEffectEvent(() => {
    openTab("bindings", { replace: true });
  });
  useEffect(() => {
    if (refused) refuse();
  }, [refused]);
  return { tab: refused ? "bindings" : tab, openTab, marked, markedSecret } as const;
}

/** Which Entra tenant it's in, how Lookout writes there, and whose it is. */
function TenantAndTeam({
  orgSlug,
  app,
  tenant,
}: {
  orgSlug: string;
  app: AppRegistration;
  tenant?: EntraTenant;
}) {
  const mode = tenant?.writeMode.mode;
  const parts: ReactNode[] = [
    tenant?.displayName,
    mode && writeModeLabel[mode],
    app.teamId ? (
      <TeamLink orgSlug={orgSlug} teamId={app.teamId} name={app.teamName} />
    ) : (
      "Unclaimed"
    ),
  ].filter(Boolean);
  return (
    <span className="[overflow-wrap:anywhere]">
      {parts.map((part, i) => (
        // They keep their order.
        <Fragment key={i}>
          {i > 0 && " · "}
          {part}
        </Fragment>
      ))}
      <AzurePortalLink app={app} separated />
    </span>
  );
}

/**
 * A text link that opens the app registration in the Azure portal, in its
 * Entra tenant, in a new tab, after what comes before it in the header's
 * line: after a " · " where separated, else after a space. The dot stays
 * with the link, so where the line wraps before it, it starts the next line
 * rather than hanging at the end of this one. It sends no Referer, and the
 * portal can't reach back to Lookout. No Azure logo, icon or colour:
 * Microsoft's terms don't allow them here
 * (docs/design/proposals/open-in-azure.md). None once Entra has deleted the
 * app registration, as the portal has no page of it then, nor without its
 * tenant, application (client) and object IDs.
 */
function AzurePortalLink({
  app,
  separated = false,
}: {
  app: AppRegistration;
  separated?: boolean;
}) {
  const href = azurePortalAppRegistrationUrl(app);
  if (href === undefined || app.deletedInEntraAt) return null;
  // The space before it is outside the span, so the line may wrap there.
  return (
    <>
      {" "}
      <span className="whitespace-nowrap">
        {separated && "· "}
        <a
          href={href}
          target="_blank"
          rel="noopener noreferrer"
          // Flex items, so the underline doesn't run on under the space before
          // its hidden text, and it keeps to one line as the line wraps.
          className={cx(linkStyles, "inline-flex items-center gap-1 whitespace-nowrap")}
        >
          Open in the Azure portal <span className="sr-only">(opens in a new tab)</span>
          <ExternalLink aria-hidden size={13} className="shrink-0" />
        </a>
      </span>
    </>
  );
}

function TeamLink({
  orgSlug,
  teamId,
  name,
}: {
  orgSlug: string;
  teamId: string;
  name: string | null;
}) {
  return (
    <Link to="/o/$orgSlug/teams/$teamId" params={{ orgSlug, teamId }} className={dataLinkStyles}>
      {name ?? "A Team"}
    </Link>
  );
}

/** The app registration's properties, and its Entra owners. */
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
    <Card title="Details" className="@container">
      <DefinitionList
        className="@max-[520px]:grid-cols-1 @max-[520px]:gap-y-0.5 @max-[520px]:[&>dd]:mb-2"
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
                <TeamLink orgSlug={orgSlug} teamId={app.teamId} name={app.teamName} />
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
          { term: "Entra owners", detail: <EntraOwners app={app} tenant={tenant} /> },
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
 * to a Key Vault: the first tab of its app registration, in place of Rotation
 * bindings.
 */
function ConnectionRotation({ orgSlug, app }: { orgSlug: string; app: AppRegistration }) {
  const keyVault = useKeyVaultConnectionLink(orgSlug, app);
  const manage = app.isKeyVaultConnection
    ? keyVault
    : `Organization admins manage it on the ${
        app.isMailConnection ? "Mail connection page" : "Entra tenants page"
      }.`;
  if (app.isKeyVaultConnection && !app.selfRotation) {
    // Only Organization admins see a Key Vault connection's, on the app
    // registration in its own Entra tenant.
    return (
      <EmptyState icon={KeyRound} title="Its client secrets can’t be bound to a Key Vault">
        Lookout keeps a client secret of this app registration for a Key Vault connection. {manage}
      </EmptyState>
    );
  }
  return (
    <>
      <p className="mb-3 text-sm text-fg-2">
        Lookout rotates its client secret itself and keeps it encrypted, so it can’t be bound to a
        Key Vault.
      </p>
      {app.selfRotation ? (
        <Card
          bodyClassName="[&>[role=group]]:mt-0"
          // No footer, rather than an empty one, until it's known where.
          footer={manage === null ? undefined : <p className="text-[12.5px] text-fg-2">{manage}</p>}
        >
          <SelfRotationStatus
            selfRotation={app.selfRotation}
            label={`the ${connectionKind(app)}`}
          />
        </Card>
      ) : (
        manage !== null && <p className="text-sm text-fg-2">{manage}</p>
      )}
    </>
  );
}

/**
 * Where a Key Vault connection's app registration is managed: on the page of
 * the Key Vault connection with its client ID in its Entra tenant, which only
 * Organization admins can see, so only they get a link, once it's known which;
 * else the Connections tab. Anyone else is told where, in words. Nothing,
 * rather than words that change, until it's known which. Not one: no query.
 */
function useKeyVaultConnectionLink(orgSlug: string, app: AppRegistration): ReactNode {
  const admin = useOrg().role === "admin";
  const connections = useQuery({
    ...keyVaultConnectionsQuery(orgSlug),
    enabled: admin && app.isKeyVaultConnection,
  });
  if (!app.isKeyVaultConnection) return null;
  if (!admin) return "Organization admins manage it on the Key Vaults page’s Connections tab.";
  if (connections.isPending) return null;
  const connection = connections.data?.connections.find(
    (c) => c.clientId === app.appId && c.tenantId === app.entraTenantId,
  );
  return connection ? (
    <>
      Organization admins manage it on its{" "}
      <Link
        to="/o/$orgSlug/key-vaults/connections/$connectionId"
        params={{ orgSlug, connectionId: connection.id }}
        className={linkStyles}
      >
        Key Vault connection’s page
      </Link>
      .
    </>
  ) : (
    <>
      Organization admins manage it on its Key Vault connection’s page, under Key Vaults ›{" "}
      <Link to="/o/$orgSlug/key-vaults/connections" params={{ orgSlug }} className={linkStyles}>
        Connections
      </Link>
      .
    </>
  );
}

const emptyNote: Note = { body: "", version: 0, updatedAt: null, updatedBy: null };

/** Below this width, the client secrets table puts each one's pills under its name. */
const COMPACT_WIDTH = 720;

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
 * Current, or Superseded, whose Expires column says when it's cleaned up, of
 * its Key Vault secret, which links to the binding's page. A superseded one has
 * Clean up under it, as it has on that page, and says when a cleanup is queued;
 * why one failed goes under the key ID (CleanupError).
 */
function SecretPills({
  orgSlug,
  secret,
  app,
  role,
  cleanup,
}: {
  orgSlug: string;
  secret: ClientSecret;
  app: AppRegistration;
  role?: BindingRole;
  /**
   * Clean up, for a superseded one or an Expired client secret, if the
   * person can.
   */
  cleanup?: ReactNode;
}) {
  if (!role) {
    if (secret.exemption) {
      return (
        <div className="flex flex-col items-start gap-1 self-stretch">
          <ClientSecretBadge secret={secret} app={app} />
          {/* A space, so the row's text doesn't run "Exempt" into the line. */}{" "}
          <ExemptionLine exemption={secret.exemption} />
        </div>
      );
    }
    return (
      <div className="flex flex-col items-start gap-1.5 self-stretch">
        <div className="flex flex-wrap gap-1.5">
          <ClientSecretBadge secret={secret} app={app} />
          <OrphanedPill secret={secret} />
        </div>
        {cleanup}
      </div>
    );
  }
  const { binding: b, secret: managed, superseded } = role;
  return (
    <div className="flex flex-col items-start gap-1 self-stretch">
      <div className="flex flex-wrap items-center gap-1.5">
        <Pill tone={superseded ? "warning" : "success"} className="shrink-0">
          {superseded ? "Superseded" : "Current"}
        </Pill>
        {managed.interruptedRotation && <InterruptedRotationPill />}
        {managed.cleanupQueued && (
          <Pill tone="info" dot className="shrink-0">
            Cleanup queued
          </Pill>
        )}
        <OrphanedPill secret={secret} />
      </div>
      {/* Keep this space: without it the row's text, which screen readers and
          tests read, runs together as "Currentof …". */}{" "}
      {/* The binding's name, vault first, on one line, cut, the vault
          first, and whole in its title and on its page, which it links to.
          No wider than the column, or the cell on a phone, so a long one
          doesn't widen the table. */}
      <span className="flex w-0 min-w-full items-baseline gap-1 text-xs text-fg-2">
        <span className="shrink-0">of </span>
        <Link
          to="/o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId"
          params={{ orgSlug, appRegistrationId: app.id, bindingId: b.id }}
          aria-label={bindingLabel(b)}
          className={cx(dataLinkStyles, "flex min-w-0")}
        >
          <BindingName binding={b} form="inline" oneLine />
        </Link>
      </span>
      {cleanup}
    </div>
  );
}

/**
 * Why a superseded client secret's last cleanup failed, if it did, under its
 * key ID: the widest column, in two lines at most, whole in its title, as
 * the binding's record of it says.
 */
function CleanupError({ role }: { role?: BindingRole }) {
  const error = role?.secret.cleanupError;
  if (!error) return null;
  const text = `Last cleanup failed: ${error}`;
  return (
    <p title={text} className={cx(clampedError, "text-danger")}>
      {text}
    </p>
  );
}

/** At most two lines, as a failed rotation's error is: the whole of it is in its title. */
const clampedError = "mt-0.5 line-clamp-2 text-xs [overflow-wrap:anywhere]";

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
 * The app registration's client secrets, its page's second tab, a row each: its name, hint and key
 * ID, when it expires, whether Lookout manages it, its Note, and
 * Subscribe. One that belongs to a Rotation binding says whether it's the
 * binding's current or a superseded client secret; a superseded one offers
 * Clean up to those who can manage the binding, as the binding's page does.
 * Where there's no room for the Expires and Managed columns, as on a phone,
 * their pills go under the name. A link's client secret, ?clientSecret=…,
 * is marked as a linked Rotation binding is.
 */
function ClientSecrets({
  orgSlug,
  detail,
  tenant,
  marked,
}: {
  orgSlug: string;
  detail: AppRegistrationDetail;
  tenant?: EntraTenant;
  /**
   * The client secret a link named, by key ID: its row is marked and
   * scrolled to. One that isn't here marks nothing.
   */
  marked?: MarkedBinding;
}) {
  const { appRegistration: app, clientSecretNotes, canEditNotes } = detail;
  const notes = new Map(clientSecretNotes.map((n) => [n.clientSecretId, n.note]));
  const roles = bindingRoles(detail.bindings);
  // Who can clean up from a binding's page can here too.
  const canManage = detail.canManageBindings && !whyNotRotatable(app, tenant);
  // What the last Clean up did: a warning if any of it failed.
  const [message, setMessage] = useState<{ text: string; tone: "success" | "warning" } | null>(
    null,
  );
  const clear = () => {
    setMessage(null);
  };
  const done = (text: string, tone: "success" | "warning" = "success") => {
    setMessage({ text, tone });
  };
  const expired = expiredUnmanagedCount(app.clientSecrets);
  // Its Expired client secrets that Lookout may clean up now (#400): each
  // row's Clean up, and the tab's own action for two or more. Where it
  // can't, for any of them, one line says why instead.
  const cleanable = cleanableExpired(app);
  const cleanableKeys = new Set(cleanable.map((s) => s.keyId));
  const noCleanup = cleanable.length > 0 ? whyNoExpiredCleanup(app, tenant) : undefined;
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const columns: Column[] = [
    "Client secret",
    ...(compact ? [] : ["Expires", "Managed"]),
    "Note",
    {
      label: detail.canExempt ? "Actions" : "Subscribe",
      kind: "actions",
      className: stickyActionsHead,
    },
  ];
  return (
    <>
      {canManage && cleanable.length >= 2 && (
        <PageAction>
          <ExpiredCleanupDialog
            orgSlug={orgSlug}
            app={app}
            secrets={cleanable}
            exempt={exemptExpiredCount(app)}
            onOpen={clear}
            onDone={done}
          />
        </PageAction>
      )}
      {message && (
        <Callout tone={message.tone} role="status" className="mb-3">
          <p>{message.text}</p>
        </Callout>
      )}
      {noCleanup && (
        <Callout className="mb-3">
          <p>{noCleanup}</p>
        </Callout>
      )}
      {app.clientSecrets.length > 0 && (
        <ListStatus
          count={app.clientSecrets.length}
          noun="client secret"
          qualifiers={[
            // Where a Team claims it, those that still work and no Rotation
            // binding has: what makes it Partially managed. Each says which
            // of the unmanaged it counts.
            app.management === "partially_managed" &&
              `${String(app.unmanagedClientSecrets)} unmanaged, working`,
            expired > 0 && `${String(expired)} unmanaged, expired`,
            app.exemptClientSecrets > 0 && `${String(app.exemptClientSecrets)} exempt`,
          ]}
        />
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
                  triggerLabel={`Clean up ${role.secret.displayName ?? role.secret.keyId} of ${bindingLabel(role.binding)}`}
                  onOpen={clear}
                  onDone={done}
                />
              );
              const cleanupExpired = canManage && cleanableKeys.has(s.keyId) && (
                <ExpiredCleanupDialog
                  orgSlug={orgSlug}
                  app={app}
                  secrets={[s]}
                  onOpen={clear}
                  onDone={done}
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
                      <MarkableRow
                        marked={marked?.id === s.keyId ? marked.links : 0}
                        settled={width !== 0 || typeof ResizeObserver === "undefined"}
                      >
                        <Cell className={cx("align-top", compact ? "min-w-40" : "min-w-52")}>
                          <div className="flex flex-wrap items-baseline gap-x-2">
                            <span className="font-medium [overflow-wrap:anywhere]">{name}</span>
                            {s.hint && <code className="text-fg-3">{s.hint}…</code>}
                          </div>
                          <div className="mt-0.5 text-xs text-fg-3 [overflow-wrap:anywhere]">
                            Key ID <code>{s.keyId}</code>
                          </div>
                          {role?.secret.interruptedRotation && <InterruptedRotationLine />}
                          <CleanupError role={role} />
                          {compact && (
                            <div className="mt-2 flex flex-col items-start gap-1.5">
                              <div>
                                <SecretExpiry secret={s} role={role} />
                              </div>
                              <SecretPills
                                orgSlug={orgSlug}
                                secret={s}
                                app={app}
                                role={role}
                                cleanup={cleanup || cleanupExpired}
                              />
                            </div>
                          )}
                        </Cell>
                        {!compact && (
                          <>
                            <Cell className="align-top">
                              <SecretExpiry secret={s} role={role} />
                            </Cell>
                            <Cell className="min-w-50 align-top">
                              <SecretPills
                                orgSlug={orgSlug}
                                secret={s}
                                app={app}
                                role={role}
                                cleanup={cleanup || cleanupExpired}
                              />
                            </Cell>
                          </>
                        )}
                        <Cell className="align-top">{view}</Cell>
                        <Cell
                          actions
                          className={cx(
                            "align-top",
                            stickyActions,
                            marked?.id === s.keyId && "bg-surface-2!",
                          )}
                        >
                          <ActionGroup>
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
                            {detail.canExempt && (
                              <ClientSecretExemptionMenu orgSlug={orgSlug} app={app} secret={s} />
                            )}
                          </ActionGroup>
                        </Cell>
                      </MarkableRow>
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
    </>
  );
}

/**
 * A table row a link may mark (marked, how many links have, 0 if none):
 * `--surface-2` with a 3px `--accent` inset bar and `aria-current`, as a
 * linked Rotation binding's, scrolled into view once for each link, once
 * the table has its layout (settled).
 */
function MarkableRow({
  marked,
  settled,
  children,
}: {
  marked: number;
  settled: boolean;
  children: ReactNode;
}) {
  const row = useRef<HTMLTableRowElement>(null);
  const scrolledFor = useRef(0);
  useEffect(() => {
    if (!settled || marked === scrolledFor.current) return;
    scrolledFor.current = marked;
    row.current?.scrollIntoView({ block: "center" });
  }, [marked, settled]);
  return (
    <tr
      ref={row}
      aria-current={marked > 0 ? "true" : undefined}
      className={cx(
        "scroll-mt-16",
        marked > 0 && "bg-surface-2 [&>td:first-child]:shadow-[inset_3px_0_0_var(--accent)]",
      )}
    >
      {children}
    </tr>
  );
}

/** The app registration's certificates, which Lookout never changes. */
function Certificates({ app }: { app: AppRegistration }) {
  if (app.certificates.length === 0) {
    return (
      <EmptyState icon={ShieldCheck} title="No certificates">
        Lookout shows when a certificate expires but never changes it.
      </EmptyState>
    );
  }
  return (
    <>
      <ListStatus count={app.certificates.length} noun="certificate" />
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
    </>
  );
}

/**
 * The app registration's Entra owners, by object ID. With an Owned-only
 * Entra connection, Lookout can rotate only where it's one of them, so it
 * says whether it is.
 */
function EntraOwners({ app, tenant }: { app: AppRegistration; tenant?: EntraTenant }) {
  const ownedOnly = tenant?.writeMode.mode === "owned_only";
  return (
    <>
      {app.ownerObjectIds.length === 0 ? (
        <>
          <span className="text-fg-3">None</span>
          <span className="mt-0.5 block text-xs text-fg-2">
            {canBeClaimed(app)
              ? "Add one in the Entra admin center: a Team owner who’s an Entra owner can claim it directly."
              : "Entra listed none when Lookout last synced it."}
          </span>
        </>
      ) : (
        <ul aria-label="Entra owners" className="flex flex-col gap-1">
          {app.ownerObjectIds.map((id) => (
            <li key={id}>
              <code>{id}</code>
            </li>
          ))}
        </ul>
      )}
      {ownedOnly &&
        (app.lookoutIsOwner ? (
          <Callout tone="success" className="mt-2">
            <p>Lookout’s Entra connection is one of them, so it can rotate client secrets here.</p>
          </Callout>
        ) : (
          <Callout tone="warning" className="mt-2">
            <p>
              Lookout’s Entra connection isn’t one of them, so it can’t rotate client secrets here.
            </p>
          </Callout>
        ))}
    </>
  );
}

/**
 * The app registration's pending Transfer request: who asked which Team to
 * take it, when, and who decides, in Requests (#408).
 */
function PendingTransferCallout({
  orgSlug,
  request: r,
}: {
  orgSlug: string;
  request: TransferRequest;
}) {
  const to = r.toTeam.name;
  return (
    <Callout tone="info" className="mt-5">
      {capitalizeFirst(r.requestedBy?.displayName ?? "a former member")} asked the {to} Team to take
      this app registration on <Time at={r.createdAt} />. A Team owner of {to}, or an Organization
      admin, accepts or declines it in{" "}
      <Link
        to="/o/$orgSlug/requests"
        params={{ orgSlug }}
        search={r.canDecide ? {} : { tab: "yours" }}
        className={linkStyles}
      >
        Requests
      </Link>
      . Until then the {r.fromTeam.name} Team manages it.
    </Callout>
  );
}

function capitalizeFirst(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}
