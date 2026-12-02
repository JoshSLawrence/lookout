import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation } from "@tanstack/react-router";
import { ArrowRight, Ellipsis, KeyRound, Pencil, Plus, Trash2, Zap } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import type {
  EntraVaultConnection,
  KeyVaultConnection,
  KeyVaultConnectionTest,
} from "../../api/client";
import {
  createKeyVaultConnection,
  entraTenantsQuery,
  keyVaultConnectionsQuery,
} from "../../api/queries";
import {
  EditDialog,
  RemoveDialog,
  SecretExpiryPill,
  SelfRotationLine,
  TestResult,
  UsedBy,
} from "../../components/KeyVaultConnections";
import { sortConnections, useConnectionTest, useReload } from "../../keyVaultConnections";
import { PageAction } from "../../components/TabbedPage";
import { HealthPill, HealthSummary } from "../../components/VaultHealth";
import {
  Button,
  Callout,
  Cell,
  Dialog,
  DialogClose,
  DropdownMenu,
  DropdownMenuItem,
  DropdownMenuSeparator,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  ListStatus,
  Name,
  Pill,
  SkeletonRows,
  Table,
  cx,
  dataLinkStyles,
  linkStyles,
  stickyActions,
  stickyActionsHead,
  useToast,
  type Column,
} from "../../components/ui";
import { plural, writeModeLabel, writeModeTone } from "../../labels";
import { useWidth } from "../../useWidth";
import { useReplaceSearch } from "../../useUrlSearch";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The Key Vaults page's Connections tab, for Organization admins: the Key
 * Vault connections, a row each, whose names open their pages; and the Entra
 * connections, which can reach vaults too. KeyVaultsLayout shows it to
 * nobody else.
 */
export function KeyVaultConnectionsPage() {
  const orgSlug = useOrgSlug();
  const list = useQuery(keyVaultConnectionsQuery(orgSlug));
  const heading = useRef<HTMLHeadingElement>(null);
  // A connection removed on its own page sends focus here.
  const focusList = useLocation({ select: (l) => l.state.focusConnections === true });
  const replaceSearch = useReplaceSearch();
  const loaded = list.data !== undefined;
  useEffect(() => {
    if (!focusList || !loaded) return;
    heading.current?.focus();
    // Once, not again on a reload.
    void replaceSearch((prev) => prev, {
      keepScroll: true,
      state: (prev) => ({ ...prev, focusConnections: undefined }),
    });
  }, [focusList, loaded, replaceSearch]);
  return (
    <>
      <PageAction>
        <AddDialog orgSlug={orgSlug} />
      </PageAction>
      {/* A reload that fails keeps what loaded, under what went wrong. */}
      <div className="mb-3 empty:hidden">
        <ErrorAlert error={list.error} />
      </div>
      {!(list.isError && list.data === undefined) && (
        <>
          <section aria-labelledby="key-vault-connections">
            <h2
              ref={heading}
              id="key-vault-connections"
              tabIndex={-1}
              className="mb-2.5 scroll-mt-16 text-heading"
            >
              Key Vault connections
            </h2>
            {list.data?.connections.length === 0 ? (
              <EmptyState icon={KeyRound} title="No Key Vault connections yet">
                A vault can be reached with an Entra connection. Add a Key Vault connection to reach
                it with an app registration that can do nothing else.
              </EmptyState>
            ) : (
              <ConnectionTable
                orgSlug={orgSlug}
                connections={list.data?.connections}
                onRemoved={() => {
                  heading.current?.focus();
                }}
              />
            )}
          </section>
          <EntraConnections orgSlug={orgSlug} connections={list.data?.entraConnections} />
        </>
      )}
    </>
  );
}

/** Below this width, a row's Health and Client secret go under its name. */
const COMPACT_WIDTH = 640;

/** What pressing Test on a row found, for the line above the table. */
interface RowTest {
  name: string;
  result?: KeyVaultConnectionTest;
  error: Error | null;
}

/**
 * The Key Vault connections, a row each, those failing or retrying first:
 * its name, a link to its page, over its client ID; how it's doing; its
 * client secret's expiry over its self-rotation; how many vaults use it;
 * and its menu.
 */
