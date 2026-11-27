import { useQuery } from "@tanstack/react-query";
import { Link, useMatches, useParams, type StaticDataRouteOption } from "@tanstack/react-router";
import type { ComponentType } from "react";

import {
  appRegistrationQuery,
  entraTenantQuery,
  keyVaultConnectionQuery,
  meQuery,
  memberQuery,
  orgQuery,
  registeredVaultQuery,
  rotationBindingQuery,
  teamQuery,
} from "../api/queries";
import { cx } from "./ui";

/**
 * Where the open page sits, built from the route tree: each route's
 * staticData.crumb, and the page a detail page belongs to
 * (staticData.crumbParent), and the one that belongs to, such as Contoso /
 * App registrations / billing-api. The last crumb is the open page. On a phone only the last
 * two show.
 */
export function Breadcrumbs() {
  const matches = useMatches();
  const crumbs = matches.flatMap((match) => {
    const { crumb, crumbParent } = match.staticData;
    return [
      ...parentCrumbs(crumbParent),
      ...(crumb ? [{ id: match.routeId, label: crumb, to: match.fullPath }] : []),
    ].map((c) => ({ ...c, params: match.params }));
  });
  if (crumbs.length === 0) return null;

  return (
    <nav aria-label="Breadcrumb" className="min-w-0">
      <ol className="flex min-w-0 items-center gap-1.5 text-[13px] text-fg-3">
        {crumbs.map((c, i) => {
          const Label = c.label;
          const text = typeof Label === "string" ? Label : <Label />;
          const last = i === crumbs.length - 1;
          return (
            <li
              key={c.id}
              className={cx(
                "flex min-w-0 items-center gap-1.5",
                i < crumbs.length - 2 && "max-[860px]:hidden",
                // The open page's name gives way last.
                last ? "shrink" : "shrink-[3]",
              )}
            >
              {i > 0 && (
                <span
                  aria-hidden
                  className={cx("shrink-0", i === crumbs.length - 2 && "max-[860px]:hidden")}
                >
                  /
                </span>
              )}
              {last ? (
                <span aria-current="page" className="truncate font-medium text-fg">
                  {text}
                </span>
              ) : (
                <Link
                  to={c.to}
                  params={c.params as never}
                  // An ancestor of the open page, never the page itself.
                  activeOptions={{ exact: true }}
                  className="truncate rounded-sm text-fg-2 transition-colors duration-[120ms] ease-out hover:text-fg"
                >
                  {text}
                </Link>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

/** The crumbs of the page a detail page belongs to, and of its parents before it. */
function parentCrumbs(
  route: StaticDataRouteOption["crumbParent"],
): { id: string; label: string | ComponentType; to: string }[] {
  if (!route) return [];
  const { crumb, crumbParent } = route.options.staticData ?? {};
  return [
    ...parentCrumbs(crumbParent),
    ...(crumb ? [{ id: route.id, label: crumb, to: route.fullPath }] : []),
  ];
}

// The crumbs that name an object. They read the query its page makes, from
// the cache, and never fetch it themselves. While it loads, or if it fails,
// they say what kind of object it is. Their return types are spelled out: the routes name these
// components, so inferring them would make the router's types circular, and
// every route's params would become any.

/** The Organization in the URL. */
export function OrganizationCrumb(): string {
  const { orgSlug = "" } = useParams({ strict: false });
  const org = useQuery({ ...orgQuery(orgSlug), enabled: false });
  const me = useQuery(meQuery);
  return (
    org.data?.name ?? me.data?.organizations.find((o) => o.slug === orgSlug)?.name ?? "Organization"
  );
}

/** The app registration in the URL. */
export function AppRegistrationCrumb(): string {
  const { orgSlug = "", appRegistrationId = "" } = useParams({ strict: false });
  const app = useQuery({ ...appRegistrationQuery(orgSlug, appRegistrationId), enabled: false });
  return app.data?.appRegistration.displayName ?? "App registration";
}

/** The Rotation binding in the URL. */
export function RotationBindingCrumb(): string {
  const { orgSlug = "", appRegistrationId = "", bindingId = "" } = useParams({ strict: false });
  const binding = useQuery({
    ...rotationBindingQuery(orgSlug, appRegistrationId, bindingId),
    enabled: false,
  });
  return binding.data?.keyVaultSecretName ?? "Rotation binding";
}

/** The Team in the URL. */
export function TeamCrumb(): string {
  const { orgSlug = "", teamId = "" } = useParams({ strict: false });
  const team = useQuery({ ...teamQuery(orgSlug, teamId), enabled: false });
  return team.data?.name ?? "Team";
}

/** The member in the URL. */
export function MemberCrumb(): string {
  const { orgSlug = "", accountId = "" } = useParams({ strict: false });
  const member = useQuery({ ...memberQuery(orgSlug, accountId), enabled: false });
  return member.data?.member.account.displayName ?? "Member";
}

/** The Entra tenant in the URL. */
export function EntraTenantCrumb(): string {
  const { orgSlug = "", tenantId = "" } = useParams({ strict: false });
  const tenant = useQuery({ ...entraTenantQuery(orgSlug, tenantId), enabled: false });
  return tenant.data?.displayName ?? "Entra tenant";
}

/** The Registered vault in the URL. */
export function RegisteredVaultCrumb(): string {
  const { orgSlug = "", vaultId = "" } = useParams({ strict: false });
  const detail = useQuery({ ...registeredVaultQuery(orgSlug, vaultId), enabled: false });
  return detail.data?.vault.name ?? "Registered vault";
}

/** The Key Vault connection in the URL. */
export function KeyVaultConnectionCrumb(): string {
  const { orgSlug = "", connectionId = "" } = useParams({ strict: false });
  const connection = useQuery({
    ...keyVaultConnectionQuery(orgSlug, connectionId),
    enabled: false,
  });
  return connection.data?.displayName ?? "Key Vault connection";
}
