import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import {
  type AccountSummary,
  type MemberDetail,
  type OwnershipTransfer,
  isNotFound,
  loadFailed,
} from "../../api/client";
import {
  memberQuery,
  patchListedMember,
  previewOwnershipTransfer,
  removeMember,
  transferOwnership,
} from "../../api/queries";
import {
  Avatar,
  Button,
  Callout,
  Card,
  Checkbox,
  Cell,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Loading,
  Notice,
  PageHeader,
  Pill,
  Section,
  Table,
  Time,
  cx,
  dataLinkStyles,
  pageWidth,
} from "../../components/ui";
import { MemberSearch } from "../../components/MemberSearch";
import { describeTransferTeam, roleLabel, teamRoleLabel } from "../../labels";
import { AdminsOnly } from "./MembersPage";
import { useOrg } from "../../useOrg";
import { useOrgSlug } from "./useOrgSlug";

/**
 * An Organization member and their Teams. Organization admins transfer their
 * Team ownership here, and remove them from the Organization, naming a
 * replacement on each Team where they're the last Team owner.
 */
export function MemberPage() {
  const orgSlug = useOrgSlug();
  const { accountId } = useParams({ strict: false });
  if (accountId === undefined) {
    throw new Error("MemberPage is only for /o/$orgSlug/members/$accountId");
  }
  const isAdmin = useOrg().role === "admin";
  // A member's page is for Organization admins (ADR-0012).
  const detail = useQuery({ ...memberQuery(orgSlug, accountId), enabled: isAdmin });
  // Whatever changes them here is in the member directory Back returns to:
  // as they're loaded afresh, not from a cache that may be older than the
  // list's (lists-at-scale.md §4.5).
  const queryClient = useQueryClient();
  const loaded = detail.isFetchedAfterMount && !detail.isRefetchError ? detail.data : undefined;
  useEffect(() => {
    if (loaded) patchListedMember(queryClient, orgSlug, loaded.member, { own: false });
  }, [queryClient, orgSlug, loaded]);

  if (!isAdmin) return <AdminsOnly title="Member" />;
  if (detail.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading />
      </main>
    );
  }
  // A reload that fails for a moment leaves the page, and any dialog open on
  // it, as it was.
  if (loadFailed(detail) || detail.data === undefined) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader
          title={isNotFound(detail.error) ? "Member not found" : "Couldn’t load the member"}
        />
        <ErrorAlert error={detail.error} />
      </main>
    );
  }

  const { member, teams } = detail.data;
  // Who can take over: anyone in the Organization but this member.
  const exclude = new Set([accountId]);

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={
          <span className="inline-flex items-center gap-3">
            <Avatar name={member.account.displayName} />
            {member.account.displayName}
          </span>
        }
        pills={
          <Pill tone={member.role === "admin" ? "accent" : "neutral"}>
            {roleLabel[member.role]}
          </Pill>
        }
        description={
          <>
            {(member.account.email ?? member.account.username) && (
              <>{member.account.email ?? member.account.username} · </>
            )}
            Last signed in <Time at={member.lastSignInAt} />
          </>
        }
        actions={
          <RemoveDialog
            orgSlug={orgSlug}
            detail={detail.data}
            exclude={exclude}
            key={`remove-${accountId}`}
          />
        }
      />

      {/* A reload that keeps failing: what's shown is what last loaded. */}
      {detail.error && (
        <div className="mb-5">
          <ErrorAlert error={detail.error} />
        </div>
      )}
      <Section title="Teams" className="mt-0">
        {teams.length === 0 ? (
          <EmptyState title="Not on any Team">
            {member.account.displayName} isn’t a Team member or Team owner of any Team.
          </EmptyState>
        ) : (
          <Table head={["Team", "Team role"]}>
            {teams.map((t) => (
              <tr key={t.team.id}>
                <Cell>
                  <Link
                    to="/o/$orgSlug/teams/$teamId"
                    params={{ orgSlug, teamId: t.team.id }}
                    className={cx("font-medium", dataLinkStyles)}
                  >
                    {t.team.name}
                  </Link>
                </Cell>
                <Cell>
                  <span className="inline-flex flex-wrap gap-1.5">
                    <Pill tone={t.role === "owner" ? "accent" : "neutral"}>
                      {teamRoleLabel[t.role]}
                    </Pill>
                    {t.lastTeamOwner && <Pill tone="warning">Last Team owner</Pill>}
                  </span>
                </Cell>
              </tr>
            ))}
          </Table>
        )}
      </Section>

      <div className="mt-7">
        <TransferSection
          orgSlug={orgSlug}
          detail={detail.data}
          exclude={exclude}
          key={`transfer-${accountId}`}
        />
      </div>
    </main>
  );
}