function ConnectionTable({
  orgSlug,
  connections,
  onRemoved,
}: {
  orgSlug: string;
  /** Undefined while they load. */
  connections: KeyVaultConnection[] | undefined;
  /** Takes focus once a removed connection's row, and its menu, are gone. */
  onRemoved: () => void;
}) {
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const [tested, setTested] = useState<RowTest | null>(null);
  // The test whose answer is said: one started since, on any row, or editing
  // or removing its own row, makes an earlier answer out of date, whenever it
  // arrives.
  const latest = useRef<{ id: string; seq: number } | null>(null);
  const seq = useRef(0);
  const tests: RowTests = {
    start: (connectionId) => {
      seq.current += 1;
      latest.current = { id: connectionId, seq: seq.current };
      setTested(null);
      return seq.current;
    },
    answer: (n, test) => {
      if (latest.current?.seq === n) setTested(test);
    },
    outOfDate: (connectionId) => {
      if (latest.current?.id !== connectionId) return;
      seq.current += 1;
      latest.current = { id: connectionId, seq: seq.current };
      setTested(null);
    },
  };
  const failing = connections?.filter((c) => c.health === "failing").length ?? 0;
  const columns: Column[] = [
    "Key Vault connection",
    ...(compact ? [] : ["Health", "Client secret", { label: "Vaults", kind: "num" as const }]),
    { label: "Actions", kind: "actions", className: stickyActionsHead },
  ];
  return (
    <div ref={root}>
      <ListStatus
        count={connections?.length}
        noun="Key Vault connection"
        qualifiers={[failing > 0 && `${failing.toLocaleString()} failing`]}
      />
      <TestResult
        result={tested?.result}
        error={tested?.error ?? null}
        named={tested?.name}
        className="mb-3"
      />
      <Table head={columns} label="Key Vault connections">
        {connections === undefined ? (
          <SkeletonRows columns={columns.length} />
        ) : (
          sortConnections(connections).map((c) => (
            <ConnectionRow
              key={c.id}
              orgSlug={orgSlug}
              connection={c}
              compact={compact}
              tests={tests}
              onRemoved={onRemoved}
            />
          ))
        )}
      </Table>
    </div>
  );
}

/** What the rows' tests tell the line above the table. */
interface RowTests {
  /** A row's test starts: what any test said before is out of date. Returns the test's number. */
  start: (connectionId: string) => number;
  /** What a test found, said only if no test has started since, and its row hasn't changed. */
  answer: (n: number, test: RowTest) => void;
  /** A row is edited or removed: what its own test said is out of date. */
  outOfDate: (connectionId: string) => void;
}

type RowDialog = "edit" | "remove";

