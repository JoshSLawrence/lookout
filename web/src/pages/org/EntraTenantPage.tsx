import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { Copy, Ellipsis, Inbox } from "lucide-react";
import { useState, type ReactNode } from "react";

import { ApiError, type EntraTenant } from "../../api/client";
import { entraTenantQuery, orgQuery, setEntraSelfRotation } from "../../api/queries";
import { ActivityLog } from "../../components/Activity";
import { ExpiryPill } from "../../components/AppRegistrationParts";
import { ClientSecretUnreadableAlert } from "../../components/ClientSecretUnreadable";
import {
  EditEntraTenantDialog,
  RemoveEntraTenantDialog,
  SyncFailure,
  SyncStatus,
  TestResult,
  WriteModePill,
} from "../../components/EntraTenants";
import { SelfRotationBadge, SelfRotationStatus } from "../../components/SelfRotation";
import { TabbedPage } from "../../components/TabbedPage";
import {
  Button,
  Callout,
  Card,
  DefinitionList,
  DropdownMenu,
  DropdownMenuItem,
  EmptyState,
  ErrorAlert,
  Loading,
  PageHeader,
  Pill,
  Time,
  cx,
  linkStyles,
  pageWidth,
  type Tab,
} from "../../components/ui";
import {
  cantSync,
  keepsReloading,
  lastSyncFailed,
  listSyncHelp,
  passwordLifetime,
  signInApprovalHelp,
  signInApprovalPill,
  syncModeWords,
  syncState,
  syncWords,
  useCopyAdminConsentLink,
  useTestConnection,
  validateEntraTenantSearch,
  type EntraTenantTab,
} from "../../entraTenants";
import { writeModeHelp } from "../../labels";
import { AppRegistrationList } from "./AppRegistrationsPage";
import { AdminsOnly } from "./MembersPage";
import { useOrgSlug } from "./useOrgSlug";

/** How often the page reloads its sync status while it's open. */
const REFRESH_MS = 10_000;

/**
 * One Entra tenant, for Organization admins, in tabs: its Entra connection,
 * which it opens on, its app registrations, its details and sign-in, and
 * its Activity. Its Entra connection has no page of its own: this is it.
 */
export function EntraTenantPage() {
  const orgSlug = useOrgSlug();
  const { tenantId } = useParams({ strict: false });
  if (tenantId === undefined) {
    throw new Error("EntraTenantPage is only for /o/$orgSlug/entra-tenants/$tenantId");
  }
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  const tenant = useQuery({
    ...entraTenantQuery(orgSlug, tenantId),
    // Only Organization admins see it: nobody else asks.
    enabled: isAdmin,
    // Not while the tab is hidden: that's refetchInterval's default.
    // Nor once the API refuses it, such as one that isn't there.
    refetchInterval: (query) => (keepsReloading(query.state.error) ? REFRESH_MS : false),
  });

  if (org.data && !isAdmin) {
    return (
      <AdminsOnly title="Entra tenant">
        <p>
          Only Organization admins can see the Organization’s Entra tenants and their Entra
          connections. Ask an Organization admin about one. The app registrations Lookout syncs from
          them are on{" "}
          <Link to="/o/$orgSlug/app-registrations" params={{ orgSlug }} className={linkStyles}>
            App registrations
          </Link>
          .
        </p>
      </AdminsOnly>
    );
  }
  const notFound = tenant.error instanceof ApiError && tenant.error.status === 404;
  // A reload that fails for a moment leaves the page, and any dialog open on
  // it, as it was.
  if (org.isError || (tenant.isError && (tenant.data === undefined || notFound))) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader
          title={notFound ? "Entra tenant not found" : "Couldn’t load the Entra tenant"}
        />
        <ErrorAlert error={org.error ?? tenant.error} />
      </main>
    );
  }
  if (!tenant.data) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading label="Loading the Entra tenant…" />
      </main>
    );
  }
  return (
    <EntraTenantView key={tenantId} orgSlug={orgSlug} tenant={tenant.data} error={tenant.error} />
  );
}

