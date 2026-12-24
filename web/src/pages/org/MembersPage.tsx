import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { Ellipsis, MailPlus, SearchX, Send, UserMinus } from "lucide-react";
import { useEffect, useId, useRef, useState, type RefObject } from "react";

import type { Invitation, InvitationList, Member, Role } from "../../api/client";
import {
  createInvitation,
  invitationCountQuery,
  invitationListQuery,
  meQuery,
  memberCountQuery,
  memberListQuery,
  patchListedInvitation,
  patchListedMember,
  removeListedMember,
  removeMember,
  resendInvitation,
  revokeInvitation,
  setInvitationRole,
  setMemberRole,
} from "../../api/queries";
import {
  ActionGroup,
  Avatar,
  Button,
  Cell,
  Dialog,
  DialogClose,
  DropdownMenu,
  DropdownMenuItem,
  EmptyState,
  ErrorAlert,
  Field,
  Highlight,
  Input,
  ListBody,
  ListFoot,
  Name,
  PageHeader,
  Pill,
  Radio,
  SearchBox,
  SelectCell,
  SelectionBar,
  Table,
  Tabs,
  Time,
  cx,
  dataLinkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  type Column,
  type PillTone,
  useToast,
} from "../../components/ui";
import {
  openInvitation,
  removeMembers,
  resendInvitations,
  revokeInvitations,
  searchMatchWhat,
} from "../../bulkMembers";
import { BulkLines } from "../../components/BulkActions";
import { useBulkSelection } from "../../components/BulkSelection";
import { CloseMatchesNote, SearchedListStatus } from "../../components/SearchedList";
import { invitationStatusLabel, roleLabel } from "../../labels";
import { cutToMaxLength } from "../../search";
import { usePagedList, type PagedList } from "../../usePagedList";
import { useSearchedList } from "../../useSearchedList";
import { useReplaceSearch } from "../../useUrlSearch";
import { useUrlTab } from "../../useUrlTab";
import { trimmedSearch } from "../../useUrlSearchBox";
import { useSearchBox, type SearchBoxState } from "../../useSearchBox";
import { useWidth } from "../../useWidth";
import { validateMembersSearch, type MembersTab } from "./membersSearch";
import { AdminGate } from "./AdminGate";
import { useOrgSlug } from "./useOrgSlug";

/**
 * An Organization's members and its Invitations, for its Organization
 * admins, in two tabs. Admins change members' roles and remove them, and
 * send, resend and revoke Invitations and change the role they give. Invite
 * is the page's primary action on both tabs. Anyone else gets an
 * explanation, and the page asks the API for nothing it would refuse
 * (ADR-0012).
 */
export function MembersPage() {
  const orgSlug = useOrgSlug();
  return (
    <AdminGate title="Members">
      <AdminMembersPage orgSlug={orgSlug} />
    </AdminGate>
  );
}

/**
 * The Members page as an Organization admin sees it. The member directory
 * is a paged list (lists-at-scale.md §6.1): 25 members by name, searched
 * and ranked by the API, with the rest a Show more away. Its search lives
 * in the URL with the tab, as ?q=…, so Back returns to it.
 */
