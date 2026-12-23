import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import { Building2, LogOut } from "lucide-react";
import { Fragment, useEffect, useRef, type ReactNode } from "react";

import type { Me, MyInvitation, MyOrganization, MyTeam } from "../api/client";
import {
  acceptInvitation,
  declineInvitation,
  meQuery,
  myInvitationsQuery,
  myTeamsQuery,
} from "../api/queries";
import { appearanceId, showAppearance } from "../appearance";
import { roleLabel } from "../labels";
import { useWidth } from "../useWidth";
import { useMakeDefault } from "../components/MakeDefault";
import { PalettePicker } from "../components/PalettePicker";
import { useSignOut } from "../components/SignOut";
import { ThemeToggle } from "../components/ThemeToggle";
import {
  ActionGroup,
  Avatar,
  Button,
  Callout,
  Card,
  Cell,
  DefinitionList,
  EmptyState,
  ErrorAlert,
  ListStatus,
  PageHeader,
  Pill,
  Section,
  Table,
  Time,
  cx,
  dataLinkStyles,
  pageWidth,
} from "../components/ui";

const none = <span className="text-fg-3">None</span>;

/**
 * The signed-in person's own page: who they are, with Sign out, in the
 * header; their pending Invitations first; then how Lookout looks in this
 * browser, and the Organizations they belong to, with where they land and
 * what each emails them. Their profile is the rail.
 */
export function AccountPage() {
  const me = useQuery(meQuery);
  if (!me.data) return null;
  return <Account me={me.data} />;
}

function Account({ me }: { me: Me }) {
  const { account, isPlatformOperator } = me;
  const { signOut, signingOut } = useSignOut();
  const invitations = useQuery(myInvitationsQuery);
  // A link to a part of the page, such as the Account menu's to Appearance,
  // or an email's to #notifications, waits for the Invitations above them,
  // which would push it down once they arrive.
  const { hash } = useLocation();
  const settled = !invitations.isPending;
  useEffect(() => {
    if (!hash || !settled) return;
    // Appearance takes focus too, so the keyboard goes on from the scheme.
    if (hash === appearanceId) showAppearance();
    else document.getElementById(hash)?.scrollIntoView({ block: "start" });
  }, [hash, settled]);

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        leading={<Avatar name={account.displayName} size="lg" />}
        title={<span className="[overflow-wrap:anywhere]">{account.displayName}</span>}
        pills={isPlatformOperator ? <Pill>Platform operator</Pill> : undefined}
        description={account.email ?? account.username ?? account.upn ?? undefined}
        actions={
          <Button icon={LogOut} loading={signingOut} loadingLabel="Signing out…" onClick={signOut}>
            Sign out
          </Button>
        }
      />

      <PendingInvitations invitations={invitations} />

      <div className="grid items-start gap-6 min-[1024px]:grid-cols-[minmax(0,1fr)_300px]">
        <div className="min-w-0">
          <div id={appearanceId} tabIndex={-1} className="scroll-mt-20 outline-none">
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
          </div>
          <YourOrganizations me={me} />
        </div>

        <div className="min-w-0 min-[1024px]:sticky min-[1024px]:top-16">
          <Card
            region
            title="Profile"
            description="From your Entra account, as of your last sign-in."
          >
            <DefinitionList
              layout="stack"
              items={[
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
              ]}
            />
          </Card>
        </div>
      </div>
    </main>
  );
}

/** A titled part of a card. */
function CardPart({
  title,
  description,
  children,
}: {
  title: string;
  description?: string;
  children: ReactNode;
}) {
  return (
    <div>
      <h3 className="text-[13.5px] font-semibold">{title}</h3>
      {description !== undefined && <p className="mt-0.5 text-sm text-fg-2">{description}</p>}
      <div className="mt-2.5">{children}</div>
    </div>
  );
}

/**
 * What waits on the person's decision, before everything else: their
 * pending Invitations, which match their UPN. With none, nothing.
 */
