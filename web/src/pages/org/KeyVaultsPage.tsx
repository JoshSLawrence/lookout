import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { KeyRound, Plus } from "lucide-react";
import { useRef, useState } from "react";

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
import { HealthSummary } from "../../components/VaultHealth";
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
  Pill,
  SkeletonRows,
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
import { UnregisteredVaults } from "./UnregisteredVaults";
import { useOrgSlug } from "./useOrgSlug";

const head: Column[] = [
  "Vault",
  "Connection",
  "Shared with",
  "Health",
  { label: "Bindings", kind: "num" },
];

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
  // Where focus goes when it closes: what opened it, or, if registering the
  // vault replaced that, the list it was in.
  const opener = useRef<HTMLElement | null>(null);
  const unregistered = useRef<HTMLHeadingElement>(null);
  const register = (vaultUri: string, from: HTMLElement) => {
    opener.current = from;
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
      {vaults.isPending && (
        <>
          <p className="sr-only">Loading Key Vaults…</p>
          <Table head={head} label="Registered vaults">
            <SkeletonRows columns={head.length} />
          </Table>
        </>
      )}
      <ErrorAlert error={vaults.error} />
      {vaults.data?.length === 0 && (
        <EmptyState icon={KeyRound} title="No Registered vaults yet">
          Register one, and choose which Teams may bind their app registrations to it. Nothing
          changes for the Rotation bindings you have.
        </EmptyState>
      )}
      {vaults.data && vaults.data.length > 0 && (
        <VaultTable orgSlug={orgSlug} vaults={vaults.data} />
      )}
      <UnregisteredVaults orgSlug={orgSlug} heading={unregistered} onRegister={register} />
      <RegisterDialog
        key={dialog.key}
        orgSlug={orgSlug}
        open={dialog.open}
        onOpenChange={(open) => {
          setDialog((d) => ({ ...d, open }));
        }}
        startUri={dialog.startUri}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          (opener.current?.isConnected ? opener.current : unregistered.current)?.focus();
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

function VaultTable({ orgSlug, vaults }: { orgSlug: string; vaults: RegisteredVault[] }) {
  return (
    <Table head={head} label="Registered vaults">
      {vaults.map((v) => (
        <tr key={v.id}>
          <Cell className="min-w-56">
            <Link
              to="/o/$orgSlug/key-vaults/$vaultId"
              params={{ orgSlug, vaultId: v.id }}
              className={cx("font-medium", dataLinkStyles)}
            >
              {v.name}
            </Link>
            <span className="block font-mono text-xs text-fg-3">{vaultHost(v.vaultUri)}</span>
          </Cell>
          <Cell className="min-w-40">
            <ConnectionLink orgSlug={orgSlug} connection={connectionOption(v.connection)} />
            <span className="block text-xs text-fg-3">
              {connectionKindLabel[v.connection.kind]}
            </span>
          </Cell>
          <Cell className="min-w-40">
            <SharedWith orgSlug={orgSlug} vault={v} />
          </Cell>
          <Cell className="whitespace-nowrap">
            <HealthSummary of={v} />
          </Cell>
          <Cell num className="whitespace-nowrap">
            <BindingCount orgSlug={orgSlug} vault={v} />
          </Cell>
        </tr>
      ))}
    </Table>
  );
}

/**
 * How many Rotation bindings are on a vault, a link to them, with those
 * failing, and those that still reach it as an unregistered vault.
 */
function BindingCount({ orgSlug, vault: v }: { orgSlug: string; vault: RegisteredVault }) {
  return (
    <>
      {v.bindingCount === 0 ? (
        "0"
      ) : (
        <Link
          to="/o/$orgSlug/key-vaults/$vaultId"
          params={{ orgSlug, vaultId: v.id }}
          hash="bindings"
          className={dataLinkStyles}
          aria-label={`${plural(v.bindingCount, "Rotation binding")} on ${v.name}`}
        >
          {v.bindingCount}
        </Link>
      )}
      {v.failingBindingCount > 0 && (
        <Pill tone="danger" dot className="ml-2">
          {v.failingBindingCount} failing
        </Pill>
      )}
      {v.unregisteredBindingCount > 0 && (
        <span className="block text-xs text-fg-3">
          {v.unregisteredBindingCount} more as an unregistered vault
        </span>
      )}
    </>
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
  onCloseAutoFocus,
}: {
  orgSlug: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  startUri: string;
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
