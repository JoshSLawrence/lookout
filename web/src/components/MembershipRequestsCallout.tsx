import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { requestCountsQuery } from "../api/queries";
import { Callout, linkStyles } from "./ui";

/**
 * On a Team page, for those who may decide them: how many people are
 * asking to join the Team, with a link to their Membership requests in
 * Requests.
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
  // The Membership requests to join this Team that the Account may decide,
  // counted by the server, however many there are.
  const count =
    useQuery(requestCountsQuery(orgSlug, { kind: "membership", teamId })).data?.toDecide ?? 0;
  if (count === 0) return null;
  return (
    <Callout tone="info" className={className}>
      <p>
        {count === 1 ? "1 person is" : `${count.toLocaleString()} people are`} asking to join.{" "}
        <Link
          to="/o/$orgSlug/requests"
          params={{ orgSlug }}
          search={{ kind: "membership", teamId }}
          className={`font-medium ${linkStyles}`}
        >
          Review them in Requests
        </Link>
      </p>
    </Callout>
  );
}