function AdminMembersPage({ orgSlug }: { orgSlug: string }) {
  const search = validateMembersSearch(useSearch({ strict: false }));
  const [tab, openTab] = useUrlTab(search.tab, "members");
  const replaceSearch = useReplaceSearch();
  // The URL's search is the open tab's.
  const memberQ = tab === "members" ? search.q : undefined;
  const invitationQ = tab === "invitations" ? search.q : undefined;
  // Each only while its tab is open: once another is, the URL is that tab's.
  const box = useSearchBox({
    search: memberQ,
    onSearch: (q) => {
      void replaceSearch(q === undefined ? {} : { q }, { keepScroll: true });
    },
    active: tab === "members",
  });
  const invitationBox = useSearchBox({
    search: invitationQ,
    onSearch: (q) => {
      void replaceSearch(q === undefined ? { tab: "invitations" } : { tab: "invitations", q }, {
        keepScroll: true,
      });
    },
    active: tab === "invitations",
  });
  const paged = usePagedList(
    "members",
    (rows) => memberListQuery(orgSlug, memberQ === undefined ? {} : { q: memberQ }, rows),
    {
      items: (p) => p.members,
      total: (p) => p.total,
      noun: { one: "member", many: "members" },
      id: (m) => m.account.id,
    },
  );
  // What's typed, as it's searched for.
  const typed = trimmedSearch(cutToMaxLength(box.text));
  // The whole directory, which a search is of: the list's own total
  // without one, so the page opens with one request.
  const whole = useQuery({
    ...memberCountQuery(orgSlug, {}),
    enabled: memberQ !== undefined || typed !== undefined,
  });
  const wholeCount = memberQ === undefined ? paged.foot.total : whole.data;
  // The Invitations, a paged list too, newest first (lists-at-scale.md
  // slice 9), loaded with the page, as its tab counts those pending.
  const invitations = usePagedList(
    "invitations",
    (rows) =>
      invitationListQuery(orgSlug, invitationQ === undefined ? {} : { q: invitationQ }, rows),
    {
      items: (p) => p.invitations,
      total: (p) => p.total,
      noun: { one: "Invitation", many: "Invitations" },
      id: (i) => i.id,
    },
  );
  const invitationTyped = trimmedSearch(cutToMaxLength(invitationBox.text));
  // Every Invitation, which a search is of, and those pending, which the
  // tab counts: the list's own counts without a search.
  const allInvitations = useQuery({
    ...invitationCountQuery(orgSlug, {}),
    enabled: invitationQ !== undefined || invitationTyped !== undefined,
  });
  const firstInvitations = invitations.query.isPlaceholderData
    ? undefined
    : invitations.query.data?.pages[0];
  const invitationCounts =
    invitationQ === undefined
      ? firstInvitations && { total: firstInvitations.total, pending: firstInvitations.pending }
      : allInvitations.data;
  const queryClient = useQueryClient();
  const [inviting, setInviting] = useState(false);

  // Opening a tab, from the tabs or a link, shows its list as it is now,
  // as opening the page would: someone may have accepted an Invitation
  // since. The page stays mounted, so this doesn't happen by itself. The
  // member directory, a paged list, loads its first page again when it
  // shows one, and checks it otherwise (lists-at-scale.md §4.5).
  const shownTab = useRef(tab);
  useEffect(() => {
    if (shownTab.current === tab) return;
    shownTab.current = tab;
    void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, tab, "list"] });
    void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, tab, "count"] });
  }, [tab, orgSlug, queryClient]);

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Members"
        description="Everyone in this Organization, and the Invitations to join it. An Organization always keeps at least one Organization admin."
        actions={
          <InviteDialog
            orgSlug={orgSlug}
            open={inviting}
            onOpenChange={setInviting}
            onSent={async () => {
              // The new Invitation is in the Invitations tab, which the
              // page opens by itself, so it changes the entry it's on.
              openTab("invitations", { replace: true });
              await queryClient.invalidateQueries({
                queryKey: ["orgs", orgSlug, "invitations"],
              });
            }}
          />
        }
      />
      <BulkLines orgSlug={orgSlug} of="members" className="mt-4" />
      <Tabs
        label="Members"
        className="mt-4"
        value={tab}
        onValueChange={(v) => {
          openTab(v as MembersTab);
        }}
        tabs={[
          {
            value: "members",
            label: "Members",
            count: wholeCount,
            content: (
              <MembersPanel
                orgSlug={orgSlug}
                q={memberQ}
                box={box}
                typed={typed}
                paged={paged}
                wholeCount={wholeCount}
              />
            ),
          },
          {
            value: "invitations",
            label: "Invitations",
            count: invitationCounts?.pending,
            countLabel: "pending",
            content: (
              <InvitationsPanel
                orgSlug={orgSlug}
                q={invitationQ}
                box={invitationBox}
                typed={invitationTyped}
                paged={invitations}
                wholeCount={invitationCounts?.total}
              />
            ),
          },
        ]}
      />
    </main>
  );
}

/**
 * Under 640px of the table's own width, the role and last sign-in go under
 * the name, on one line, so the table never scrolls sideways
 * (lists-at-scale.md §4.6, §6.1).
 */
const compactBelow = 640;

function columnsFor(compact: boolean): Column[] {
  return compact
    ? ["Name", { label: "Actions", kind: "actions", className: stickyActionsHead }]
    : [
        "Name",
        "Role",
        "Last sign-in",
        { label: "Actions", kind: "actions", className: stickyActionsHead },
      ];
}

/**
 * The Members tab: a page of members at a time, searched by name, email or
 * username (lists-at-scale.md §6.1). The API searches, ranks and pages;
 * while it answers, the rows on screen narrow at once by the same rules.
 */
