import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { Ellipsis, MailPlus, Search, SearchX, Send, UserMinus } from "lucide-react";
import { useEffect, useEffectEvent, useId, useRef, useState, type ReactNode } from "react";

import type { Invitation, Member, Role } from "../../api/client";
import {
  createInvitation,
  invitationsQuery,
  meQuery,
  membersQuery,
  orgQuery,
  removeMember,
  resendInvitation,
  revokeInvitation,
  setMemberRole,
} from "../../api/queries";
import {
  ActionGroup,
  Avatar,
  Button,
  Callout,
  Cell,
  ConfirmDialog,
  Dialog,
  DialogClose,
  DropdownMenu,
  DropdownMenuItem,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  ListStatus,
  Loading,
  PageHeader,
  Pill,
  SkeletonRows,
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
import { invitationStatusLabel, roleLabel } from "../../labels";
import { useReplaceSearch } from "../../useUrlSearch";
import { useUrlTab } from "../../useUrlTab";
import { trimmedSearch, useUrlSearchBox } from "../../useUrlSearchBox";
import { MAX_MEMBER_SEARCH_LENGTH, validateMembersSearch, type MembersTab } from "./membersSearch";

/** How long the search waits for typing to pause before it changes the URL. */
const SEARCH_DEBOUNCE_MS = 300;
import { useOrgSlug } from "./useOrgSlug";

/**
 * An Organization's members and its Invitations, for its Organization
 * admins, in two tabs. Admins change members' roles and remove them, and
 * send, resend and revoke Invitations. Invite is the page's primary action
 * on both tabs. Anyone else gets an explanation, and the page asks the API
 * for nothing it would refuse (ADR-0012).
 */
export function MembersPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  const [tab, openTab] = useUrlTab(
    validateMembersSearch(useSearch({ strict: false })).tab,
    "members",
  );
  const members = useQuery({ ...membersQuery(orgSlug), enabled: isAdmin });
  const invitations = useQuery({ ...invitationsQuery(orgSlug), enabled: isAdmin });
  const queryClient = useQueryClient();
  const [inviting, setInviting] = useState(false);

  // Opening a tab, from the tabs or a link, shows its list as it is now,
  // as opening the page would: someone may have accepted an Invitation
  // since. The page stays mounted, so this doesn't happen by itself.
  const shownTab = useRef(tab);
  useEffect(() => {
    if (shownTab.current === tab) return;
    shownTab.current = tab;
    void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, tab], exact: true });
  }, [tab, orgSlug, queryClient]);

  // Nothing for admins only until the role is known.
  if (!org.data) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title="Members" />
        <ErrorAlert error={org.error} />
        {!org.isError && <Loading />}
      </main>
    );
  }
  if (!isAdmin) return <AdminsOnly title="Members" />;

  const pending = invitations.data?.filter((i) => i.status === "pending").length;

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
            count: members.data?.length,
            content: <MembersPanel orgSlug={orgSlug} members={members} open={tab === "members"} />,
          },
          {
            value: "invitations",
            label: "Invitations",
            count: pending,
            countLabel: "pending",
            content: <InvitationsPanel orgSlug={orgSlug} invitations={invitations} />,
          },
        ]}
      />
    </main>
  );
}

/**
 * What a page for Organization admins shows anyone else, instead of asking
 * for what the API would refuse (ADR-0012): by default, the member
 * directory's explanation, or children's.
 */
export function AdminsOnly({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader title={title} />
      <Callout tone="info">
        {children ?? (
          <p>
            Only Organization admins can see the Organization’s members and Invitations. Ask an
            Organization admin to invite someone. To add someone to a Team you own, use Add a member
            on the Team’s page, which finds them by name.
          </p>
        )}
      </Callout>
    </main>
  );
}

/** Whether a member's name, email or username contains the search, ignoring case. */
function matches(member: Member, search: string): boolean {
  const { displayName, email, username } = member.account;
  return [displayName, email, username].some((v) => v?.toLocaleLowerCase().includes(search));
}

