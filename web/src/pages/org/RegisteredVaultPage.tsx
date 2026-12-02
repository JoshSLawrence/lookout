import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useNavigate, useParams } from "@tanstack/react-router";
import { KeyRound, Pencil, Trash2 } from "lucide-react";
import { Fragment, useEffect, useRef, useState, type ReactNode, type RefObject } from "react";

import {
  ApiError,
  type RegisteredVault,
  type RegisteredVaultBinding,
  type RegisteredVaultBindingList,
  type RegisteredVaultDetail,
  isNotFound,
  loadFailed,
} from "../../api/client";
import {
  keyVaultConnectionsQuery,
  registeredVaultBindingsQuery,
  registeredVaultQuery,
  removeRegisteredVault,
  testRegisteredVault,
  updateRegisteredVault,
} from "../../api/queries";
import { BindingStateLine, BindingStatePills } from "../../components/BindingState";
import {
  ConnectionField,
  ConnectionLink,
  SharedWith,
  SharingFields,
} from "../../components/KeyVaults";
import { CountButton, ListDialog } from "../../components/ListDialog";
import { HealthPill, LastTested, VaultFailedCheck } from "../../components/VaultHealth";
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
  ListFoot,
  ListStatus,
  Loading,
  Name,
  PageHeader,
  Pill,
  SkeletonRows,
  Table,
  Time,
  cx,
  dataLinkStyles,
  linkStyles,
  pageWidth,
  useToast,
  type Column,
} from "../../components/ui";
import {
  connectionKindLabel,
  connectionOption,
  connectionOptions,
  connectionRef,
  sameConnection,
  sameSharing,
  sharingRequest,
  type ConnectionOption,
  type SharingDraft,
} from "../../keyVaults";
import { clearsTeamDefaultVault, counted, plural } from "../../labels";
import { usePagedList, type PagedList } from "../../usePagedList";
import { useWidth } from "../../useWidth";
import { KeyVaultsAdminsOnly } from "./KeyVaultsLayout";
import { useOrg } from "../../useOrg";
import { useOrgSlug } from "./useOrgSlug";

/**
 * A Registered vault, for Organization admins: what it is, who it's shared
 * with, and every Rotation binding that writes to it, including those that
 * still reach it as an unregistered vault.
 */
export function RegisteredVaultPage() {
  const orgSlug = useOrgSlug();
  const { vaultId } = useParams({ strict: false });
  if (vaultId === undefined) {
    throw new Error("RegisteredVaultPage is only for /o/$orgSlug/key-vaults/$vaultId");
  }
  const isAdmin = useOrg().role === "admin";
  const detail = useQuery({ ...registeredVaultQuery(orgSlug, vaultId), enabled: isAdmin });

  if (!isAdmin) return <KeyVaultsAdminsOnly />;
  if (detail.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading />
      </main>
    );
  }
  // A reload that fails for a moment leaves the page, and any dialog open on
  // it, as it was.
  if (loadFailed(detail) || detail.data === undefined) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader
          title={
            isNotFound(detail.error)
              ? "Registered vault not found"
              : "Couldn’t load the Registered vault"
          }
        />
        <ErrorAlert error={detail.error} />
      </main>
    );
  }
  return <VaultDetail key={vaultId} orgSlug={orgSlug} detail={detail.data} error={detail.error} />;
}