function MembersPanel({
  orgSlug,
  q,
  box,
  typed,
  paged,
  wholeCount,
}: {
  orgSlug: string;
  /** The URL's search. */
  q: string | undefined;
  box: SearchBoxState;
  /** What's typed, as it's searched for. */
  typed: string | undefined;
  paged: PagedList<Member, { closeMatches: boolean; members: Member[] }>;
  /** How many members the Organization has, once known. */
  wholeCount: number | undefined;
}) {
  const queryClient = useQueryClient();
  const me = useQuery(meQuery);
  const list = paged.query;
  const total = paged.foot.total;
  // While a search is out, the rows on screen narrow at once (§5.1).
  const shown = useSearchedList(paged, {
    q,
    typed,
    fields: (m) => [m.account.displayName, m.account.email, m.account.username],
  });
  const members = shown.items;

  const root = useRef<HTMLDivElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const width = useWidth(root);
  const compact = width > 0 && width < compactBelow;
  const columns = columnsFor(compact);

  // Selection (bulk-actions.md slice 8): Remove from the Organization, of
  // the rows ticked or every member that matches the search.
  const myId = me.data?.account.id;
  const bulk = useBulkSelection<Member>({
    orgSlug,
    queryKey: memberListQuery(orgSlug, q === undefined ? {} : { q }, paged.foot.rows).queryKey,
    rows: members,
    id: (m) => m.account.id,
    total,
    what: searchMatchWhat(q),
    plural: "members",
    actions: [
      { ...removeMembers, applies: (m) => removeMembers.applies({ self: m.account.id === myId }) },
    ],
    query: (except) => ({ memberQuery: q === undefined ? {} : { q }, except }),
    afterStart: () => root.current?.querySelector<HTMLElement>("thead input[type=checkbox]"),
  });
  const status = (covered: boolean) => (
    <SearchedListStatus
      list={shown}
      paged={paged}
      noun="member"
      whole={wholeCount}
      covered={covered}
    />
  );

  // A change to your own role or membership changes what you can see.
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug] }),
      queryClient.invalidateQueries({ queryKey: ["me"] }),
    ]);
  const removeMutation = useMutation({
    mutationFn: (accountId: string) => removeMember(orgSlug, accountId),
    onSuccess: async (_, accountId) => {
      // Gone at once, however many pages are shown, before the list is checked.
      removeListedMember(queryClient, orgSlug, accountId);
      await refresh();
    },
  });
  const busy = removeMutation.isPending;

  return (
    <>
      <ErrorAlert error={removeMutation.error} />
      <SearchBox
        box={box}
        label="Search members"
        placeholder="Search members…"
        searching={shown.searching}
        inputRef={searchInput}
      />
      <div ref={root} className="mt-4">
        <ErrorAlert error={list.error} />
        <SelectionBar
          status={status}
          words={bulk.words}
          label="Actions for the selected members"
          actions={bulk.barActions}
          onSelectAll={bulk.selection.selectAllMatching}
          onClear={bulk.selection.clear}
        />
        {bulk.dialog}
        <ListBody
          rows={members}
          failed={list.isError}
          head={[{ label: "Select", hidden: true, className: "w-10" }, ...columns]}
          label="Members"
          loading="Loading members…"
          empty={
            !shown.narrowed &&
            q !== undefined && (
              <EmptyState
                icon={SearchX}
                title={`No member matches “${q}”`}
                action={
                  <Button
                    variant="primary"
                    size="sm"
                    onClick={() => {
                      // Its button goes with the message: focus goes back to the box, as from the ✕.
                      box.clear();
                      searchInput.current?.focus();
                    }}
                  >
                    Clear search
                  </Button>
                }
              >
                The search looks at names, email addresses and usernames.
              </EmptyState>
            )
          }
        >
          {(members) => (
            <>
              <CloseMatchesNote list={shown} />
              <Table
                head={columns}
                label="Members"
                selection={{
                  head: bulk.selection.head,
                  label: `Select all ${members.length.toLocaleString()} shown`,
                  onToggle: bulk.selection.toggleShown,
                }}
              >
                {members.map((m) => (
                  <MemberRow
                    key={m.account.id}
                    member={m}
                    selected={bulk.selection.isSelected(m.account.id)}
                    onSelect={(on, shift) => {
                      bulk.selection.toggle(m.account.id, on, shift);
                    }}
                    self={m.account.id === me.data?.account.id}
                    busy={busy}
                    compact={compact}
                    mark={shown.mark}
                    onRole={async (role) => {
                      const changed = await setMemberRole(orgSlug, m.account.id, role);
                      // In its row at once, however many pages are shown,
                      // before the list is checked (lists-at-scale.md §4.5).
                      patchListedMember(queryClient, orgSlug, changed, { own: true });
                      await refresh();
                    }}
                    onRemove={() => {
                      removeMutation.mutate(m.account.id);
                    }}
                  />
                ))}
              </Table>
            </>
          )}
        </ListBody>
        {!shown.narrowed && <ListFoot foot={paged.foot} />}
      </div>
    </>
  );
}

