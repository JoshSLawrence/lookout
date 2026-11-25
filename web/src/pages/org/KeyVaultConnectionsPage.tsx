import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation } from "@tanstack/react-router";
import { KeyRound, Pencil, Plus, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import {
  ApiError,
  type EntraVaultConnection,
  type KeyVaultConnection,
  type VaultConnectionUses,
} from "../../api/client";
import {
  createKeyVaultConnection,
  entraTenantsQuery,
  keyVaultConnectionsQuery,
  removeKeyVaultConnection,
  setKeyVaultConnectionSelfRotation,
  testKeyVaultConnection,
  updateKeyVaultConnection,
} from "../../api/queries";
import { ClientSecretUnreadableAlert } from "../../components/ClientSecretUnreadable";
import { LinkedNames } from "../../components/KeyVaults";
import { SelfRotationBadge, SelfRotationStatus } from "../../components/SelfRotation";
import { PageAction } from "../../components/TabbedPage";
import { ConnectionFailedCheck, HealthPill, LastTested } from "../../components/VaultHealth";
import {
  Button,
  Callout,
  Card,
  Cell,
  DefinitionList,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  Pill,
  Skeleton,
  SkeletonRows,
  Table,
  Time,
  cx,
  dataLinkStyles,
  linkStyles,
  useToast,
  type Column,
} from "../../components/ui";
import { plural, writeModeLabel, writeModeTone } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

/** Loads again whatever a Key Vault connection's change changes. */
function useReload(orgSlug: string) {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
}

/**
 * The Key Vaults page's Connections tab, for Organization admins: the Key
 * Vault connections, and the Entra connections, which can reach vaults too.
 * KeyVaultsLayout shows it to nobody else.
 */
export function KeyVaultConnectionsPage() {
  const orgSlug = useOrgSlug();
  const list = useQuery(keyVaultConnectionsQuery(orgSlug));
  const heading = useRef<HTMLHeadingElement>(null);
  return (
    <>
      <PageAction>
        <AddDialog orgSlug={orgSlug} />
      </PageAction>
      <ErrorAlert error={list.error} />
      {!list.isError && (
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
            {list.isPending && <ConnectionSkeleton />}
            {list.data?.connections.length === 0 && (
              <EmptyState icon={KeyRound} title="No Key Vault connections yet">
                A vault can be reached with an Entra connection. Add a Key Vault connection to reach
                it with an app registration that can do nothing else.
              </EmptyState>
            )}
            {list.data && list.data.connections.length > 0 && (
              <ul className="flex flex-col gap-4">
                {list.data.connections.map((c) => (
                  <li key={c.id}>
                    <ConnectionCard
                      orgSlug={orgSlug}
                      connection={c}
                      onRemoved={() => {
                        heading.current?.focus();
                      }}
                    />
                  </li>
                ))}
              </ul>
            )}
          </section>
          <EntraConnections orgSlug={orgSlug} connections={list.data?.entraConnections} />
        </>
      )}
    </>
  );
}

function ConnectionSkeleton() {
  return (
    <div className="rounded-lg border border-border bg-surface p-[18px] shadow-sm">
      <span className="sr-only">Loading the connections…</span>
      <Skeleton className="h-5 w-1/3" />
      <Skeleton className="mt-4 h-4 w-full max-w-xl" />
      <Skeleton className="mt-2 h-4 w-2/3 max-w-md" />
    </div>
  );
}

function ConnectionCard({
  orgSlug,
  connection: c,
  onRemoved,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
  onRemoved: () => void;
}) {
  const reload = useReload(orgSlug);
  const queryClient = useQueryClient();
  const test = useMutation({
    mutationFn: () => testKeyVaultConnection(orgSlug, c.id),
    onSuccess: reload,
  });
  // Not a failure to fix: calls go on with the previous client secret.
  const propagating = test.data?.problem === "secret_propagating";
  // A link to it, such as a vault's.
  const card = useRef<HTMLDivElement>(null);
  const { hash } = useLocation();
  useEffect(() => {
    if (hash === c.id) card.current?.scrollIntoView({ block: "start" });
  }, [hash, c.id]);
  return (
    <div ref={card} id={c.id} className="scroll-mt-16">
      <Card
        region
        title={c.displayName}
        pills={
          <>
            <Pill tone="info">Key Vault connection</Pill>
            <SelfRotationBadge selfRotation={c.selfRotation} />
            <HealthPill health={c.health} />
          </>
        }
        actions={
          <>
            <Button
              size="sm"
              loading={test.isPending}
              loadingLabel="Testing…"
              onClick={() => {
                test.mutate();
              }}
              aria-label={`Test connection ${c.displayName}`}
            >
              Test connection
            </Button>
            <EditDialog
              orgSlug={orgSlug}
              connection={c}
              onOpen={() => {
                test.reset();
              }}
            />
            <RemoveDialog orgSlug={orgSlug} connection={c} onRemoved={onRemoved} />
          </>
        }
      >
        <DefinitionList
          className="max-[480px]:grid-cols-1 max-[480px]:gap-y-0.5 max-[480px]:[&>dd]:mb-2"
          items={[
            {
              term: "Entra tenant",
              detail: (
                <>
                  {c.entraTenantName === null ? (
                    "Not registered in Lookout"
                  ) : (
                    <Link
                      to="/o/$orgSlug/entra-tenants"
                      params={{ orgSlug }}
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
            {
              term: "Client secret",
              detail: (
                <>
                  Set <Time at={c.clientSecretSetAt} />
                  {c.selfRotation.status === "scheduled" && c.entraTenantName !== null && (
                    <span className="block text-xs text-fg-3">
                      Lookout rotates it through {c.entraTenantName}’s Entra connection.
                    </span>
                  )}
                </>
              ),
            },
            {
              term: "Last tested",
              detail: c.clientSecretUnreadable ? (
                <>
                  {c.lastTest ? <Time at={c.lastTest.testedAt} /> : "Not tested yet"}
                  <span className="block text-xs text-fg-3">
                    Lookout can’t check this connection until its client secret is entered again.
                  </span>
                </>
              ) : (
                <LastTested of={c} what="connection" />
              ),
            },
            {
              term: "Used by",
              detail: <UsedBy orgSlug={orgSlug} uses={c.uses} what={c.displayName} />,
            },
          ]}
        />
        <ClientSecretUnreadableAlert
          unreadable={c.clientSecretUnreadable}
          label={`the Key Vault connection ${c.displayName}`}
          className="mt-4"
        />
        {!test.data && <ConnectionFailedCheck connection={c} />}
        {test.data && (
          <Callout
            tone={test.data.ok ? "success" : propagating ? "warning" : "danger"}
            role={test.data.ok || propagating ? "status" : "alert"}
            className="mt-4"
          >
            <p>
              {test.data.ok || propagating ? "" : "Connection failed. "}
              {test.data.message}
            </p>
          </Callout>
        )}
        <ErrorAlert error={test.error} />
        <div className="mt-4 border-t border-border pt-1">
          <SelfRotationStatus
            selfRotation={c.selfRotation}
            label={`the Key Vault connection ${c.displayName}`}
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
    </div>
  );
}

/** Whether nothing reaches a vault with a connection. */
function unused(u: VaultConnectionUses): boolean {
  return u.vaults.length === 0 && !u.unregisteredVaults && u.unregisteredBindingCount === 0;
}

/** What reaches vaults with a connection, each vault a link. */
function UsedBy({
  orgSlug,
  uses: u,
  what,
}: {
  orgSlug: string;
  uses: VaultConnectionUses;
  /** The connection, for the accessible name of the rest of its vaults. */
  what: string;
}) {
  if (unused(u)) return "No vaults";
  return (
    <>
      {u.vaults.length > 0 && (
        <>
          <LinkedNames
            items={u.vaults}
            moreLabel={`More vaults that use ${what}`}
            link={(v) => (
              <Link
                to="/o/$orgSlug/key-vaults/$vaultId"
                params={{ orgSlug, vaultId: v.id }}
                className={dataLinkStyles}
              >
                {v.name}
              </Link>
            )}
          />{" "}
          · {plural(u.vaultBindingCount, "Rotation binding")}
        </>
      )}
      {u.unregisteredBindingCount > 0 && (
        <span className={cx(u.vaults.length > 0 && "block text-xs text-fg-3")}>
          {plural(u.unregisteredBindingCount, "Rotation binding")} to unregistered vaults
        </span>
      )}
      {u.unregisteredVaults && (
        <span className="block text-xs text-fg-3">Chosen for unregistered vaults</span>
      )}
    </>
  );
}

const head: Column[] = ["Entra tenant", "Write mode", "Used by"];

/** The Entra connections, which can reach vaults too, and are managed elsewhere. */
function EntraConnections({
  orgSlug,
  connections,
}: {
  orgSlug: string;
  /** Undefined while they load. */
  connections: EntraVaultConnection[] | undefined;
}) {
  return (
    <section aria-labelledby="entra-connections" className="mt-7">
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
        <Table head={head} label="Entra connections">
          {connections === undefined ? (
            <SkeletonRows columns={head.length} />
          ) : (
            connections.map((c) => (
              <tr key={c.entraTenantId}>
                <Cell className="min-w-44">
                  <Link
                    to="/o/$orgSlug/entra-tenants"
                    params={{ orgSlug }}
                    className={cx("font-medium", dataLinkStyles)}
                  >
                    {c.displayName}
                  </Link>
                  <span className="block font-mono text-xs text-fg-3 [overflow-wrap:anywhere]">
                    {c.clientId}
                  </span>
                </Cell>
                <Cell>
                  {c.writeMode ? (
                    <Pill tone={writeModeTone[c.writeMode]}>{writeModeLabel[c.writeMode]}</Pill>
                  ) : (
                    <Pill tone="outline">Not checked yet</Pill>
                  )}
                </Cell>
                <Cell className="min-w-44">
                  <UsedBy
                    orgSlug={orgSlug}
                    uses={c.uses}
                    what={`${c.displayName}’s Entra connection`}
                  />
                </Cell>
              </tr>
            ))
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

function EditDialog({
  orgSlug,
  connection,
  onOpen,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
  onOpen: () => void;
}) {
  const reload = useReload(orgSlug);
  const toast = useToast();
  const [open, setOpen] = useState(false);
  // The connection as it was when the dialog opened: what the draft started
  // from and is compared with, and the version a save is made from, however
  // the connection changes meanwhile.
  const [base, setBase] = useState(connection);
  const [draft, setDraft] = useState({ displayName: connection.displayName, clientSecret: "" });
  const newSecret = draft.clientSecret !== "";
  const save = useMutation({
    mutationFn: () =>
      updateKeyVaultConnection(orgSlug, base.id, {
        version: base.version,
        ...(draft.displayName.trim() !== base.displayName
          ? { displayName: draft.displayName.trim() }
          : {}),
        ...(newSecret ? { clientSecret: draft.clientSecret } : {}),
      }),
    onSuccess: async (c) => {
      await reload();
      setOpen(false);
      setDraft((d) => ({ ...d, clientSecret: "" }));
      toast.show({ title: `Saved ${c.displayName}.`, tone: "success" });
    },
    onError: async (error) => {
      // The dialog stays as it is, saying why; reopened, it starts from the
      // connection as it is now.
      if (error instanceof ApiError && error.code === "key_vault_connection_changed") {
        await reload();
      }
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Each time it opens, it starts from what's saved; closed, it keeps no
        // client secret.
        setBase(connection);
        setDraft({ displayName: connection.displayName, clientSecret: "" });
        if (o) {
          save.reset();
          onOpen();
        }
        setOpen(o);
      }}
      trigger={
        <Button
          size="sm"
          variant="ghost"
          icon={Pencil}
          aria-label={`Edit ${connection.displayName}`}
        >
          Edit
        </Button>
      }
      title={`Edit ${base.displayName}`}
      description="Its Entra tenant and client ID can’t change. To use another app registration, add another connection and give the vaults that one."
      form={{
        label: `Edit ${base.displayName}`,
        onSubmit: () => {
          save.mutate();
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            variant="primary"
            loading={save.isPending}
            loadingLabel={newSecret ? "Testing…" : "Saving…"}
          >
            {newSecret ? "Test and save" : "Save"}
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
              setDraft((d) => ({ ...d, displayName: e.target.value }));
            }}
          />
        </Field>
        <Field
          label="New client secret"
          help="A client secret of the same app registration. Its vaults go on as they are, with it."
        >
          <Input
            type="password"
            autoComplete="off"
            value={draft.clientSecret}
            onChange={(e) => {
              setDraft((d) => ({ ...d, clientSecret: e.target.value }));
            }}
            placeholder="Leave blank to keep the current one"
          />
        </Field>
        <ErrorAlert error={save.error} />
      </div>
    </Dialog>
  );
}

function RemoveDialog({
  orgSlug,
  connection: c,
  onRemoved,
}: {
  orgSlug: string;
  connection: KeyVaultConnection;
  /** Takes focus once the connection's card, and the button that opened the dialog, are gone. */
  onRemoved: () => void;
}) {
  const reload = useReload(orgSlug);
  const queryClient = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const removed = useRef(false);
  const remove = useMutation({
    mutationFn: () => removeKeyVaultConnection(orgSlug, c.id, typed.trim()),
    onSuccess: async () => {
      removed.current = true;
      setOpen(false);
      toast.show({ title: `Removed ${c.displayName}.`, tone: "success" });
      // Its app registration is no longer marked as a connection's.
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
      await reload();
    },
    onError: async (error) => {
      // Something came to use it meanwhile: the dialog then says what.
      if (error instanceof ApiError && error.code === "connection_in_use") await reload();
    },
  });
  const inUse = !unused(c.uses);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) {
          setTyped("");
          remove.reset();
        }
        setOpen(o);
      }}
      onCloseAutoFocus={(event) => {
        if (!removed.current) return;
        removed.current = false;
        event.preventDefault();
        onRemoved();
      }}
      trigger={
        <Button size="sm" variant="danger" icon={Trash2} aria-label={`Remove ${c.displayName}`}>
          Remove
        </Button>
      }
      title={inUse ? `${c.displayName} is in use` : `Remove ${c.displayName}?`}
      form={
        inUse
          ? undefined
          : {
              label: `Remove ${c.displayName}`,
              onSubmit: () => {
                if (typed.trim() === c.displayName) remove.mutate();
              },
            }
      }
      footer={
        inUse ? (
          <DialogClose>
            <Button>Close</Button>
          </DialogClose>
        ) : (
          <>
            <DialogClose>
              <Button>Cancel</Button>
            </DialogClose>
            <Button
              type="submit"
              variant="danger-solid"
              disabled={typed.trim() !== c.displayName}
              loading={remove.isPending}
              loadingLabel="Removing…"
            >
              Remove connection
            </Button>
          </>
        )
      }
    >
      {inUse ? (
        <InUse orgSlug={orgSlug} uses={c.uses} />
      ) : (
        <div className="flex flex-col gap-3">
          <Callout tone="warning">
            <p>
              Removing it takes it, and its client secret, from Lookout. Nothing changes in Azure:
              delete the app registration there if nothing else uses it.
            </p>
          </Callout>
          <Field label={`Type ${c.displayName} to confirm`}>
            <Input
              autoComplete="off"
              value={typed}
              onChange={(e) => {
                setTyped(e.target.value);
              }}
            />
          </Field>
          <ErrorAlert error={remove.error} />
        </div>
      )}
    </Dialog>
  );
}

/** What uses a connection, and what to do about each before removing it. */
function InUse({ orgSlug, uses: u }: { orgSlug: string; uses: VaultConnectionUses }) {
  const n = u.unregisteredBindingCount;
  return (
    <div className="flex flex-col gap-2">
      {u.vaults.length > 0 && (
        <p>
          {u.vaults.length === 1 ? "A Registered vault uses it: " : "Registered vaults use it: "}
          <LinkedNames
            all
            items={u.vaults}
            moreLabel="More vaults"
            link={(v) => (
              <Link
                to="/o/$orgSlug/key-vaults/$vaultId"
                params={{ orgSlug, vaultId: v.id }}
                className={linkStyles}
              >
                {v.name}
              </Link>
            )}
          />
          . Give {u.vaults.length === 1 ? "it" : "each"} another connection, or remove it.
        </p>
      )}
      {u.unregisteredVaults && (
        <p>
          The setting for{" "}
          <Link to="/o/$orgSlug/key-vaults" params={{ orgSlug }} className={linkStyles}>
            unregistered vaults
          </Link>{" "}
          names it. Choose another connection for it.
        </p>
      )}
      {n > 0 && (
        <p>
          {plural(n, "Rotation binding")} {n === 1 ? "reaches" : "reach"} an unregistered vault with
          it. Move {n === 1 ? "it" : "each"} to a Registered vault with another connection, or
          release {n === 1 ? "its" : "each one’s"} app registration, which deletes it.
        </p>
      )}
    </div>
  );
}
