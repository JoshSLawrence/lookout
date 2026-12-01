import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useId, useState, type RefObject } from "react";

import { ApiError, type KeyVaultSettings, type UnregisteredVault } from "../../api/client";
import {
  keyVaultConnectionsQuery,
  keyVaultSettingsQuery,
  unregisteredVaultsQuery,
  updateKeyVaultSettings,
} from "../../api/queries";
import {
  ConnectionLink,
  ConnectionOptions,
  LinkedNames,
  TeamLink,
} from "../../components/KeyVaults";
import {
  Button,
  Callout,
  Card,
  Cell,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  ListFoot,
  ListStatus,
  Pill,
  Radio,
  Select,
  Skeleton,
  SkeletonRows,
  Table,
  buttonStyles,
  dataLinkStyles,
  useToast,
  type Column,
} from "../../components/ui";
import {
  connectionInWords,
  connectionKey,
  connectionOption,
  connectionOptions,
  connectionRef,
  vaultHost,
  withKept,
  type ConnectionOption,
} from "../../keyVaults";
import { counted, plural } from "../../labels";
import { usePagedList } from "../../usePagedList";

/**
 * The Key Vaults page's unregistered vaults, for Organization admins:
 * whether new Rotation bindings may use one and what Lookout then reaches it
 * with, and those in use.
 */
export function UnregisteredVaults({
  orgSlug,
  heading,
  onRegister,
}: {
  orgSlug: string;
  /** Its heading, which can have focus. */
  heading: RefObject<HTMLHeadingElement | null>;
  /** Registers the vault at a URI, asked for from a button. */
  onRegister: (vaultUri: string, from: HTMLElement) => void;
}) {
  const settings = useQuery(keyVaultSettingsQuery(orgSlug));
  const id = useId();
  return (
    <section aria-labelledby={id} className="mt-7">
      <div className="mb-2.5">
        <h2 ref={heading} id={id} tabIndex={-1} className="scroll-mt-16 text-heading">
          Unregistered vaults
        </h2>
        <p className="mt-1 max-w-[72ch] text-sm text-fg-2">
          Vaults that Rotation bindings write to by URI.
        </p>
      </div>
      <div className="flex flex-col gap-3">
        <ErrorAlert error={settings.error} />
        {settings.isPending && <Skeleton className="h-28" />}
        {settings.data && <SettingsCard orgSlug={orgSlug} settings={settings.data} />}
        <VaultsInUse orgSlug={orgSlug} onRegister={onRegister} />
      </div>
    </section>
  );
}

/** The connection the setting names, in a sentence, as a link to it. */
function NamedConnection({
  orgSlug,
  connection: c,
}: {
  orgSlug: string;
  connection: ConnectionOption;
}) {
  return c.kind === "entra" ? (
    <>
      <ConnectionLink orgSlug={orgSlug} connection={c} />
      ’s Entra connection
    </>
  ) : (
    <>
      the Key Vault connection <ConnectionLink orgSlug={orgSlug} connection={c} />
    </>
  );
}

function SettingsCard({ orgSlug, settings: s }: { orgSlug: string; settings: KeyVaultSettings }) {
  const allowed = s.unregisteredVaults === "allowed";
  const c = savedConnection(s);
  return (
    <Card
      region
      title="New bindings to unregistered vaults"
      pills={
        allowed ? (
          <Pill tone="warning" dot>
            Allowed
          </Pill>
        ) : (
          <Pill tone="success" dot>
            Registered vaults only
          </Pill>
        )
      }
      actions={<SettingsDialog orgSlug={orgSlug} settings={s} />}
    >
      <div className="flex max-w-[72ch] flex-col gap-2 text-sm text-fg-2">
        {allowed ? (
          <>
            <p>
              Connection for new bindings:{" "}
              <span className="font-medium text-fg">
                {c ? (
                  <NamedConnection orgSlug={orgSlug} connection={c} />
                ) : (
                  "the app registration’s own Entra tenant’s Entra connection"
                )}
              </span>
              .
            </p>
            <p>
              Any Team owner can bind to any unregistered vault that connection can write to. Choose
              Registered vaults only to stop that. Changing either leaves existing bindings as they
              are.
            </p>
          </>
        ) : (
          <>
            <p>
              A new Rotation binding, or one that moves, needs a Registered vault shared with its
              Team. Those on unregistered vaults keep rotating, as they are.
            </p>
            {c && (
              <p>
                If you allow them again, the connection is{" "}
                <span className="font-medium text-fg">
                  <NamedConnection orgSlug={orgSlug} connection={c} />
                </span>
                .
              </p>
            )}
          </>
        )}
      </div>
    </Card>
  );
}