function MemberRow({
  member,
  selected,
  onSelect,
  self,
  busy,
  compact,
  mark,
  onRole,
  onRemove,
}: {
  member: Member;
  /** Whether it's ticked. */
  selected: boolean;
  /** Ticks or unticks it; shift, with Shift held, the rows between (bulk-actions.md §5). */
  onSelect: (on: boolean, shift: boolean) => void;
  /** Whether it's the signed-in Account's own row. */
  self: boolean;
  busy: boolean;
  /** Whether the role and last sign-in go under the name. */
  compact: boolean;
  /** What to mark in the name and the line under it: the search, or nothing for close matches. */
  mark: string | undefined;
  onRole: (role: Role) => Promise<void>;
  onRemove: () => void;
}) {
  const orgSlug = useOrgSlug();
  const { account, role } = member;
  const detail = account.email ?? account.username;
  return (
    <tr data-selected={selected || undefined}>
      <SelectCell
        checked={selected}
        label={`Select ${account.displayName}`}
        onChange={onSelect}
        top={compact}
      />
      <Cell className={cx(compact && "w-full")}>
        <div className="flex items-center gap-2.5">
          <Avatar name={account.displayName} size="sm" />
          <div className="min-w-0">
            {/* A name column that can run short of room (direction.md, Names).
                Under 640px it has the row to itself, but for the box and the
                ⋯, and no minimum, so a 320px phone doesn't scroll sideways. */}
            <Name className={compact ? undefined : "min-w-40"} anywhere>
              <Link
                to="/o/$orgSlug/members/$accountId"
                params={{ orgSlug, accountId: account.id }}
                className={cx("font-medium [&_mark]:text-fg", dataLinkStyles)}
              >
                <Highlight text={account.displayName} query={mark ?? ""} />
              </Link>
            </Name>
            {detail && (
              // A mark's text on this --fg-3 line is --fg-2, which reads on --surface-3.
              <span className="block text-xs text-fg-3 [overflow-wrap:anywhere] [&_mark]:text-fg-2">
                <Highlight text={detail} query={mark ?? ""} />
              </span>
            )}
            {compact && (
              <span className="block text-xs whitespace-normal text-fg-2">
                <span className="font-medium">{roleLabel[role]}</span>
                {" · Last sign-in "}
                <Time at={member.lastSignInAt} dateOnly />
              </span>
            )}
          </div>
        </div>
      </Cell>
      {!compact && (
        <>
          <Cell>
            <Pill tone={role === "admin" ? "accent" : "neutral"}>{roleLabel[role]}</Pill>
          </Cell>
          <Cell className="whitespace-nowrap text-fg-2">
            <Time at={member.lastSignInAt} />
          </Cell>
        </>
      )}
      <Cell actions className={stickyActions}>
        <MemberActions
          member={member}
          self={self}
          busy={busy}
          compact={compact}
          onRole={onRole}
          onRemove={onRemove}
        />
      </Cell>
    </tr>
  );
}

/**
 * A member's one text action, which changes their role once a dialog has
 * asked, and a menu with Remove. Under 640px (compact), the role change is
 * in the menu too, so the row keeps only its ⋯, as a phone has no room for
 * the button beside the name.
 */
function MemberActions({
  member,
  self,
  busy,
  compact,
  onRole,
  onRemove,
}: {
  member: Member;
  self: boolean;
  busy: boolean;
  compact: boolean;
  onRole: (role: Role) => Promise<void>;
  onRemove: () => void;
}) {
  const { account, role } = member;
  const name = account.displayName;
  const to: Role = role === "admin" ? "member" : "admin";
  const [removing, setRemoving] = useState(false);
  // The role the open role change dialog gives, fixed as it opens, so a
  // reload under it can't change what's sent; null while it's closed.
  const [giving, setGiving] = useState<Role | null>(null);
  const menuButton = useRef<HTMLButtonElement>(null);
  const actionLabel = role === "admin" ? "Make member" : "Make Organization admin";
  return (
    <div className="inline-flex items-center gap-1">
      <RoleChangeDialog
        name={name}
        self={self}
        to={to}
        giving={giving}
        onGivingChange={setGiving}
        disabled={busy}
        returnFocus={menuButton}
        // Its name, "Make member: <name>", starts with what it shows.
        trigger={compact ? undefined : { label: `${actionLabel}: ${name}`, text: actionLabel }}
        onConfirm={onRole}
      />
      <DropdownMenu
        align="end"
        label={`More actions for ${name}`}
        trigger={
          <Button
            ref={menuButton}
            size="sm"
            variant="ghost"
            icon={Ellipsis}
            disabled={busy}
            aria-label={`More actions for ${name}`}
          />
        }
      >
        {compact && (
          <DropdownMenuItem
            onSelect={() => {
              setGiving(to);
            }}
          >
            {actionLabel}…
          </DropdownMenuItem>
        )}
        <DropdownMenuItem
          danger
          icon={UserMinus}
          onSelect={() => {
            setRemoving(true);
          }}
        >
          Remove…
        </DropdownMenuItem>
      </DropdownMenu>
      <Dialog
        open={removing}
        onOpenChange={setRemoving}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          if (menuButton.current?.isConnected) {
            menuButton.current.focus();
          } else {
            // The row has gone: focus the page's title instead.
            focusPageTitle();
          }
        }}
        title={`Remove ${name}?`}
        description={`${name} loses access to this Organization and leaves every Team they’re on. If they’re the last Team owner of one, open them from the list instead, to choose who replaces them.`}
        footer={
          <>
            <DialogClose>
              <Button>Cancel</Button>
            </DialogClose>
            <Button
              variant="danger-solid"
              disabled={busy}
              onClick={() => {
                setRemoving(false);
                onRemove();
              }}
            >
              Remove {name}
            </Button>
          </>
        }
      />
    </div>
  );
}

