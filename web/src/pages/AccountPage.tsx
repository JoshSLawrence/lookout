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
  organizationDigestQuery,
  setDefaultOrganization,
} from "../api/queries";
import { teamRoleLabel } from "../labels";
import { PalettePicker } from "../components/PalettePicker";
import { ThemeToggle } from "../components/ThemeToggle";
import {
  ActionGroup,
  Button,
  Card,
  DefinitionList,
  ErrorAlert,
  Field,
  Loading,
  PageHeader,
  Pill,
  Select,
  Time,
  linkStyles,
  pageWidth,
} from "../components/ui";

const none = <span className="text-fg-3">None</span>;

/**
 * How Lookout looks in this browser, who you're signed in as, your Default
 * Organization, your pending Invitations, and a link to each
 * Organization's Notifications page.
 */
export function AccountPage() {
  const me = useQuery(meQuery);
  if (!me.data) return null;
  const { account, isPlatformOperator } = me.data;

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Account"
        description="How Lookout looks, who you’re signed in as, the Organizations you belong to, and the emails you get."
      />
      <div className="grid items-start gap-4 min-[1024px]:grid-cols-2">
        <Card region title="Appearance" description="How Lookout looks in this browser.">
          <div className="flex flex-col gap-6">
            <CardPart title="Theme" description="System follows your device.">
              <ThemeToggle />
            </CardPart>
            <CardPart title="Colour scheme" description="Each has a light and a dark theme.">
              <PalettePicker />
            </CardPart>
          </div>
        </Card>
        <Card
          region
          title="Profile"
          description="From your Entra account, as of your last sign-in."
        >
          <DefinitionList
            items={[
              { term: "Name", detail: account.displayName },
              { term: "Email", detail: account.email ?? none },
              { term: "Username", detail: account.username ?? none },
              { term: "UPN", detail: account.upn ?? none },
              {
                term: "Entra tenant ID",
                detail: <span className="font-mono">{account.entraTenantId}</span>,
              },
              {
                term: "Object ID",
                detail: <span className="font-mono">{account.entraObjectId}</span>,
              },
              { term: "Last sign-in", detail: <Time at={account.lastSignInAt} /> },
              {
                term: "Roles",
                detail: <Roles me={me.data} isPlatformOperator={isPlatformOperator} />,
              },
            ]}
          />
        </Card>
        <Card
          region
          title="Organizations"
          description="Joining them, where you land, and what you’re emailed about."
        >
          <div className="flex flex-col gap-6">
            <PendingInvitations />
            <DefaultOrganization me={me.data} />
            <Notifications me={me.data} />
          </div>
        </Card>
      </div>
    </main>
  );
}

