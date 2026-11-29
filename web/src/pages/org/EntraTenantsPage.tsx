import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { ArrowRight, Building2, Ellipsis, Pencil, Plug, Plus, Trash2 } from "lucide-react";
import { useLayoutEffect, useRef, useState, useEffectEvent, type ReactNode } from "react";

import type { ConnectionTest, EntraTenant, SignInApproval } from "../../api/client";
import { entraTenantsQuery, orgQuery, registerEntraTenant } from "../../api/queries";
import {
  EditEntraTenantDialog,
  RemoveEntraTenantDialog,
  SignInCheckbox,
  TestResult,
  WriteModePill,
} from "../../components/EntraTenants";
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
  PageHeader,
  Pill,
  SkeletonRows,
  Table,
  Time,
  cx,
  dataLinkStyles,
  linkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  type Column,
} from "../../components/ui";
import {
  cantSync,
  lastSyncFailed,
  neverSynced,
  sortTenants,
  syncState,
  useTestConnection,
  validateEntraTenantsSearch,
} from "../../entraTenants";
import { formatLag } from "../../labels";
import { useReplaceSearch } from "../../useUrlSearch";
import { useWidth } from "../../useWidth";
import { AdminsOnly } from "./MembersPage";
import { useOrgSlug } from "./useOrgSlug";

/** How often the page reloads sync status while it's open. */
const REFRESH_MS = 10_000;

/** Below this width, a row's write mode, sync and the rest go under its name. */
const COMPACT_WIDTH = 640;

/** What testing a connection from a row found, said above the table. */
type Tested = { name: string; result: ConnectionTest } | { name: string; error: Error };

/**
 * The Organization's Entra tenants, for its admins: a row each, those that
 * can't sync first, each name a link to the Entra tenant's page, which is
 * its Entra connection's too.
 */
export function EntraTenantsPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  const tenants = useQuery({
    ...entraTenantsQuery(orgSlug),
    refetchInterval: REFRESH_MS,
    enabled: isAdmin,
  });
  const [tested, setTested] = useState<Tested | null>(null);

  if (org.data && !isAdmin) {
    return (
      <AdminsOnly title="Entra tenants">
        <p>
          Only Organization admins can see the Organization’s Entra tenants and their Entra
          connections. Ask an Organization admin to register one. The app registrations Lookout
          syncs from them are on{" "}
          <Link to="/o/$orgSlug/app-registrations" params={{ orgSlug }} className={linkStyles}>
            App registrations
          </Link>
          .
        </p>
      </AdminsOnly>
    );
  }
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Entra tenants"
        description="The Entra directories Lookout reads, each through its Entra connection."
        actions={isAdmin ? <RegisterDialog orgSlug={orgSlug} /> : undefined}
      />
      <ErrorAlert error={org.error ?? tenants.error} />
      {tested && (
        <div className="mb-2">
          {"result" in tested ? (
            <TestResult name={tested.name} result={tested.result} className="" />
          ) : (
            <Callout tone="danger" role="status">
              <p>
                <span className="font-semibold">{tested.name}: </span>
                {tested.error.message}
              </p>
            </Callout>
          )}
        </div>
      )}
      {tenants.data?.length === 0 ? (
        <EmptyState icon={Building2} title="No Entra tenants yet">
          Register one, with its Entra connection, and Lookout syncs its app registrations within a
          minute.
        </EmptyState>
      ) : (
        <TenantTable
          orgSlug={orgSlug}
          tenants={tenants.data}
          onTesting={() => {
            setTested(null);
          }}
          onTested={setTested}
        />
      )}
    </main>
  );
}

/**
 * The tenants to show: all of them or, filtered, those that can't sync. The
 * filter lives in the URL, as ?cantSync=true, so Back returns to it. One
 * that couldn't when the filter went on, or when the page opened filtered,
 * stays until it goes off, as its menu or dialog may be open when a reload
 * says it syncs again.
 */
