import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useState } from "react";

import type { Member, TeamMember, TeamRole } from "../../api/client";
import {
  addTeamMember,
  deleteTeam,
  meQuery,
  membersQuery,
  removeTeamMember,
  setTeamMemberRole,
  teamMembersQuery,
  teamQuery,
} from "../../api/queries";
import {
  Button,
  Cell,
  ConfirmDialog,
  EmptyState,
  ErrorAlert,
  Loading,
  Section,
  Table,
  Time,
  inputStyles,
  linkStyles,
  pageWidth,
} from "../../components/ui";
import { TeamDigestPanel } from "../../components/Digests";
import { SubscriptionsPanel } from "../../components/Subscriptions";
import { teamRoleLabel } from "../../labels";
import { AppRegistrationList } from "./AppRegistrationsPage";
import { useOrgSlug } from "./useOrgSlug";

/** A change to a Team member that may need a replacement Team owner. */
interface Change {
  member: TeamMember;
  action: "demote" | "remove";
}

/**
 * A Team: its members, and the app registrations it claims (the master list
 * scoped to the Team). Team owners and Organization admins add, promote,
 * demote and remove members, and delete the Team; any Team member can
 * leave it.
 */
export function TeamPage() {
  const orgSlug = useOrgSlug();
  const { teamId } = useParams({ strict: false });
  if (teamId === undefined) throw new Error("TeamPage is only for /o/$orgSlug/teams/$teamId");
  const me = useQuery(meQuery);
  const team = useQuery(teamQuery(orgSlug, teamId));
  const members = useQuery(teamMembersQuery(orgSlug, teamId));
  const orgMembers = useQuery({ ...membersQuery(orgSlug), enabled: team.data?.canManage === true });
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  // A change to the last Team owner, waiting for a replacement.
  const [replacing, setReplacing] = useState<Change | null>(null);
  const [tab, setTab] = useState<"members" | "app-registrations" | "digest" | "subscriptions">(
    "members",
  );

  const refresh = () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
  const change = useMutation({
    mutationFn: async ({ member, action, replacement }: Change & { replacement?: string }) => {
      if (action === "demote") {
        await setTeamMemberRole(orgSlug, teamId, member.account.id, "member", replacement);
      } else {
        await removeTeamMember(orgSlug, teamId, member.account.id, replacement);
      }
    },
    onSuccess: async () => {
      setReplacing(null);
      await refresh();
    },
  });
  const promote = useMutation({
    mutationFn: (accountId: string) => setTeamMemberRole(orgSlug, teamId, accountId, "owner"),
    onSuccess: refresh,
  });
  const add = useMutation({
    mutationFn: ({ accountId, role }: { accountId: string; role: TeamRole }) =>
      addTeamMember(orgSlug, teamId, accountId, role),
    onSuccess: refresh,
  });
  const remove = useMutation({
    mutationFn: (confirmName: string) => deleteTeam(orgSlug, teamId, confirmName),
    onSuccess: async () => {
      queryClient.removeQueries({ queryKey: ["orgs", orgSlug, "teams", teamId] });
      await refresh();
      await navigate({ to: "/o/$orgSlug/teams", params: { orgSlug } });
    },
  });

  if (team.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading />
      </main>
    );
  }
  if (team.isError) {
    return (
      <main className={`${pageWidth} py-8`}>
        <ErrorAlert error={team.error} />
      </main>
    );
  }

  const { canManage } = team.data;
  const ownerCount = team.data.owners.length;
  const myId = me.data?.account.id;
  const busy = change.isPending || promote.isPending || add.isPending;
  // Changing the last Team owner needs a replacement.
  const start = (c: Change) => {
    if (c.member.role === "owner" && ownerCount === 1) {
      setReplacing(c);
    } else {
      change.mutate(c);
    }
  };

  return (
    <main className={`${pageWidth} py-8`}>
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-lg font-semibold text-stone-900">{team.data.name}</h2>
        <Link
          to="/o/$orgSlug/subscriptions"
          params={{ orgSlug }}
          search={{ subscribe: true, teamIds: [teamId] }}
          aria-label={`Subscribe to ${team.data.name}’s app registrations`}
          className="ml-auto rounded-md border border-stone-300 px-3 py-1.5 text-sm text-stone-700 hover:bg-stone-100"
        >
          Subscribe
        </Link>
      </div>
      <p className="mt-1 text-sm text-stone-600">
        {canManage
          ? "You can manage this Team. Every Team keeps at least one Team owner."
          : "Only Team owners and Organization admins can manage this Team."}
      </p>
      <ErrorAlert error={change.error ?? promote.error ?? add.error} />

      <div
        role="tablist"
        aria-label="Team"
        className="mt-6 flex gap-6 border-b border-stone-200 text-sm"
      >
        {(
          [
            ["members", "Members"],
            ["app-registrations", "App registrations"],
            ["digest", "Digest"],
            // A Team's Subscriptions are for its Team owners and
            // Organization admins to manage.
            ...(canManage ? ([["subscriptions", "Subscriptions"]] as const) : []),
          ] as const
        ).map(([id, label]) => (
          <button
            key={id}
            type="button"
            role="tab"
            aria-selected={tab === id}
            onClick={() => {
              setTab(id);
            }}
            className={`-mb-px border-b-2 pb-2 ${tab === id ? "border-orange-600 text-stone-900" : "border-transparent text-stone-600 hover:text-stone-900"}`}
          >
            {label}
          </button>
        ))}
      </div>

      {tab === "digest" && (
        <div role="tabpanel" aria-label="Digest">
          <TeamDigestPanel orgSlug={orgSlug} teamId={teamId} />
        </div>
      )}

      {tab === "app-registrations" && (
        <div role="tabpanel" aria-label="App registrations">
          <p className="mt-4 text-sm text-stone-600">
            The app registrations {team.data.name} claims.{" "}
            <Link
              to="/o/$orgSlug/app-registrations"
              params={{ orgSlug }}
              search={{ teamId }}
              className={linkStyles}
            >
              Filter them in the master list
            </Link>
          </p>
          <AppRegistrationList
            orgSlug={orgSlug}
            filters={{ teamId }}
            filtered={false}
            empty={
              <EmptyState title="No app registrations yet">
                {team.data.name} hasn’t claimed any. Claim them from the master list.
              </EmptyState>
            }
          />
        </div>
      )}

      {tab === "subscriptions" && canManage && (
        <div role="tabpanel" aria-label="Subscriptions">
          <p className="mt-4 text-sm text-stone-600">
            A Team’s Subscriptions email every member of {team.data.name}, as they are when each
            event happens. Each person still gets each event once.
          </p>
          <SubscriptionsPanel orgSlug={orgSlug} teamId={teamId} />
        </div>
      )}

      {tab === "members" && (
        <div role="tabpanel" aria-label="Members">
          <Section title="Members">
            {members.isPending && <Loading />}
            <ErrorAlert error={members.error} />
            {members.data && (
              <Table head={["Name", "Team role", "Last sign-in", ""]}>
                {members.data.map((m) => {
                  const self = m.account.id === myId;
                  return (
                    <tr key={m.account.id}>
                      <Cell>
                        <span className="font-medium">{m.account.displayName}</span>
                        <span className="block text-xs text-stone-500">
                          {m.account.email ?? m.account.username}
                        </span>
                      </Cell>
                      <Cell>{teamRoleLabel[m.role]}</Cell>
                      <Cell className="whitespace-nowrap text-stone-600">
                        <Time at={m.lastSignInAt} />
                      </Cell>
                      <Cell className="whitespace-nowrap text-right">
                        <span className="inline-flex gap-2">
                          {canManage && m.role === "member" && (
                            <Button
                              disabled={busy}
                              aria-label={`Make ${m.account.displayName} a Team owner`}
                              onClick={() => {
                                promote.mutate(m.account.id);
                              }}
                            >
                              Make Team owner
                            </Button>
                          )}
                          {canManage && m.role === "owner" && (
                            <Button
                              disabled={busy}
                              aria-label={`Make ${m.account.displayName} a Team member`}
                              onClick={() => {
                                start({ member: m, action: "demote" });
                              }}
                            >
                              Make Team member
                            </Button>
                          )}
                          {(canManage || self) && (
                            <ConfirmDialog
                              label={self ? "Leave Team" : "Remove"}
                              confirmLabel={
                                self ? "Leave this Team" : `Remove ${m.account.displayName}`
                              }
                              description={
                                self
                                  ? `You leave ${team.data.name}. A Team owner can add you back.`
                                  : `${m.account.displayName} leaves ${team.data.name}. You can add them back.`
                              }
                              disabled={busy}
                              onConfirm={() => {
                                start({ member: m, action: "remove" });
                              }}
                            />
                          )}
                        </span>
                      </Cell>
                    </tr>
                  );
                })}
              </Table>
            )}
            {replacing && (
              <ReplacementForm
                change={replacing}
                candidates={(orgMembers.data ?? []).filter(
                  (o) => o.account.id !== replacing.member.account.id,
                )}
                busy={change.isPending}
                onConfirm={(replacement) => {
                  change.mutate({ ...replacing, replacement });
                }}
                onCancel={() => {
                  setReplacing(null);
                }}
              />
            )}
          </Section>

          {canManage && orgMembers.data && members.data && (
            <AddMemberForm
              candidates={orgMembers.data.filter(
                (o) => !members.data.some((m) => m.account.id === o.account.id),
              )}
              busy={busy}
              onAdd={(accountId, role) => {
                add.mutate({ accountId, role });
              }}
            />
          )}

          {canManage && (
            <DeleteTeamForm
              name={team.data.name}
              busy={remove.isPending}
              error={remove.error}
              onDelete={(confirmName) => {
                remove.mutate(confirmName);
              }}
            />
          )}
        </div>
      )}
    </main>
  );
}

