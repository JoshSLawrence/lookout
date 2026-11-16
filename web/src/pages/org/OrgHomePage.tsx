import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { orgQuery } from "../../api/queries";
import { useOrgSlug } from "./useOrgSlug";
import { pageWidth } from "../../components/ui";

/** An Organization's overview. */
export function OrgHomePage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  if (!org.data) return null;

  return (
    <main className={`${pageWidth} py-8 text-sm text-stone-600`}>
      <p>
        You’re {org.data.role === "admin" ? "an Organization admin" : "a member"} of{" "}
        <span className="font-medium text-stone-900">{org.data.name}</span>.
      </p>
      <p className="mt-2">
        Browse every app registration in its Entra tenants, and their client secrets, on the{" "}
        <Link
          to="/o/$orgSlug/app-registrations"
          params={{ orgSlug }}
          className="text-orange-700 hover:underline"
        >
          App registrations
        </Link>{" "}
        page.
      </p>
      <p className="mt-2">
        See who else is here on the{" "}
        <Link
          to="/o/$orgSlug/members"
          params={{ orgSlug }}
          className="text-orange-700 hover:underline"
        >
          Members
        </Link>{" "}
        page.
      </p>
    </main>
  );
}