function useFilter(tenants: EntraTenant[]) {
  const filtering = validateEntraTenantsSearch(useSearch({ strict: false })).cantSync === true;
  const replaceSearch = useReplaceSearch();
  const [kept, setKept] = useState<ReadonlySet<string> | null>(null);
  const current = filtering
    ? (kept ?? new Set(tenants.filter(cantSync).map((t) => t.tenantId)))
    : null;
  // Those that come to fail meanwhile, or once they've loaded, are kept as well.
  const added = current ? tenants.filter((t) => cantSync(t) && !current.has(t.tenantId)) : [];
  const next =
    current && added.length > 0 ? new Set([...current, ...added.map((t) => t.tenantId)]) : current;
  if (next !== kept) setKept(next);
  return {
    filtering,
    shown: next ? tenants.filter((t) => next.has(t.tenantId)) : tenants,
    filter: (on: boolean) => {
      // It changes the entry it's on, and leaves the page where it is.
      if (on !== filtering) void replaceSearch(on ? { cantSync: true } : {}, { keepScroll: true });
    },
  };
}

function plural(n: number, noun: string): string {
  return `${String(n)} ${noun}${n === 1 ? "" : "s"}`;
}

/** The status line, the can't-sync line, and the table, or its skeleton while it loads. */
function TenantTable({
  orgSlug,
  tenants,
  onTesting,
  onTested,
}: {
  orgSlug: string;
  tenants: EntraTenant[] | undefined;
  onTesting: () => void;
  onTested: (tested: Tested) => void;
}) {
  const sorted = sortTenants(tenants ?? []);
  const { filtering, shown, filter } = useFilter(sorted);
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const columns: Column[] = compact
    ? [
        { label: "Entra tenant", className: "w-full" },
        { label: "Actions", kind: "actions", className: stickyActionsHead },
      ]
    : [
        { label: "Entra tenant", className: "w-full" },
        "Write mode",
        { label: "App registrations", kind: "num" },
        "Sync",
        "Sign-in",
        { label: "Actions", kind: "actions", className: stickyActionsHead },
      ];
  const failing = sorted.filter(cantSync).length;
  const never = sorted.filter((t) => !cantSync(t) && neverSynced(t)).length;
  // What had focus may have gone with a row that's gone.
  const refocus = () => {
    setTimeout(() => {
      if (document.activeElement === document.body) {
        const title = document.querySelector<HTMLElement>("main h1");
        if (title && !title.hasAttribute("tabindex")) title.tabIndex = -1;
        title?.focus({ preventScroll: true });
      }
    });
  };

  return (
    <div ref={root}>
      <CantSyncLine count={failing} total={sorted.length} filtering={filtering} onFilter={filter} />
      <ListStatus
        count={tenants === undefined ? undefined : shown.length}
        of={filtering ? sorted.length : undefined}
        noun="Entra tenant"
        qualifiers={[
          failing > 0 && `${String(failing)} can’t sync`,
          never > 0 && `${String(never)} never synced`,
        ]}
      />
      {tenants === undefined ? (
        <>
          <p className="sr-only">Loading Entra tenants…</p>
          <Table head={columns}>
            <SkeletonRows columns={columns.length} />
          </Table>
        </>
      ) : (
        <Table head={columns} label="Entra tenants">
          {shown.map((t) => (
            <TenantRow
              key={t.tenantId}
              orgSlug={orgSlug}
              tenant={t}
              compact={compact}
              onTesting={onTesting}
              onTested={onTested}
              onFocusGone={refocus}
            />
          ))}
        </Table>
      )}
    </div>
  );
}

/**
 * How many can't sync, and the button that shows only those. It isn't an
 * alert: it was so when the page loaded. It stays while its button has
 * focus, or the rows are filtered, once a reload says none can't.
 */
