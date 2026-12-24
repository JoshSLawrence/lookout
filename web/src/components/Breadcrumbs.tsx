import { useQuery } from "@tanstack/react-query";
import {
  useMatches,
  useParams,
  useSearch,
  type LinkProps,
  type StaticDataRouteOption,
} from "@tanstack/react-router";
import type { ComponentType } from "react";

import {
  appRegistrationQuery,
  bulkActionQuery,
  entraTenantQuery,
  keyVaultConnectionQuery,
  meQuery,
  memberQuery,
  orgQuery,
  registeredVaultQuery,
  rotationBindingQuery,
  teamQuery,
} from "../api/queries";
import { Breadcrumb, type Crumb } from "./ui";

/**
 * Where the open page sits, built from the route tree: each route's
 * staticData.crumb, and the page a detail page belongs to
 * (staticData.crumbParent), and the one that belongs to, such as Contoso /
 * App registrations / billing-api. The last crumb is the open page.
 * Breadcrumb lays them out.
 */
export function Breadcrumbs() {
  const matches = useMatches();
  const defaults = useDefaultsParent();
  const crumbs = matches.flatMap((match) => {
    const { crumb, crumbParent } = match.staticData;
    return [
      ...parentCrumbs(crumbParent).filter(({ to }) => to !== defaultsPath || defaults !== null),
      ...(crumb ? [{ id: match.routeId, label: crumb, to: match.fullPath }] : []),
    ].map(({ id, label: Label, to }): Crumb => ({
      id,
      label: typeof Label === "string" ? Label : <Label />,
      // Each route's own path and params, which the router checks itself.
      link:
        to === defaultsPath && defaults
          ? defaults
          : { to: to as never, params: match.params as never },
    }));
  });
  return <Breadcrumb crumbs={crumbs} />;
}

const defaultsPath = "/o/$orgSlug/defaults";

/**
 * Where Defaults leads from a page under it, the Rotation bindings that
 * differ from them or an update of those, for someone who isn't an
 * Organization admin, whom the Organization's page isn't for: the Defaults
 * tab of the Team the list is, or was, filtered to; or null, for no crumb,
 * with no one Team. Undefined, for an Organization admin, is the page itself.
 */
function useDefaultsParent(): LinkProps | null | undefined {
  const { orgSlug = "", bulkActionId = "" } = useParams({ strict: false });
  const { teamId: filtered } = useSearch({ strict: false });
  const org = useQuery({ ...orgQuery(orgSlug), enabled: false });
  const bulk = useQuery({ ...bulkActionQuery(orgSlug, bulkActionId), enabled: false });
  if (org.data === undefined || org.data.role === "admin") return undefined;
  const teamId = filtered ?? bulk.data?.selection.bindingQuery?.teamId;
  if (teamId === undefined) return null;
  return {
    to: "/o/$orgSlug/teams/$teamId",
    params: { orgSlug, teamId },
    search: { tab: "defaults" },
  };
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
