import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Check, Inbox, X } from "lucide-react";
import { useState } from "react";

import type { ClaimRequest } from "../../api/client";
import { claimRequestsQuery, decideClaimRequest } from "../../api/queries";
import { JUSTIFICATION_MAX_LENGTH } from "../../components/Claims";
import {
  ActionGroup,
  Button,
  Cell,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  PageHeader,
  Pill,
  Section,
  Skeleton,
  SkeletonRows,
  Table,
  Time,
  cx,
  linkStyles,
  pageWidth,
  type PillTone,
} from "../../components/ui";
import { claimRequestStatusLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

const outcomeTones: Record<ClaimRequest["status"], PillTone> = {
  pending: "warning",
  approved: "success",
  denied: "danger",
  cancelled: "neutral",
};

const decidedHead = ["App registration", "Team", "Outcome", "Decided", "Reason"];

/**
 * The Requests view, for Organization admins: pending claim requests to
 * approve or deny, with an optional reason the requesting Team's owners
 * are emailed, and the recently decided ones.
 */
export function RequestsPage() {
  const orgSlug = useOrgSlug();
  const pending = useQuery(claimRequestsQuery(orgSlug, "pending"));
  const decided = useQuery(claimRequestsQuery(orgSlug, "decided"));

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Claim requests"
        pills={
          pending.data !== undefined &&
          pending.data.length > 0 && (
            <Pill tone="warning" dot>
              {pending.data.length} pending
            </Pill>
          )
        }
        description="Teams ask here to claim app registrations they aren’t Entra owners of. Approving one lets the Team claim it and denies every other Team’s request for it. Each requesting Team’s owners are emailed the outcome."
      />
      <Section title="Pending">
        <ErrorAlert error={pending.error} />
        {pending.isPending && (
          <div aria-hidden className="rounded-lg border border-border bg-surface p-4 shadow-sm">
            <Skeleton className="h-4 w-1/2" />
            <Skeleton className="mt-3 h-4 w-3/4" />
          </div>
        )}
        {pending.data?.length === 0 && (
          <EmptyState icon={Inbox} title="No claim requests are waiting.">
            When a Team asks to claim an app registration it isn’t an Entra owner of, its request
            waits here for your decision.
          </EmptyState>
        )}
        {pending.data && pending.data.length > 0 && (
          <ul className="flex flex-col gap-3">
            {pending.data.map((r) => (
              <PendingRequest key={r.id} orgSlug={orgSlug} request={r} />
            ))}
          </ul>
        )}
      </Section>
      <Section title="Decided">
        <ErrorAlert error={decided.error} />
        {decided.isPending && (
          <Table head={decidedHead} label="Decided claim requests">
            <SkeletonRows columns={decidedHead.length} />
          </Table>
        )}
        {decided.data?.length === 0 && (
          <EmptyState title="No claim requests have been decided yet." />
        )}
        {decided.data && decided.data.length > 0 && (
          <Table head={decidedHead} label="Decided claim requests">
            {decided.data.map((r) => (
              <tr key={r.id}>
                <Cell>
                  <AppLink orgSlug={orgSlug} request={r} />
                </Cell>
                <Cell>{r.team.name}</Cell>
                <Cell>
                  <span className="inline-flex flex-wrap items-center gap-1.5">
                    <Pill tone={outcomeTones[r.status]} dot>
                      {claimRequestStatusLabel[r.status]}
                    </Pill>
                    {r.automatic && <Pill tone="outline">Automatic</Pill>}
                  </span>
                </Cell>
                <Cell className="whitespace-nowrap text-fg-2 tabular-nums">
                  {r.decidedAt && <Time at={r.decidedAt} />}
                  {r.decidedBy && (
                    <span className="block text-xs">by {r.decidedBy.displayName}</span>
                  )}
                </Cell>
                <Cell className="min-w-48 text-fg-2">{r.reason ?? "—"}</Cell>
              </tr>
            ))}
          </Table>
        )}
      </Section>
    </main>
  );
}

function AppLink({ orgSlug, request }: { orgSlug: string; request: ClaimRequest }) {
  return (
    <Link
      to="/o/$orgSlug/app-registrations/$appRegistrationId"
      params={{ orgSlug, appRegistrationId: request.appRegistration.id }}
      className={cx("font-medium", linkStyles)}
    >
      {request.appRegistration.displayName}
    </Link>
  );
}

function PendingRequest({ orgSlug, request }: { orgSlug: string; request: ClaimRequest }) {
  const queryClient = useQueryClient();
  const [reason, setReason] = useState("");
  const decide = useMutation({
    mutationFn: (decision: "approve" | "deny") =>
      decideClaimRequest(orgSlug, request.id, decision, reason),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "claim-requests"] }),
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] }),
      ]);
    },
  });
  const label = `${request.team.name}’s request for ${request.appRegistration.displayName}`;
  return (
    <li
      aria-label={label}
      className="overflow-hidden rounded-lg border border-border bg-surface shadow-sm"
    >
      <div className="px-[18px] py-4">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <AppLink orgSlug={orgSlug} request={request} />
          <Pill tone="warning" dot>
            {claimRequestStatusLabel[request.status]}
          </Pill>
        </div>
        <p className="mt-1 text-sm text-fg-2">
          For <span className="font-medium text-fg">{request.team.name}</span>, requested by{" "}
          {request.requestedBy?.displayName ?? "a former member"} on <Time at={request.createdAt} />
        </p>
        <p className="mt-3 max-w-[70ch] whitespace-pre-wrap">{request.justification}</p>
        <ErrorAlert error={decide.error} />
      </div>
      <div className="flex flex-wrap items-end gap-x-3 gap-y-2 border-t border-border bg-surface-2 px-[18px] py-3">
        <Field label="Reason (optional)" className="flex-[1_1_240px] min-[860px]:max-w-sm">
          <Input
            value={reason}
            maxLength={JUSTIFICATION_MAX_LENGTH}
            onChange={(e) => {
              setReason(e.target.value);
            }}
          />
        </Field>
        <ActionGroup>
          <Button
            variant="primary"
            icon={Check}
            disabled={decide.isPending}
            aria-label={`Approve ${label}`}
            onClick={() => {
              decide.mutate("approve");
            }}
          >
            Approve
          </Button>
          <Button
            variant="danger"
            icon={X}
            disabled={decide.isPending}
            aria-label={`Deny ${label}`}
            onClick={() => {
              decide.mutate("deny");
            }}
          >
            Deny
          </Button>
        </ActionGroup>
      </div>
    </li>
  );
}