function CantSyncLine({
  count,
  total,
  filtering,
  onFilter,
}: {
  count: number;
  total: number;
  filtering: boolean;
  onFilter: (on: boolean) => void;
}) {
  const [focused, setFocused] = useState(false);
  if (count === 0 && !filtering && !focused) return null;
  // With all of them failing there's nothing to leave out.
  const useless = !filtering && (count === 0 || count === total);
  return (
    <Callout tone={count === 0 ? "success" : "danger"} role="none" className="mb-2 py-[7px]!">
      <p>
        <span className="font-semibold">
          {count === 0
            ? "Every Entra tenant syncs now."
            : `${plural(count, "Entra tenant")} can’t sync.`}
        </span>
        {(!useless || focused) && (
          <>
            {" "}
            <button
              type="button"
              aria-disabled={useless || undefined}
              onFocus={() => {
                setFocused(true);
              }}
              onBlur={() => {
                setFocused(false);
              }}
              onClick={() => {
                if (!useless) onFilter(!filtering);
              }}
              className="cursor-pointer underline decoration-1 underline-offset-2 hover:decoration-2"
            >
              {filtering ? "Show all" : "Show only those"}
            </button>
          </>
        )}
      </p>
    </Callout>
  );
}

/**
 * Where its sync is: a Pill, over a line of when. Failing is the Overview's
 * rule, failingSince; a sync that failed once keeps its Pill, and its line
 * says so in warning, as a Rotation binding's last failed rotation does.
 */
function syncOf(t: EntraTenant): { pill: ReactNode; line: ReactNode; tone?: "danger" | "warning" } {
  const ago = (seconds: number | null, at: string) =>
    seconds === null ? <Time at={at} ago /> : `${formatLag(seconds)} ago`;
  const s = t.sync;
  const failedOnce =
    lastSyncFailed(t) && s.lastErrorAt !== null
      ? {
          line: (
            <>
              Last sync failed <Time at={s.lastErrorAt} ago />
            </>
          ),
          tone: "warning" as const,
        }
      : {};
  switch (syncState(t)) {
    case "stopped":
      // Its write mode stops each sync, whatever the last one's error.
      return {
        pill: (
          <Pill tone="danger" dot>
            Stopped
          </Pill>
        ),
        // When it last synced, if it did, still says how stale its copy is.
        line: s.lastSucceededAt ? (
          <>Write mode Insufficient · last synced {ago(s.lagSeconds, s.lastSucceededAt)}</>
        ) : (
          "Write mode Insufficient"
        ),
        tone: "danger",
      };
    case "failing":
      return {
        pill: (
          <Pill tone="danger" dot>
            Failing
          </Pill>
        ),
        line: s.failingSince && (
          <>
            Since <Time at={s.failingSince} />
          </>
        ),
        tone: "danger",
      };
    case "first":
      return {
        pill: (
          <Pill tone="info" dot>
            Syncing
          </Pill>
        ),
        line: "First sync running",
        ...failedOnce,
      };
    case "never":
      return {
        pill: <Pill>Never synced</Pill>,
        line: (
          <>
            Registered <Time at={t.createdAt} ago />
          </>
        ),
        ...failedOnce,
      };
    default:
      return {
        pill: (
          <Pill tone="success" dot>
            Synced
          </Pill>
        ),
        line: (
          <>
            {s.lastSucceededAt && ago(s.lagSeconds, s.lastSucceededAt)}
            {/* A list sync reads everything each time: when the last full sync was says little. */}
            {s.mode === "list"
              ? " · list sync"
              : s.lastFullSyncAt && (
                  <>
                    {" · full sync "}
                    <Time at={s.lastFullSyncAt} dateOnly />
                  </>
                )}
          </>
        ),
        ...failedOnce,
      };
  }
}

/** The colour of a sync's line, by its tone, or plain. */
const lineTone = {
  danger: "text-danger",
  warning: "text-warning-soft-fg",
} as const;