/**
 * The Members tab: every member, filtered by a search as you type. The
 * search lives in the URL with the tab, as ?q=…, which follows once typing
 * pauses, so Back returns to it.
 */
function MembersPanel({
  orgSlug,
  members,
  open,
}: {
  orgSlug: string;
  members: UseQueryResult<Member[]>;
  /** Whether its tab is the open one. */
  open: boolean;
}) {
  const queryClient = useQueryClient();
  const me = useQuery(meQuery);
  const q = validateMembersSearch(useSearch({ strict: false })).q;
  const {
    text: search,
    setText: setSearch,
    typed,
    sent,
    composition,
  } = useUrlSearchBox(q, (text) => trimmedSearch(text.slice(0, MAX_MEMBER_SEARCH_LENGTH)));
  const needle = search.trim().toLocaleLowerCase();
  const searchInput = useRef<HTMLInputElement>(null);
  const replaceSearch = useReplaceSearch();
  const commitNow = () => {
    sent(typed);
    void replaceSearch(typed === undefined ? {} : { q: typed }, { keepScroll: true });
  };
  const commit = useEffectEvent(commitNow);
  // Only while its tab is open: once another is, the URL is that tab's.
  useEffect(() => {
    if (!open || typed === q) return;
    const timer = setTimeout(commit, SEARCH_DEBOUNCE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [open, typed, q]);

  // A change to your own role or membership changes what you can see.
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug] }),
      queryClient.invalidateQueries({ queryKey: ["me"] }),
    ]);
  const removeMutation = useMutation({
    mutationFn: (accountId: string) => removeMember(orgSlug, accountId),
    onSuccess: refresh,
  });
  const busy = removeMutation.isPending;
  const head: Column[] = [
    "Name",
    "Role",
    "Last sign-in",
    { label: "Actions", kind: "actions", className: stickyActionsHead },
  ];
  const all = members.data;
  const shown = all && (needle === "" ? all : all.filter((m) => matches(m, needle)));

  return (
    <>
      <ErrorAlert error={removeMutation.error} />
      <ErrorAlert error={members.error} />
      {!members.isError && (
        <>
          <div className="relative mb-2.5 sm:max-w-[280px]">
            <Search
              aria-hidden
              size={15}
              className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-fg-3"
            />
            <Input
              ref={searchInput}
              type="search"
              aria-label="Search members"
              placeholder="Name, email or username…"
              value={search}
              maxLength={MAX_MEMBER_SEARCH_LENGTH}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => {
                setSearch(e.target.value);
              }}
              {...composition}
              // Leaving the box, such as for a link or a tab, puts what's
              // typed in the URL at once, so the entry keeps it.
              onBlur={() => {
                if (open && typed !== q) commitNow();
              }}
              className="pl-8"
            />
          </div>
          <ListStatus
            count={shown?.length}
            of={needle === "" ? undefined : all?.length}
            noun="member"
            qualifiers={[needle !== "" && `“${search.trim()}”`]}
          />
          {shown?.length === 0 ? (
            <EmptyState
              icon={SearchX}
              title="No members match"
              action={
                <Button
                  variant="primary"
                  size="sm"
                  onClick={() => {
                    // Its button goes with the message: focus goes back to the box.
                    setSearch("");
                    searchInput.current?.focus();
                  }}
                >
                  Clear search
                </Button>
              }
            >
              No member’s name, email or username contains “{search.trim()}”.
            </EmptyState>
          ) : (
            <Table head={head} label="Members">
              {shown === undefined ? (
                <SkeletonRows columns={head.length} />
              ) : (
                shown.map((m) => (
                  <MemberRow
                    key={m.account.id}
                    member={m}
                    self={m.account.id === me.data?.account.id}
                    busy={busy}
                    onRole={async (role) => {
                      await setMemberRole(orgSlug, m.account.id, role);
                      await refresh();
                    }}
                    onRemove={() => {
                      removeMutation.mutate(m.account.id);
                    }}
                  />
                ))
              )}
            </Table>
          )}
        </>
      )}
    </>
  );
}

