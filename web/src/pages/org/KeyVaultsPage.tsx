import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { KeyRound, Plus } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";

import type { RegisteredVault } from "../../api/client";
import {
  keyVaultConnectionsQuery,
  keyVaultSettingsQuery,
  registerKeyVault,
  registeredVaultsQuery,
} from "../../api/queries";
import {
  ConnectionField,
  ConnectionLink,
  SharedWith,
  SharingFields,
} from "../../components/KeyVaults";
import { PageAction } from "../../components/TabbedPage";
import { HealthPill, HealthSummary } from "../../components/VaultHealth";
import {
  Button,
  Callout,
  Cell,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  ListStatus,
  Name,
  Pill,
  ListBody,
  Table,
  cx,
  dataLinkStyles,
  useToast,
  type Column,
} from "../../components/ui";
import {
  connectionKindLabel,
  connectionOption,
  connectionOptions,
  connectionRef,
  sharingRequest,
  vaultHost,
  type ConnectionOption,
  type SharingDraft,
} from "../../keyVaults";
import { counted, plural, registersTeamDefaultVault } from "../../labels";
import { useWidth } from "../../useWidth";
import { UnregisteredVaults } from "./UnregisteredVaults";
import { useOrgSlug } from "./useOrgSlug";

const head: Column[] = [
  "Vault",
  "Connection",
  "Shared with",
  "Health",
  { label: "Bindings", kind: "num" },
];

/** Below this width, each vault is a block: its name, its Pills, then a line of the rest. */
const COMPACT_WIDTH = 640;
const compactHead: Column[] = ["Vault"];

/**
 * The Key Vaults page's Vaults tab, for Organization admins: the Registered
 * vaults, who each is shared with and which connection Lookout reaches it
 * with. Below them, the unregistered ones in use, and whether more are
 * allowed. KeyVaultsLayout shows it to nobody else.
 */
export function KeyVaultsPage() {
  const orgSlug = useOrgSlug();
  const vaults = useQuery(registeredVaultsQuery(orgSlug));
  // The Register dialog: whether it's open, the unregistered vault's URI it
  // starts with, if any, and a key, so it starts afresh each time it opens.
  const [dialog, setDialog] = useState({ open: false, startUri: "", key: 0 });
  // Where focus goes when it closes: what opened it, or, once it registered
  // an unregistered vault from its row, the list that row was in, as Review
  // takes Register's place there whenever the row is drawn again.
  const opener = useRef<HTMLElement | null>(null);
  const registered = useRef(false);
  const unregistered = useRef<HTMLHeadingElement>(null);
  // The table's width: under 640px, as on a phone, each vault is a block.
  // Unmeasured, such as before the first layout, assume room for all.
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const columns = compact ? compactHead : head;
  const register = (vaultUri: string, from: HTMLElement) => {
    opener.current = from;
    registered.current = false;
    setDialog((d) => ({ open: true, startUri: vaultUri, key: d.key + 1 }));
  };

  return (
    <>
      <PageAction>
        <Button
          variant="primary"
          icon={Plus}
          aria-haspopup="dialog"
          onClick={(e) => {
            register("", e.currentTarget);
          }}
        >
          Register a vault
        </Button>
      </PageAction>
      <VaultsStatus vaults={vaults.data} />
      <div ref={root}>
        <ErrorAlert error={vaults.error} />
        <ListBody
          rows={vaults.data}
          failed={vaults.isError}
          head={columns}
          label="Registered vaults"
          loading="Loading Key Vaults…"
          empty={
            <EmptyState icon={KeyRound} title="No Registered vaults yet">
              Register one, and choose which Teams may bind their app registrations to it. Nothing
              changes for the Rotation bindings you have.
            </EmptyState>
          }
        >
          {(data) => <VaultTable orgSlug={orgSlug} vaults={data} compact={compact} />}
        </ListBody>
      </div>
      <UnregisteredVaults orgSlug={orgSlug} heading={unregistered} onRegister={register} />
      <RegisterDialog
        key={dialog.key}
        orgSlug={orgSlug}
        open={dialog.open}
        onOpenChange={(open) => {
          setDialog((d) => ({ ...d, open }));
        }}
        startUri={dialog.startUri}
        onRegistered={() => {
          registered.current = true;
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          const fromRow = registered.current && dialog.startUri !== "";
          (fromRow || !opener.current?.isConnected
            ? unregistered.current
            : opener.current
          )?.focus();
        }}
      />
    </>
  );
}

/** How many Registered vaults there are, once they've loaded. */
function VaultsStatus({ vaults }: { vaults: RegisteredVault[] | undefined }) {
  const bindings = vaults?.reduce((n, v) => n + v.bindingCount, 0) ?? 0;
  const failing = vaults?.filter((v) => v.health === "failing").length ?? 0;
  return (
    <ListStatus
      count={vaults?.length}
      noun="Registered vault"
      qualifiers={[
        vaults !== undefined && vaults.length > 0 && counted(bindings, "Rotation binding"),
        failing > 0 && `${failing.toLocaleString()} failing`,
      ]}
    />
  );
}