function PendingInvitations({ invitations }: { invitations: UseQueryResult<MyInvitation[]> }) {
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

  if (invitations.isError) {
    return (
      <div className="mb-6">
        <ErrorAlert error={invitations.error} />
      </div>
    );
  }
  const pending = invitations.data ?? [];
  const [only] = pending;
  if (only === undefined) return null;
  const busy = accept.isPending || decline.isPending;

  return (
    <div className="mb-6">
      <Callout
        className="mb-3"
        title={
          pending.length === 1
            ? "1 Invitation is waiting for you."
            : `${String(pending.length)} Invitations are waiting for you.`
        }
      >
        <p>
          {pending.length === 1 ? (
            <>
              {only.organization.name} invited {only.email} on <Time at={only.createdAt} dateOnly />
              .
            </>
          ) : (
            "Accept one to join its Organization."
          )}
        </p>
      </Callout>
      <PendingInvitationsTable
        pending={pending}
        busy={busy}
        onAccept={(id) => {
          accept.mutate(id);
        }}
        onDecline={(id) => {
          decline.mutate(id);
        }}
      />
      <ErrorAlert error={accept.error ?? decline.error} />
    </div>
  );
}

/**
 * Under 640px of the table's own width, the role, who sent it and when it
 * expires go under the Organization's name, so Accept stays on screen.
 */
const compactBelow = 640;

function PendingInvitationsTable({
  pending,
  busy,
  onAccept,
  onDecline,
}: {
  pending: MyInvitation[];
  busy: boolean;
  onAccept: (id: string) => void;
  onDecline: (id: string) => void;
}) {
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  const compact = width > 0 && width < compactBelow;
  const actions = { label: "Actions", kind: "actions" } as const;
  return (
    <div ref={root}>
      <Table
        label="Pending Invitations"
        head={
          compact
            ? ["Organization", actions]
            : ["Organization", "Role", "Invited by", "Expires", actions]
        }
      >
        {pending.map((inv) => {
          const role = (
            <Pill tone={inv.role === "admin" ? "accent" : "neutral"}>{roleLabel[inv.role]}</Pill>
          );
          return (
            <tr key={inv.id}>
              <Cell className={cx("[overflow-wrap:anywhere]", compact ? "w-full" : "min-w-40")}>
                <span className="font-medium">{inv.organization.name}</span>
                {compact && (
                  <span className="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs text-fg-2">
                    {role}
                    <span>
                      {"Invited by "}
                      {inv.invitedBy.displayName}
                      {" · Expires "}
                      <Time at={inv.expiresAt} dateOnly />
                    </span>
                  </span>
                )}
              </Cell>
              {!compact && (
                <>
                  <Cell>{role}</Cell>
                  <Cell>{inv.invitedBy.displayName}</Cell>
                  <Cell>
                    <Time at={inv.expiresAt} dateOnly />
                  </Cell>
                </>
              )}
              <Cell actions>
                <ActionGroup stacked={compact}>
                  <Button
                    variant="primary"
                    size="sm"
                    disabled={busy}
                    aria-label={`Accept the Invitation to ${inv.organization.name}`}
                    onClick={() => {
                      onAccept(inv.id);
                    }}
                  >
                    Accept
                  </Button>
                  <Button
                    size="sm"
                    disabled={busy}
                    aria-label={`Decline the Invitation to ${inv.organization.name}`}
                    onClick={() => {
                      onDecline(inv.id);
                    }}
                  >
                    Decline
                  </Button>
                </ActionGroup>
              </Cell>
            </tr>
          );
        })}
      </Table>
    </div>
  );
}

/**
 * One table of the person's Organizations: which is their Default
 * Organization, and "Make default" on the others; their role, and the Teams
 * they own there; and a link to its Notifications page, for what it emails
 * them. An Invitation's email links to #notifications, and emails sent
 * before that to #subscriptions, so it answers to both.
 */
