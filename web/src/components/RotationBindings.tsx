import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { ArrowRight, Ellipsis, KeyRound, ListChecks, Pencil, RotateCw, Wrench } from "lucide-react";
import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
  type RefObject,
} from "react";

import type {
  AppRegistration,
  AppRegistrationDetail,
  EntraTenant,
  OrganizationDefaults,
  RotationBinding,
} from "../api/client";
import {
  orgDefaultsQuery,
  orgQuery,
  registeredVaultsQuery,
  teamKeyVaultsQuery,
} from "../api/queries";
import { validateAppRegistrationSearch } from "../appRegistrationSearch";
import {
  attentionCount,
  currentIsGone,
  needAttention,
  needsAttention,
  policyOf,
  whyNotRotatable,
} from "../bindings";
import { bindingLabel, bindingLinkLabel } from "../bindingNames";
import { plural } from "../labels";
import type { TenantPolicy } from "../rotationPolicy";
import { differingValues } from "../updateToDefaults";
import { useRotationNews } from "../useRotationNews";
import { useReplaceSearch } from "../useUrlSearch";
import { useWidth } from "../useWidth";
import { ExpiryPill } from "./AppRegistrationParts";
import { BindingName } from "./BindingName";
import {
  CreateBindingDialog,
  EditBindingDialog,
  ForceRotationDialog,
  RepairDialog,
  UpdateToDefaultsDialog,
  WriteNowDialog,
} from "./Bindings";
import { BindingStateLine, BindingStatePills } from "./BindingState";
import { PageAction } from "./TabbedPage";
import {
  Button,
  Callout,
  Cell,
  DropdownMenu,
  DropdownMenuItem,
  DropdownMenuSeparator,
  EmptyState,
  ListStatus,
  Pill,
  Table,
  Time,
  cx,
  dataLinkStyles,
  linkStyles,
  stickyActions,
  stickyActionsHead,
  type Column,
} from "./ui";

/** Below this width, the table puts each binding's state and expiry under its name. */
const COMPACT_WIDTH = 680;

/** Below this width, the name gets what the other columns leave, and wraps. */
const NARROW_WIDTH = 860;

/** A Callout of one line above the table, with less padding than a paragraph's. */
const lineStyles = "mb-2 py-[7px]!";

/** What an action on a binding did, said above the table. */
export interface BindingMessage {
  text: string;
  /** The binding whose rotation it's about, if it is: it's over once that is. */
  rotationOf?: string;
}

/** The binding a link named, and how many links have: each scrolls to it. */
export interface MarkedBinding {
  id: string;
  links: number;
}

/**
 * Says what's new of a binding's rotation to a screen reader, whichever tab is
 * open and whichever rows are shown, as the page updates itself.
 */
export function RotationNews({
  orgSlug,
  binding,
  onEnd,
}: {
  orgSlug: string;
  binding: RotationBinding;
  onEnd: () => void;
}) {
  const [ended, setEnded] = useState(0);
  const news = useRotationNews(orgSlug, binding, () => {
    setEnded((n) => n + 1);
  });
  const over = useEffectEvent(onEnd);
  useEffect(() => {
    if (ended > 0) over();
  }, [ended]);
  return (
    <p aria-live="polite" className="sr-only">
      {news}
    </p>
  );
}

/**
 * An app registration's Rotation bindings, its page's first tab: what needs
 * attention in a line, a row each, and where a new one starts. Its Team
 * owners and Organization admins create and edit them, force rotations, write
 * one that's waiting now, and repair Broken bindings, each in a dialog. The
 * rest of each is on its own page, which its name links to.
 */
