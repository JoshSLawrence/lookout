import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Ellipsis, UserMinus } from "lucide-react";
import { useRef, useState } from "react";

import type { Member, Role } from "../../api/client";
import { membersQuery, orgQuery, removeMember, setMemberRole } from "../../api/queries";
import {
  Avatar,
  Button,
  Cell,
  Dialog,
  DialogClose,
  DropdownMenu,
  DropdownMenuItem,
  ErrorAlert,
  PageHeader,
  Pill,
  SkeletonRows,
  Table,
  Time,
  Tooltip,
  pageWidth,
  type Column,
} from "../../components/ui";
import { roleLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

/** An Organization's members. Organization admins promote, demote and remove them. */
export function MembersPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const members = useQuery(membersQuery(orgSlug));
  const queryClient = useQueryClient();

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
  const isAdmin = org.data?.role === "admin";
  const busy = roleMutation.isPending || removeMutation.isPending;
  const head: Column[] = [
    "Name",
    "Role",
    "Last sign-in",
    ...(isAdmin ? [{ label: "Actions", kind: "actions", hidden: true } as const] : []),
  ];

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Members"
        description={
          isAdmin
            ? "An Organization always keeps at least one Organization admin. Open a member to see their Teams, transfer their Team ownership, or remove someone who is the last Team owner of a Team."
            : "Everyone in this Organization. Open a member to see their Teams."
        }
      />
      <ErrorAlert error={roleMutation.error ?? removeMutation.error} />
      <ErrorAlert error={members.error} />
      {!members.isError && (
        <Table head={head} label="Members" className="mt-4">
          {members.data === undefined ? (
            <SkeletonRows columns={head.length} />
          ) : (
            members.data.map((m) => (
              <MemberRow
                key={m.account.id}
                member={m}
                isAdmin={isAdmin}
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
    </main>
  );
}

function MemberRow({
  member,
  isAdmin,
  busy,
  onRole,
  onRemove,
}: {
  member: Member;
  isAdmin: boolean;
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
              className="block font-medium text-fg hover:text-link hover:underline"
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
      {isAdmin && (
        <Cell actions>
          <MemberActions member={member} busy={busy} onRole={onRole} onRemove={onRemove} />
        </Cell>
      )}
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
  return (
    <div className="inline-flex items-center gap-1">
      <Tooltip
        content={
          role === "admin"
            ? `Make ${name} a ${roleLabel.member}`
            : `Make ${name} an ${roleLabel.admin}`
        }
      >
        <Button
          size="sm"
          variant="ghost"
          // The hidden part of its name stays inside it, not off the side of the page.
          className="relative"
          disabled={busy}
          onClick={() => {
            onRole(role === "admin" ? "member" : "admin");
          }}
        >
          {/* Its name, "Demote <name>", starts with what it shows. */}
          <span>
            {role === "admin" ? "Demote" : "Promote"} <span className="sr-only">{name}</span>
          </span>
        </Button>
      </Tooltip>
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