function VaultTable({
  orgSlug,
  vaults,
  compact,
}: {
  orgSlug: string;
  vaults: RegisteredVault[];
  compact: boolean;
}) {
  return (
    <Table head={compact ? compactHead : head} label="Registered vaults">
      {vaults.map((v) =>
        compact ? (
          <VaultBlock key={v.id} orgSlug={orgSlug} vault={v} />
        ) : (
          <tr key={v.id}>
            <Cell className="min-w-56">
              <VaultName orgSlug={orgSlug} vault={v} />
            </Cell>
            <Cell className="min-w-40">
              <Name>
                <ConnectionLink orgSlug={orgSlug} connection={connectionOption(v.connection)} />
              </Name>
              <span className="block text-xs text-fg-3">
                {connectionKindLabel[v.connection.kind]}
              </span>
            </Cell>
            <Cell className="min-w-48">
              <SharedWith orgSlug={orgSlug} vault={v} />
            </Cell>
            <Cell className="whitespace-nowrap">
              <HealthSummary of={v} />
            </Cell>
            <Cell num className="whitespace-nowrap">
              <BindingCount orgSlug={orgSlug} vault={v} />
            </Cell>
          </tr>
        ),
      )}
    </Table>
  );
}

/** A vault's name, a link to its page, over its host. */
function VaultName({ orgSlug, vault: v }: { orgSlug: string; vault: RegisteredVault }) {
  return (
    <>
      <Name>
        <Link
          to="/o/$orgSlug/key-vaults/$vaultId"
          params={{ orgSlug, vaultId: v.id }}
          className={cx("font-medium", dataLinkStyles)}
        >
          {v.name}
        </Link>
      </Name>
      <span className="block font-mono text-xs text-fg-3 [overflow-wrap:anywhere]">
        {vaultHost(v.vaultUri)}
      </span>
    </>
  );
}

/**
 * A vault's row as a block, where the table is narrower than 640px: its name
 * over its host, then its health and failing Pills, then its connection on a
 * 12px line of its own, cut to one line, and one 12px line of who it's
 * shared with and its Rotation bindings (direction.md §3, Tables). The
 * connection's kind is for a screen reader only, to keep the block short.
 */
function VaultBlock({ orgSlug, vault: v }: { orgSlug: string; vault: RegisteredVault }) {
  return (
    <tr>
      <Cell className="w-full max-w-0">
        <VaultName orgSlug={orgSlug} vault={v} />
        <div className="mt-2 flex flex-wrap items-center gap-1">
          <HealthPill health={v.health} />
          <FailingPill vault={v} />
        </div>
        <div className="mt-1.5 text-xs text-fg-3">
          <Name lines={1}>
            <ConnectionLink orgSlug={orgSlug} connection={connectionOption(v.connection)} />
          </Name>
          {/* After the Name's box, not in its cut line, so it starts at the cell's edge. */}
          <span className="sr-only">{connectionKindLabel[v.connection.kind]}</span>
        </div>
        <p className="text-xs text-fg-3">
          <SharedWith orgSlug={orgSlug} vault={v} compact />
          {" · "}
          <BindingsLink orgSlug={orgSlug} vault={v}>
            {v.bindingCount === 0
              ? "No Rotation bindings"
              : plural(v.bindingCount, "Rotation binding")}
          </BindingsLink>
        </p>
        <UnregisteredBindings vault={v} />
      </Cell>
    </tr>
  );
}

/**
 * How many Rotation bindings are on a vault, a link to them, after those
 * failing, so every row's count ends at the same edge; and under it those
 * that still reach it as an unregistered vault.
 */
function BindingCount({ orgSlug, vault: v }: { orgSlug: string; vault: RegisteredVault }) {
  return (
    <>
      <FailingPill vault={v} className="mr-2" />
      <BindingsLink orgSlug={orgSlug} vault={v}>
        {v.bindingCount}
      </BindingsLink>
      <UnregisteredBindings vault={v} />
    </>
  );
}

/**
 * How many of the Rotation bindings at a vault's URI are failing, if any
 * are. It counts those that reach it as an unregistered vault too (#491), so
 * while there are any it says of how many in all, "8 of 51 failing", as the
 * count beside it is of those on the vault alone.
 */
function FailingPill({ vault: v, className }: { vault: RegisteredVault; className?: string }) {
  if (v.failingBindingCount === 0) return null;
  const all = v.bindingCount + v.unregisteredBindingCount;
  return (
    <Pill tone="danger" dot className={className}>
      {v.unregisteredBindingCount > 0
        ? `${v.failingBindingCount.toLocaleString()} of ${all.toLocaleString()} failing`
        : `${v.failingBindingCount.toLocaleString()} failing`}
    </Pill>
  );
}