function ConnectionRow({
  orgSlug,
  connection: c,
  compact,
  tests,
  onRemoved,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
  compact: boolean;
  tests: RowTests;
  onRemoved: () => void;
}) {
  const reload = useReload(orgSlug);
  const test = useConnectionTest(orgSlug, c.id);
  const menu = useRef<HTMLButtonElement>(null);
  const [dialog, setDialog] = useState<RowDialog | null>(null);
  const openedBy = {
    returnFocus: menu,
    onClose: () => {
      setDialog(null);
    },
  };
  const name = c.displayName;
  const vaults = <VaultCount orgSlug={orgSlug} connection={c} compact={compact} />;
  return (
    <tr>
      <Cell className={cx("align-top", compact ? "w-full max-w-0" : "min-w-56")}>
        <Link
          to="/o/$orgSlug/key-vaults/connections/$connectionId"
          params={{ orgSlug, connectionId: c.id }}
          className={cx("font-medium [overflow-wrap:anywhere]", dataLinkStyles)}
        >
          {name}
        </Link>
        <span className="mt-0.5 block font-mono text-xs text-fg-3 [overflow-wrap:anywhere]">
          {c.clientId}
        </span>
        {/* It's broken whatever its last check found: nothing has been checked since. */}
        {c.clientSecretUnreadable && (
          <Pill tone="danger" dot className="mt-1">
            Can’t read its client secret
          </Pill>
        )}
        {compact && (
          <div className="mt-2 flex flex-col items-start gap-1">
            <div className="flex flex-wrap items-center gap-1">
              <HealthPill health={c.health} />
              <SecretExpiryPill selfRotation={c.selfRotation} />
            </div>
            <SelfRotationLine selfRotation={c.selfRotation} />
            {vaults}
          </div>
        )}
      </Cell>
      {!compact && (
        <>
          <Cell className="align-top whitespace-nowrap">
            <HealthSummary of={c} />
          </Cell>
          <Cell className="align-top whitespace-nowrap">
            <SecretExpiryPill selfRotation={c.selfRotation} />
            <SelfRotationLine selfRotation={c.selfRotation} className="mt-0.5" />
          </Cell>
          <Cell num className="align-top whitespace-nowrap">
            {vaults}
          </Cell>
        </>
      )}
      <Cell actions className={cx("align-top", stickyActions)}>
        <DropdownMenu
          align="end"
          label={`Actions for ${name}`}
          trigger={
            <Button
              ref={menu}
              size="sm"
              variant="ghost"
              icon={Ellipsis}
              aria-label={`Actions for ${name}`}
              loading={test.isPending}
              // Focus comes back to it as the menu closes and the test
              // starts, so it mustn't go disabled then.
              keepFocus
            />
          }
        >
          <DropdownMenuItem asChild>
            <Link
              to="/o/$orgSlug/key-vaults/connections/$connectionId"
              params={{ orgSlug, connectionId: c.id }}
            >
              <ArrowRight aria-hidden size={15} className="text-fg-3" />
              Open
            </Link>
          </DropdownMenuItem>
          <DropdownMenuItem
            icon={Zap}
            disabled={test.isPending}
            onSelect={() => {
              const n = tests.start(c.id);
              test.mutate(undefined, {
                onSuccess: (result) => {
                  tests.answer(n, { name, result, error: null });
                },
                onError: (error) => {
                  tests.answer(n, { name, error });
                },
              });
            }}
          >
            Test the connection
          </DropdownMenuItem>
          <DropdownMenuItem
            icon={Pencil}
            onSelect={() => {
              // What a test of it said may be out of date once it's edited.
              tests.outOfDate(c.id);
              setDialog("edit");
            }}
          >
            Edit…
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            icon={Trash2}
            danger
            onSelect={() => {
              tests.outOfDate(c.id);
              setDialog("remove");
            }}
          >
            Remove…
          </DropdownMenuItem>
        </DropdownMenu>
        {dialog === "edit" && (
          <EditDialog
            orgSlug={orgSlug}
            connection={c}
            onOpen={() => undefined}
            openedBy={openedBy}
          />
        )}
        {dialog === "remove" && (
          <RemoveDialog
            orgSlug={orgSlug}
            connection={c}
            onRemoved={reload}
            focusAfter={onRemoved}
            openedBy={openedBy}
          />
        )}
      </Cell>
    </tr>
  );
}

/**
 * How many Registered vaults a connection reaches, a link to them on its
 * page, and whether it reaches unregistered ones too. compact, under the
 * name, it says what it counts.
 */
function VaultCount({
  orgSlug,
  connection: c,
  compact,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
  compact: boolean;
}) {
  const n = c.uses.vaults.length;
  const unregistered = c.uses.unregisteredVaults || c.uses.unregisteredBindingCount > 0;
  if (n === 0 && unregistered) {
    return (
      <span className={cx("block", compact ? "text-xs" : "text-[13px]")}>
        Unregistered vaults only
      </span>
    );
  }
  return (
    <span className={cx("block", compact && "text-xs")}>
      {n === 0 ? (
        <span className={cx(compact && "text-fg-3")}>{compact ? "No vaults" : "0"}</span>
      ) : (
        <Link
          to="/o/$orgSlug/key-vaults/connections/$connectionId"
          params={{ orgSlug, connectionId: c.id }}
          search={{ tab: "vaults" }}
          className={dataLinkStyles}
          aria-label={`${plural(n, "vault")} ${n === 1 ? "uses" : "use"} ${c.displayName}`}
        >
          {compact ? plural(n, "vault") : n}
        </Link>
      )}
      {unregistered && <span className="block text-xs text-fg-3">and unregistered vaults</span>}
    </span>
  );
}