function MemberRow({
  member,
  self,
  busy,
  onRole,
  onRemove,
}: {
  member: Member;
  /** Whether it's the signed-in Account's own row. */
  self: boolean;
  busy: boolean;
  onRole: (role: Role) => Promise<void>;
  onRemove: () => void;
}) {
  const orgSlug = useOrgSlug();
  const { account, role } = member;
  const detail = account.email ?? account.username;
  return (
    <tr>
      <Cell>
        <div className="flex items-center gap-2.5">
          <Avatar name={account.displayName} size="sm" />
          <div className="min-w-0">
            <Link
              to="/o/$orgSlug/members/$accountId"
              params={{ orgSlug, accountId: account.id }}
              className={cx("block font-medium", dataLinkStyles)}
            >
              {account.displayName}
            </Link>
            {detail && <span className="block text-xs text-fg-3">{detail}</span>}
          </div>
        </div>
      </Cell>
      <Cell>
        <Pill tone={role === "admin" ? "accent" : "neutral"}>{roleLabel[role]}</Pill>
      </Cell>
      <Cell className="whitespace-nowrap text-fg-2">
        <Time at={member.lastSignInAt} />
      </Cell>
      <Cell actions className={stickyActions}>
        <MemberActions
          member={member}
          self={self}
          busy={busy}
          onRole={onRole}
          onRemove={onRemove}
        />
      </Cell>
    </tr>
  );
}

/**
 * A member's one text action, which changes their role once a dialog has
 * asked, and a menu with Remove.
 */