/** Asks who becomes Team owner in place of the last one. */
function ReplacementForm({
  change,
  candidates,
  busy,
  onConfirm,
  onCancel,
}: {
  change: Change;
  candidates: Member[];
  busy: boolean;
  onConfirm: (replacement: string) => void;
  onCancel: () => void;
}) {
  const [replacement, setReplacement] = useState("");
  const name = change.member.account.displayName;
  return (
    <form
      aria-label="Replacement Team owner"
      className="mt-4 rounded-md border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-900"
      onSubmit={(e) => {
        e.preventDefault();
        onConfirm(replacement);
      }}
    >
      <p>
        {name} is this Team’s only Team owner. Choose who becomes Team owner in their place. They
        join the Team if they aren’t on it.
      </p>
      <div className="mt-3 flex flex-wrap items-end gap-3">
        <label className="flex flex-col gap-1">
          Replacement Team owner
          <select
            required
            value={replacement}
            onChange={(e) => {
              setReplacement(e.target.value);
            }}
            className={inputStyles}
          >
            <option value="">Choose a member…</option>
            {candidates.map((c) => (
              <option key={c.account.id} value={c.account.id}>
                {c.account.displayName}
              </option>
            ))}
          </select>
        </label>
        <Button type="submit" variant="danger" disabled={busy || replacement === ""}>
          {change.action === "demote" ? `Make ${name} a Team member` : `Remove ${name}`}
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}

function AddMemberForm({
  candidates,
  busy,
  onAdd,
}: {
  candidates: Member[];
  busy: boolean;
  onAdd: (accountId: string, role: TeamRole) => void;
}) {
  const [accountId, setAccountId] = useState("");
  const [role, setRole] = useState<TeamRole>("member");
  return (
    <Section
      title="Add a member"
      description="Anyone in this Organization can join its Teams. Invite people to the Organization first."
    >
      <form
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          onAdd(accountId, role);
          setAccountId("");
        }}
      >
        <label className="flex flex-col gap-1 text-sm text-stone-700">
          Organization member
          <select
            required
            value={accountId}
            onChange={(e) => {
              setAccountId(e.target.value);
            }}
            className={`${inputStyles} w-64`}
          >
            <option value="">Choose a member…</option>
            {candidates.map((c) => (
              <option key={c.account.id} value={c.account.id}>
                {c.account.displayName}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col gap-1 text-sm text-stone-700">
          Team role
          <select
            value={role}
            onChange={(e) => {
              setRole(e.target.value as TeamRole);
            }}
            className={inputStyles}
          >
            <option value="member">{teamRoleLabel.member}</option>
            <option value="owner">{teamRoleLabel.owner}</option>
          </select>
        </label>
        <Button type="submit" variant="primary" disabled={busy || accountId === ""}>
          Add to Team
        </Button>
      </form>
    </Section>
  );
}

function DeleteTeamForm({
  name,
  busy,
  error,
  onDelete,
}: {
  name: string;
  busy: boolean;
  error: Error | null;
  onDelete: (confirmName: string) => void;
}) {
  const [typed, setTyped] = useState("");
  return (
    <Section
      title="Delete this Team"
      description={`This ends every membership of the Team, releases every app registration it claims and cancels its pending claim requests. It can’t be undone. Type ${name} to confirm.`}
    >
      <form
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          onDelete(typed);
        }}
      >
        <label className="flex flex-col gap-1 text-sm text-stone-700">
          Team name
          <input
            value={typed}
            onChange={(e) => {
              setTyped(e.target.value);
            }}
            autoComplete="off"
            className={`${inputStyles} w-64`}
          />
        </label>
        <Button type="submit" variant="danger" disabled={busy || typed !== name}>
          Delete Team
        </Button>
      </form>
      <ErrorAlert error={error} />
    </Section>
  );
}