const head: Column[] = ["Entra tenant", "Write mode", "Used by"];
const compactHead: Column[] = ["Entra tenant"];

/** The Entra connections, which can reach vaults too, and are managed elsewhere. */
function EntraConnections({
  orgSlug,
  connections,
}: {
  orgSlug: string;
  /** Undefined while they load. */
  connections: EntraVaultConnection[] | undefined;
}) {
  // Under 640px, as on a phone, each is a block: its name, its Pill, then
  // a 12px line of what uses it.
  const root = useRef<HTMLElement>(null);
  const width = useWidth(root);
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const columns = compact ? compactHead : head;
  return (
    <section ref={root} aria-labelledby="entra-connections" className="mt-7">
      <h2 id="entra-connections" className="text-heading">
        Entra connections
      </h2>
      <p className="mt-1 mb-2.5 max-w-[72ch] text-sm text-fg-2">
        Each registered Entra tenant’s connection can also reach vaults in that tenant, as it always
        has. Manage them under{" "}
        <Link to="/o/$orgSlug/entra-tenants" params={{ orgSlug }} className={linkStyles}>
          Entra tenants
        </Link>
        .
      </p>
      {connections?.length === 0 ? (
        <p className="text-[13px] text-fg-2">No Entra tenant is registered.</p>
      ) : (
        <Table head={columns} label="Entra connections">
          {connections === undefined ? (
            <SkeletonRows columns={columns.length} />
          ) : (
            connections.map((c) => {
              const writeMode = c.writeMode ? (
                <Pill tone={writeModeTone[c.writeMode]}>{writeModeLabel[c.writeMode]}</Pill>
              ) : (
                <Pill tone="outline">Not checked yet</Pill>
              );
              const usedBy = (
                <UsedBy
                  orgSlug={orgSlug}
                  uses={c.uses}
                  what={`${c.displayName}’s Entra connection`}
                />
              );
              return (
                <tr key={c.entraTenantId}>
                  <Cell className={compact ? "w-full max-w-0" : "min-w-44"}>
                    <Name>
                      <Link
                        to="/o/$orgSlug/entra-tenants/$tenantId"
                        params={{ orgSlug, tenantId: c.entraTenantId }}
                        className={cx("font-medium", dataLinkStyles)}
                      >
                        {c.displayName}
                      </Link>
                    </Name>
                    <span className="block font-mono text-xs text-fg-3 [overflow-wrap:anywhere]">
                      {c.clientId}
                    </span>
                    {compact && (
                      <>
                        <div className="mt-2">{writeMode}</div>
                        <div className="mt-1.5 text-xs text-fg-3 [overflow-wrap:anywhere]">
                          {usedBy}
                        </div>
                      </>
                    )}
                  </Cell>
                  {!compact && (
                    <>
                      <Cell>{writeMode}</Cell>
                      <Cell className="min-w-44">{usedBy}</Cell>
                    </>
                  )}
                </tr>
              );
            })
          )}
        </Table>
      )}
    </section>
  );
}

interface Addition {
  displayName: string;
  tenantId: string;
  clientId: string;
  clientSecret: string;
}

const noAddition: Addition = { displayName: "", tenantId: "", clientId: "", clientSecret: "" };

