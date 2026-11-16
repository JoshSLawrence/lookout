import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";

import type { ClaimRequest } from "../../api/client";
import { claimRequestsQuery, decideClaimRequest } from "../../api/queries";
import { JUSTIFICATION_MAX_LENGTH } from "../../components/Claims";
import {
  Button,
  Cell,
  ErrorAlert,
  Loading,
  Section,
  Table,
  Time,
  inputStyles,
  pageWidth,
} from "../../components/ui";
import { claimRequestStatusLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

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
      <h2 className="text-lg font-semibold text-stone-900">Claim requests</h2>
      <p className="mt-1 text-sm text-stone-600">
        Teams ask here to claim app registrations they aren’t Entra owners of. Approving one lets
        the Team claim it and denies every other Team’s request for it. Each requesting Team’s
        owners are emailed the outcome.
      </p>
      <Section title="Pending">
        {pending.isPending && <Loading />}
        <ErrorAlert error={pending.error} />
        {pending.data?.length === 0 && (
          <p className="text-sm text-stone-500">No claim requests are waiting.</p>
        )}
        {pending.data && pending.data.length > 0 && (
          <ul className="space-y-3">
            {pending.data.map((r) => (
              <PendingRequest key={r.id} orgSlug={orgSlug} request={r} />
            ))}
          </ul>
        )}
      </Section>
      <Section title="Decided">
        {decided.isPending && <Loading />}
        <ErrorAlert error={decided.error} />
        {decided.data?.length === 0 && (
          <p className="text-sm text-stone-500">No claim requests have been decided yet.</p>
        )}
        {decided.data && decided.data.length > 0 && (
          <Table head={["App registration", "Team", "Outcome", "Decided", "Reason"]}>
            {decided.data.map((r) => (
              <tr key={r.id}>
                <Cell>
                  <AppLink orgSlug={orgSlug} request={r} />
                </Cell>
                <Cell>{r.team.name}</Cell>
                <Cell>
                  {claimRequestStatusLabel[r.status]}
                  {r.automatic && <span className="block text-xs text-stone-500">Automatic</span>}
                </Cell>
                <Cell className="whitespace-nowrap text-stone-600">
                  {r.decidedAt && <Time at={r.decidedAt} />}
                  {r.decidedBy && (
                    <span className="block text-xs">by {r.decidedBy.displayName}</span>
                  )}
                </Cell>
                <Cell className="text-stone-700">{r.reason ?? "—"}</Cell>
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
      className="font-medium text-orange-700 hover:underline"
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
    <li aria-label={label} className="rounded-md border border-stone-200 p-4 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <AppLink orgSlug={orgSlug} request={request} />
        <span className="text-stone-600">
          for <span className="font-medium text-stone-900">{request.team.name}</span>, requested by{" "}
          {request.requestedBy?.displayName ?? "a former member"} on <Time at={request.createdAt} />
        </span>
      </div>
      <p className="mt-2 whitespace-pre-wrap text-stone-800">{request.justification}</p>
      <div className="mt-3 flex flex-wrap items-end gap-2">
        <label className="flex flex-col gap-1 text-xs font-medium text-stone-600">
          Reason (optional)
          <input
            value={reason}
            maxLength={JUSTIFICATION_MAX_LENGTH}
            onChange={(e) => {
              setReason(e.target.value);
            }}
            className={`${inputStyles} w-72`}
          />
        </label>
        <Button
          variant="primary"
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
          disabled={decide.isPending}
          aria-label={`Deny ${label}`}
          onClick={() => {
            decide.mutate("deny");
          }}
        >
          Deny
        </Button>
      </div>
      <ErrorAlert error={decide.error} />
    </li>
  );
}