/** What each sign-in approval says under Allowed. */
const approvalWords: Record<SignInApproval["status"], string> = {
  approved: "Approved",
  not_approved: "Not yet approved",
  unknown: "Approval unknown",
};

/** The dialogs a row's menu opens. */
type RowDialog = "edit" | "remove";

/**
 * One Entra tenant: its name, a link to its page, over its tenant ID; its
 * write mode; how many app registrations; its sync; whether its people may
 * sign in; and a menu of the rest. With no room, all but the menu go under
 * its name.
 */
function TenantRow({
  orgSlug,
  tenant: t,
  compact,
  onTesting,
  onTested,
  onFocusGone,
}: {
  orgSlug: string;
  tenant: EntraTenant;
  compact: boolean;
  onTesting: () => void;
  onTested: (tested: Tested) => void;
  /** When it goes, and what it had open, or focus, goes with it. */
  onFocusGone: () => void;
}) {
  const name = t.displayName;
  const row = useRef<HTMLTableRowElement>(null);
  const menu = useRef<HTMLButtonElement>(null);
  const [dialog, setDialog] = useState<RowDialog | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const test = useTestConnection(orgSlug, t.tenantId);
  const focusGone = useEffectEvent(() => {
    if (menuOpen || dialog !== null || row.current?.contains(document.activeElement)) onFocusGone();
  });
  useLayoutEffect(
    () => () => {
      focusGone();
    },
    [],
  );
  const openedBy = {
    returnFocus: menu,
    onClose: () => {
      setDialog(null);
    },
  };
  const sync = syncOf(t);
  const synced = t.sync.lastSucceededAt !== null;
  const approval = t.signInApproval;
  const pills = (
    <div className="mt-1.5 flex flex-wrap items-center gap-1">
      <WriteModePill tenant={t} short />
      {sync.pill}
    </div>
  );
  return (
    <tr ref={row}>
      <Cell className="align-top">
        <Link
          to="/o/$orgSlug/entra-tenants/$tenantId"
          params={{ orgSlug, tenantId: t.tenantId }}
          className={cx(dataLinkStyles, "[overflow-wrap:anywhere]")}
        >
          {name}
        </Link>
        <span className="mt-1 block font-mono text-xs text-fg-3 [overflow-wrap:anywhere]">
          {t.tenantId}
        </span>
        {compact && (
          <>
            {pills}
            <p className={cx("mt-1 text-xs", sync.tone ? lineTone[sync.tone] : "text-fg-2")}>
              {sync.line}
              {" · "}
              {synced
                ? plural(t.appRegistrationCount, "app registration")
                : "no app registrations yet"}
              {t.usersMaySignIn && " · sign-in allowed"}
            </p>
          </>
        )}
      </Cell>
      {!compact && (
        <>
          <Cell className="align-top whitespace-nowrap">
            <WriteModePill tenant={t} short />
          </Cell>
          <Cell className="text-right align-top tabular-nums">
            {synced ? String(t.appRegistrationCount) : <span className="text-fg-3">—</span>}
          </Cell>
          <Cell className="align-top whitespace-nowrap">
            {sync.pill}
            <span
              className={cx("mt-1 block text-xs", sync.tone ? lineTone[sync.tone] : "text-fg-3")}
            >
              {sync.line}
            </span>
          </Cell>
          <Cell className="align-top whitespace-nowrap">
            {t.usersMaySignIn ? (
              <>
                <Pill tone="outline">Allowed</Pill>
                {approval && (
                  <span className="mt-1 block text-xs text-fg-3">
                    {approvalWords[approval.status]}
                  </span>
                )}
              </>
            ) : (
              <span className="text-fg-3">—</span>
            )}
          </Cell>
        </>
      )}
      <Cell actions className={cx("align-top", stickyActions)}>
        <DropdownMenu
          align="end"
          label={`Actions for ${name}`}
          onOpenChange={setMenuOpen}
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
              to="/o/$orgSlug/entra-tenants/$tenantId"
              params={{ orgSlug, tenantId: t.tenantId }}
            >
              <ArrowRight aria-hidden size={15} className="text-fg-3" />
              Open
            </Link>
          </DropdownMenuItem>
          <DropdownMenuItem
            icon={Plug}
            disabled={test.isPending}
            onSelect={() => {
              onTesting();
              test.mutate(undefined, {
                onSuccess: (result) => {
                  onTested({ name, result });
                },
                onError: (error) => {
                  onTested({ name, error });
                },
              });
            }}
          >
            {test.isPending ? "Testing…" : "Test the connection"}
          </DropdownMenuItem>
          <DropdownMenuItem
            icon={Pencil}
            onSelect={() => {
              onTesting();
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
              onTesting();
              setDialog("remove");
            }}
          >
            Remove…
          </DropdownMenuItem>
        </DropdownMenu>
        {/* Each stays open, whatever a reload says of the tenant. */}
        {dialog === "edit" && (
          <EditEntraTenantDialog orgSlug={orgSlug} tenant={t} openedBy={openedBy} />
        )}
        {dialog === "remove" && (
          <RemoveEntraTenantDialog orgSlug={orgSlug} tenant={t} openedBy={openedBy} />
        )}
      </Cell>
    </tr>
  );
}