/** The page's primary action, and the dialog it opens. */
function AddDialog({ orgSlug }: { orgSlug: string }) {
  const reload = useReload(orgSlug);
  const queryClient = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(noAddition);
  const tenants = useQuery({ ...entraTenantsQuery(orgSlug), enabled: open });
  const set = (change: Partial<Addition>) => {
    setDraft((d) => ({ ...d, ...change }));
  };
  const add = useMutation({
    mutationFn: () =>
      createKeyVaultConnection(orgSlug, {
        displayName: draft.displayName.trim(),
        tenantId: draft.tenantId.trim(),
        clientId: draft.clientId.trim(),
        clientSecret: draft.clientSecret,
      }),
    onSuccess: async (c) => {
      // Its app registration is now marked as a connection's.
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
      await reload();
      setOpen(false);
      setDraft(noAddition);
      toast.show({ title: `Added ${c.displayName}.`, tone: "success" });
    },
  });
  const registered = tenants.data?.find(
    (t) => t.tenantId === draft.tenantId.trim().toLowerCase(),
  )?.displayName;
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Each time it opens, it starts empty; closed, it keeps no client secret.
        setDraft(noAddition);
        if (o) add.reset();
        setOpen(o);
      }}
      trigger={
        <Button variant="primary" icon={Plus}>
          Add a Key Vault connection
        </Button>
      }
      title="Add a Key Vault connection"
      description="An app registration that Lookout signs in as to write Key Vault secrets, and nothing else. Give it no Microsoft Graph permissions; it gets its access from a role on each vault."
      form={{
        label: "Add a Key Vault connection",
        onSubmit: () => {
          add.mutate();
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button type="submit" variant="primary" loading={add.isPending} loadingLabel="Adding…">
            Add connection
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <Field label="Display name">
          <Input
            required
            maxLength={100}
            value={draft.displayName}
            onChange={(e) => {
              set({ displayName: e.target.value });
            }}
            placeholder="Vault writer"
          />
        </Field>
        <Field
          label="Tenant ID"
          help={`The Entra tenant the vaults are in.${registered ? ` It’s registered here as ${registered}.` : " It needn’t be registered here."} It can’t be changed later.`}
        >
          <Input
            required
            value={draft.tenantId}
            onChange={(e) => {
              set({ tenantId: e.target.value });
            }}
            placeholder="00000000-0000-0000-0000-000000000000"
            autoComplete="off"
            spellCheck={false}
            className="font-mono"
          />
        </Field>
        <Field label="Client ID" help="It can’t be changed later.">
          <Input
            required
            value={draft.clientId}
            onChange={(e) => {
              set({ clientId: e.target.value });
            }}
            placeholder="The connection’s application (client) ID"
            autoComplete="off"
            spellCheck={false}
            className="font-mono"
          />
        </Field>
        <Field
          label="Client secret"
          help="The secret’s Value, not its Secret ID. Lookout stores it encrypted and never shows it again."
        >
          <Input
            required
            type="password"
            autoComplete="off"
            value={draft.clientSecret}
            onChange={(e) => {
              set({ clientSecret: e.target.value });
            }}
          />
        </Field>
        <RotationNote
          registered={registered}
          unregistered={tenants.isSuccess && tenantIdPattern.test(draft.tenantId.trim())}
        />
        <ErrorAlert error={add.error} />
      </div>
    </Dialog>
  );
}

const tenantIdPattern = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;

/** Who'll rotate the client secret of the connection being added. */
function RotationNote({
  registered,
  unregistered,
}: {
  /** The Entra tenant's display name, if it's registered. */
  registered: string | undefined;
  /** Whether an Entra tenant's been entered that, if it isn't that one, isn't registered. */
  unregistered: boolean;
}) {
  if (registered !== undefined) {
    return (
      <Callout tone="info" title="Lookout can rotate this client secret itself">
        <p>
          It does so through {registered}’s Entra connection, as the tenant is registered, when that
          connection may write to this app registration. Otherwise it emails Organization admins
          before the client secret expires or, if that connection can’t read the app registration,
          every week, as it can’t see when that is.
        </p>
      </Callout>
    );
  }
  if (unregistered) {
    return (
      <Callout tone="info" title="You replace this client secret by hand">
        <p>
          The tenant isn’t registered, so Lookout can’t rotate the client secret, or warn you before
          it expires, as it can’t see when that is. It reminds Organization admins every week. Once
          the tenant is registered, Lookout can rotate it.
        </p>
      </Callout>
    );
  }
  return (
    <Callout tone="info" title="Lookout can rotate this client secret itself">
      <p>
        It does so through the tenant’s Entra connection, if the tenant is registered. For a tenant
        that isn’t registered, you replace it by hand and Lookout can’t warn you before it expires.
      </p>
    </Callout>
  );
}
