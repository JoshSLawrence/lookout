import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useState } from "react";

import { ApiError, type MemberDetail, type OwnershipTransfer } from "../../api/client";
import {
  memberQuery,
  membersQuery,
  orgQuery,
  previewOwnershipTransfer,
  removeMember,
  transferOwnership,
} from "../../api/queries";
import {
  Avatar,
  Button,
  Card,
  Checkbox,
  Cell,
  ConfirmDialog,
  EmptyState,
  ErrorAlert,
  Field,
  Loading,
  Notice,
  PageHeader,
  Pill,
  Section,
  Select,
  Table,
  Time,
  pageWidth,
} from "../../components/ui";
import { describeTransferTeam, roleLabel, teamRoleLabel } from "../../labels";
import { AdminsOnly } from "./MembersPage";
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
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  // A member's page is for Organization admins (ADR-0012).
  const detail = useQuery({ ...memberQuery(orgSlug, accountId), enabled: isAdmin });
  const others = useQuery({ ...membersQuery(orgSlug), enabled: isAdmin });

  if (org.data && !isAdmin) return <AdminsOnly title="Member" />;
  if (detail.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading />
      </main>
    );
  }
  if (detail.isError) {
    const notFound = detail.error instanceof ApiError && detail.error.status === 404;
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title={notFound ? "Member not found" : "Couldn’t load the member"} />
        <ErrorAlert error={detail.error} />
      </main>
    );
  }

  const { member, teams } = detail.data;
  const candidates = (others.data ?? [])
    .filter((m) => m.account.id !== accountId)
    .map((m) => ({ id: m.account.id, name: m.account.displayName }));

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
      />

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
                    className="font-medium text-fg hover:text-link hover:underline"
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

      {isAdmin && (
        <div className="mt-7 flex flex-col gap-5">
          <TransferSection
            orgSlug={orgSlug}
            detail={detail.data}
            candidates={candidates}
            key={`transfer-${accountId}`}
          />
          <RemoveSection
            orgSlug={orgSlug}
            detail={detail.data}
            candidates={candidates}
            key={`remove-${accountId}`}
          />
        </div>
      )}
    </main>
  );
}

interface Candidate {
  id: string;
  name: string;
}

function CandidateSelect({
  label,
  value,
  candidates,
  onChange,
}: {
  label: string;
  value: string;
  candidates: Candidate[];
  onChange: (id: string) => void;
}) {
  return (
    <Field label={label} className="w-64 max-w-full">
      <Select
        required
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      >
        <option value="">Choose a member…</option>
        {candidates.map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
          </option>
        ))}
      </Select>
    </Field>
  );
}

/** Transfer Team ownership: preview, then apply. */
function TransferSection({
  orgSlug,
  detail,
  candidates,
}: {
  orgSlug: string;
  detail: MemberDetail;
  candidates: Candidate[];
}) {
  const queryClient = useQueryClient();
  const accountId = detail.member.account.id;
  const [target, setTarget] = useState("");
  const [removeSource, setRemoveSource] = useState(false);
  const [preview, setPreview] = useState<OwnershipTransfer | null>(null);
  const [done, setDone] = useState<OwnershipTransfer | null>(null);

  const plan = useMutation({
    mutationFn: () => previewOwnershipTransfer(orgSlug, accountId, target, removeSource),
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
        target,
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
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          plan.mutate();
        }}
      >
        <CandidateSelect
          label="New Team owner"
          value={target}
          candidates={candidates}
          onChange={(id) => {
            setTarget(id);
            reset();
          }}
        />
        <Checkbox
          className="pb-2"
          label={`Remove ${name} from those Teams`}
          checked={removeSource}
          onChange={(e) => {
            setRemoveSource(e.target.checked);
            reset();
          }}
        />
        <Button
          type="submit"
          disabled={target === ""}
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

/** Remove from the Organization, naming replacement Team owners where needed. */
function RemoveSection({
  orgSlug,
  detail,
  candidates,
}: {
  orgSlug: string;
  detail: MemberDetail;
  candidates: Candidate[];
}) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const accountId = detail.member.account.id;
  const name = detail.member.account.displayName;
  const needOwner = detail.teams.filter((t) => t.lastTeamOwner);
  const [replacements, setReplacements] = useState<Record<string, string>>({});
  const ready = needOwner.every((t) => replacements[t.team.id]);

  const remove = useMutation({
    mutationFn: () => removeMember(orgSlug, accountId, replacements),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug] }),
        queryClient.invalidateQueries({ queryKey: ["me"] }),
      ]);
      await navigate({ to: "/o/$orgSlug/members", params: { orgSlug } });
    },
  });

  return (
    <Card
      region
      title="Remove from the Organization"
      tone="danger"
      description={`${name} also leaves every Team they’re on.`}
    >
      {needOwner.length > 0 && (
        <div className="mb-4 flex flex-col gap-3">
          <p className="text-sm text-fg-2">
            {name} is the last Team owner of {needOwner.length === 1 ? "this Team" : "these Teams"}.
            Choose who takes over each one; they join the Team if they aren’t on it.
          </p>
          {needOwner.map((t) => (
            <CandidateSelect
              key={t.team.id}
              label={`Team owner of ${t.team.name}`}
              value={replacements[t.team.id] ?? ""}
              candidates={candidates}
              onChange={(id) => {
                setReplacements((r) => ({ ...r, [t.team.id]: id }));
              }}
            />
          ))}
        </div>
      )}
      <ConfirmDialog
        label="Remove from the Organization"
        confirmLabel={`Remove ${name}`}
        description={`${name} loses access to this Organization and leaves every Team they’re on.`}
        disabled={remove.isPending || !ready}
        onConfirm={() => {
          remove.mutate();
        }}
      />
      <ErrorAlert error={remove.error} />
    </Card>
  );
}
