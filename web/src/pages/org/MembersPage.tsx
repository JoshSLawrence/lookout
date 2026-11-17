import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import type { Member, Role } from "../../api/client";
import { membersQuery, orgQuery, removeMember, setMemberRole } from "../../api/queries";
import {
  Button,
  Cell,
  ConfirmDialog,
  ErrorAlert,
  Loading,
  Table,
  Time,
  pageWidth,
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
  const refresh = () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug] });
  const roleMutation = useMutation({
    mutationFn: ({ accountId, role }: { accountId: string; role: Role }) =>
      setMemberRole(orgSlug, accountId, role),
    onSuccess: async () => {
      await Promise.all([refresh(), queryClient.invalidateQueries({ queryKey: ["me"] })]);
    },
  });
  const removeMutation = useMutation({
    mutationFn: (accountId: string) => removeMember(orgSlug, accountId),
    onSuccess: async () => {
      await Promise.all([refresh(), queryClient.invalidateQueries({ queryKey: ["me"] })]);
    },
  });
  const isAdmin = org.data?.role === "admin";
  const busy = roleMutation.isPending || removeMutation.isPending;

  return (
    <main className={`${pageWidth} py-8`}>
      <h2 className="text-lg font-semibold text-stone-900">Members</h2>
      {isAdmin && (
        <p className="mt-1 text-sm text-stone-600">
          An Organization always keeps at least one Organization admin. Open a member to see their
          Teams, transfer their Team ownership, or remove someone who is the last Team owner of a
          Team.
        </p>
      )}
      <ErrorAlert error={roleMutation.error ?? removeMutation.error} />
      {members.isPending && <Loading />}
      <ErrorAlert error={members.error} />
      {members.data && (
        <div className="mt-4">
          <Table
            head={isAdmin ? ["Name", "Role", "Last sign-in", ""] : ["Name", "Role", "Last sign-in"]}
          >
            {members.data.map((m) => (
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
            ))}
          </Table>
        </div>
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
  return (
    <tr>
      <Cell>
        <Link
          to="/o/$orgSlug/members/$accountId"
          params={{ orgSlug, accountId: account.id }}
          className="font-medium text-orange-700 hover:underline"
        >
          {account.displayName}
        </Link>
        <span className="block text-xs text-stone-500">{account.email ?? account.username}</span>
      </Cell>
      <Cell>{roleLabel[role]}</Cell>
      <Cell className="whitespace-nowrap text-stone-600">
        <Time at={member.lastSignInAt} />
      </Cell>
      {isAdmin && (
        <Cell className="whitespace-nowrap text-right">
          <span className="inline-flex gap-2">
            <Button
              disabled={busy}
              onClick={() => {
                onRole(role === "admin" ? "member" : "admin");
              }}
              aria-label={`${role === "admin" ? "Demote" : "Promote"} ${account.displayName}`}
            >
              {role === "admin" ? "Make member" : "Make Organization admin"}
            </Button>
            <ConfirmDialog
              label="Remove"
              confirmLabel={`Remove ${account.displayName}`}
              description={`${account.displayName} loses access to this Organization and leaves every Team they’re on.`}
              disabled={busy}
              onConfirm={onRemove}
            />
          </span>
        </Cell>
      )}
    </tr>
  );
}