function VaultDetail({
  orgSlug,
  detail,
  error,
}: {
  orgSlug: string;
  detail: RegisteredVaultDetail;
  /** Why the last reload failed, while what last loaded is shown. */
  error: Error | null;
}) {
  const { vault } = detail;
  // Its Rotation bindings, a paged list of their own (lists-at-scale.md
  // slice 9). Every vault's share one rows at a time.
  const paged = usePagedList(
    "vault-bindings",
    (rows) => registeredVaultBindingsQuery(orgSlug, vault.id, rows),
    {
      items: (p) => p.bindings,
      total: (p) => p.total,
      describe: (added, shown, total) =>
        `${counted(added, "more Rotation binding")} shown. Showing ${shown.toLocaleString()} of ${(total ?? shown).toLocaleString()}.`,
      noun: { one: "Rotation binding", many: "Rotation bindings" },
      id: (b) => b.id,
    },
  );
  const queryClient = useQueryClient();
  const reload = () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
  const test = useMutation({
    mutationFn: () => testRegisteredVault(orgSlug, vault.id),
    onSuccess: reload,
  });
  const bindings = useRef<HTMLHeadingElement>(null);
  const showBindings = () => {
    bindings.current?.scrollIntoView({ block: "start" });
    bindings.current?.focus({ preventScroll: true });
  };
  // A link to the bindings, such as a count on the Key Vaults page.
  const { hash } = useLocation();
  useEffect(() => {
    if (hash === "bindings") bindings.current?.scrollIntoView({ block: "start" });
  }, [hash]);

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={vault.name}
        pills={<HealthPill health={vault.health} />}
        description={
          <span className="font-mono text-[0.92em] [overflow-wrap:anywhere]">{vault.vaultUri}</span>
        }
        actions={
          <>
            <Button
              loading={test.isPending}
              loadingLabel="Testing…"
              onClick={() => {
                test.mutate();
              }}
            >
              Test vault
            </Button>
            <EditDialog
              orgSlug={orgSlug}
              detail={detail}
              onOpen={() => {
                test.reset();
              }}
            />
            <RemoveDialog orgSlug={orgSlug} detail={detail} onShowBindings={showBindings} />
          </>
        }
      />
      {/* A reload that keeps failing: what's shown is what last loaded. */}
      {error && (
        <div className="mb-5">
          <ErrorAlert error={error} />
        </div>
      )}
      <div className="flex flex-col gap-3">
        <Card>
          <DefinitionList
            className="max-[480px]:grid-cols-1 max-[480px]:gap-y-0.5 max-[480px]:[&>dd]:mb-2"
            items={[
              { term: "Connection", detail: <Connection orgSlug={orgSlug} vault={vault} /> },
              { term: "Shared with", detail: <Sharing orgSlug={orgSlug} detail={detail} /> },
              { term: "Last tested", detail: <Tested vault={vault} /> },
            ]}
          />
          {/* Always there, so a screen reader announces what's put in it. */}
          <div role="status">
            {test.error ? (
              <Callout tone="danger" role="none" className="mt-4">
                <p>{test.error.message}</p>
              </Callout>
            ) : (
              test.data && (
                <Callout tone={test.data.ok ? "success" : "danger"} role="none" className="mt-4">
                  <p>
                    {test.data.ok ? "The test passed. " : "The test failed. "}
                    {test.data.message}
                  </p>
                </Callout>
              )
            )}
          </div>
          {!test.data && <VaultFailedCheck vault={vault} />}
        </Card>
        {vault.unregisteredBindingCount > 0 && (
          <UnregisteredCallout
            orgSlug={orgSlug}
            detail={detail}
            firstPage={
              paged.query.isPlaceholderData ? undefined : paged.query.data?.pages[0]?.bindings
            }
            onReview={showBindings}
          />
        )}
      </div>
      <BindingsSection orgSlug={orgSlug} detail={detail} paged={paged} heading={bindings} />
    </main>
  );
}

function Connection({ orgSlug, vault }: { orgSlug: string; vault: RegisteredVault }) {
  return (
    <>
      <span className="inline-flex flex-wrap items-center gap-2">
        <ConnectionLink orgSlug={orgSlug} connection={connectionOption(vault.connection)} />
        <Pill tone="info">{connectionKindLabel[vault.connection.kind]}</Pill>
      </span>
      <span className="block text-xs text-fg-3">
        Client ID <code>{vault.connection.clientId}</code> needs Key Vault Secrets Officer on this
        vault.
      </span>
    </>
  );
}

