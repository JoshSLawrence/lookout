import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Ellipsis, MailPlus, Search, SearchX, Send, UserMinus } from "lucide-react";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";

import type { Invitation, Member, Role } from "../../api/client";
import {
  createInvitation,
  invitationsQuery,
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
} from "../../components/ui";
import { invitationStatusLabel, roleLabel } from "../../labels";
import { validateMembersSearch, type MembersTab } from "./membersSearch";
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
  const tab: MembersTab = validateMembersSearch(useSearch({ strict: false })).tab ?? "members";
  const navigate = useNavigate();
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

  const openTab = (next: MembersTab) => {
    void navigate({
      to: "/o/$orgSlug/members",
      params: { orgSlug },
      search: next === "invitations" ? { tab: "invitations" } : {},
      replace: true,
    });
  };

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
              // The new Invitation is in the Invitations tab.
              openTab("invitations");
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
            content: <MembersPanel orgSlug={orgSlug} members={members} />,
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

/** The Members tab: every member, filtered by a search as you type. */
function MembersPanel({
  orgSlug,
  members,
}: {
  orgSlug: string;
  members: UseQueryResult<Member[]>;
}) {
  const queryClient = useQueryClient();
  const [search, setSearch] = useState("");
  const needle = search.trim().toLocaleLowerCase();

  // A change to your own role or membership changes what you can see.
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug] }),
      queryClient.invalidateQueries({ queryKey: ["me"] }),
    ]);
  const roleMutation = useMutation({
    mutationFn: ({ accountId, role }: { accountId: string; role: Role }) =>
      setMemberRole(orgSlug, accountId, role),
    onSuccess: refresh,
  });
  const removeMutation = useMutation({
    mutationFn: (accountId: string) => removeMember(orgSlug, accountId),
    onSuccess: refresh,
  });
  const busy = roleMutation.isPending || removeMutation.isPending;
  const head: Column[] = [
    "Name",
    "Role",
    "Last sign-in",
    { label: "Actions", kind: "actions", hidden: true, className: stickyActionsHead },
  ];
  const all = members.data;
  const shown = all && (needle === "" ? all : all.filter((m) => matches(m, needle)));

  return (
    <>
      <p className="text-sm text-fg-2">
        Open a member to see their Teams, transfer their Team ownership, or remove someone who is
        the last Team owner of a Team.
      </p>
      <ErrorAlert error={roleMutation.error ?? removeMutation.error} />
      <ErrorAlert error={members.error} />
      {!members.isError && (
        <>
          <div className="mt-4 mb-2.5 flex flex-wrap items-center gap-x-3 gap-y-2 text-[13px] text-fg-2">
            <div className="relative min-w-0 flex-[1_1_200px] sm:max-w-[280px]">
              <Search
                aria-hidden
                size={15}
                className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-fg-3"
              />
              <Input
                type="search"
                aria-label="Search members"
                placeholder="Name, email or username…"
                value={search}
                maxLength={200}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => {
                  setSearch(e.target.value);
                }}
                className="pl-8"
              />
            </div>
            {all && shown && (
              <p role="status">
                {needle === "" ? (
                  <>
                    <b className="font-semibold text-fg">{all.length}</b>
                    {all.length === 1 ? " member." : " members."}
                  </>
                ) : (
                  <>
                    <b className="font-semibold text-fg">{shown.length}</b> of {all.length}
                    {all.length === 1 ? " member" : " members"}
                    {shown.length === 1 ? " matches" : " match"} “{search.trim()}”.
                  </>
                )}
              </p>
            )}
          </div>
          {shown?.length === 0 ? (
            <EmptyState
              icon={SearchX}
              title="No members match"
              action={
                <Button
                  variant="primary"
                  size="sm"
                  onClick={() => {
                    setSearch("");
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
                    busy={busy}
                    onRole={(role) => {
                      roleMutation.mutate({ accountId: m.account.id, role });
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
  busy,
  onRole,
  onRemove,
}: {
  member: Member;
  busy: boolean;
  onRole: (role: Role) => void;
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
        <MemberActions member={member} busy={busy} onRole={onRole} onRemove={onRemove} />
      </Cell>
    </tr>
  );
}

/** A member's one text action, which changes their role, and a menu with Remove. */
function MemberActions({
  member,
  busy,
  onRole,
  onRemove,
}: {
  member: Member;
  busy: boolean;
  onRole: (role: Role) => void;
  onRemove: () => void;
}) {
  const { account, role } = member;
  const name = account.displayName;
  const [removing, setRemoving] = useState(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  const actionLabel = role === "admin" ? "Make member" : "Make Organization admin";
  return (
    <div className="inline-flex items-center gap-1">
      <Button
        size="sm"
        variant="ghost"
        disabled={busy}
        // Its name, "Make member: <name>", starts with what it shows.
        aria-label={`${actionLabel}: ${name}`}
        onClick={() => {
          onRole(role === "admin" ? "member" : "admin");
        }}
      >
        {actionLabel}
      </Button>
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
            const title = document.querySelector<HTMLElement>("main h1");
            if (title) {
              title.tabIndex = -1;
              title.focus();
            }
          }
        }}
        title={`Remove ${name}?`}
        description={`${name} loses access to this Organization and leaves every Team they’re on.`}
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
  { label: "Actions", kind: "actions" as const, hidden: true },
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
      <p className="text-sm text-fg-2">
        Lookout emails the Invitation through this Organization’s Mail connection, and the Email
        deliveries page shows whether it was sent. The person signs in with the Entra account whose
        UPN (user principal name) is this address, then accepts the Invitation from their Account
        page. Invitations expire after 14 days.
      </p>
      <ErrorAlert error={resend.error ?? revoke.error} />
      {invitations.isPending && (
        <Table head={invitationsHead} label="Invitations" className="mt-4">
          <SkeletonRows columns={invitationsHead.length} />
        </Table>
      )}
      <ErrorAlert error={invitations.error} />
      {invitations.data?.length === 0 && (
        <EmptyState icon={MailPlus} title="No Invitations yet" className="mt-4">
          Invite someone to let them join this Organization.
        </EmptyState>
      )}
      {invitations.data && invitations.data.length > 0 && (
        <Table head={invitationsHead} label="Invitations" className="mt-4">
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
      description="Lookout emails them an Invitation to this Organization. It expires after 14 days."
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