interface Registration {
  tenantId: string;
  displayName: string;
  clientId: string;
  clientSecret: string;
  usersMaySignIn: boolean;
}

const noRegistration: Registration = {
  tenantId: "",
  displayName: "",
  clientId: "",
  clientSecret: "",
  usersMaySignIn: false,
};

/** The page's primary action, and the dialog it opens. */
function RegisterDialog({ orgSlug }: { orgSlug: string }) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(noRegistration);
  const set = (change: Partial<Registration>) => {
    setDraft((d) => ({ ...d, ...change }));
  };
  const register = useMutation({
    mutationFn: () =>
      registerEntraTenant(orgSlug, {
        tenantId: draft.tenantId.trim(),
        displayName: draft.displayName,
        clientId: draft.clientId.trim(),
        clientSecret: draft.clientSecret,
        usersMaySignIn: draft.usersMaySignIn,
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "entra-tenants"] });
      setOpen(false);
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Each time it opens, it starts empty.
        if (o) {
          setDraft(noRegistration);
          register.reset();
        }
        setOpen(o);
      }}
      trigger={
        <Button variant="primary" icon={Plus}>
          Register an Entra tenant
        </Button>
      }
      title="Register an Entra tenant"
      description="Lookout connects to it through its Entra connection: a single-tenant app registration there, with Application.ReadWrite.All, or Application.Read.All and Application.ReadWrite.OwnedBy."
      form={{
        label: "Register an Entra tenant",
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
            loading={register.isPending}
            loadingLabel="Registering…"
          >
            Register
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <Field label="Tenant ID">
          <Input
            required
            value={draft.tenantId}
            onChange={(e) => {
              set({ tenantId: e.target.value });
            }}
            placeholder="00000000-0000-0000-0000-000000000000"
            className="font-mono"
          />
        </Field>
        <Field label="Display name">
          <Input
            required
            maxLength={100}
            value={draft.displayName}
            onChange={(e) => {
              set({ displayName: e.target.value });
            }}
            placeholder="Contoso production"
          />
        </Field>
        <Field label="Client ID">
          <Input
            required
            value={draft.clientId}
            onChange={(e) => {
              set({ clientId: e.target.value });
            }}
            placeholder="The connection’s application (client) ID"
            className="font-mono"
          />
        </Field>
        <Field
          label="Client secret"
          help="Lookout stores the client secret encrypted and never shows it again."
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
        <SignInCheckbox
          checked={draft.usersMaySignIn}
          onChange={(usersMaySignIn) => {
            set({ usersMaySignIn });
          }}
        />
        <ErrorAlert error={register.error} />
      </div>
    </Dialog>
  );
}