function Sharing({ orgSlug, detail }: { orgSlug: string; detail: RegisteredVaultDetail }) {
  const { vault } = detail;
  const { allTeams, teams } = vault.sharing;
  const shared = new Set(teams.map((t) => t.id));
  // Unsharing a vault stops no Rotation binding.
  const unshared = allTeams ? [] : detail.teamBindings.filter((t) => !shared.has(t.teamId));
  return (
    <>
      <SharedWith orgSlug={orgSlug} vault={vault} all />
      <span className="block text-xs text-fg-3">
        {allTeams ? "" : "Selected Teams. "}Changing this never stops a Rotation binding that
        exists.
      </span>
      {unshared.length > 0 && (
        <span className="block text-xs text-fg-3">
          No longer shared with{" "}
          {unshared
            .map((t) => `${t.teamName} (${plural(t.bindings, "Rotation binding")})`)
            .join(", ")}
          .
        </span>
      )}
    </>
  );
}

function Tested({ vault }: { vault: RegisteredVault }) {
  return (
    <LastTested of={vault} what="vault">
      {vault.lastWrittenAt ? (
        <>
          A rotation last wrote here <Time at={vault.lastWrittenAt} />.
        </>
      ) : (
        "No rotation has written here yet."
      )}
    </LastTested>
  );
}

/** The bindings that reach the vault without being on it, and what that means. */
function UnregisteredCallout({
  orgSlug,
  detail,
  firstPage,
  onReview,
}: {
  orgSlug: string;
  detail: RegisteredVaultDetail;
  /** The first page of the vault's Rotation bindings, once loaded. */
  firstPage: RegisteredVaultBinding[] | undefined;
  onReview: () => void;
}) {
  const { sharing, unregisteredBindingCount: n } = detail.vault;
  const one = n === 1;
  // They're listed first, but only those on the first page when there are many.
  const listed = (firstPage ?? []).filter((b) => !b.registered);
  const teams = new Map<string, string>();
  for (const b of listed) {
    if (b.teamId !== null && b.teamName !== null) teams.set(b.teamId, b.teamName);
  }
  const shared = new Set(sharing.teams.map((t) => t.id));
  return (
    <Callout
      tone="warning"
      title={`${plural(n, "Rotation binding")} ${one ? "writes" : "write"} to this vault without using it as a Registered vault`}
    >
      <p>
        {teams.size > 0 && (
          <>
            {one ? "It belongs to " : "They belong to "}
            {listed.length < n && "Teams including "}
            {[...teams].map(([id, name], i) => (
              <span key={id}>
                {i > 0 && ", "}
                <Link
                  to="/o/$orgSlug/teams/$teamId"
                  params={{ orgSlug, teamId: id }}
                  className={linkStyles}
                >
                  {name}
                </Link>
                {!sharing.allTeams && !shared.has(id) && " (which it isn’t shared with)"}
              </span>
            ))}
            .{" "}
          </>
        )}
        {one
          ? "It keeps the connection it has. Nothing about it has changed."
          : "They keep the connection they have. Nothing about them has changed."}
      </p>
      <Button size="sm" className="mt-2" onClick={onReview}>
        {one ? "Review this binding" : "Review these bindings"}
      </Button>
    </Callout>
  );
}

/** From this width of the table's container, each column has a cell; below it, each binding is a block. */
const WIDE_WIDTH = 860;

const wideHead: Column[] = ["App registration", "Key Vault secret", "Team", "State"];
const blockHead: Column[] = ["Rotation binding"];