/** Focuses the page's title, made focusable from script only. */
function focusPageTitle(options?: FocusOptions) {
  const title = document.querySelector<HTMLElement>("main h1");
  if (title) {
    title.tabIndex = -1;
    title.focus(options);
  }
}

/**
 * Asks before changing a member's Organization role, saying what it gives
 * or takes away, and, for your own, that you can't undo it. A failure shows
 * in the dialog; a success closes it, with a toast. Cancel, Escape and the
 * backdrop send nothing. Its trigger, the row's button, opens it; without
 * one, as under 640px, the row's menu does, setting giving. Focus goes back
 * to the trigger as it closes, else to returnFocus, the row's ⋯, or, once
 * the row has gone, as after making yourself a member, which closes this
 * page, to the page's title.
 */
function RoleChangeDialog({
  name,
  self,
  to,
  giving,
  onGivingChange,
  disabled,
  trigger,
  returnFocus,
  onConfirm,
}: {
  name: string;
  /** Whether it's your own role. */
  self: boolean;
  /** The role it gives them. */
  to: Role;
  /** The role the open dialog gives, fixed as it opens, or null while it's closed. */
  giving: Role | null;
  onGivingChange: (giving: Role | null) => void;
  disabled: boolean;
  /** The button that opens it, if it has one: its name and what it shows. */
  trigger?: { label: string; text: string };
  /** Where focus goes as it closes, without a trigger. */
  returnFocus: RefObject<HTMLElement | null>;
  onConfirm: (role: Role) => Promise<void>;
}) {
  const toast = useToast();
  const triggerRef = useRef<HTMLButtonElement>(null);
  const change = useMutation({
    mutationFn: onConfirm,
    onSuccess: (_, role) => {
      onGivingChange(null);
      toast.show({
        title:
          role === "admin"
            ? `Made ${name} an Organization admin.`
            : self
              ? "You’re no longer an Organization admin."
              : `${name} is no longer an Organization admin.`,
      });
    },
  });
  const shown = giving ?? to;
  const verb =
    shown === "admin"
      ? `Make ${name} an Organization admin`
      : self
        ? "Make yourself a member"
        : `Make ${name} a member`;
  return (
    <Dialog
      open={giving !== null}
      onOpenChange={(open) => {
        // Not while it's being sent: the dialog shows how that ends.
        if (change.isPending) return;
        if (open) {
          change.reset();
          onGivingChange(to);
        } else {
          change.reset();
          onGivingChange(null);
        }
      }}
      onCloseAutoFocus={(event) => {
        if (triggerRef.current?.isConnected) return;
        event.preventDefault();
        if (returnFocus.current?.isConnected) {
          returnFocus.current.focus();
        } else {
          focusPageTitle();
        }
      }}
      trigger={
        trigger && (
          <Button
            ref={triggerRef}
            size="sm"
            variant="ghost"
            disabled={disabled}
            aria-label={trigger.label}
          >
            {trigger.text}
          </Button>
        )
      }
      title={`${verb}?`}
      description={
        shown === "admin"
          ? `As an Organization admin, ${name} can manage this Organization’s members, Entra tenants, Key Vaults, defaults and mail configuration, and act as a Team owner of any of its Teams.`
          : self
            ? "You’ll stay a member of this Organization and keep your Team roles, but you’ll no longer be an Organization admin: you can’t manage its members, Entra tenants, Key Vaults, defaults or mail configuration, or act as a Team owner of Teams you don’t own, and you’ll no longer see this page. Another Organization admin can make you one again."
            : `${name} stays a member of this Organization and keeps their Team roles, but is no longer an Organization admin: they can’t manage its members, Entra tenants, Key Vaults, defaults or mail configuration, or act as a Team owner of Teams they don’t own.`
      }
      footer={
        <>
          <DialogClose>
            <Button disabled={change.isPending}>Cancel</Button>
          </DialogClose>
          <Button
            // One press undoes it, so it's not a red verb, unless it's your
            // own admin role, which you can't give yourself back.
            variant={shown === "member" && self ? "danger-solid" : "primary"}
            disabled={disabled}
            loading={change.isPending}
            // Focus stays on it while it's sent, and after a failure.
            keepFocus
            onClick={() => {
              if (!change.isPending) change.mutate(shown);
            }}
          >
            {verb}
          </Button>
        </>
      }
    >
      {/* Nothing until a try fails, so the dialog has no empty body. */}
      {change.error ? <ErrorAlert error={change.error} /> : undefined}
    </Dialog>
  );
}

