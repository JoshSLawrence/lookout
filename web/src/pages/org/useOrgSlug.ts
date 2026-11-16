import { useParams } from "@tanstack/react-router";

/** The slug of the Organization in the URL, for pages under /o/$orgSlug. */
export function useOrgSlug(): string {
  const { orgSlug } = useParams({ strict: false });
  if (orgSlug === undefined) {
    throw new Error("useOrgSlug is only for pages under /o/$orgSlug");
  }
  return orgSlug;
}