function BindingsSection({
  orgSlug,
  detail,
  paged,
  heading,
}: {
  orgSlug: string;
  detail: RegisteredVaultDetail;
  paged: PagedList<RegisteredVaultBinding, RegisteredVaultBindingList>;
  heading: RefObject<HTMLHeadingElement | null>;
}) {
  const list = paged.query;
  const bindings = paged.items;
  const total = paged.foot.total;
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const wide = width === 0 || width >= WIDE_WIDTH;
  const head = wide ? wideHead : blockHead;
  const { failingBindingCount: failing, unregisteredBindingCount: unregistered } = detail.vault;
  return (
    <section aria-labelledby="bindings" className="mt-7">
      <h2
        ref={heading}
        id="bindings"
        tabIndex={-1}
        className="mb-2.5 flex scroll-mt-16 items-center gap-2 text-heading"
      >
        Rotation bindings
        {total !== undefined && total > 0 && <Pill>{total}</Pill>}
      </h2>
      <ErrorAlert error={list.error} />
      <div ref={root}>
        {bindings === undefined ? (
          !list.isError && (
            <Table head={head} label={`Rotation bindings on ${detail.vault.name}`}>
              <SkeletonRows columns={head.length} />
            </Table>
          )
        ) : bindings.length === 0 ? (
          <EmptyState icon={KeyRound} title="No Rotation bindings yet">
            Nothing writes to this vault. Its Rotation bindings will be listed here.
          </EmptyState>
        ) : (
          <>
            {/* What matters of them, and their Teams as a count once there
                are more than three (direction.md, Counts that stand for a
                list). Those that reach its URI as an unregistered vault are
                in the count, and said apart. */}
            <ListStatus
              count={total}
              noun="Rotation binding"
              qualifiers={[
                failing > 0 && `${failing.toLocaleString()} failing`,
                detail.teamBindings.length > 0 && (
                  <BindingTeams key="teams" orgSlug={orgSlug} detail={detail} />
                ),
                unregistered > 0 && `${unregistered.toLocaleString()} unregistered`,
              ]}
              loaded={paged.status}
            />
            <Table head={head} label={`Rotation bindings on ${detail.vault.name}`}>
              {bindings.map((b) =>
                wide ? (
                  <BindingRow key={b.id} orgSlug={orgSlug} binding={b} />
                ) : (
                  <BindingBlock key={b.id} orgSlug={orgSlug} binding={b} />
                ),
              )}
            </Table>
            <ListFoot foot={paged.foot} />
          </>
        )}
      </div>
    </section>
  );
}

/**
 * The Teams whose Rotation bindings are on the vault, with how many each:
 * up to three named, or a count that opens them, with a search, as each
 * has a number to compare.
 */
function BindingTeams({ orgSlug, detail }: { orgSlug: string; detail: RegisteredVaultDetail }) {
  const teams = detail.teamBindings;
  if (teams.length <= 3) {
    return teams.map((t, i) => (
      <Fragment key={t.teamId}>
        {i > 0 && " · "}
        <TeamLink orgSlug={orgSlug} teamId={t.teamId}>
          {t.teamName}
        </TeamLink>
        {/* A no-break space, so a Team's count never wraps away from it. */}
        {"\u00a0"}
        {t.bindings.toLocaleString()}
      </Fragment>
    ));
  }
  const count = plural(teams.length, "Team");
  return (
    <ListDialog
      trigger={
        <CountButton aria-label={`${count} with Rotation bindings on this vault`}>
          {count}
        </CountButton>
      }
      title="Teams with Rotation bindings on this vault"
      searchLabel="Search Teams"
      placeholder="Team name contains…"
      noun="Team"
      head={["Team", { label: "Rotation bindings", kind: "num" }]}
      rows={teams.map((t) => ({
        key: t.teamId,
        search: [t.teamName],
        cells: (
          <>
            <Cell>
              <Name anywhere className="min-w-32">
                <TeamLink orgSlug={orgSlug} teamId={t.teamId}>
                  {t.teamName}
                </TeamLink>
              </Name>
            </Cell>
            <Cell num>{t.bindings.toLocaleString()}</Cell>
          </>
        ),
      }))}
    />
  );
}

