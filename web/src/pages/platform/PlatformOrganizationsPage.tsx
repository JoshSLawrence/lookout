import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";

import { allOrganizationsQuery, createOrganization, meQuery } from "../../api/queries";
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
import { slugify } from "../../labels";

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
    <main className={`${pageWidth} pb-8`}>
      <Section
        title="Create an Organization"
        description="You become its first Organization admin. The slug names it in URLs, such as /o/contoso."
      >
        <form
          className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            create.mutate();
          }}
        >
          <label className="flex flex-col gap-1 text-sm text-stone-700">
            Name
            <input
              required
              maxLength={100}
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                if (!slugEdited) setSlug(slugify(e.target.value));
              }}
              placeholder="Contoso"
              className={`${inputStyles} w-64`}
            />
          </label>
          <label className="flex flex-col gap-1 text-sm text-stone-700">
            Slug
            <input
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
              className={`${inputStyles} w-48 font-mono`}
            />
          </label>
          <Button type="submit" variant="primary" disabled={create.isPending}>
            Create Organization
          </Button>
        </form>
        <ErrorAlert error={create.error} />
      </Section>

      <Section title="Organizations">
        {orgs.isPending && <Loading />}
        <ErrorAlert error={orgs.error} />
        {orgs.data?.length === 0 && (
          <p className="text-sm text-stone-500">There are no Organizations yet.</p>
        )}
        {orgs.data && orgs.data.length > 0 && (
          <Table head={["Name", "Slug", "Created", ""]}>
            {orgs.data.map((o) => (
              <tr key={o.id}>
                <Cell className="font-medium">{o.name}</Cell>
                <Cell className="font-mono text-stone-600">{o.slug}</Cell>
                <Cell className="whitespace-nowrap text-stone-600">
                  <Time at={o.createdAt} />
                </Cell>
                <Cell className="text-right">
                  {mine.has(o.slug) ? (
                    <Link
                      to="/o/$orgSlug"
                      params={{ orgSlug: o.slug }}
                      className="text-orange-700 hover:underline"
                      aria-label={`Open ${o.name}`}
                    >
                      Open
                    </Link>
                  ) : (
                    <span className="text-xs text-stone-500">Not a member</span>
                  )}
                </Cell>
              </tr>
            ))}
          </Table>
        )}
      </Section>
    </main>
  );
}
