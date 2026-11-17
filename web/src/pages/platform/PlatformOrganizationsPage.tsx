import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Building, Plus } from "lucide-react";
import { useState } from "react";

import { allOrganizationsQuery, createOrganization, meQuery } from "../../api/queries";
import {
  Button,
  Card,
  Cell,
  EmptyState,
  ErrorAlert,
  Field,
  Input,
  Pill,
  Section,
  SkeletonRows,
  Table,
  Time,
  buttonStyles,
} from "../../components/ui";
import { slugify } from "../../labels";

const head = [
  "Name",
  "Slug",
  "Created",
  { label: "Actions", kind: "actions" as const, hidden: true },
];

/** Every Organization, and a form to create one. */
export function PlatformOrganizationsPage() {
  const me = useQuery(meQuery);
  const orgs = useQuery(allOrganizationsQuery);
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [slugEdited, setSlugEdited] = useState(false);

  const create = useMutation({
    mutationFn: () => createOrganization(name, slug),
    onSuccess: async () => {
      setName("");
      setSlug("");
      setSlugEdited(false);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["platform", "organizations"] }),
        queryClient.invalidateQueries({ queryKey: ["me"] }),
      ]);
    },
  });
  const mine = new Set(me.data?.organizations.map((o) => o.slug));

  return (
    <div>
      <form
        className="mt-7"
        aria-label="Create an Organization"
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
      >
        <Card
          title="Create an Organization"
          description="You become its first Organization admin. The slug names it in URLs, such as /o/contoso."
          footer={
            <Button
              type="submit"
              variant="primary"
              icon={Plus}
              loading={create.isPending}
              loadingLabel="Creating…"
            >
              Create Organization
            </Button>
          }
        >
          <div className="grid gap-4 min-[640px]:grid-cols-2">
            <Field label="Name">
              <Input
                required
                maxLength={100}
                value={name}
                onChange={(e) => {
                  setName(e.target.value);
                  if (!slugEdited) setSlug(slugify(e.target.value));
                }}
                placeholder="Contoso"
              />
            </Field>
            <Field
              label="Slug"
              help="Lowercase letters and digits, in words joined by single hyphens."
            >
              <Input
                required
                maxLength={40}
                pattern="[a-z0-9]+(-[a-z0-9]+)*"
                title="Lowercase letters and digits, in words joined by single hyphens"
                value={slug}
                onChange={(e) => {
                  setSlug(e.target.value);
                  setSlugEdited(true);
                }}
                placeholder="contoso"
                className="font-mono"
              />
            </Field>
          </div>
          <ErrorAlert error={create.error} />
        </Card>
      </form>

      <Section title="Organizations">
        <ErrorAlert error={orgs.error} />
        {orgs.isPending && (
          <Table head={head} label="Organizations">
            <SkeletonRows columns={head.length} />
          </Table>
        )}
        {orgs.data?.length === 0 && (
          <EmptyState icon={Building} title="There are no Organizations yet.">
            Create the first one above.
          </EmptyState>
        )}
        {orgs.data && orgs.data.length > 0 && (
          <Table head={head} label="Organizations">
            {orgs.data.map((o) => (
              <tr key={o.id}>
                <Cell className="font-medium">{o.name}</Cell>
                <Cell className="font-mono whitespace-nowrap text-fg-2">{o.slug}</Cell>
                <Cell className="whitespace-nowrap text-fg-2 tabular-nums">
                  <Time at={o.createdAt} />
                </Cell>
                <Cell actions>
                  {mine.has(o.slug) ? (
                    <Link
                      to="/o/$orgSlug"
                      params={{ orgSlug: o.slug }}
                      className={buttonStyles("secondary", "sm")}
                      aria-label={`Open ${o.name}`}
                    >
                      Open
                    </Link>
                  ) : (
                    <Pill tone="outline">Not a member</Pill>
                  )}
                </Cell>
              </tr>
            ))}
          </Table>
        )}
      </Section>
    </div>
  );
}