function TeamLink({
  orgSlug,
  teamId,
  children,
}: {
  orgSlug: string;
  teamId: string;
  children: ReactNode;
}) {
  return (
    <Link to="/o/$orgSlug/teams/$teamId" params={{ orgSlug, teamId }} className={dataLinkStyles}>
      {children}
    </Link>
  );
}

function SecretLink({ orgSlug, binding: b }: { orgSlug: string; binding: RegisteredVaultBinding }) {
  return (
    <Link
      to="/o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId"
      params={{ orgSlug, appRegistrationId: b.appRegistrationId, bindingId: b.id }}
      className={cx("font-mono text-xs", dataLinkStyles)}
    >
      {b.keyVaultSecretName}
    </Link>
  );
}

function AppLink({ orgSlug, binding: b }: { orgSlug: string; binding: RegisteredVaultBinding }) {
  return (
    <Link
      to="/o/$orgSlug/app-registrations/$appRegistrationId"
      params={{ orgSlug, appRegistrationId: b.appRegistrationId }}
      className={cx("font-medium", dataLinkStyles)}
    >
      {b.appRegistrationName}
    </Link>
  );
}

function StatePills({ binding: b }: { binding: RegisteredVaultBinding }) {
  return (
    <>
      <span className="flex flex-wrap gap-1.5">
        <BindingStatePills binding={b} />
        {!b.registered && <Pill tone="outline">Unregistered vault</Pill>}
      </span>
      <BindingStateLine binding={b} />
    </>
  );
}

/**
 * A binding where the table is wide: the Key Vault secret's name on one
 * line, cut, as in the app registration page's table, as it takes the
 * column the rest leave; the other names two lines at most.
 */
function BindingRow({ orgSlug, binding: b }: { orgSlug: string; binding: RegisteredVaultBinding }) {
  return (
    <tr>
      <Cell>
        <Name anywhere className="min-w-44">
          <AppLink orgSlug={orgSlug} binding={b} />
        </Name>
        <span className="block text-xs text-fg-3">{b.entraTenantName}</span>
      </Cell>
      {/* A width of its own, so a long name doesn't widen it. */}
      <Cell className="w-[36%] max-w-0">
        <Name lines={1}>
          <SecretLink orgSlug={orgSlug} binding={b} />
        </Name>
      </Cell>
      <Cell>
        {b.teamId !== null && b.teamName !== null && (
          <Name anywhere className="min-w-28">
            <TeamLink orgSlug={orgSlug} teamId={b.teamId}>
              {b.teamName}
            </TeamLink>
          </Name>
        )}
      </Cell>
      <Cell className="min-w-62">
        <StatePills binding={b} />
      </Cell>
    </tr>
  );
}

/**
 * A binding where the table is narrow, as on a phone, as a block, so the
 * table doesn't scroll sideways: the Key Vault secret's name, three lines
 * at most, then its Pills and state, then its app registration, and one
 * 12px line, cut, of its Entra tenant and Team.
 */
function BindingBlock({
  orgSlug,
  binding: b,
}: {
  orgSlug: string;
  binding: RegisteredVaultBinding;
}) {
  return (
    <tr>
      <Cell className="w-full max-w-0">
        <Name lines={3} anywhere>
          <SecretLink orgSlug={orgSlug} binding={b} />
        </Name>
        <div className="mt-1.5">
          <StatePills binding={b} />
        </div>
        <Name className="mt-1.5 text-xs">
          <AppLink orgSlug={orgSlug} binding={b} />
        </Name>
        {/* One 12px line of the rest, cut, as the Team links to its page
            and the Entra tenant is on its app registration's. */}
        <Name lines={1} className="text-xs text-fg-3">
          {b.entraTenantName}
          {b.teamId !== null && b.teamName !== null && (
            <>
              {" · "}
              <TeamLink orgSlug={orgSlug} teamId={b.teamId}>
                {b.teamName}
              </TeamLink>
            </>
          )}
        </Name>
      </Cell>
    </tr>
  );
}

interface Edit {
  name: string;
  connection: ConnectionOption;
  sharing: SharingDraft;
}