export function RotationBindings({
  orgSlug,
  detail,
  tenant,
  marked,
  message,
  onMessage,
}: {
  orgSlug: string;
  detail: AppRegistrationDetail;
  tenant?: EntraTenant;
  /** The binding a link named: its row is marked, scrolled to, and never filtered out. */
  marked?: MarkedBinding;
  message: BindingMessage | null;
  onMessage: (message: BindingMessage | null) => void;
}) {
  const { appRegistration: app, bindings, canManageBindings } = detail;
  const defaults = useQuery(orgDefaultsQuery(orgSlug));
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  const blocked = whyNotRotatable(app, tenant);
  const canManage = canManageBindings && !blocked;
  const policy = policyOf(tenant);
  const teamId = app.teamId ?? "";
  // Only the Team's members and Organization admins may list them.
  const vaults = useQuery({
    ...teamKeyVaultsQuery(orgSlug, teamId),
    enabled: teamId !== "" && (canManageBindings || detail.canSeeActivity),
  });
  // Where the Organization allows only Registered vaults, a binding on an
  // unregistered one can't move within it, so its row says so in words.
  // Elsewhere its host, in mono on the vault's line, marks it (#398, the
  // owner's option C).
  const registeredOnly = vaults.data !== undefined && !vaults.data.unregisteredVaultsAllowed;
  const onFailingVault = useOnFailingVault(orgSlug, bindings, isAdmin);
  const { filtering, shown, filter } = useFilter(bindings, marked?.id);

  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const compact = width !== 0 && width < COMPACT_WIDTH;
  const narrow = width !== 0 && width < NARROW_WIDTH;
  // What had focus may have gone with a binding that's gone.
  const refocus = () => {
    setTimeout(() => {
      const panel = root.current?.closest<HTMLElement>("[role=tabpanel]");
      if (document.activeElement === document.body) panel?.focus({ preventScroll: true });
    });
  };
  const columns: Column[] = [
    "Key Vault secret",
    ...(compact ? [] : ["State", "Expires"]),
    ...(canManage
      ? [{ label: "Actions", kind: "actions" as const, className: stickyActionsHead }]
      : []),
  ];
  const attention = attentionCount(bindings);
  const rotating = bindings.filter((b) => b.rotation).length;

  return (
    <div ref={root}>
      {canManage && (
        <PageAction>
          <CreateBindingDialog
            orgSlug={orgSlug}
            detail={detail}
            defaults={defaults}
            policy={policy}
            isAdmin={isAdmin}
            onOpen={() => {
              onMessage(null);
            }}
            onDone={(text) => {
              onMessage({ text });
              // The new one needs no attention yet, so it would be hidden.
              filter(false);
            }}
          />
        </PageAction>
      )}
      {message && (
        <Callout tone="success" role="status" className="mb-2">
          <p className="[overflow-wrap:anywhere]">{message.text}</p>
        </Callout>
      )}
      {bindings.length === 0 ? (
        <EmptyState icon={KeyRound} title="No Rotation bindings yet">
          {blocked ??
            (canManage
              ? "Bind a client secret to a Key Vault secret, and Lookout rotates it before it expires. It writes the new value to the vault and never keeps it."
              : "Its Team owners and Organization admins create them.")}
        </EmptyState>
      ) : (
        <>
          {/* The page says that it was deleted in Entra. */}
          {blocked && !app.deletedInEntraAt && (
            <Callout className="mb-2">
              <p>{blocked}</p>
            </Callout>
          )}
          <AttentionLine
            count={attention}
            total={bindings.length}
            filtering={filtering}
            onFilter={filter}
          />
          <FailingVaultLine
            // One that needs attention is counted above, whatever its vault.
            count={bindings.filter((b) => !needsAttention(b) && onFailingVault(b)).length}
            follows={attention > 0}
          />
          <ListStatus
            count={shown.length}
            of={filtering ? bindings.length : undefined}
            noun="Rotation binding"
            qualifiers={[
              attention > 0 && needAttention(attention),
              !filtering && rotating > 0 && `${String(rotating)} rotating`,
            ]}
          />
          <Table head={columns} label={`Rotation bindings of ${app.displayName}`}>
            {shown.map((b) => (
              <BindingRow
                key={b.id}
                orgSlug={orgSlug}
                app={app}
                binding={b}
                layout={compact ? "compact" : narrow ? "narrow" : "wide"}
                // Where it isn't measured, as without a layout, it won't change.
                settled={width !== 0 || typeof ResizeObserver === "undefined"}
                marked={marked?.id === b.id ? marked.links : 0}
                canManage={canManage}
                isAdmin={isAdmin}
                registeredOnly={registeredOnly}
                vaultFailing={onFailingVault(b)}
                waitSeconds={detail.rotationPropagationWaitSeconds}
                defaults={defaults}
                policy={policy}
                onMessage={onMessage}
                onFocusGone={refocus}
              />
            ))}
          </Table>
        </>
      )}
      {canManageBindings && app.teamId && (
        <p className="text-sm text-fg-2">
          New Rotation bindings start from the{" "}
          <Link
            to="/o/$orgSlug/teams/$teamId"
            params={{ orgSlug, teamId: app.teamId }}
            search={{ tab: "defaults" }}
            className={linkStyles}
          >
            {app.teamName ? `${app.teamName} Team’s` : "Team’s"} defaults
          </Link>
          .
        </p>
      )}
    </div>
  );
}