function EntraTenantView({
  orgSlug,
  tenant: t,
  error,
}: {
  orgSlug: string;
  tenant: EntraTenant;
  /** Why it can't be reloaded: what's shown is what last loaded. */
  error: Error | null;
}) {
  const { tab, openTab } = useOpenTab(orgSlug, t.tenantId);
  // These load once they're first opened, and then stay, as every panel does.
  const [opened, setOpened] = useState<ReadonlySet<EntraTenantTab>>(() => new Set([tab]));
  if (!opened.has(tab)) setOpened(new Set([...opened, tab]));
  const navigate = useNavigate();
  const test = useTestConnection(orgSlug, t.tenantId);
  const copy = useCopyAdminConsentLink();
  const name = t.displayName;
  // Since when its syncs have been failing, while that's its state.
  const failingSince = syncState(t) === "failing" ? (t.sync.failingSince ?? null) : null;
  const connectionLabel = `the Entra connection of ${name}`;

  const tabs: (Tab & { value: EntraTenantTab })[] = [
    {
      value: "connection",
      label: "Connection",
      content: <ConnectionTab orgSlug={orgSlug} tenant={t} label={connectionLabel} />,
    },
    {
      value: "app-registrations",
      label: "App registrations",
      // None before it has synced, which isn't known to be 0.
      count: t.sync.lastSucceededAt === null ? undefined : t.appRegistrationCount,
      content: opened.has("app-registrations") && (
        <AppRegistrationList
          orgSlug={orgSlug}
          filters={{ entraTenantId: t.tenantId }}
          filtered={false}
          empty={<NoAppRegistrations tenant={t} />}
        />
      ),
    },
    {
      value: "details",
      label: "Details",
      content: <DetailsTab tenant={t} />,
    },
    {
      value: "activity",
      label: "Activity",
      content: opened.has("activity") && (
        <>
          <p className="mb-3 text-sm text-fg-2">
            Everything Lookout recorded about this Entra tenant, its Entra connection and its app
            registrations.
          </p>
          <ActivityLog
            orgSlug={orgSlug}
            label={`Activity of ${name}`}
            of={{ entraTenantId: t.tenantId }}
            options={{
              teams: true,
              appRegistrations: true,
              appRegistrationEntraTenantId: t.tenantId,
            }}
          />
        </>
      ),
    },
  ];

  return (
    <TabbedPage
      title={name}
      pills={
        <>
          <WriteModePill tenant={t} />
          {t.usersMaySignIn && <Pill>Users may sign in</Pill>}
          {cantSync(t) && (
            <Pill tone="danger" dot>
              Can’t sync
            </Pill>
          )}
          {/* Not failing yet: a warning, as a Rotation binding's last failed rotation is. */}
          {lastSyncFailed(t) && (
            <Pill tone="warning" dot>
              Last sync failed
            </Pill>
          )}
          <SelfRotationBadge selfRotation={t.selfRotation} />
        </>
      }
      description={
        <span className="[overflow-wrap:anywhere]">
          <code className="text-[0.92em]">{t.tenantId}</code>
          {/* No count before it has synced: none isn't known to be 0. */}
          {t.sync.lastSucceededAt !== null &&
            ` · ${String(t.appRegistrationCount)} app registration${t.appRegistrationCount === 1 ? "" : "s"}`}
          {failingSince !== null ? (
            <>
              {" · failing since "}
              <Time at={failingSince} dateOnly />
            </>
          ) : (
            ` · ${syncWords(t)}`
          )}
        </span>
      }
      actions={
        <>
          <Button
            loading={test.isPending}
            loadingLabel="Testing…"
            onClick={() => {
              test.mutate();
            }}
            aria-label={`Test the connection to ${name}`}
          >
            Test the connection
          </Button>
          <EditEntraTenantDialog
            orgSlug={orgSlug}
            tenant={t}
            onOpen={() => {
              test.reset();
            }}
          />
          {t.signInApproval && (
            <MoreActions
              name={name}
              onCopy={() => {
                if (t.signInApproval) void copy(t.signInApproval.adminConsentUrl);
              }}
            />
          )}
          <span aria-hidden className="h-5 w-px bg-border-strong max-[860px]:hidden" />
          <RemoveEntraTenantDialog
            orgSlug={orgSlug}
            tenant={t}
            onRemoved={() => navigate({ to: "/o/$orgSlug/entra-tenants", params: { orgSlug } })}
          />
        </>
      }
      notices={
        <div className="mt-5 flex flex-col gap-2 empty:hidden">
          {/* A reload that keeps failing: what's shown is what last loaded. */}
          <ErrorAlert error={error} />
          <ClientSecretUnreadableAlert
            unreadable={t.connection.clientSecretUnreadable}
            label={connectionLabel}
            className=""
          />
          <SyncFailure tenant={t} />
          {test.data && <TestResult result={test.data} className="" />}
          <ErrorAlert error={test.error} />
        </div>
      }
      tabs={tabs}
      open={tab}
      onOpen={(value) => {
        const next = tabs.find((x) => x.value === value);
        if (next) openTab(next.value);
      }}
    />
  );
}

