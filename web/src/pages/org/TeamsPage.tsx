import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Plus, Users } from "lucide-react";
import { useId, useState } from "react";

import { createTeam, teamsQuery } from "../../api/queries";
import {
  Button,
  Cell,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  PageHeader,
  Pill,
  SkeletonRows,
  Table,
  pageWidth,
  type Column,
} from "../../components/ui";
import { teamRoleLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

const head: Column[] = ["Team", "Team owners", { label: "Members", kind: "num" }, "Your role"];

/** The Organization's Teams. Any member can create one. */
export function TeamsPage() {
  const orgSlug = useOrgSlug();
  const teams = useQuery(teamsQuery(orgSlug));

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Teams"
        description="A Team claims app registrations, gets their expiry emails and rotates their client secrets."
        actions={<CreateTeamDialog orgSlug={orgSlug} />}
      />
      <ErrorAlert error={teams.error} />
      {teams.data?.length === 0 ? (
        <EmptyState icon={Users} title="No Teams yet">
          Create a Team to claim app registrations. You become its first Team owner.
        </EmptyState>
      ) : (
        !teams.isError && (
          <Table head={head} label="Teams">
            {teams.data === undefined ? (
              <SkeletonRows columns={head.length} />
            ) : (
              teams.data.map((team) => (
                <tr key={team.id}>
                  <Cell>
                    <Link
                      to="/o/$orgSlug/teams/$teamId"
                      params={{ orgSlug, teamId: team.id }}
                      className="font-medium text-fg hover:text-link hover:underline"
                    >
                      {team.name}
                    </Link>
                  </Cell>
                  <Cell className="text-fg-2">
                    {team.owners.map((o) => o.displayName).join(", ")}
                  </Cell>
                  <Cell num>{team.memberCount}</Cell>
                  <Cell>
                    {team.myRole ? (
                      <Pill tone={team.myRole === "owner" ? "accent" : "neutral"}>
                        {teamRoleLabel[team.myRole]}
                      </Pill>
                    ) : (
                      <span className="text-fg-3">—</span>
                    )}
                  </Cell>
                </tr>
              ))
            )}
          </Table>
        )
      )}
    </main>
  );
}

/** Create a Team: a header button that opens a dialog asking for its name. */
function CreateTeamDialog({ orgSlug }: { orgSlug: string }) {
  const formId = useId();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");

  const create = useMutation({
    mutationFn: () => createTeam(orgSlug, name),
    onSuccess: async (team) => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
      setOpen(false);
      setName("");
      await navigate({ to: "/o/$orgSlug/teams/$teamId", params: { orgSlug, teamId: team.id } });
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) create.reset();
        setOpen(o);
      }}
      trigger={
        <Button variant="primary" icon={Plus}>
          Create a Team
        </Button>
      }
      title="Create a Team"
      description="You become its first Team owner, and can then add other members of this Organization."
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            disabled={name.trim() === ""}
            loading={create.isPending}
            loadingLabel="Creating…"
          >
            Create Team
          </Button>
        </>
      }
    >
      <form
        id={formId}
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
      >
        <Field label="Team name" help="Unique in this Organization, ignoring case.">
          <Input
            required
            maxLength={100}
            value={name}
            onChange={(e) => {
              setName(e.target.value);
            }}
            placeholder="Payments"
            autoComplete="off"
          />
        </Field>
        <ErrorAlert error={create.error} />
      </form>
    </Dialog>
  );
}