/** A titled part of a card. */
function CardPart({
  id,
  title,
  description,
  children,
}: {
  /** Its anchor, such as the Notifications' that an Invitation's footer links to. */
  id?: string;
  title: string;
  description?: string;
  children: ReactNode;
}) {
  return (
    <div id={id} className="scroll-mt-6">
      <h3 className="text-[13.5px] font-semibold">{title}</h3>
      {description !== undefined && <p className="mt-0.5 text-sm text-fg-2">{description}</p>}
      <div className="mt-2.5">{children}</div>
    </div>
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
        <p role="alert" className="mt-1 text-danger">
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
    <ul aria-label="Your roles" className="flex flex-col gap-1">
      {isPlatformOperator && <li>Platform operator</li>}
      {me.organizations.map((o) => {
        const teams = allTeams.filter((t) => t.organizationSlug === o.slug);
        return (
          <li key={o.slug}>
            {o.role === "admin" ? "Organization admin" : "Organization member"} of{" "}
            <Link to="/o/$orgSlug" params={{ orgSlug: o.slug }} className={linkStyles}>
              {o.name}
            </Link>
            {teams.length > 0 && (
              <ul className="mt-1 ml-4 flex flex-col gap-1 text-fg-2">
                {teams.map((t) => (
                  <li key={t.team.id}>
                    {teamRoleLabel[t.role]} of{" "}
                    <Link
                      to="/o/$orgSlug/teams/$teamId"
                      params={{ orgSlug: o.slug, teamId: t.team.id }}
                      className={linkStyles}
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
    <CardPart
      title="Pending Invitations"
      description="Invitations addressed to your UPN, ignoring case. Your email address doesn’t count."
    >
      {invitations.isPending && <Loading lines={2} />}
      <ErrorAlert error={invitations.error ?? accept.error ?? decline.error} />
      {invitations.data?.length === 0 && (
        <p className="text-sm text-fg-3">You have no pending Invitations.</p>
      )}
      {invitations.data && invitations.data.length > 0 && (
        <ul className="flex flex-col gap-2">
          {invitations.data.map((inv) => (
            <li
              key={inv.id}
              className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-md border border-border bg-surface-2 px-3 py-2.5"
            >
              <div className="min-w-0 grow">
                <span className="flex items-center gap-2 font-medium">
                  {inv.organization.name}
                  <Pill tone="warning" dot>
                    Pending
                  </Pill>
                </span>
                <span className="block text-sm text-fg-2">
                  {inv.invitedBy.displayName} invited {inv.email}. Expires{" "}
                  <Time at={inv.expiresAt} />.
                </span>
              </div>
              <ActionGroup>
                <Button
                  variant="primary"
                  size="sm"
                  disabled={accept.isPending || decline.isPending}
                  aria-label={`Accept the Invitation to ${inv.organization.name}`}
                  onClick={() => {
                    accept.mutate(inv.id);
                  }}
                >
                  Accept
                </Button>
                <Button
                  size="sm"
                  disabled={accept.isPending || decline.isPending}
                  aria-label={`Decline the Invitation to ${inv.organization.name}`}
                  onClick={() => {
                    decline.mutate(inv.id);
                  }}
                >
                  Decline
                </Button>
              </ActionGroup>
            </li>
          ))}
        </ul>
      )}
    </CardPart>
  );
}

/**
 * A line for each of the Account's Organizations, linking to its
 * Notifications page, where its digests and Subscriptions are, and saying
 * whether its Organization digest is on. The emails of old linked to
 * #subscriptions, so it answers to that too.
 */
function Notifications({ me }: { me: Me }) {
  return (
    <div id="subscriptions" className="scroll-mt-6">
      <CardPart
        id="notifications"
        title="Notifications"
        description="What each Organization emails you: your Organization digest, your Teams’ digests and your Subscriptions."
      >
        {me.organizations.length === 0 ? (
          <p className="text-sm text-fg-3">
            Join an Organization to choose what it emails you about.
          </p>
        ) : (
          <ul className="flex flex-col gap-1.5 text-[13.5px]">
            {me.organizations.map((o) => (
              <OrganizationNotifications key={o.slug} slug={o.slug} name={o.name} />
            ))}
          </ul>
        )}
      </CardPart>
    </div>
  );
}

function OrganizationNotifications({ slug, name }: { slug: string; name: string }) {
  const digest = useQuery(organizationDigestQuery(slug));
  const cadence = digest.data?.cadence;
  return (
    <li className="flex flex-wrap items-center gap-x-2 gap-y-1">
      <Link to="/o/$orgSlug/notifications" params={{ orgSlug: slug }} className={linkStyles}>
        Notifications in {name}
      </Link>
      {cadence !== undefined && (
        <span className="text-xs text-fg-3">
          {cadence === "off"
            ? "Your Organization digest is off."
            : `Your Organization digest is ${cadence}.`}
        </span>
      )}
    </li>
  );
}

function DefaultOrganization({ me }: { me: Me }) {
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: setDefaultOrganization,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["me"] }),
  });

  return (
    <CardPart title="Default Organization" description="Where you land after signing in.">
      {me.organizations.length === 0 ? (
        <p className="text-sm text-fg-3">
          You aren’t a member of any Organization yet. Accept an Invitation to join one.
        </p>
      ) : (
        <Field label="Default Organization" className="max-w-xs">
          <Select
            value={me.defaultOrganizationSlug ?? ""}
            disabled={save.isPending}
            onChange={(e) => {
              save.mutate(e.target.value);
            }}
          >
            {me.organizations.map((o) => (
              <option key={o.slug} value={o.slug}>
                {o.name}
              </option>
            ))}
          </Select>
        </Field>
      )}
      <ErrorAlert error={save.error} />
    </CardPart>
  );
}
