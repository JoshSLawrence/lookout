import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import type { ReactNode } from "react";

import type { Me, MyTeam } from "../api/client";
import {
  acceptInvitation,
  declineInvitation,
  meQuery,
  myTeamsQuery,
  myInvitationsQuery,
  setDefaultOrganization,
} from "../api/queries";
import { OrganizationDigestSection } from "../components/Digests";
import { teamRoleLabel } from "../labels";
import { Button, ErrorAlert, Loading, Section, Time, pageWidth } from "../components/ui";

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-3 gap-4 py-3">
      <dt className="text-sm text-stone-500">{label}</dt>
      <dd className="col-span-2 text-sm break-all text-stone-900">{children}</dd>
    </div>
  );
}

const none = <span className="text-stone-400">None</span>;

/**
 * Who you're signed in as, your Default Organization, your pending
 * Invitations and your Organization digests.
 */
export function AccountPage() {
  const me = useQuery(meQuery);
  if (!me.data) return null;
  const { account, isPlatformOperator } = me.data;

  return (
    <main className={`${pageWidth} py-8`}>
      <h1 className="text-2xl font-semibold tracking-tight text-stone-900">Account</h1>
      <dl className="mt-6 divide-y divide-stone-200 border-y border-stone-200">
        <Field label="Name">{account.displayName}</Field>
        <Field label="Email">{account.email ?? none}</Field>
        <Field label="Username">{account.username ?? none}</Field>
        <Field label="UPN">{account.upn ?? none}</Field>
        <Field label="Entra tenant ID">
          <span className="font-mono">{account.entraTenantId}</span>
        </Field>
        <Field label="Object ID">
          <span className="font-mono">{account.entraObjectId}</span>
        </Field>
        <Field label="Last sign-in">
          <Time at={account.lastSignInAt} />
        </Field>
        <Field label="Roles">
          <Roles me={me.data} isPlatformOperator={isPlatformOperator} />
        </Field>
      </dl>
      <PendingInvitations />
      <DefaultOrganization me={me.data} />
      <OrganizationDigestSection me={me.data} />
      <Subscriptions me={me.data} />
    </main>
  );
}

/**
 * Every role the Account holds: Platform operator, its Organization role in
 * each Organization, and its role on each Team there.
 */
function Roles({ me, isPlatformOperator }: { me: Me; isPlatformOperator: boolean }) {
  const myTeams = useQuery({ ...myTeamsQuery, enabled: me.organizations.length > 0 });
  if (!isPlatformOperator && me.organizations.length === 0) return none;
  return (
    <>
      <RoleList me={me} isPlatformOperator={isPlatformOperator} teams={myTeams.data ?? []} />
      {myTeams.isError && (
        <p role="alert" className="mt-1 text-red-700">
          {myTeams.error.message}
        </p>
      )}
    </>
  );
}

function RoleList({
  me,
  isPlatformOperator,
  teams: allTeams,
}: {
  me: Me;
  isPlatformOperator: boolean;
  teams: MyTeam[];
}) {
  return (
    <ul aria-label="Your roles" className="space-y-1">
      {isPlatformOperator && <li>Platform operator</li>}
      {me.organizations.map((o) => {
        const teams = allTeams.filter((t) => t.organizationSlug === o.slug);
        return (
          <li key={o.slug}>
            {o.role === "admin" ? "Organization admin" : "Organization member"} of{" "}
            <Link
              to="/o/$orgSlug"
              params={{ orgSlug: o.slug }}
              className="text-orange-700 hover:underline"
            >
              {o.name}
            </Link>
            {teams.length > 0 && (
              <ul className="mt-1 ml-4 space-y-1 text-stone-700">
                {teams.map((t) => (
                  <li key={t.team.id}>
                    {teamRoleLabel[t.role]} of{" "}
                    <Link
                      to="/o/$orgSlug/teams/$teamId"
                      params={{ orgSlug: o.slug, teamId: t.team.id }}
                      className="text-orange-700 hover:underline"
                    >
                      {t.team.name}
                    </Link>
                  </li>
                ))}
              </ul>
            )}
          </li>
        );
      })}
    </ul>
  );
}