function YourOrganizations({ me }: { me: Me }) {
  const myTeams = useQuery({ ...myTeamsQuery, enabled: me.organizations.length > 0 });
  // Once one is the default, its Make default goes, so focus goes to its name.
  const names = useRef(new Map<string, HTMLAnchorElement>());
  const makeDefault = useMakeDefault({
    onDone: (slug) => {
      names.current.get(slug)?.focus();
    },
  });
  // The Organization being made the default, while it's under way.
  const making = makeDefault.isPending ? makeDefault.variables.slug : undefined;

  return (
    <div id="subscriptions" className="scroll-mt-20">
      <div id="notifications" className="scroll-mt-20">
        <Section title="Your Organizations">
          {me.organizations.length === 0 ? (
            <EmptyState icon={Building2} title="No Organizations yet">
              You aren’t a member of any Organization yet. Accept an Invitation to join one.
            </EmptyState>
          ) : (
            <>
              <ListStatus count={me.organizations.length} noun="Organization" />
              <Table
                label="Your Organizations"
                head={[
                  "Organization",
                  "Your role",
                  "Emails",
                  { label: "Actions", kind: "actions" },
                ]}
              >
                {me.organizations.map((o) => (
                  <OrganizationRow
                    key={o.slug}
                    org={o}
                    isDefault={o.slug === me.defaultOrganizationSlug}
                    teams={(myTeams.data ?? []).filter(
                      (t) => t.organizationSlug === o.slug && t.role === "owner",
                    )}
                    nameRef={(el) => {
                      if (el) names.current.set(o.slug, el);
                      else names.current.delete(o.slug);
                    }}
                    making={making}
                    onMakeDefault={() => {
                      if (making === undefined) makeDefault.mutate(o);
                    }}
                  />
                ))}
              </Table>
            </>
          )}
          {/* The person's own action first. */}
          <ErrorAlert error={makeDefault.error} />
          <ErrorAlert error={myTeams.error} />
        </Section>
      </div>
    </div>
  );
}

function OrganizationRow({
  org,
  isDefault,
  teams,
  nameRef,
  making,
  onMakeDefault,
}: {
  org: MyOrganization;
  isDefault: boolean;
  /** The Teams the person owns in it. */
  teams: MyTeam[];
  nameRef: (el: HTMLAnchorElement | null) => void;
  /** The slug of the Organization being made the default, if any. */
  making: string | undefined;
  onMakeDefault: () => void;
}) {
  return (
    <tr>
      <Cell>
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <Link
            ref={nameRef}
            to="/o/$orgSlug"
            params={{ orgSlug: org.slug }}
            className={cx(dataLinkStyles, "font-medium")}
          >
            {org.name}
          </Link>{" "}
          {isDefault && <Pill>Default</Pill>}
        </span>
        {isDefault && (
          <span className="mt-0.5 block text-xs text-fg-3">Where you land after signing in</span>
        )}
      </Cell>
      <Cell>
        <Pill>{roleLabel[org.role]}</Pill>
        {teams.length > 0 && (
          <span className="mt-1 block text-xs text-fg-2">
            Team owner of{" "}
            {teams.map((t, i) => (
              <Fragment key={t.team.id}>
                {i > 0 && ", "}
                <Link
                  to="/o/$orgSlug/teams/$teamId"
                  params={{ orgSlug: org.slug, teamId: t.team.id }}
                  className={dataLinkStyles}
                >
                  {t.team.name}
                </Link>
              </Fragment>
            ))}
          </span>
        )}
      </Cell>
      <Cell>
        <Link
          to="/o/$orgSlug/notifications"
          params={{ orgSlug: org.slug }}
          // It starts with what it shows, and says whose they are.
          aria-label={`Notifications in ${org.name}`}
          className={dataLinkStyles}
        >
          Notifications
        </Link>
      </Cell>
      <Cell actions>
        {!isDefault && (
          <Button
            size="sm"
            // The pressed one keeps focus while it works, so a failure
            // leaves it there; the others wait.
            loading={making === org.slug}
            loadingLabel="Making default…"
            keepFocus
            disabled={making !== undefined && making !== org.slug}
            // It starts with what it shows, for voice control.
            aria-label={`Make default: ${org.name}`}
            onClick={onMakeDefault}
          >
            Make default
          </Button>
        )}
      </Cell>
    </tr>
  );
}