function editOf(vault: RegisteredVault): Edit {
  return {
    name: vault.name,
    connection: connectionOption(vault.connection),
    sharing: { allTeams: vault.sharing.allTeams, teams: vault.sharing.teams },
  };
}

function EditDialog({
  orgSlug,
  detail,
  onOpen,
}: {
  orgSlug: string;
  detail: RegisteredVaultDetail;
  onOpen: () => void;
}) {
  const { vault } = detail;
  const queryClient = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  // The vault as it was when the dialog opened: what the draft started from
  // and is compared with, and the version a save is made from, however the
  // vault changes meanwhile.
  const [base, setBase] = useState(vault);
  const [draft, setDraft] = useState(() => editOf(vault));
  const connections = useQuery({ ...keyVaultConnectionsQuery(orgSlug), enabled: open });
  const set = (change: Partial<Edit>) => {
    setDraft((d) => ({ ...d, ...change }));
  };
  const newConnection = !sameConnection(draft.connection, base.connection);
  // The Teams whose default Key Vault it is that the new sharing leaves out.
  const losing = draft.sharing.allTeams
    ? []
    : detail.teamDefaults.filter((t) => !draft.sharing.teams.some((x) => x.id === t.teamId));
  const save = useMutation({
    mutationFn: () =>
      // What was edited, and the version it was edited from: if another admin
      // has changed the vault since, the API refuses it.
      updateRegisteredVault(orgSlug, vault.id, {
        version: base.version,
        ...(draft.name.trim() !== base.name ? { name: draft.name.trim() } : {}),
        ...(newConnection ? { connection: connectionRef(draft.connection) } : {}),
        ...(sameSharing(draft.sharing, base) ? {} : { sharing: sharingRequest(draft.sharing) }),
      }),
    onSuccess: async (v) => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
      setOpen(false);
      toast.show({ title: `Saved ${v.name}.`, tone: "success" });
    },
    onError: async (error) => {
      // The dialog stays as it is, saying why; reopened, it starts from the
      // vault as it is now.
      if (error instanceof ApiError && error.code === "key_vault_changed") {
        await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
      }
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Each time it opens, it starts from what's saved.
        if (o) {
          setBase(vault);
          setDraft(editOf(vault));
          save.reset();
          onOpen();
        }
        setOpen(o);
      }}
      trigger={
        <Button variant="ghost" icon={Pencil}>
          Edit
        </Button>
      }
      title={`Edit ${base.name}`}
      description="Its vault URI can’t change. To use another vault, register it and move the Rotation bindings there."
      form={{
        label: `Edit ${base.name}`,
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
            loadingLabel={newConnection ? "Testing…" : "Saving…"}
          >
            {newConnection ? "Test and save" : "Save"}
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
          />
        </Field>
        <ConnectionField
          orgSlug={orgSlug}
          options={connections.data && connectionOptions(connections.data)}
          kept={connectionOption(base.connection)}
          value={draft.connection}
          onChange={(connection) => {
            set({ connection });
          }}
        />
        {newConnection && <ConnectionWarning detail={detail} />}
        <SharingFields
          orgSlug={orgSlug}
          value={draft.sharing}
          onChange={(sharing) => {
            set({ sharing });
          }}
        />
        {losing.length > 0 && (
          <Callout tone="warning">
            <p>{clearsTeamDefaultVault(losing, "Unsharing")}</p>
          </Callout>
        )}
        <ErrorAlert error={save.error ?? connections.error} />
      </div>
    </Dialog>
  );
}

/** What changing a vault's connection does, before it's saved. */
function ConnectionWarning({ detail }: { detail: RegisteredVaultDetail }) {
  const n = detail.vault.bindingCount;
  return (
    <Callout tone="warning" role="status" title="This changes how Lookout reaches the vault">
      <p>
        Lookout tests the vault with the new connection before it saves.{" "}
        {n === 0
          ? "No Rotation binding is on it yet."
          : `It affects ${plural(n, "Rotation binding")} of ${plural(detail.teamBindings.length, "Team")}: ${teamCounts(detail)}. Each shows as not yet verified until its next rotation writes with it.`}
      </p>
    </Callout>
  );
}

/** The Rotation bindings on a vault, per Team: "Payments 38, Platform 3". */
function teamCounts(detail: RegisteredVaultDetail): string {
  return detail.teamBindings.map((t) => `${t.teamName} ${String(t.bindings)}`).join(", ");
}

function RemoveDialog({
  orgSlug,
  detail,
  onShowBindings,
}: {
  orgSlug: string;
  detail: RegisteredVaultDetail;
  onShowBindings: () => void;
}) {
  const { vault } = detail;
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  // Whether focus goes to the bindings as the dialog closes.
  const toBindings = useRef(false);
  const remove = useMutation({
    mutationFn: () => removeRegisteredVault(orgSlug, vault.id, typed.trim()),
    onSuccess: async () => {
      setOpen(false);
      toast.show({ title: `Removed ${vault.name}.`, tone: "success" });
      await navigate({ to: "/o/$orgSlug/key-vaults", params: { orgSlug } });
      queryClient.removeQueries({ queryKey: ["orgs", orgSlug, "key-vaults", vault.id] });
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
    },
    onError: async (error) => {
      // Someone bound to it meanwhile: the dialog then says so.
      if (error instanceof ApiError && error.code === "key_vault_in_use") {
        await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "key-vaults"] });
      }
    },
  });
  const inUse = vault.bindingCount > 0;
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
        if (!toBindings.current) return;
        toBindings.current = false;
        event.preventDefault();
        onShowBindings();
      }}
      trigger={
        <Button variant="danger" icon={Trash2}>
          Remove
        </Button>
      }
      title={inUse ? `${vault.name} is in use` : `Remove ${vault.name}?`}
      form={
        inUse
          ? undefined
          : {
              label: `Remove ${vault.name}`,
              onSubmit: () => {
                if (typed.trim() === vault.name) remove.mutate();
              },
            }
      }
      footer={
        inUse ? (
          <>
            <DialogClose>
              <Button>Close</Button>
            </DialogClose>
            <Button
              variant="primary"
              onClick={() => {
                toBindings.current = true;
                setOpen(false);
              }}
            >
              Show its bindings
            </Button>
          </>
        ) : (
          <>
            <DialogClose>
              <Button>Cancel</Button>
            </DialogClose>
            <Button
              type="submit"
              variant="danger-solid"
              disabled={typed.trim() !== vault.name}
              loading={remove.isPending}
              loadingLabel="Removing…"
            >
              Remove vault
            </Button>
          </>
        )
      }
    >
      {inUse ? (
        <p>
          {vault.bindingCount === 1
            ? "A Rotation binding writes"
            : `${String(vault.bindingCount)} Rotation bindings write`}{" "}
          to it: {teamCounts(detail)}. Delete {vault.bindingCount === 1 ? "it" : "them"}, or move{" "}
          {vault.bindingCount === 1 ? "it" : "them"} to another vault, then remove this one.
        </p>
      ) : (
        <div className="flex flex-col gap-3">
          <Callout tone="warning">
            <p>
              Removing it takes it from Lookout, and from the Teams it’s shared with. Nothing
              changes in Azure.
              {detail.teamDefaults.length > 0 &&
                ` ${clearsTeamDefaultVault(detail.teamDefaults, "Removing")}`}
              {vault.unregisteredBindingCount > 0 &&
                ` ${plural(vault.unregisteredBindingCount, "Rotation binding")} that ${vault.unregisteredBindingCount === 1 ? "reaches" : "reach"} it as an unregistered vault ${vault.unregisteredBindingCount === 1 ? "keeps" : "keep"} working.`}
            </p>
          </Callout>
          <Field label={`Type ${vault.name} to confirm`}>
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
