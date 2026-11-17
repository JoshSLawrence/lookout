import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { createTeam, teamsQuery } from "../../api/queries";
import {
  Button,
  Cell,
  ErrorAlert,
  Loading,
  Table,
  inputStyles,
  pageWidth,
} from "../../components/ui";
import { teamRoleLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

/** The Organization's Teams, and a form any member can use to create one. */
export function TeamsPage() {
  const orgSlug = useOrgSlug();
  const teams = useQuery(teamsQuery(orgSlug));
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [name, setName] = useState("");

  const create = useMutation({
    mutationFn: () => createTeam(orgSlug, name),
    onSuccess: async (team) => {
      setName("");
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
      await navigate({ to: "/o/$orgSlug/teams/$teamId", params: { orgSlug, teamId: team.id } });
    },
  });

  return (
    <main className={`${pageWidth} py-8`}>
      <h1 className="text-title">Teams</h1>
      <h2 className="mt-6 text-lg font-semibold text-stone-900">Create a Team</h2>
      <p className="mt-1 text-sm text-stone-600">
        You become its first Team owner, and can then add other members of this Organization.
      </p>
      <form
        className="mt-3 flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
      >
        <label className="flex flex-col gap-1 text-sm text-stone-700">
          Team name
          <input
            required
            maxLength={100}
            value={name}
            onChange={(e) => {
              setName(e.target.value);
            }}
            placeholder="Payments"
            className={`${inputStyles} w-64`}
          />
        </label>
        <Button type="submit" variant="primary" disabled={create.isPending}>
          Create Team
        </Button>
      </form>
      <ErrorAlert error={create.error} />

      <h2 className="mt-8 text-lg font-semibold text-stone-900">All Teams</h2>
      {teams.isPending && <Loading />}
      <ErrorAlert error={teams.error} />
      {teams.data?.length === 0 && <p className="mt-2 text-sm text-stone-500">No Teams yet.</p>}
      {teams.data && teams.data.length > 0 && (
        <div className="mt-4">
          <Table head={["Team", "Team owners", "Members", "Your role"]}>
            {teams.data.map((team) => (
              <tr key={team.id}>
                <Cell>
                  <Link
                    to="/o/$orgSlug/teams/$teamId"
                    params={{ orgSlug, teamId: team.id }}
                    className="font-medium text-orange-700 hover:underline"
                  >
                    {team.name}
                  </Link>
                </Cell>
                <Cell>{team.owners.map((o) => o.displayName).join(", ")}</Cell>
                <Cell>{team.memberCount}</Cell>
                <Cell className="text-stone-600">
                  {team.myRole ? teamRoleLabel[team.myRole] : "—"}
                </Cell>
              </tr>
            ))}
          </Table>
        </div>
      )}
    </main>
  );
}