const statusTones: Record<Invitation["status"], PillTone> = {
  pending: "warning",
  expired: "neutral",
  accepted: "success",
  declined: "neutral",
  revoked: "danger",
};

function invitationColumns(compact: boolean): Column[] {
  return compact
    ? ["Email", { label: "Actions", kind: "actions", className: stickyActionsHead }]
    : [
        "Email",
        "Role",
        "Status",
        "Invited by",
        "Expires",
        { label: "Actions", kind: "actions", className: stickyActionsHead },
      ];
}

/**
 * The Invitations tab: a page of Invitations at a time, newest first,
 * searched by email address (lists-at-scale.md §5.7, slice 9), with Resend,
 * a role change and Revoke while one is open. The API searches, ranks and
 * pages; while it answers, the rows on screen narrow at once by the same
 * rules.
 */
function InvitationsPanel({
  orgSlug,
  q,
  box,
  typed,
  paged,
  wholeCount,
}: {
  orgSlug: string;
  /** The URL's search. */
  q: string | undefined;
  box: SearchBoxState;
  /** What's typed, as it's searched for. */
  typed: string | undefined;
  paged: PagedList<Invitation, InvitationList>;
  /** How many Invitations the Organization has, once known. */
  wholeCount: number | undefined;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const list = paged.query;
  const total = paged.foot.total;
  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "invitations"] });
  // Each answers the Invitation, which goes in its row at once, however
  // many pages are shown, before the list and its counts are checked.
  const changed = async (invitation: Invitation) => {
    patchListedInvitation(queryClient, orgSlug, invitation);
    await refresh();
  };
  const resend = useMutation({
    mutationFn: (id: string) => resendInvitation(orgSlug, id),
    onSuccess: changed,
  });
  const revoke = useMutation({
    mutationFn: (id: string) => revokeInvitation(orgSlug, id),
    onSuccess: changed,
  });
  const changeRole = useMutation({
    mutationFn: ({ id, role }: { id: string; role: Role }) => setInvitationRole(orgSlug, id, role),
    onSuccess: async (invitation) => {
      toast.show({
        title: `The Invitation to ${invitation.email} now makes them an ${orgRoleName[invitation.role]}.`,
      });
      await changed(invitation);
    },
  });
  // Each action shows its own failure, not the one before's.
  const clearErrors = () => {
    resend.reset();
    revoke.reset();
    changeRole.reset();
  };

  // While a search is out, the rows on screen narrow at once (§5.1).
  const shown = useSearchedList(paged, { q, typed, fields: (i) => [i.email] });
  const invitations = shown.items;

  const root = useRef<HTMLDivElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const width = useWidth(root);
  const compact = width > 0 && width < compactBelow;
  const columns = invitationColumns(compact);

  // Selection (bulk-actions.md slice 8): Resend and Revoke, of the rows
  // ticked or every Invitation that matches the search.
  const bulk = useBulkSelection<Invitation>({
    orgSlug,
    queryKey: invitationListQuery(orgSlug, q === undefined ? {} : { q }, paged.foot.rows).queryKey,
    rows: invitations,
    id: (i) => i.id,
    total,
    what: searchMatchWhat(q),
    plural: "Invitations",
    actions: [resendInvitations, revokeInvitations],
    query: (except) => ({ invitationQuery: q === undefined ? {} : { q }, except }),
    afterStart: () => root.current?.querySelector<HTMLElement>("thead input[type=checkbox]"),
  });
  const status = (covered: boolean) => (
    <SearchedListStatus
      list={shown}
      paged={paged}
      noun="Invitation"
      whole={wholeCount}
      covered={covered}
    />
  );

  return (
    <>
      <ErrorAlert error={resend.error ?? revoke.error ?? changeRole.error} />
      <SearchBox
        box={box}
        label="Search Invitations"
        placeholder="Search Invitations…"
        searching={shown.searching}
        inputRef={searchInput}
      />
      <div ref={root} className="mt-4">
        <ErrorAlert error={list.error} />
        <SelectionBar
          status={status}
          words={bulk.words}
          label="Actions for the selected Invitations"
          actions={bulk.barActions}
          onSelectAll={bulk.selection.selectAllMatching}
          onClear={bulk.selection.clear}
        />
        {bulk.dialog}
        <ListBody
          rows={invitations}
          failed={list.isError}
          head={[{ label: "Select", hidden: true, className: "w-10" }, ...columns]}
          label="Invitations"
          loading="Loading Invitations…"
          empty={
            shown.narrowed ? undefined : q === undefined ? (
              <EmptyState icon={MailPlus} title="No Invitations yet">
                Invite someone to let them join this Organization. They sign in with Entra and
                accept it from their Account page.
              </EmptyState>
            ) : (
              <EmptyState
                icon={SearchX}
                title={`No Invitation matches “${q}”`}
                action={
                  <Button
                    variant="primary"
                    size="sm"
                    onClick={() => {
                      // Its button goes with the message: focus goes back to the box, as from the ✕.
                      box.clear();
                      searchInput.current?.focus();
                    }}
                  >
                    Clear search
                  </Button>
                }
              >
                The search looks at email addresses.
              </EmptyState>
            )
          }
        >
          {(invitations) => (
            <>
              <CloseMatchesNote list={shown} />
              <Table
                head={columns}
                label="Invitations"
                selection={{
                  head: bulk.selection.head,
                  label: `Select all ${invitations.length.toLocaleString()} shown`,
                  onToggle: bulk.selection.toggleShown,
                }}
              >
                {invitations.map((inv) => (
                  <InvitationRow
                    key={inv.id}
                    invitation={inv}
                    selected={bulk.selection.isSelected(inv.id)}
                    onSelect={(on, shift) => {
                      bulk.selection.toggle(inv.id, on, shift);
                    }}
                    compact={compact}
                    mark={shown.mark}
                    busy={resend.isPending || revoke.isPending || changeRole.isPending}
                    changingRole={changeRole.isPending && changeRole.variables.id === inv.id}
                    onResend={() => {
                      clearErrors();
                      resend.mutate(inv.id);
                    }}
                    onRole={(role) => {
                      clearErrors();
                      changeRole.mutate({ id: inv.id, role });
                    }}
                    onRevoke={() => {
                      clearErrors();
                      revoke.mutate(inv.id);
                    }}
                  />
                ))}
              </Table>
            </>
          )}
        </ListBody>
        {!shown.narrowed && <ListFoot foot={paged.foot} />}
      </div>
    </>
  );
}