function MemberActions({
  member,
  self,
  busy,
  onRole,
  onRemove,
}: {
  member: Member;
  self: boolean;
  busy: boolean;
  onRole: (role: Role) => Promise<void>;
  onRemove: () => void;
}) {
  const { account, role } = member;
  const name = account.displayName;
  const [removing, setRemoving] = useState(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  const actionLabel = role === "admin" ? "Make member" : "Make Organization admin";
  return (
    <div className="inline-flex items-center gap-1">
      <RoleChangeDialog
        name={name}
        self={self}
        to={role === "admin" ? "member" : "admin"}
        disabled={busy}
        // Its name, "Make member: <name>", starts with what it shows.
        triggerLabel={`${actionLabel}: ${name}`}
        triggerText={actionLabel}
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
        <DropdownMenuItem
          danger
          icon={UserMinus}
          onSelect={() => {
            setRemoving(true);
          }}
        >
          Remove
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
function focusPageTitle() {
  const title = document.querySelector<HTMLElement>("main h1");
  if (title) {
    title.tabIndex = -1;
    title.focus();
  }
}

/**
 * Asks before changing a member's Organization role, saying what it gives
 * or takes away, and, for your own, that you can't undo it. A failure shows
 * in the dialog; a success closes it, with a toast. Cancel, Escape and the
 * backdrop send nothing. Its trigger is the row's button, which gets focus
 * back as it closes, or, once it's gone, as after making yourself a member,
 * which closes this page, the page's title.
 */
function RoleChangeDialog({
  name,
  self,
  to,
  disabled,
  triggerLabel,
  triggerText,
  onConfirm,
}: {
  name: string;
  /** Whether it's your own role. */
  self: boolean;
  /** The role it gives them. */
  to: Role;
  disabled: boolean;
  triggerLabel: string;
  triggerText: string;
  onConfirm: (role: Role) => Promise<void>;
}) {
  const toast = useToast();
  const trigger = useRef<HTMLButtonElement>(null);
  // The role the open dialog gives, fixed as it opens, so a reload under it
  // can't change what's sent; null while it's closed.
  const [giving, setGiving] = useState<Role | null>(null);
  const change = useMutation({
    mutationFn: onConfirm,
    onSuccess: (_, role) => {
      setGiving(null);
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
          setGiving(to);
        } else {
          setGiving(null);
        }
      }}
      onCloseAutoFocus={(event) => {
        if (trigger.current?.isConnected) return;
        event.preventDefault();
        focusPageTitle();
      }}
      trigger={
        <Button
          ref={trigger}
          size="sm"
          variant="ghost"
          disabled={disabled}
          aria-label={triggerLabel}
        >
          {triggerText}
        </Button>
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

const invitationsHead = [
  "Email",
  "Status",
  "Invited by",
  "Expires",
  { label: "Actions", kind: "actions" as const },
];

/** The Invitations tab: each Invitation, with Resend and Revoke while it's open. */
function InvitationsPanel({
  orgSlug,
  invitations,
}: {
  orgSlug: string;
  invitations: UseQueryResult<Invitation[]>;
}) {
  const queryClient = useQueryClient();
  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "invitations"] });
  const resend = useMutation({
    mutationFn: (id: string) => resendInvitation(orgSlug, id),
    onSuccess: refresh,
  });
  const revoke = useMutation({
    mutationFn: (id: string) => revokeInvitation(orgSlug, id),
    onSuccess: refresh,
  });

  return (
    <>
      <ErrorAlert error={resend.error ?? revoke.error} />
      {invitations.isPending && (
        <Table head={invitationsHead} label="Invitations">
          <SkeletonRows columns={invitationsHead.length} />
        </Table>
      )}
      <ErrorAlert error={invitations.error} />
      {invitations.data?.length === 0 && (
        <EmptyState icon={MailPlus} title="No Invitations yet">
          Invite someone to let them join this Organization. They sign in with Entra and accept it
          from their Account page.
        </EmptyState>
      )}
      {invitations.data && invitations.data.length > 0 && (
        <Table head={invitationsHead} label="Invitations">
          {invitations.data.map((inv) => {
            const open = inv.status === "pending" || inv.status === "expired";
            return (
              <tr key={inv.id}>
                <Cell className="min-w-48 font-medium [overflow-wrap:anywhere]">{inv.email}</Cell>
                <Cell>
                  <Pill tone={statusTones[inv.status]} dot>
                    {invitationStatusLabel[inv.status]}
                  </Pill>
                </Cell>
                <Cell>{inv.invitedBy.displayName}</Cell>
                <Cell className="whitespace-nowrap text-fg-2 tabular-nums">
                  {open ? <Time at={inv.expiresAt} /> : "—"}
                </Cell>
                <Cell actions>
                  {open && (
                    <ActionGroup>
                      <Button
                        size="sm"
                        disabled={resend.isPending}
                        aria-label={`Resend the Invitation to ${inv.email}`}
                        onClick={() => {
                          resend.mutate(inv.id);
                        }}
                      >
                        Resend
                      </Button>
                      <ConfirmDialog
                        label="Revoke"
                        size="sm"
                        confirmLabel={`Revoke the Invitation to ${inv.email}`}
                        description={`Its link stops working, so ${inv.email} can’t use it to join. You can send a new Invitation later.`}
                        disabled={revoke.isPending}
                        onConfirm={() => {
                          revoke.mutate(inv.id);
                        }}
                      />
                    </ActionGroup>
                  )}
                </Cell>
              </tr>
            );
          })}
        </Table>
      )}
    </>
  );
}

/** Invite opens it: the address to invite, and Send Invitation. */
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
  const [email, setEmail] = useState("");
  const invite = useMutation({
    mutationFn: (address: string) => createInvitation(orgSlug, address),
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
        if (!next) invite.reset();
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
          invite.mutate(email);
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
        <ErrorAlert error={invite.error} />
      </form>
    </Dialog>
  );
}