/**
 * Whether a binding writes to a Registered vault that's failing Lookout's
 * checks. Only Organization admins see what those find, so to anyone else
 * none does.
 */
function useOnFailingVault(orgSlug: string, bindings: RotationBinding[], isAdmin: boolean) {
  const { data } = useQuery({
    ...registeredVaultsQuery(orgSlug),
    enabled: isAdmin && bindings.some((b) => b.registeredVault !== null),
  });
  const failing = new Set(data?.filter((v) => v.health === "failing").map((v) => v.id));
  return (b: RotationBinding) =>
    isAdmin && b.registeredVault !== null && failing.has(b.registeredVault.id);
}

/**
 * The bindings to show: all of them or, filtered, those that need attention,
 * with the one a link named. The filter lives in the page's URL with its
 * tab, as ?needsAttention=true, so Back returns to it. One that needed
 * attention when the filter went on, or when the page opened filtered,
 * stays until it goes off, as its menu or dialog may be open when a reload
 * says it's well.
 */
function useFilter(bindings: RotationBinding[], markedId: string | undefined) {
  const filtering =
    validateAppRegistrationSearch(useSearch({ strict: false })).needsAttention === true;
  const replaceSearch = useReplaceSearch();
  const [kept, setKept] = useState<ReadonlySet<string> | null>(null);
  const current = filtering
    ? (kept ?? new Set(bindings.filter(needsAttention).map((b) => b.id)))
    : null;
  // Those that come to need attention meanwhile are kept as well.
  const added = current ? bindings.filter((b) => needsAttention(b) && !current.has(b.id)) : [];
  const next =
    current && added.length > 0 ? new Set([...current, ...added.map((b) => b.id)]) : current;
  if (next !== kept) setKept(next);
  return {
    filtering,
    shown: next ? bindings.filter((b) => next.has(b.id) || b.id === markedId) : bindings,
    filter: (on: boolean) => {
      // It changes the entry it's on, and leaves the page where it is.
      if (on !== filtering) {
        void replaceSearch(on ? { needsAttention: true } : {}, { keepScroll: true });
      }
    },
  };
}

/**
 * How many need attention, and the button that shows only those. It isn't an
 * alert: it was so when the page loaded. It stays while its button has focus,
 * or the rows are filtered, once a reload says none does.
 */
