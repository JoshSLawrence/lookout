import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { KeyRound } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";

import { ApiError, type KeyVaultConnection } from "../../api/client";
import {
  keyVaultConnectionQuery,
  keyVaultConnectionsQuery,
  orgQuery,
  registeredVaultsQuery,
  setKeyVaultConnectionSelfRotation,
} from "../../api/queries";
import { ActivityLog } from "../../components/Activity";
import { ClientSecretUnreadableAlert } from "../../components/ClientSecretUnreadable";
import {
  EditDialog,
  RemoveDialog,
  SecretExpiryPill,
  TestResult,
} from "../../components/KeyVaultConnections";
import { useConnectionTest, useReload } from "../../keyVaultConnections";
import { SharedWith } from "../../components/KeyVaults";
import { SelfRotationBadge, SelfRotationStatus } from "../../components/SelfRotation";
import { TabbedPage } from "../../components/TabbedPage";
import {
  ConnectionFailedCheck,
  HealthPill,
  HealthSummary,
  LastTested,
} from "../../components/VaultHealth";
import {
  Button,
  Card,
  Cell,
  DefinitionList,
  EmptyState,
  ErrorAlert,
  Loading,
  PageHeader,
  Pill,
  SkeletonRows,
  Table,
  Time,
  dataLinkStyles,
  linkStyles,
  pageWidth,
  type Column,
  type Tab,
} from "../../components/ui";
import {
  validateKeyVaultConnectionSearch,
  type KeyVaultConnectionTab,
} from "../../keyVaultConnectionSearch";
import { vaultHost } from "../../keyVaults";
import { plural } from "../../labels";
import { useWidth } from "../../useWidth";
import { KeyVaultsAdminsOnly } from "./KeyVaultsLayout";
import { useOrgSlug } from "./useOrgSlug";

/**
 * One Key Vault connection, for Organization admins, in tabs: how it's
 * doing and its client secret, the Registered vaults reached with it, its
 * details and its Activity. Everything that can be done to it is in the
 * header. Anyone else is told it's for Organization admins, and the page asks
 * the API for nothing it would refuse.
 */
export function KeyVaultConnectionPage() {
  const orgSlug = useOrgSlug();
  const { connectionId } = useParams({ strict: false });
  if (connectionId === undefined) {
    throw new Error(
      "KeyVaultConnectionPage is only for /o/$orgSlug/key-vaults/connections/$connectionId",
    );
  }
  const org = useQuery(orgQuery(orgSlug));
  // Nothing for admins only until the role is known.
  if (!org.data) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title="Key Vault connection" />
        <ErrorAlert error={org.error} />
        {!org.isError && <Loading />}
      </main>
    );
  }
  if (org.data.role !== "admin") return <KeyVaultsAdminsOnly />;
  return <ConnectionLoader key={connectionId} orgSlug={orgSlug} connectionId={connectionId} />;
}

function ConnectionLoader({ orgSlug, connectionId }: { orgSlug: string; connectionId: string }) {
  const connection = useQuery(keyVaultConnectionQuery(orgSlug, connectionId));
  if (connection.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading label="Loading the Key Vault connection…" />
      </main>
    );
  }
  const notFound = connection.error instanceof ApiError && connection.error.status === 404;
  // A reload that fails for a moment leaves the page, and any dialog open on
  // it, as it was.
  if (connection.isError && (connection.data === undefined || notFound)) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader
          title={
            notFound ? "Key Vault connection not found" : "Couldn’t load the Key Vault connection"
          }
        />
        <ErrorAlert error={connection.error} />
      </main>
    );
  }
  return <ConnectionView orgSlug={orgSlug} connection={connection.data} error={connection.error} />;
}