const head: Column[] = [
  "Vault URI",
  "Teams",
  { label: "Bindings", kind: "num" },
  { label: "Actions", kind: "actions" },
];

/**
 * The unregistered vaults that Rotation bindings write to: a paged list,
 * the most used first (lists-at-scale.md slice 9).
 */
function VaultsInUse({
  orgSlug,
  onRegister,
}: {
  orgSlug: string;
  onRegister: (vaultUri: string, from: HTMLElement) => void;
}) {
  const paged = usePagedList(
    "unregistered-vaults",
    (rows) => unregisteredVaultsQuery(orgSlug, rows),
    {
      items: (p) => p.vaults,
      total: (p) => p.total,
      describe: (added, shown, total) =>
        `${counted(added, "more unregistered vault")} shown. Showing ${shown.toLocaleString()} of ${(total ?? shown).toLocaleString()}.`,
      noun: { one: "unregistered vault", many: "unregistered vaults" },
      id: (v) => v.vaultUri,
    },
  );
  const list = paged.query;
  const vaults = paged.items;
  const total = paged.foot.total;
  const bindingsTotal = list.isPlaceholderData ? undefined : list.data?.pages[0]?.bindingsTotal;
  return (
    <div>
      <ListStatus
        count={total}
        noun="unregistered vault"
        qualifiers={[
          total !== undefined &&
            total > 0 &&
            bindingsTotal !== undefined &&
            counted(bindingsTotal, "Rotation binding"),
        ]}
        loaded={paged.status}
      />
      <ErrorAlert error={list.error} />
      {vaults === undefined
        ? !list.isError && (
            <Table head={head} label="Unregistered vaults">
              <SkeletonRows columns={head.length} />
            </Table>
          )
        : vaults.length === 0 && (
            <p className="text-[13px] text-fg-2">
              No Rotation binding writes to an unregistered vault.
            </p>
          )}
      {vaults !== undefined && vaults.length > 0 && (
        <>
          <Table head={head} label="Unregistered vaults">
            {vaults.map((v) => (
              <tr key={v.vaultUri}>
                <Cell className="min-w-56">
                  <span className="block font-mono text-xs [overflow-wrap:anywhere]">
                    {vaultHost(v.vaultUri)}
                  </span>
                  <Reached orgSlug={orgSlug} vault={v} />
                </Cell>
                <Cell className="min-w-40">
                  <LinkedNames
                    items={v.teams}
                    moreLabel={`More Teams with Rotation bindings on ${vaultHost(v.vaultUri)}`}
                    link={(t) => <TeamLink orgSlug={orgSlug} team={t} />}
                  />
                </Cell>
                <Cell num>{v.bindings}</Cell>
                <Cell actions>
                  {v.registeredVault ? (
                    <Link
                      to="/o/$orgSlug/key-vaults/$vaultId"
                      params={{ orgSlug, vaultId: v.registeredVault.id }}
                      hash="bindings"
                      className={buttonStyles("secondary", "sm")}
                      aria-label={`Review the Rotation bindings on ${vaultHost(v.vaultUri)}`}
                    >
                      Review
                    </Link>
                  ) : (
                    <Button
                      size="sm"
                      aria-haspopup="dialog"
                      aria-label={`Register ${vaultHost(v.vaultUri)}`}
                      onClick={(e) => {
                        onRegister(v.vaultUri, e.currentTarget);
                      }}
                    >
                      Register
                    </Button>
                  )}
                </Cell>
              </tr>
            ))}
          </Table>
          <ListFoot foot={paged.foot} />
        </>
      )}
    </div>
  );
}