function PendingInvitations() {
  const invitations = useQuery(myInvitationsQuery);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const refresh = () => queryClient.invalidateQueries({ queryKey: ["me"] });

  const accept = useMutation({
    mutationFn: acceptInvitation,
    onSuccess: async (org) => {
      await refresh();
      await navigate({ to: "/o/$orgSlug", params: { orgSlug: org.slug } });
    },
  });
  const decline = useMutation({ mutationFn: declineInvitation, onSuccess: refresh });

  return (
    <Section
      title="Pending Invitations"
      description="Invitations addressed to your UPN, ignoring case. Your email address doesn’t count."
    >
      {invitations.isPending && <Loading />}
      <ErrorAlert error={invitations.error ?? accept.error ?? decline.error} />
      {invitations.data?.length === 0 && (
        <p className="text-sm text-stone-500">You have no pending Invitations.</p>
      )}
      <ul className="divide-y divide-stone-200">
        {invitations.data?.map((inv) => (
          <li key={inv.id} className="flex flex-wrap items-center gap-4 py-3 text-sm">
            <div className="grow">
              <span className="font-medium text-stone-900">{inv.organization.name}</span>
              <span className="block text-stone-600">
                {inv.invitedBy.displayName} invited {inv.email}. Expires <Time at={inv.expiresAt} />
                .
              </span>
            </div>
            <Button
              variant="primary"
              disabled={accept.isPending || decline.isPending}
              aria-label={`Accept the Invitation to ${inv.organization.name}`}
              onClick={() => {
                accept.mutate(inv.id);
              }}
            >
              Accept
            </Button>
            <Button
              disabled={accept.isPending || decline.isPending}
              aria-label={`Decline the Invitation to ${inv.organization.name}`}
              onClick={() => {
                decline.mutate(inv.id);
              }}
            >
              Decline
            </Button>
          </li>
        ))}
      </ul>
    </Section>
  );
}

/** Links to the Account's Subscriptions page in each of its Organizations. */
function Subscriptions({ me }: { me: Me }) {
  return (
    <Section
      title="Subscriptions"
      description="Choose which notification events you’re emailed about. Each Organization has its own Subscriptions."
    >
      {me.organizations.length === 0 ? (
        <p className="text-sm text-stone-500">Join an Organization to subscribe to its events.</p>
      ) : (
        <ul className="space-y-1 text-sm">
          {me.organizations.map((o) => (
            <li key={o.slug}>
              <Link
                to="/o/$orgSlug/subscriptions"
                params={{ orgSlug: o.slug }}
                className="text-orange-700 hover:underline"
              >
                Your Subscriptions in {o.name}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

function DefaultOrganization({ me }: { me: Me }) {
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: setDefaultOrganization,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["me"] }),
  });

  return (
    <Section title="Default Organization" description="Where you land after signing in.">
      {me.organizations.length === 0 ? (
        <p className="text-sm text-stone-500">
          You aren’t a member of any Organization yet. Accept an Invitation to join one.
        </p>
      ) : (
        <label className="flex flex-col gap-1 text-sm text-stone-700">
          Default Organization
          <select
            value={me.defaultOrganizationSlug ?? ""}
            disabled={save.isPending}
            onChange={(e) => {
              save.mutate(e.target.value);
            }}
            className="w-64 rounded-md border border-stone-300 bg-white px-2 py-1.5 text-sm text-stone-900"
          >
            {me.organizations.map((o) => (
              <option key={o.slug} value={o.slug}>
                {o.name}
              </option>
            ))}
          </select>
        </label>
      )}
      <ErrorAlert error={save.error} />
    </Section>
  );
}
