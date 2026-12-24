import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { differingBindingCountsQuery } from "../api/queries";
import { linkStyles } from "./ui/styles";

/**
 * How many Rotation bindings differ from the current defaults, in the footer
 * of the Organization defaults, or of a Team's Defaults tab, teamId's:
 * "**412** of 2,318 Rotation bindings differ from the current defaults.
 * Review them", which opens the list of them. Nothing while none does, or
 * while they can't be counted. Only for people who may edit them.
 */
export function DifferingBindingsCount({ orgSlug, teamId }: { orgSlug: string; teamId?: string }) {
  const counts = useQuery(differingBindingCountsQuery(orgSlug, teamId)).data;
  if (!counts || counts.differing === 0) return null;
  const { differing, total } = counts;
  const one = differing === 1;
  return (
    <p className="text-sm text-fg-2">
      <b className="font-semibold text-fg tabular-nums">{differing.toLocaleString()}</b> of{" "}
      {teamId !== undefined && "this Team’s "}
      {total.toLocaleString()} Rotation binding{total === 1 ? "" : "s"} {one ? "differs" : "differ"}{" "}
      from the current defaults.{" "}
      <Link
        to="/o/$orgSlug/defaults/rotation-bindings"
        params={{ orgSlug }}
        search={teamId === undefined ? {} : { teamId }}
        className={linkStyles}
      >
        {one ? "Review it" : "Review them"}
      </Link>
    </p>
  );
}