/** What an unregistered vault is reached with, and the Registered vault at its URI. */
function Reached({ orgSlug, vault: v }: { orgSlug: string; vault: UnregisteredVault }) {
  return (
    <>
      <span className="block text-xs text-fg-3">
        Reached with{" "}
        <LinkedNames
          items={v.connections.map(connectionOption)}
          moreLabel={`More connections that reach ${vaultHost(v.vaultUri)}`}
          link={(c) => <ConnectionLink orgSlug={orgSlug} connection={c} />}
        />
      </span>
      {v.registeredVault && (
        <span className="block text-xs text-fg-3">
          Registered as{" "}
          <Link
            to="/o/$orgSlug/key-vaults/$vaultId"
            params={{ orgSlug, vaultId: v.registeredVault.id }}
            className={dataLinkStyles}
          >
            {v.registeredVault.name}
          </Link>
        </span>
      )}
    </>
  );
}

/** The setting as its dialog edits it. */
interface Draft {
  allowed: boolean;
  /** The connection it names, or null for each app registration's own Entra tenant's. */
  connection: ConnectionOption | null;
}

function savedConnection(s: KeyVaultSettings): ConnectionOption | null {
  const c = s.unregisteredVaultConnection;
  return c && connectionOption(c);
}

function draftOf(s: KeyVaultSettings): Draft {
  return {
    allowed: s.unregisteredVaults === "allowed",
    connection: savedConnection(s),
  };
}