/** A link to a vault's Rotation bindings, on its page, or plain text when it has none. */
function BindingsLink({
  orgSlug,
  vault: v,
  children,
}: {
  orgSlug: string;
  vault: RegisteredVault;
  children: ReactNode;
}) {
  if (v.bindingCount === 0) return children;
  return (
    <Link
      to="/o/$orgSlug/key-vaults/$vaultId"
      params={{ orgSlug, vaultId: v.id }}
      hash="bindings"
      className={dataLinkStyles}
      aria-label={`${plural(v.bindingCount, "Rotation binding")} on ${v.name}`}
    >
      {children}
    </Link>
  );
}

/**
 * How many Rotation bindings still reach a vault as an unregistered vault, if
 * any do. It wraps, so it doesn't make its numeric column, whose count and
 * Pill don't, wider than they are.
 */
function UnregisteredBindings({ vault: v }: { vault: RegisteredVault }) {
  if (v.unregisteredBindingCount === 0) return null;
  return (
    <span className="block text-xs whitespace-normal text-fg-3">
      {v.unregisteredBindingCount} more as an unregistered vault
    </span>
  );
}

interface Registration {
  name: string;
  vaultUri: string;
  connection: ConnectionOption | null;
  sharing: SharingDraft;
}

const noRegistration: Registration = {
  name: "",
  vaultUri: "",
  connection: null,
  sharing: { allTeams: false, teams: [] },
};

/** Registers a vault: any, or the unregistered one at startUri. */
function RegisterDialog({
  orgSlug,
  open,
  onOpenChange,
  startUri,
  onRegistered,
  onCloseAutoFocus,
}: {
  orgSlug: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  startUri: string;
  /** Hears it registered, before it closes. */
  onRegistered: () => void;
  onCloseAutoFocus: (event: Event) => void;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [draft, setDraft] = useState({ ...noRegistration, vaultUri: startUri });
  const connections = useQuery({ ...keyVaultConnectionsQuery(orgSlug), enabled: open });
  const options = connections.data && connectionOptions(connections.data);
  // The Teams whose default Key Vault is the vault URI typed: registering it
  // makes it their Registered vault where it's shared with them, and
  // clears it where it isn't.
  const settings = useQuery({ ...keyVaultSettingsQuery(orgSlug), enabled: open });
  const typed = vaultHost(draft.vaultUri.trim().toLowerCase());
  const atUri = (settings.data?.teamDefaultVaultUris ?? []).filter(
    (t) => typed !== "" && vaultHost(t.vaultUri) === typed,
  );
  const shared = (teamId: string) =>
    draft.sharing.allTeams || draft.sharing.teams.some((t) => t.id === teamId);
  const changes = registersTeamDefaultVault(
    atUri.filter((t) => shared(t.teamId)),
    atUri.filter((t) => !shared(t.teamId)),
  );
  const set = (change: Partial<Registration>) => {
    setDraft((d) => ({ ...d, ...change }));
  };
  const register = useMutation({
    mutationFn: () => {
      if (!draft.connection) throw new Error("Choose a connection before registering the vault.");
      return registerKeyVault(orgSlug, {
        name: draft.name.trim(),
        vaultUri: draft.vaultUri.trim(),
        connection: connectionRef(draft.connection),
        sharing: sharingRequest(draft.sharing),
      });
    },
    onSuccess: async (v) => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
      onRegistered();
      onOpenChange(false);
      toast.show({ title: `Registered ${v.name}.`, tone: "success" });
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      onCloseAutoFocus={onCloseAutoFocus}
      title="Register a vault"
      description="Lookout checks it can reach the vault with the connection before it saves. Nothing is written."
      form={{
        label: "Register a vault",
        onSubmit: () => {
          register.mutate();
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
            disabled={options?.length === 0}
            loading={register.isPending}
            loadingLabel="Testing…"
          >
            Test and register
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <Field label="Name" help="What Team owners see when they pick a vault.">
          <Input
            required
            maxLength={100}
            value={draft.name}
            onChange={(e) => {
              set({ name: e.target.value });
            }}
            placeholder="Payments production"
          />
        </Field>
        <Field
          label="Vault URI"
          help="It can’t be changed later. A vault is registered once in an Organization."
        >
          <Input
            required
            maxLength={300}
            value={draft.vaultUri}
            onChange={(e) => {
              set({ vaultUri: e.target.value });
            }}
            placeholder="https://contoso-prod.vault.azure.net/"
            autoComplete="off"
            spellCheck={false}
            className="font-mono"
          />
        </Field>
        <ConnectionField
          orgSlug={orgSlug}
          options={options}
          kept={draft.connection}
          value={draft.connection}
          onChange={(connection) => {
            set({ connection });
          }}
        />
        <SharingFields
          orgSlug={orgSlug}
          value={draft.sharing}
          onChange={(sharing) => {
            set({ sharing });
          }}
        />
        {changes.length > 0 && (
          <Callout tone={atUri.some((t) => !shared(t.teamId)) ? "warning" : "info"}>
            {changes.map((c) => (
              <p key={c}>{c}</p>
            ))}
          </Callout>
        )}
        <ErrorAlert error={register.error ?? connections.error} />
      </div>
    </Dialog>
  );
}