function ConnectionView({
  orgSlug,
  connection: c,
  error,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
  /** Why it can't be reloaded: what's shown is what last loaded. */
  error: Error | null;
}) {
  const [tab, openTab] = useOpenTab(orgSlug, c.id);
  // The Activity loads once it's first opened, and then keeps its filters.
  const [activityOpened, setActivityOpened] = useState(tab === "activity");
  if (tab === "activity" && !activityOpened) setActivityOpened(true);
  const test = useConnectionTest(orgSlug, c.id);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const reload = useReload(orgSlug);
  const label = `the Key Vault connection ${c.displayName}`;

  const tabs: (Tab & { value: KeyVaultConnectionTab })[] = [
    {
      value: "connection",
      label: "Connection",
      content: <ConnectionTab orgSlug={orgSlug} connection={c} tested={test.data !== undefined} />,
    },
    {
      value: "vaults",
      label: "Vaults",
      count: c.uses.vaults.length,
      content: <VaultsTab orgSlug={orgSlug} connection={c} />,
    },
    {
      value: "details",
      label: "Details",
      content: <DetailsTab orgSlug={orgSlug} connection={c} />,
    },
    {
      value: "activity",
      label: "Activity",
      content: activityOpened && (
        <>
          <p className="mb-3 text-sm text-fg-2">
            Everything Lookout recorded about it, including after it’s removed.
          </p>
          <ActivityLog
            orgSlug={orgSlug}
            label={`Activity of ${c.displayName}`}
            of={{ keyVaultConnectionId: c.id }}
            options={{}}
          />
        </>
      ),
    },
  ];

  return (
    <TabbedPage
      title={c.displayName}
      pills={
        <>
          <Pill tone="info">Key Vault connection</Pill>
          <HealthPill health={c.health} />
          <SelfRotationBadge selfRotation={c.selfRotation} />
        </>
      }
      description={<TenantAndClient orgSlug={orgSlug} connection={c} />}
      actions={
        <>
          <Button
            loading={test.isPending}
            loadingLabel="Testing…"
            onClick={() => {
              test.mutate();
            }}
          >
            Test connection
          </Button>
          <EditDialog
            orgSlug={orgSlug}
            connection={c}
            onOpen={() => {
              // What a test said may be out of date once it's edited.
              test.reset();
            }}
          />
          <span aria-hidden className="h-5 w-px bg-border-strong max-[860px]:hidden" />
          <RemoveDialog
            orgSlug={orgSlug}
            connection={c}
            onRemoved={async () => {
              // The list shows it gone at once, however long it takes to load
              // again, and no load already under way puts it back.
              await queryClient.cancelQueries({
                queryKey: keyVaultConnectionsQuery(orgSlug).queryKey,
                exact: true,
              });
              queryClient.setQueryData(
                keyVaultConnectionsQuery(orgSlug).queryKey,
                (list) =>
                  list && {
                    ...list,
                    connections: list.connections.filter((other) => other.id !== c.id),
                  },
              );
              await navigate({
                to: "/o/$orgSlug/key-vaults/connections",
                params: { orgSlug },
                state: { focusConnections: true },
              });
              queryClient.removeQueries({
                queryKey: keyVaultConnectionQuery(orgSlug, c.id).queryKey,
              });
              await reload();
            }}
          />
        </>
      }
      notices={
        <>
          {/* A reload that keeps failing: what's shown is what last loaded. */}
          <ErrorAlert error={error} />
          <ClientSecretUnreadableAlert
            unreadable={c.clientSecretUnreadable}
            label={label}
            className="mt-4"
          />
          <TestResult result={test.data} error={test.error} className="mt-4" />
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

/** The open tab, which lives in the URL. */
function useOpenTab(orgSlug: string, connectionId: string) {
  const search = validateKeyVaultConnectionSearch(useSearch({ strict: false }));
  const navigate = useNavigate();
  const openTab = (tab: KeyVaultConnectionTab) => {
    void navigate({
      to: "/o/$orgSlug/key-vaults/connections/$connectionId",
      params: { orgSlug, connectionId },
      search: tab === "connection" ? {} : { tab },
      replace: true,
      resetScroll: false,
    });
  };
  return [search.tab ?? "connection", openTab] as const;
}

/** Its Entra tenant, as a data link where it's registered, and its client ID. */
function TenantAndClient({
  orgSlug,
  connection: c,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
}) {
  return (
    <span className="[overflow-wrap:anywhere]">
      {c.entraTenantName === null ? (
        <>
          Entra tenant <code>{c.tenantId}</code> (not registered)
        </>
      ) : (
        <Link
          to="/o/$orgSlug/entra-tenants/$tenantId"
          params={{ orgSlug, tenantId: c.tenantId }}
          className={dataLinkStyles}
        >
          {c.entraTenantName}
        </Link>
      )}
      {" · "}
      <code>{c.clientId}</code>
    </span>
  );
}

/** A second line of a definition list's row. */
function Detail({ children }: { children: ReactNode }) {
  return <span className="mt-0.5 block text-xs text-fg-2">{children}</span>;
}

// Two columns in a card half a page wide; one in a card a phone wide.
const stackOnPhone = "@max-[400px]:grid-cols-1 @max-[400px]:gap-y-0.5 @max-[400px]:[&>dd]:mb-2";

/**
 * What's wrong with it first, then its client secret, with how Lookout
 * rotates it, and its access, with how Lookout checks it.
 */
function ConnectionTab({
  orgSlug,
  connection: c,
  tested,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
  /** Whether pressing Test said how it's doing, which stands in for the last check. */
  tested: boolean;
}) {
  const queryClient = useQueryClient();
  const reload = useReload(orgSlug);
  const label = `the Key Vault connection ${c.displayName}`;
  return (
    <div className="flex flex-col gap-4">
      {!tested && <ConnectionFailedCheck connection={c} className="" />}
      <div className="grid items-start gap-4 min-[1024px]:grid-cols-2">
        <Card
          region
          title="Client secret"
          pills={<SecretExpiryPill selfRotation={c.selfRotation} />}
          className="@container"
        >
          <DefinitionList
            className={stackOnPhone}
            items={[
              {
                term: "Set",
                detail: (
                  <>
                    <Time at={c.clientSecretSetAt} />
                    {c.selfRotation.status === "scheduled" && c.entraTenantName !== null && (
                      <Detail>
                        Lookout rotates it through {c.entraTenantName}’s Entra connection.
                      </Detail>
                    )}
                  </>
                ),
              },
            ]}
          />
          <div className="mt-4 border-t border-border pt-1">
            <SelfRotationStatus
              selfRotation={c.selfRotation}
              label={label}
              onToggle={async (enabled) => {
                await setKeyVaultConnectionSelfRotation(orgSlug, c.id, enabled);
                // It's what its app registration is managed by.
                void queryClient.invalidateQueries({
                  queryKey: ["orgs", orgSlug, "app-registrations"],
                });
                await reload();
              }}
            />
          </div>
        </Card>
        <Card
          region
          title="Access"
          pills={<HealthPill health={c.health} />}
          className="@container"
          footer={
            <p className="text-xs text-fg-2">
              A Key Vault connection needs no Microsoft Graph permission; each vault’s role is
              tested on the vault.
            </p>
          }
        >
          <DefinitionList
            className={stackOnPhone}
            items={[
              // Its checks go on, but nothing is tested by them.
              c.clientSecretUnreadable
                ? {
                    term: "Checks",
                    detail:
                      "Lookout can’t check this connection until its client secret is entered again.",
                  }
                : { term: "Last tested", detail: <LastTested of={c} what="connection" /> },
              // As above: what an unreadable client secret says is all there is.
              c.failingSince === null || c.clientSecretUnreadable
                ? null
                : { term: "Failing since", detail: <Time at={c.failingSince} /> },
            ]}
          />
        </Card>
      </div>
    </div>
  );
}

/** Below this width, the Vaults tab's table has a vault's health and bindings under its name. */
const COMPACT_WIDTH = 640;

/** The Registered vaults reached with it, and the unregistered ones. */
function VaultsTab({
  orgSlug,
  connection: c,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
}) {
  const vaults = useQuery(registeredVaultsQuery(orgSlug));
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const columns: Column[] = compact
    ? ["Vault"]
    : ["Vault", "Shared with", "Health", { label: "Bindings", kind: "num" }];
  const mine = vaults.data?.filter(
    (v) => v.connection.kind === "key_vault" && v.connection.id === c.id,
  );
  const u = c.uses;
  const unregistered = (
    <>
      {u.unregisteredVaults && (
        <p>
          The setting for{" "}
          <Link to="/o/$orgSlug/key-vaults" params={{ orgSlug }} className={linkStyles}>
            unregistered vaults
          </Link>{" "}
          names it, for new Rotation bindings to vault URIs that aren’t registered.
        </p>
      )}
      {u.unregisteredBindingCount > 0 && (
        <p>
          {plural(u.unregisteredBindingCount, "Rotation binding")}{" "}
          {u.unregisteredBindingCount === 1 ? "reaches" : "reach"} unregistered vaults with it.
        </p>
      )}
    </>
  );
  if (u.vaults.length === 0) {
    return (
      <>
        <EmptyState icon={KeyRound} title="No Registered vault uses this connection yet">
          Register a vault and choose it, under{" "}
          <Link to="/o/$orgSlug/key-vaults" params={{ orgSlug }} className={linkStyles}>
            Key Vaults
          </Link>
          .
        </EmptyState>
        <div className="mt-3 flex flex-col gap-1 text-[13px] text-fg-2 empty:hidden">
          {unregistered}
        </div>
      </>
    );
  }
  return (
    <div ref={root}>
      <div className="mb-3 empty:hidden">
        <ErrorAlert error={vaults.error} />
      </div>
      {/* A reload that fails keeps what loaded, under what went wrong. */}
      {!(vaults.isError && vaults.data === undefined) && (
        <Table head={columns} label={`Vaults that use ${c.displayName}`}>
          {mine === undefined ? (
            <SkeletonRows columns={columns.length} />
          ) : (
            mine.map((v) => (
              <tr key={v.id}>
                <Cell className={compact ? "w-full max-w-0" : "min-w-56"}>
                  <Link
                    to="/o/$orgSlug/key-vaults/$vaultId"
                    params={{ orgSlug, vaultId: v.id }}
                    className={`font-medium [overflow-wrap:anywhere] ${dataLinkStyles}`}
                  >
                    {v.name}
                  </Link>
                  <span className="block font-mono text-xs text-fg-3 [overflow-wrap:anywhere]">
                    {vaultHost(v.vaultUri)}
                  </span>
                  {compact && (
                    <div className="mt-2">
                      <HealthSummary of={v} />
                      <span className="mt-1 block text-xs text-fg-2">
                        {plural(v.bindingCount, "Rotation binding")}
                      </span>
                    </div>
                  )}
                </Cell>
                {!compact && (
                  <>
                    <Cell className="min-w-40">
                      <SharedWith orgSlug={orgSlug} vault={v} />
                    </Cell>
                    <Cell className="whitespace-nowrap">
                      <HealthSummary of={v} />
                    </Cell>
                    <Cell num className="whitespace-nowrap">
                      {v.bindingCount.toLocaleString()}
                    </Cell>
                  </>
                )}
              </tr>
            ))
          )}
        </Table>
      )}
      <div className="mt-3 flex flex-col gap-1 text-[13px] text-fg-2 empty:hidden">
        {unregistered}
      </div>
    </div>
  );
}

/** Its IDs, its Entra tenant, and when it was added. */
function DetailsTab({
  orgSlug,
  connection: c,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
}) {
  return (
    <Card region title="Details" className="@container max-w-3xl">
      <DefinitionList
        className={stackOnPhone}
        items={[
          {
            term: "Entra tenant",
            detail: (
              <>
                {c.entraTenantName === null ? (
                  "Not registered in Lookout"
                ) : (
                  <Link
                    to="/o/$orgSlug/entra-tenants/$tenantId"
                    params={{ orgSlug, tenantId: c.tenantId }}
                    className={dataLinkStyles}
                  >
                    {c.entraTenantName}
                  </Link>
                )}
                <span className="block text-xs text-fg-3">
                  <code>{c.tenantId}</code>
                </span>
              </>
            ),
          },
          { term: "Client ID", detail: <code>{c.clientId}</code> },
          { term: "Connection ID", detail: <code>{c.id}</code> },
          { term: "Created", detail: <Time at={c.createdAt} /> },
        ]}
      />
    </Card>
  );
}