function InvitationRow({
  invitation: inv,
  selected,
  onSelect,
  compact,
  mark,
  busy,
  changingRole,
  onResend,
  onRole,
  onRevoke,
}: {
  invitation: Invitation;
  /** Whether it's ticked. */
  selected: boolean;
  /** Ticks or unticks it; shift, with Shift held, the rows between (bulk-actions.md §5). */
  onSelect: (on: boolean, shift: boolean) => void;
  /** Whether the status, the role, who sent it and when it expires go under the address. */
  compact: boolean;
  /** What to mark in the address: the search, or nothing for close matches. */
  mark: string | undefined;
  busy: boolean;
  /** Whether its own role is being changed. */
  changingRole: boolean;
  onResend: () => void;
  onRole: (role: Role) => void;
  onRevoke: () => void;
}) {
  const open = openInvitation(inv);
  const status = (
    <Pill tone={statusTones[inv.status]} dot>
      {invitationStatusLabel[inv.status]}
    </Pill>
  );
  const role = (
    <Pill tone={inv.role === "admin" ? "accent" : "neutral"}>{roleLabel[inv.role]}</Pill>
  );
  return (
    <tr data-selected={selected || undefined}>
      <SelectCell
        checked={selected}
        label={`Select the Invitation to ${inv.email}`}
        onChange={onSelect}
        top={compact}
      />
      <Cell className={cx("[overflow-wrap:anywhere]", compact ? "w-full" : "min-w-48")}>
        <span className="font-medium">
          <Highlight text={inv.email} query={mark ?? ""} />
        </span>
        {compact && (
          <span className="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs text-fg-2">
            {status}
            {role}
            <span>
              {"Invited by "}
              {inv.invitedBy.displayName}
              {open && (
                <>
                  {" · Expires "}
                  <Time at={inv.expiresAt} dateOnly />
                </>
              )}
            </span>
          </span>
        )}
      </Cell>
      {!compact && (
        <>
          <Cell>{role}</Cell>
          <Cell>{status}</Cell>
          <Cell>{inv.invitedBy.displayName}</Cell>
          <Cell className="whitespace-nowrap text-fg-2 tabular-nums">
            {open ? <Time at={inv.expiresAt} /> : "—"}
          </Cell>
        </>
      )}
      <Cell actions className={stickyActions}>
        {open && (
          <InvitationActions
            invitation={inv}
            busy={busy}
            compact={compact}
            changingRole={changingRole}
            onResend={onResend}
            onRole={onRole}
            onRevoke={onRevoke}
          />
        )}
      </Cell>
    </tr>
  );
}

/**
 * An open Invitation's Resend, and a menu with its role change, which asks
 * nothing first, as it can be changed back until it's accepted, and Revoke,
 * which does.
 */
