import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { membershipRequestsQuery } from "../api/queries";
import { Callout, linkStyles } from "./ui";

/**
 * On a Team page, for those who may decide them: how many people are
 * asking to join the Team, with a link to their Membership requests in
 * Requests. It shares the pending list the sidebar's count loads.
 */
export function MembershipRequestsCallout({
  orgSlug,
  teamId,
  className,
}: {
  orgSlug: string;
  teamId: string;
  className?: string;
}) {
  const pending = useQuery(membershipRequestsQuery(orgSlug, "pending"));
  const count = (pending.data ?? []).filter((r) => r.team.id === teamId && r.canDecide).length;
  if (count === 0) return null;
  return (
    <Callout tone="info" className={className}>
      <p>
        {count === 1 ? "1 person is" : `${String(count)} people are`} asking to join.{" "}
        <Link
          to="/o/$orgSlug/requests"
          params={{ orgSlug }}
          search={{ tab: "decide", kind: "membership", teamId }}
          className={`font-medium ${linkStyles}`}
        >
          Review them in Requests
        </Link>
      </p>
    </Callout>
  );
}