/** Transfer Team ownership: preview, then apply. */
function TransferSection({
  orgSlug,
  detail,
  exclude,
}: {
  orgSlug: string;
  detail: MemberDetail;
  /** Who can't take over. */
  exclude: ReadonlySet<string>;
}) {
  const queryClient = useQueryClient();
  const accountId = detail.member.account.id;
  const [target, setTarget] = useState<AccountSummary>();
  const [removeSource, setRemoveSource] = useState(false);
  const [preview, setPreview] = useState<OwnershipTransfer | null>(null);
  const [done, setDone] = useState<OwnershipTransfer | null>(null);

  const plan = useMutation({
    mutationFn: (to: AccountSummary) =>
      previewOwnershipTransfer(orgSlug, accountId, to.id, removeSource),
    onSuccess: (p) => {
      setDone(null);
      setPreview(p);
    },
  });
  // The transfer goes ahead only if it would change exactly the previewed
  // Teams.
  const apply = useMutation({
    mutationFn: (previewed: OwnershipTransfer) =>
      transferOwnership(
        orgSlug,
        accountId,
        previewed.target.id,
        removeSource,
        previewed.teams.map((t) => t.team.id),
      ),
    onSuccess: async (result) => {
      setPreview(null);
      setDone(result);
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug] });
    },
  });
  // A preview is for the choices it was made with.
  const reset = () => {
    setPreview(null);
    setDone(null);
  };
  const name = detail.member.account.displayName;

  return (
    <Card
      region
      title="Transfer Team ownership"
      description={`Make another member Team owner of every Team ${name} is a Team owner of. ${name} then becomes a Team member there, or leaves those Teams.`}
    >
      <form
        className="flex flex-col items-start gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (target) plan.mutate(target);
        }}
      >
        <MemberSearch
          orgSlug={orgSlug}
          label="New Team owner"
          className="w-96 max-w-full"
          exclude={exclude}
          value={target}
          onChange={(a) => {
            setTarget(a);
            reset();
          }}
        />
        <Checkbox
          label={`Remove ${name} from those Teams`}
          checked={removeSource}
          onChange={(e) => {
            setRemoveSource(e.target.checked);
            reset();
          }}
        />
        <Button
          type="submit"
          disabled={target === undefined}
          loading={plan.isPending}
          loadingLabel="Previewing…"
        >
          Preview
        </Button>
      </form>
      <ErrorAlert error={plan.error ?? apply.error} />
      {preview && (
        <div className="mt-4">
          {preview.teams.length === 0 ? (
            <Notice>{name} isn’t a Team owner of any Team, so there’s nothing to transfer.</Notice>
          ) : (
            <>
              <TransferTable transfer={preview} />
              <div className="mt-3">
                <Button
                  variant="primary"
                  loading={apply.isPending}
                  loadingLabel="Transferring…"
                  onClick={() => {
                    apply.mutate(preview);
                  }}
                >
                  Transfer ownership
                </Button>
              </div>
            </>
          )}
        </div>
      )}
      {done && (
        <div className="mt-4">
          <p role="status" className="mb-3 text-sm text-fg">
            Transferred Team ownership of {done.teams.length}{" "}
            {done.teams.length === 1 ? "Team" : "Teams"} to {done.target.displayName}.
          </p>
          {done.teams.length > 0 && <TransferTable transfer={done} />}
        </div>
      )}
    </Card>
  );
}

function TransferTable({ transfer }: { transfer: OwnershipTransfer }) {
  return (
    <Table head={["Team", "What changes"]}>
      {transfer.teams.map((t) => (
        <tr key={t.team.id}>
          <Cell className="font-medium">{t.team.name}</Cell>
          <Cell>{describeTransferTeam(t, transfer)}</Cell>
        </tr>
      ))}
    </Table>
  );
}

/**
 * Remove from the Organization, naming replacement Team owners where needed:
 * the page header's last action.
 */
function RemoveDialog({
  orgSlug,
  detail,
  exclude,
}: {
  orgSlug: string;
  detail: MemberDetail;
  /** Who can't take over. */
  exclude: ReadonlySet<string>;
}) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const accountId = detail.member.account.id;
  const name = detail.member.account.displayName;
  const needOwner = detail.teams.filter((t) => t.lastTeamOwner);
  const [open, setOpen] = useState(false);
  const [replacements, setReplacements] = useState<Record<string, AccountSummary>>({});
  const ready = needOwner.every((t) => replacements[t.team.id]);

  const remove = useMutation({
    mutationFn: () =>
      removeMember(
        orgSlug,
        accountId,
        Object.fromEntries(Object.entries(replacements).map(([teamId, a]) => [teamId, a.id])),
      ),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug] }),
        queryClient.invalidateQueries({ queryKey: ["me"] }),
      ]);
      await navigate({ to: "/o/$orgSlug/members", params: { orgSlug } });
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Not while removing, whose answer, such as an error, it shows.
        if (remove.isPending) return;
        setOpen(o);
        if (!o) {
          setReplacements({});
          remove.reset();
        }
      }}
      trigger={<Button variant="danger">Remove from Organization…</Button>}
      title={`Remove ${name}?`}
      description={`${name} loses access to this Organization and leaves every Team they’re on.`}
      // Not a form: Enter in a search, over a name half typed, must not
      // remove them with whoever was picked before.
      footer={
        <>
          <DialogClose>
            <Button disabled={remove.isPending}>Cancel</Button>
          </DialogClose>
          <Button
            variant="danger-solid"
            disabled={!ready}
            loading={remove.isPending}
            loadingLabel="Removing…"
            keepFocus
            onClick={() => {
              if (!remove.isPending) remove.mutate();
            }}
          >
            Remove {name}
          </Button>
        </>
      }
    >
      {/* No body, and so no gap, when there's nothing to say or ask. */}
      {needOwner.length === 0 && !remove.error ? undefined : (
        <div className="flex flex-col gap-3">
          {needOwner.length > 0 && (
            <Callout tone="warning">
              <p>
                {name} is the last Team owner of{" "}
                {needOwner.length === 1 ? "this Team" : "these Teams"}. Choose who takes over each
                one; they join the Team if they aren’t on it.
              </p>
            </Callout>
          )}
          {needOwner.map((t) => (
            <MemberSearch
              key={t.team.id}
              orgSlug={orgSlug}
              label={`Team owner of ${t.team.name}`}
              exclude={exclude}
              value={replacements[t.team.id]}
              onChange={(a) => {
                setReplacements((r) => ({ ...r, [t.team.id]: a }));
              }}
            />
          ))}
          <ErrorAlert error={remove.error} />
        </div>
      )}
    </Dialog>
  );
}
