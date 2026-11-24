import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Plus, Vault } from "lucide-react";
import { useRef, useState } from "react";

import type { RegisteredVault } from "../../api/client";
import {
  entraTenantsQuery,
  orgQuery,
  registerKeyVault,
  registeredVaultsQuery,
} from "../../api/queries";
import { ConnectionField, SharedWith, SharingFields } from "../../components/KeyVaults";
import {
  Button,
  Cell,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  Loading,
  PageHeader,
  Pill,
  SkeletonRows,
  Table,
  cx,
  dataLinkStyles,
  pageWidth,
  useToast,
  type Column,
} from "../../components/ui";
import { sharingRequest, vaultHost, type SharingDraft } from "../../keyVaults";
import { plural } from "../../labels";
import { AdminsOnly } from "./MembersPage";
import { UnregisteredVaults } from "./UnregisteredVaults";
import { useOrgSlug } from "./useOrgSlug";

const head: Column[] = ["Vault", "Connection", "Shared with", { label: "Bindings", kind: "num" }];

/**
 * The Organization's Registered vaults, for Organization admins: who each is
 * shared with, and which connection Lookout reaches it with. Below them, the
 * unregistered ones in use, and whether more are allowed. Anyone else is
 * told so, and the page asks the API for nothing it would refuse.
 */
export function KeyVaultsPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  const vaults = useQuery({ ...registeredVaultsQuery(orgSlug), enabled: isAdmin });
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

  if (org.data && !isAdmin) return <KeyVaultsAdminsOnly />;
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Key Vaults"
        description="The Key Vaults that Rotation bindings write to. Register a vault once, choose the connection Lookout reaches it with, and share it with the Teams that may bind to it."
        actions={
          isAdmin ? (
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
          ) : undefined
        }
      />
      {!org.data && !org.isError && <Loading />}
      {isAdmin && vaults.isPending && (
        <>
          <p className="sr-only">Loading Key Vaults…</p>
          <Table head={head} label="Registered vaults">
            <SkeletonRows columns={head.length} />
          </Table>
        </>
      )}
      <ErrorAlert error={org.error ?? vaults.error} />
      {vaults.data?.length === 0 && (
        <EmptyState icon={Vault} title="No Registered vaults yet">
          Register one, and choose which Teams may bind their app registrations to it. Nothing
          changes for the Rotation bindings you have.
        </EmptyState>
      )}
      {vaults.data && vaults.data.length > 0 && (
        <VaultTable orgSlug={orgSlug} vaults={vaults.data} />
      )}
      {isAdmin && (
        <>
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
      )}
    </main>
  );
}

/** What the Key Vaults pages show anyone but an Organization admin. */
export function KeyVaultsAdminsOnly() {
  return (
    <AdminsOnly title="Key Vaults">
      <p>
        Only Organization admins can see the Organization’s Registered vaults and how Lookout
        reaches them. To bind an app registration to a vault, ask one of them.
      </p>
    </AdminsOnly>
  );
}

function VaultTable({ orgSlug, vaults }: { orgSlug: string; vaults: RegisteredVault[] }) {
  const bindings = vaults.reduce((n, v) => n + v.bindingCount, 0);
  return (
    <>
      <p role="status" className="mb-2.5 text-[13px] text-fg-2">
        {plural(vaults.length, "Registered vault")} · {plural(bindings, "Rotation binding")}
      </p>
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
              <Link to="/o/$orgSlug/entra-tenants" params={{ orgSlug }} className={dataLinkStyles}>
                {v.connection.displayName}
              </Link>
              <span className="block text-xs text-fg-3">Entra connection</span>
            </Cell>
            <Cell className="min-w-40">
              <SharedWith orgSlug={orgSlug} vault={v} />
            </Cell>
            <Cell num className="whitespace-nowrap">
              <BindingCount orgSlug={orgSlug} vault={v} />
            </Cell>
          </tr>
        ))}
      </Table>
    </>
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
  entraTenantId: string;
  sharing: SharingDraft;
}

const noRegistration: Registration = {
  name: "",
  vaultUri: "",
  entraTenantId: "",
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
  const tenants = useQuery({ ...entraTenantsQuery(orgSlug), enabled: open });
  const set = (change: Partial<Registration>) => {
    setDraft((d) => ({ ...d, ...change }));
  };
  const register = useMutation({
    mutationFn: () =>
      registerKeyVault(orgSlug, {
        name: draft.name.trim(),
        vaultUri: draft.vaultUri.trim(),
        entraTenantId: draft.entraTenantId,
        sharing: sharingRequest(draft.sharing),
      }),
    onSuccess: async (v) => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
      onOpenChange(false);
      toast.show({ title: `Registered ${v.name}`, tone: "success" });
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
            disabled={tenants.data?.length === 0}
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
          tenants={tenants.data}
          value={draft.entraTenantId}
          onChange={(entraTenantId) => {
            set({ entraTenantId });
          }}
        />
        <SharingFields
          orgSlug={orgSlug}
          value={draft.sharing}
          onChange={(sharing) => {
            set({ sharing });
          }}
        />
        <ErrorAlert error={register.error ?? tenants.error} />
      </div>
    </Dialog>
  );
}