/** The open tab, which lives in the URL. */
function useOpenTab(orgSlug: string, tenantId: string) {
  const search = validateEntraTenantSearch(useSearch({ strict: false }));
  const navigate = useNavigate();
  const openTab = (tab: EntraTenantTab) => {
    void navigate({
      to: "/o/$orgSlug/entra-tenants/$tenantId",
      params: { orgSlug, tenantId },
      search: tab === "connection" ? {} : { tab },
      replace: true,
      resetScroll: false,
    });
  };
  return { tab: search.tab ?? "connection", openTab } as const;
}

/** The header's ⋯: what's done once in a while. */
function MoreActions({ name, onCopy }: { name: string; onCopy: () => void }) {
  return (
    <DropdownMenu
      align="end"
      label={`More actions for ${name}`}
      trigger={<Button variant="ghost" icon={Ellipsis} aria-label={`More actions for ${name}`} />}
    >
      <DropdownMenuItem icon={Copy} onSelect={onCopy}>
        Copy the admin-consent link
      </DropdownMenuItem>
    </DropdownMenu>
  );
}

/**
 * The Entra connection: what stops it first, then its client secret and
 * how Lookout rotates it, and what it may do in the Entra tenant.
 */
function ConnectionTab({
  orgSlug,
  tenant: t,
  label,
}: {
  orgSlug: string;
  tenant: EntraTenant;
  label: string;
}) {
  const queryClient = useQueryClient();
  const mode = t.writeMode.mode;
  const sr = t.selfRotation;
  return (
    <div className="flex flex-col gap-4">
      {mode === "insufficient" && (
        // Not an alert: it was so when the page loaded.
        <Callout tone="danger" role="none">
          <p>
            The connection can’t read every app registration. Grant it Application.ReadWrite.All, or
            Application.Read.All and Application.ReadWrite.OwnedBy, then Test the connection.
          </p>
        </Callout>
      )}
      <div className="grid items-start gap-4 min-[1024px]:grid-cols-2">
        <Card
          region
          title="Client secret"
          pills={
            sr.expiresAt ? (
              <ExpiryPill endAt={sr.expiresAt} />
            ) : (
              <Pill tone="outline">
                {sr.expiryStatus === "unchecked" ? "Not checked yet" : "Expiry unknown"}
              </Pill>
            )
          }
        >
          <Definitions
            items={[
              {
                term: "Set",
                detail: <Time at={t.connection.clientSecretSetAt} />,
              },
            ]}
          />
          <div className="mt-4 border-t border-border pt-1">
            <SelfRotationStatus
              selfRotation={sr}
              label={label}
              onToggle={async (enabled) => {
                await setEntraSelfRotation(orgSlug, t.tenantId, enabled);
                // This page's, the list's, and the audit log's, which records it.
                await Promise.all([
                  queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] }),
                  queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "audit"] }),
                ]);
              }}
            />
          </div>
        </Card>
        <Card
          region
          title="Access"
          pills={<WriteModePill tenant={t} short />}
          description={mode && mode !== "insufficient" ? writeModeHelp[mode] : undefined}
          footer={
            <p className="text-xs text-fg-2">
              Lookout checks the permissions on every sync, and when you press Test the connection.
            </p>
          }
        >
          <Definitions
            items={[
              {
                term: "Granted permissions",
                detail:
                  t.writeMode.grantedPermissions.length > 0 ? (
                    <ul>
                      {t.writeMode.grantedPermissions.map((p) => (
                        <li key={p}>
                          <code>{p}</code>
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <span className="text-fg-3">None</span>
                  ),
              },
              { term: "Client secret lifetime limit", detail: passwordLifetime(t) },
              { term: "Sync", detail: <SyncMode tenant={t} /> },
              { term: "Last sync", detail: <SyncStatus tenant={t} /> },
              {
                term: "Checked",
                detail: t.writeMode.checkedAt ? (
                  <Time at={t.writeMode.checkedAt} />
                ) : (
                  "Not checked yet"
                ),
              },
            ]}
          />
        </Card>
      </div>
    </div>
  );
}

/**
 * How Lookout syncs the Entra tenant, and how often; for a list sync, why,
 * since when, and how to try a delta query again.
 */
function SyncMode({ tenant: t }: { tenant: EntraTenant }) {
  const since = t.sync.modeChangedAt;
  return (
    <span>
      {syncModeWords(t)}
      {t.sync.mode === "list" && (
        <span className="block text-xs text-fg-3">
          {listSyncHelp}
          {since != null && (
            <>
              {" "}
              Switched to list sync <Time at={since} />.
            </>
          )}{" "}
          Test the connection, or save it, to try a delta query again.
        </span>
      )}
    </span>
  );
}

/** A definition list that puts each term over its detail on a phone. */
function Definitions({ items }: { items: { term: string; detail: ReactNode }[] }) {
  return (
    <DefinitionList
      className="max-[480px]:grid-cols-1 max-[480px]:gap-y-0.5 max-[480px]:[&>dd]:mb-2"
      items={items}
    />
  );
}

/** Its IDs and when it was registered, then who may sign in from it. */
function DetailsTab({ tenant: t }: { tenant: EntraTenant }) {
  return (
    <div className="grid items-start gap-4 min-[1024px]:grid-cols-2">
      <Card region title="Details">
        <Definitions
          items={[
            { term: "Tenant ID", detail: <code>{t.tenantId}</code> },
            { term: "Connection client ID", detail: <code>{t.connection.clientId}</code> },
            { term: "Registered", detail: <Time at={t.createdAt} /> },
            { term: "Users may sign in", detail: t.usersMaySignIn ? "Yes" : "No" },
          ]}
        />
      </Card>
      <SignInCard tenant={t} />
    </div>
  );
}

/**
 * Whether the Entra tenant has approved the deployment's sign-in app
 * registration, and the admin-consent link that approves it.
 */
function SignInCard({ tenant: t }: { tenant: EntraTenant }) {
  const copy = useCopyAdminConsentLink();
  const approval = t.signInApproval;
  if (!approval) return null;
  const pill = signInApprovalPill[approval.status];
  return (
    <Card
      region
      title="Sign-in"
      pills={
        <Pill tone={pill.tone} dot>
          {pill.label}
        </Pill>
      }
      description={
        <>
          People from this tenant may need an admin to approve Lookout’s sign-in first.{" "}
          {signInApprovalHelp[approval.status]}
        </>
      }
      footer={
        <Button
          size="sm"
          icon={Copy}
          onClick={() => {
            void copy(approval.adminConsentUrl);
          }}
          aria-label={`Copy the admin-consent link for ${t.displayName}`}
        >
          Copy the admin-consent link
        </Button>
      }
    >
      <Definitions
        items={[
          {
            term: "Admin-consent link",
            detail: (
              <a
                href={approval.adminConsentUrl}
                target="_blank"
                rel="noreferrer"
                className={cx(linkStyles, "font-mono text-[0.86em] [overflow-wrap:anywhere]")}
              >
                {approval.adminConsentUrl}
              </a>
            ),
          },
          { term: "Sign-in client ID", detail: <code>{approval.signInClientId}</code> },
          {
            term: "Last checked",
            detail: approval.checkedAt ? <Time at={approval.checkedAt} /> : "Not checked yet",
          },
        ]}
      />
    </Card>
  );
}

/** The App registrations tab with none: not synced yet, or none in Entra. */
function NoAppRegistrations({ tenant: t }: { tenant: EntraTenant }) {
  const state = syncState(t);
  if (state === "stopped") {
    // It won't sync until its permissions are granted: say how.
    return (
      <EmptyState
        icon={Inbox}
        title={
          t.sync.lastSucceededAt === null ? "Lookout can’t sync it yet" : "Lookout can’t sync it"
        }
      >
        Grant its Entra connection Application.ReadWrite.All, or Application.Read.All and
        Application.ReadWrite.OwnedBy, then Test the connection.
      </EmptyState>
    );
  }
  if (state === "never" || state === "first") {
    return (
      <EmptyState icon={Inbox} title="Nothing synced yet">
        Lookout syncs within a minute of registering.
      </EmptyState>
    );
  }
  return (
    <EmptyState icon={Inbox} title={`No app registrations in ${t.displayName}`}>
      {state === "failing"
        ? "Lookout lists them here once a sync succeeds."
        : "Its last sync found none."}
    </EmptyState>
  );
}