function SettingsDialog({ orgSlug, settings }: { orgSlug: string; settings: KeyVaultSettings }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  // The setting as it was when the dialog opened: what the draft started
  // from, and the version a save is made from, however it changes meanwhile.
  const [base, setBase] = useState(settings);
  const [draft, setDraft] = useState(() => draftOf(settings));
  const connections = useQuery({ ...keyVaultConnectionsQuery(orgSlug), enabled: open });
  const reload = () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
  const save = useMutation({
    mutationFn: () =>
      updateKeyVaultSettings(orgSlug, {
        unregisteredVaults: draft.allowed ? "allowed" : "registered_only",
        unregisteredVaultConnection: draft.connection && connectionRef(draft.connection),
        version: base.version,
      }),
    onSuccess: async () => {
      await reload();
      setOpen(false);
      toast.show({ title: "Saved the setting for unregistered vaults.", tone: "success" });
    },
    onError: async (error) => {
      // The dialog stays as it is, saying why; reopened, it starts from the
      // setting as it is now.
      if (error instanceof ApiError && error.code === "settings_changed") await reload();
    },
  });
  const n = base.unregisteredBindingCount;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Each time it opens, it starts from what's saved.
        if (o) {
          setBase(settings);
          setDraft(draftOf(settings));
          save.reset();
        }
        setOpen(o);
      }}
      trigger={
        <Button size="sm" aria-label="Change the setting for unregistered vaults">
          Change
        </Button>
      }
      title="Unregistered vaults"
      description="Whether a Team owner may enter a vault URI instead of picking a Registered vault."
      form={{
        label: "Unregistered vaults",
        onSubmit: () => {
          save.mutate();
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button type="submit" variant="primary" loading={save.isPending} loadingLabel="Saving…">
            Save
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <SettingRadios
          allowed={draft.allowed}
          onChange={(allowed) => {
            setDraft((d) => ({ ...d, allowed }));
          }}
        />
        {/* It's kept while it has no effect, when it can still be let go, as a
            connection it names can't be removed. */}
        {(draft.allowed || base.unregisteredVaultConnection) && (
          <ConnectionSelect
            options={connections.data && connectionOptions(connections.data)}
            base={base}
            draft={draft}
            onChange={(connection) => {
              setDraft((d) => ({ ...d, connection }));
            }}
          />
        )}
        {draft.allowed && <Warning connection={draft.connection} />}
        {!draft.allowed &&
          base.unregisteredVaults === "allowed" &&
          base.teamDefaultVaultUris.length > 0 && (
            <Callout
              tone="warning"
              title={`Allowing only Registered vaults clears the default Key Vault of ${plural(base.teamDefaultVaultUris.length, "Team")}.`}
            >
              <p>
                {base.teamDefaultVaultUris
                  .map((t) => `${t.team} (${vaultHost(t.vaultUri)}${t.locked ? ", Locked" : ""})`)
                  .join(", ")}
                . Each Team’s Activity records it.
              </p>
            </Callout>
          )}
        {n > 0 && (
          <Callout
            tone="info"
            title={`Nothing changes for the ${plural(n, "Rotation binding")} on unregistered vaults.`}
          >
            <p>
              {n === 1 ? "It keeps rotating, with" : "Each keeps rotating, with"} the connection it
              has, until someone changes its vault or Key Vault secret name.
            </p>
          </Callout>
        )}
        <ErrorAlert error={save.error ?? connections.error} />
      </div>
    </Dialog>
  );
}

function SettingRadios({
  allowed,
  onChange,
}: {
  allowed: boolean;
  onChange: (allowed: boolean) => void;
}) {
  const group = useId();
  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-2 text-xs font-medium text-fg-2">New Rotation bindings may use</legend>
      <Radio
        name={group}
        label="Registered vaults only"
        help="New Organizations start here. Rotation bindings that exist keep rotating."
        checked={!allowed}
        onChange={() => {
          onChange(false);
        }}
      />
      <Radio
        name={group}
        label="Registered vaults, or any vault URI"
        help="Organizations from before this setting start here."
        checked={allowed}
        onChange={() => {
          onChange(true);
        }}
      />
    </fieldset>
  );
}

function ConnectionSelect({
  options,
  base,
  draft,
  onChange,
}: {
  /** Undefined while they load. */
  options: ConnectionOption[] | undefined;
  base: KeyVaultSettings;
  draft: Draft;
  onChange: (connection: ConnectionOption | null) => void;
}) {
  // With the one saved and the one chosen, even if it has gone.
  const list = withKept(options, savedConnection(base), draft.connection);
  const asToday = base.unregisteredVaults === "allowed" && !base.unregisteredVaultConnection;
  return (
    <Field
      label="Connection for unregistered vaults"
      help={
        draft.allowed
          ? "What Lookout reaches them with, from the next Rotation binding created or moved."
          : "It has no effect while only Registered vaults are allowed."
      }
    >
      <Select
        value={draft.connection ? connectionKey(draft.connection) : ""}
        onChange={(e) => {
          onChange(list.find((c) => connectionKey(c) === e.target.value) ?? null);
        }}
      >
        <option value="">
          The app registration’s own Entra tenant’s{asToday && " (as today)"}
        </option>
        <ConnectionOptions options={list} />
      </Select>
    </Field>
  );
}

/** What allowing unregistered vaults lets Team owners do. */
function Warning({ connection }: { connection: ConnectionOption | null }) {
  const reach = connection
    ? connectionInWords(connection)
    : "the Entra connection of their app registration’s own Entra tenant";
  return (
    <Callout
      tone="warning"
      role="status"
      title={`Any Team owner can then write to any vault ${reach} can write to`}
    >
      <p>
        {connection === null
          ? "Except"
          : "Whichever Entra tenant their app registration is in, except"}{" "}
        for Registered vaults that aren’t shared with their Team.
      </p>
    </Callout>
  );
}