function InvitationActions({
  invitation: inv,
  busy,
  compact,
  changingRole,
  onResend,
  onRole,
  onRevoke,
}: {
  invitation: Invitation;
  busy: boolean;
  compact: boolean;
  changingRole: boolean;
  onResend: () => void;
  onRole: (role: Role) => void;
  onRevoke: () => void;
}) {
  const other: Role = inv.role === "admin" ? "member" : "admin";
  // The role the menu gives, fixed as it opens, so a reload under it can't
  // change what's sent.
  const [to, setTo] = useState(other);
  const [revoking, setRevoking] = useState(false);
  const revoked = useRef(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  const menuLabel = `More actions for ${inv.email}`;
  return (
    // Under 640px Resend goes over the ⋯, so the address keeps the room the
    // box column takes on a 320px phone.
    <ActionGroup stacked={compact}>
      <Button
        size="sm"
        disabled={busy}
        aria-label={`Resend the Invitation to ${inv.email}`}
        onClick={onResend}
      >
        Resend
      </Button>
      <DropdownMenu
        align="end"
        label={menuLabel}
        onOpenChange={(open) => {
          if (open) setTo(other);
        }}
        trigger={
          <Button
            ref={menuButton}
            size="sm"
            variant="ghost"
            icon={Ellipsis}
            // Focus goes back to it as a role change starts, and stays.
            loading={changingRole}
            keepFocus
            className={compact ? "justify-self-end" : undefined}
            disabled={busy && !changingRole}
            aria-label={menuLabel}
          />
        }
      >
        <DropdownMenuItem
          disabled={busy}
          onSelect={() => {
            onRole(to);
          }}
        >
          Make {orgRoleName[to]}
        </DropdownMenuItem>
        <DropdownMenuItem
          danger
          disabled={busy}
          onSelect={() => {
            revoked.current = false;
            setRevoking(true);
          }}
        >
          Revoke…
        </DropdownMenuItem>
      </DropdownMenu>
      <Dialog
        open={revoking}
        onOpenChange={setRevoking}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          // Once revoked, the row has no actions, so focus goes to the
          // page's title, without scrolling up to it.
          if (revoked.current) focusPageTitle({ preventScroll: true });
          else menuButton.current?.focus();
        }}
        title={`Revoke the Invitation to ${inv.email}?`}
        description={`Its link stops working, so ${inv.email} can’t use it to join. You can send a new Invitation later.`}
        footer={
          <>
            <DialogClose>
              <Button>Cancel</Button>
            </DialogClose>
            <Button
              variant="danger-solid"
              disabled={busy}
              onClick={() => {
                revoked.current = true;
                setRevoking(false);
                onRevoke();
              }}
            >
              Revoke the Invitation to {inv.email}
            </Button>
          </>
        }
      />
    </ActionGroup>
  );
}

/** An Organization's roles by their whole names, where "Member" alone could be a Team's. */
const orgRoleName: Record<Role, string> = {
  admin: "Organization admin",
  member: "Organization member",
};

/** What each role lets the invitee do, under its name in the Invite dialog. */
const roleHelp: Record<Role, string> = {
  member: "Sees its app registrations and Teams, and can create Teams or ask to join them.",
  admin:
    "Also manages its members, Entra tenants, Key Vaults, defaults and mail configuration, and can act as a Team owner of any Team.",
};

/**
 * Invite opens it: the address to invite, the role they get, and Send
 * Invitation. It opens on Organization member every time, so an Organization
 * admin is always a choice made for this Invitation.
 */
function InviteDialog({
  orgSlug,
  open,
  onOpenChange,
  onSent,
}: {
  orgSlug: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSent: () => Promise<void>;
}) {
  const formId = useId();
  const roleName = useId();
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<Role>("member");
  const invite = useMutation({
    mutationFn: () => createInvitation(orgSlug, email, role),
    onSuccess: async () => {
      setEmail("");
      onOpenChange(false);
      await onSent();
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) setRole("member");
        else invite.reset();
        onOpenChange(next);
      }}
      trigger={
        <Button variant="primary" icon={MailPlus}>
          Invite
        </Button>
      }
      title="Invite someone"
      description="Lookout emails them an Invitation to this Organization, which they accept from their Account page. It expires after 14 days."
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            icon={Send}
            loading={invite.isPending}
            loadingLabel="Sending…"
          >
            Send Invitation
          </Button>
        </>
      }
    >
      <form
        id={formId}
        aria-label="Invite someone"
        onSubmit={(e) => {
          e.preventDefault();
          invite.mutate();
        }}
      >
        <Field
          label="Email address"
          help="Their UPN (user principal name): the address they sign in to Entra with."
        >
          <Input
            type="email"
            required
            value={email}
            onChange={(e) => {
              setEmail(e.target.value);
            }}
            placeholder="someone@contoso.example"
          />
        </Field>
        <fieldset className="mt-4 flex flex-col gap-3">
          <legend className="mb-2 text-xs font-medium text-fg-2">Role</legend>
          {(["member", "admin"] as const).map((r) => (
            <Radio
              key={r}
              name={roleName}
              label={orgRoleName[r]}
              help={roleHelp[r]}
              checked={role === r}
              onChange={() => {
                setRole(r);
              }}
            />
          ))}
        </fieldset>
        <ErrorAlert error={invite.error} />
      </form>
    </Dialog>
  );
}