function AttentionLine({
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
  // With all of them needing attention there's nothing to leave out.
  const useless = !filtering && (count === 0 || count === total);
  return (
    <Callout tone={count === 0 ? "success" : "danger"} role="none" className={lineStyles}>
      <p>
        <span className="font-semibold">
          {count === 0
            ? "No Rotation bindings need attention now."
            : `${plural(count, "Rotation binding")} ${count === 1 ? "needs" : "need"} attention.`}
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

/** How many active bindings write to a vault that's failing Lookout's checks. */
function FailingVaultLine({
  count,
  follows,
}: {
  count: number;
  /** Whether it follows a line that says what it counts. */
  follows: boolean;
}) {
  if (count === 0) return null;
  return (
    <Callout tone="warning" className={lineStyles}>
      <p>
        {follows ? String(count) : plural(count, "Rotation binding")}{" "}
        {count === 1 ? "writes" : "write"} to a vault that’s failing its health checks.
      </p>
    </Callout>
  );
}

/** The dialogs a row's menu opens. */
type RowDialog = "repair" | "force" | "update" | "edit";

/**
 * One binding: its vault, over its name, which links to its page; its state,
 * over a line of it; when its current client secret expires; and, for those
 * who manage it, Write now while a rotation waits, and a menu of the rest.
 * With no room, its state and expiry go under its name.
 */
function BindingRow({
  orgSlug,
  app,
  binding: b,
  layout,
  settled,
  marked,
  canManage,
  isAdmin,
  registeredOnly,
  vaultFailing,
  waitSeconds,
  defaults,
  policy,
  onMessage,
  onFocusGone,
}: {
  orgSlug: string;
  app: AppRegistration;
  binding: RotationBinding;
  layout: "compact" | "narrow" | "wide";
  /** Whether layout is what there's room for, so the rows have their heights. */
  settled: boolean;
  /** How many links have named it: 0 if none has. */
  marked: number;
  canManage: boolean;
  isAdmin: boolean;
  /** Whether the Organization allows only Registered vaults. */
  registeredOnly: boolean;
  vaultFailing: boolean;
  /** How long a rotation waits before it writes to Key Vault. */
  waitSeconds: number;
  defaults: UseQueryResult<OrganizationDefaults>;
  policy: TenantPolicy;
  onMessage: (message: BindingMessage | null) => void;
  /** When it goes, and what it had open, or focus, goes with it. */
  onFocusGone: () => void;
}) {
  const compact = layout === "compact";
  const row = useRef<HTMLTableRowElement>(null);
  // Once for each link, however often its layout changes after.
  const scrolledFor = useRef(0);
  useEffect(() => {
    if (!settled || marked === scrolledFor.current) return;
    scrolledFor.current = marked;
    row.current?.scrollIntoView({ block: "center" });
  }, [marked, settled]);
  // Where focus goes when what had it has gone.
  const menu = useRef<HTMLButtonElement>(null);
  const [dialog, setDialog] = useState<RowDialog | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const focusGone = useEffectEvent(() => {
    if (menuOpen || dialog !== null || row.current?.contains(document.activeElement)) onFocusGone();
  });
  useLayoutEffect(
    () => () => {
      focusGone();
    },
    [],
  );

  const name = b.keyVaultSecretName;
  const nameLink = useRef<HTMLAnchorElement>(null);
  const nameCut = useCut(nameLink, `${layout} ${name}`);
  // Two rows can have the same Key Vault secret's name in different vaults,
  // so what it says, and its buttons' names, say the vault too.
  const label = bindingLabel(b);
  const action = {
    orgSlug,
    app,
    binding: b,
    onOpen: () => {
      onMessage(null);
    },
    // Above the table, it says which binding it's about.
    onDone: (text: string) => {
      onMessage({ text: text.includes(label) ? text : `${label}: ${text}` });
    },
  };
  const rotationDone = (text: string) => {
    onMessage({ text: `${label}: ${text}`, rotationOf: b.id });
  };
  const openedBy = {
    returnFocus: menu,
    onClose: () => {
      setDialog(null);
    },
  };
  const open = (which: RowDialog) => {
    onMessage(null);
    setDialog(which);
  };

  const pills = (
    <div className="flex flex-wrap items-center gap-1">
      <BindingStatePills binding={b} />
      {vaultFailing && (
        <Pill tone="warning" dot className="shrink-0">
          Vault failing
        </Pill>
      )}
      {/* Where only Registered vaults are allowed, it can't move within this one. */}
      {registeredOnly && b.registeredVault === null && (
        <Pill tone="outline" className="shrink-0">
          Unregistered vault
        </Pill>
      )}
    </div>
  );
  return (
    <tr
      ref={row}
      aria-current={marked > 0 ? "true" : undefined}
      className={cx(
        "scroll-mt-16",
        marked > 0 && "bg-surface-2 [&>td:first-child]:shadow-[inset_3px_0_0_var(--accent)]",
      )}
    >
      {/* A width of its own, or what the rest leaves, so a long name doesn't widen it. */}
      <Cell
        className={cx(
          "align-top",
          layout === "wide" && "w-[42%] max-w-0",
          layout === "narrow" && "w-full max-w-0",
        )}
      >
        {/* The vault above, as two rows can have the same name in different vaults. */}
        <BindingName binding={b} form="stacked">
          <Link
            ref={nameLink}
            to="/o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId"
            params={{ orgSlug, appRegistrationId: app.id, bindingId: b.id }}
            // The whole name only while it's cut: else a screen reader would
            // hear it again after the link's name, as a description.
            title={nameCut ? name : undefined}
            aria-label={bindingLinkLabel(b)}
            className={cx(
              dataLinkStyles,
              "font-mono",
              layout === "narrow" ? "text-xs" : "text-[13px]",
              layout === "wide" && "block w-fit max-w-full truncate",
              // Names may differ only at their ends, and there's less room.
              layout === "narrow" && "line-clamp-3 w-fit [overflow-wrap:anywhere]",
              compact && "[overflow-wrap:anywhere]",
            )}
          >
            {name}
          </Link>
        </BindingName>
        {compact && (
          <div className="mt-2 flex flex-col items-start gap-1.5">
            <div>
              {pills}
              <BindingStateLine binding={b} />
            </div>
            <div>
              <CurrentExpiry binding={b} compact />
            </div>
          </div>
        )}
      </Cell>
      {!compact && (
        <>
          {/* Its line fits, whatever that leaves the name. */}
          <Cell className="min-w-62 align-top">
            {pills}
            <BindingStateLine binding={b} />
          </Cell>
          <Cell className="align-top whitespace-nowrap">
            <CurrentExpiry binding={b} />
          </Cell>
        </>
      )}
      {canManage && (
        <Cell actions className={cx("align-top", stickyActions, marked > 0 && "bg-surface-2!")}>
          <span
            className={cx(
              "inline-flex gap-1",
              // One over the other leaves the name more room, which a Pill
              // under it needs on a phone.
              layout === "wide" ? "items-center" : "flex-col items-end",
            )}
          >
            <WriteNowDialog {...action} returnFocus={menu} onDone={rotationDone} />
            <DropdownMenu
              align="end"
              label={`More actions for ${label}`}
              onOpenChange={setMenuOpen}
              trigger={
                <Button
                  ref={menu}
                  size="sm"
                  variant="ghost"
                  icon={Ellipsis}
                  aria-label={`More actions for ${label}`}
                />
              }
            >
              <RowMenu orgSlug={orgSlug} app={app} binding={b} onOpen={open} />
            </DropdownMenu>
          </span>
          {/* Each stays open, whatever a reload says of the binding. */}
          {dialog === "repair" && <RepairDialog {...action} openedBy={openedBy} />}
          {dialog === "force" && (
            <ForceRotationDialog
              {...action}
              waitSeconds={waitSeconds}
              openedBy={openedBy}
              onDone={rotationDone}
            />
          )}
          {dialog === "update" && (
            <UpdateToDefaultsDialog {...action} policy={policy} openedBy={openedBy} />
          )}
          {dialog === "edit" && (
            <EditBindingDialog
              {...action}
              defaults={defaults}
              policy={policy}
              isAdmin={isAdmin}
              openedBy={openedBy}
            />
          )}
        </Cell>
      )}
    </tr>
  );
}

/** What a row's menu offers. It's mounted while the menu is open. */
function RowMenu({
  orgSlug,
  app,
  binding: b,
  onOpen,
}: {
  orgSlug: string;
  app: AppRegistration;
  binding: RotationBinding;
  onOpen: (dialog: RowDialog) => void;
}) {
  const broken = b.state === "broken";
  // It stays once a reload says the binding isn't, as it may have focus.
  const [wasBroken] = useState(broken);
  const differs = differingValues(b).length > 0;
  // As above.
  const [differed] = useState(differs);
  const rotating = b.rotation !== null;
  return (
    <>
      <DropdownMenuItem asChild>
        <Link
          to="/o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId"
          params={{ orgSlug, appRegistrationId: app.id, bindingId: b.id }}
        >
          <ArrowRight aria-hidden size={15} className="text-fg-3" />
          Open
        </Link>
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      {(broken || wasBroken) && (
        <DropdownMenuItem
          icon={Wrench}
          disabled={!broken}
          onSelect={() => {
            onOpen("repair");
          }}
        >
          Repair…
        </DropdownMenuItem>
      )}
      <DropdownMenuItem
        icon={RotateCw}
        disabled={rotating}
        onSelect={() => {
          onOpen("force");
        }}
      >
        {rotating ? "Rotating…" : "Force rotation…"}
      </DropdownMenuItem>
      {(differs || differed) && (
        <DropdownMenuItem
          icon={ListChecks}
          disabled={!differs}
          onSelect={() => {
            onOpen("update");
          }}
        >
          Update to current defaults…
        </DropdownMenuItem>
      )}
      <DropdownMenuItem
        icon={Pencil}
        onSelect={() => {
          onOpen("edit");
        }}
      >
        Edit…
      </DropdownMenuItem>
    </>
  );
}

/**
 * Whether what ref holds is cut, on one line or after its last line, as its
 * layout or its text, key, changes, or its box is resized, or once fonts
 * arrive.
 */
function useCut(ref: RefObject<HTMLElement | null>, key: string): boolean {
  const [cut, setCut] = useState(false);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const check = () => {
      // A pixel of slack below: a line's height can round up by a fraction.
      setCut(el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight + 1);
    };
    check();
    const resized = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(check);
    resized?.observe(el);
    if ("fonts" in document) void document.fonts.ready.then(check);
    return () => {
      resized?.disconnect();
    };
  }, [ref, key]);
  return cut;
}

/** When its current client secret expires, if it has one that's still in Entra. */
function CurrentExpiry({
  binding: b,
  compact = false,
}: {
  binding: RotationBinding;
  /** Whether it's a Pill alone, under the name. */
  compact?: boolean;
}) {
  const current = currentIsGone(b) ? null : b.currentClientSecret;
  if (b.awaitingFirstClientSecret) {
    return (
      <>
        <Pill tone="outline">None yet</Pill>
        {!compact && (
          <span className="mt-1 block text-xs text-fg-3">
            {b.lastError ? "Its first rotation failed" : "Its first client secret is on its way"}
          </span>
        )}
      </>
    );
  }
  if (!current) {
    return (
      <>
        <Pill tone="outline">None</Pill>
        <span className="mt-1 block text-xs text-fg-3">No current client secret</span>
      </>
    );
  }
  return (
    <>
      <ExpiryPill endAt={current.endAt} />
      {!compact && current.endAt && (
        <span className="mt-1 block text-xs text-fg-3">
          <Time at={current.endAt} />
        </span>
      )}
    </>
  );
}
