import type { QueryClient } from "@tanstack/react-query";
import {
  Outlet,
  createRootRouteWithContext,
  createRoute,
  createRouter,
  lazyRouteComponent,
  redirect,
} from "@tanstack/react-router";

import type { ComponentType } from "react";

import { UnauthorizedError } from "./api/client";
import { meQuery } from "./api/queries";
import { validateAuditSearch, type AuditFilters } from "./auditFilters";
import { AppShell } from "./components/AppShell";
import {
  AppRegistrationCrumb,
  MemberCrumb,
  OrganizationCrumb,
  RegisteredVaultCrumb,
  RotationBindingCrumb,
  TeamCrumb,
} from "./components/Breadcrumbs";
import { AccountPage } from "./pages/AccountPage";
import { HomePage } from "./pages/HomePage";
import { AppRegistrationPage } from "./pages/org/AppRegistrationPage";
import { AppRegistrationsPage } from "./pages/org/AppRegistrationsPage";
import { BindingPage } from "./pages/org/BindingPage";
import { DeliveriesPage } from "./pages/org/DeliveriesPage";
import { EntraTenantsPage } from "./pages/org/EntraTenantsPage";
import { validateMasterListSearch, type MasterListSearch } from "./pages/org/masterListSearch";
import { DefaultsPage } from "./pages/org/DefaultsPage";
import { EmailLayout } from "./pages/org/EmailLayout";
import { ExtraAddressesPage } from "./pages/org/ExtraAddressesPage";
import { KeyVaultConnectionsPage } from "./pages/org/KeyVaultConnectionsPage";
import { KeyVaultsLayout } from "./pages/org/KeyVaultsLayout";
import { KeyVaultsPage } from "./pages/org/KeyVaultsPage";
import { MailConnectionPage } from "./pages/org/MailConnectionPage";
import { MemberPage } from "./pages/org/MemberPage";
import { MembersPage } from "./pages/org/MembersPage";
import { validateMembersSearch, type MembersSearch } from "./pages/org/membersSearch";
import { OrgAuditPage } from "./pages/org/OrgAuditPage";
import { OrgHomePage } from "./pages/org/OrgHomePage";
import { NotificationsPage } from "./pages/org/NotificationsPage";
import { RegisteredVaultPage } from "./pages/org/RegisteredVaultPage";
import { RequestsPage } from "./pages/org/RequestsPage";
import { OrgLayout } from "./pages/org/OrgLayout";
import { TeamPage } from "./pages/org/TeamPage";
import { validateTeamsSearch, type TeamsSearch } from "./pages/org/teamsSearch";
import { validateTeamSearch, type TeamSearch } from "./teamSearch";
import { TeamsPage } from "./pages/org/TeamsPage";
import { PlatformAuditPage } from "./pages/platform/PlatformAuditPage";
import { PlatformLayout } from "./pages/platform/PlatformLayout";
import { PlatformOperatorsPage } from "./pages/platform/PlatformOperatorsPage";
import { PlatformOrganizationsPage } from "./pages/platform/PlatformOrganizationsPage";
import { SignInPage } from "./pages/SignInPage";
import { validateRequestsSearch, type RequestsSearch } from "./requests";
import {
  browser,
  claimAutoSignIn,
  clearAutoSignInGuard,
  returnToPath,
  signedOutHere,
  signInURL,
  type SignInSearch,
} from "./signIn";
import { validateSubscriptionDraft, type SubscriptionDraft } from "./subscriptions";
import { validateStopSearch, type StopSearch } from "./teamEmailStop";

export interface RouterContext {
  queryClient: QueryClient;
}

const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: Outlet,
});

// Without a session, every page lands here, with the page in returnTo, so
// sign-in returns there. It starts sign-in straight away, unless the person
// just signed out, there's an error to show, such as too_many_attempts, or
// this tab already tried a moment ago (see claimAutoSignIn).
const signInRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/sign-in",
  validateSearch: (search: Record<string, unknown>): SignInSearch => {
    // The router parses ?retryAfter=12 as a number.
    const retryAfter = Number(search.retryAfter);
    // Every key, even when undefined, so an invalid value doesn't survive.
    return {
      error: typeof search.error === "string" ? search.error : undefined,
      retryAfter: Number.isInteger(retryAfter) && retryAfter > 0 ? retryAfter : undefined,
      signedOut: search.signedOut === true || search.signedOut === "true" ? true : undefined,
      notice: search.notice === "sign_in_approved" ? "sign_in_approved" : undefined,
      returnTo: returnToPath(search.returnTo),
    };
  },
  beforeLoad: ({ search }) => {
    const signingIn = claimAutoSignIn(search);
    if (signingIn) browser.replace(signInURL(search.returnTo));
    return { signingIn };
  },
  component: SignInPage,
});

// Every route under this one needs a signed-in Account. Without one, it
// redirects to the sign-in page, which returns here once signed in.
const signedInRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "signed-in",
  beforeLoad: async ({ context, location }) => {
    try {
      // Reuses the signed-in Account if it has already loaded.
      await context.queryClient.query({ ...meQuery, staleTime: "static" });
      clearAutoSignInGuard();
    } catch (error) {
      if (error instanceof UnauthorizedError) {
        redirect({
          to: "/sign-in",
          search: {
            signedOut: signedOutHere() ? true : undefined,
            returnTo: returnToPath(location.pathname + location.searchStr),
          },
          throw: true,
        });
      }
      throw error;
    }
  },
  component: AppShell,
});

// The home page sends anyone with an Organization to their Default
// Organization. It reloads the Account, whose Organizations may have
// changed.
const indexRoute = createRoute({
  getParentRoute: () => signedInRoute,
  path: "/",
  beforeLoad: async ({ context }) => {
    const me = await context.queryClient.query(meQuery);
    if (me.defaultOrganizationSlug) {
      redirect({
        to: "/o/$orgSlug",
        params: { orgSlug: me.defaultOrganizationSlug },
        replace: true,
        throw: true,
      });
    }
  },
  component: HomePage,
});

const accountRoute = createRoute({
  getParentRoute: () => signedInRoute,
  path: "/account",
  staticData: { crumb: "Account" },
  component: AccountPage,
});

// An Organization's pages. The API answers 404 for an Organization the
// Account isn't a member of, and OrgLayout says so.
const orgRoute = createRoute({
  getParentRoute: () => signedInRoute,
  path: "/o/$orgSlug",
  staticData: { crumb: OrganizationCrumb },
  component: OrgLayout,
});

const orgIndexRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/",
  component: OrgHomePage,
});

// The master list. Its filters live in the URL, so a filtered list can be
// shared.
const appRegistrationsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/app-registrations",
  staticData: { crumb: "App registrations" },
  validateSearch: (search: Record<string, unknown>): MasterListSearch =>
    validateMasterListSearch(search),
  component: AppRegistrationsPage,
});

const appRegistrationRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/app-registrations/$appRegistrationId",
  staticData: { crumb: AppRegistrationCrumb, crumbParent: appRegistrationsRoute },
  component: AppRegistrationPage,
});

// One of an app registration's Rotation bindings.
const rotationBindingRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/app-registrations/$appRegistrationId/bindings/$bindingId",
  staticData: { crumb: RotationBindingCrumb, crumbParent: appRegistrationRoute },
  component: BindingPage,
});

// The member directory and the Invitations, for Organization admins, in
// tabs. The open tab lives in the URL, so a link can open Invitations.
const membersRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/members",
  staticData: { crumb: "Members" },
  validateSearch: (search: Record<string, unknown>): MembersSearch => validateMembersSearch(search),
  component: MembersPage,
});

const memberRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/members/$accountId",
  staticData: { crumb: MemberCrumb, crumbParent: membersRoute },
  component: MemberPage,
});

// The Teams page. Its search and Your Teams / All Teams toggle live in the
// URL, so a reload keeps them.
const teamsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/teams",
  staticData: { crumb: "Teams" },
  validateSearch: (search: Record<string, unknown>): TeamsSearch => validateTeamsSearch(search),
  component: TeamsPage,
});

const teamRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/teams/$teamId",
  staticData: { crumb: TeamCrumb, crumbParent: teamsRoute },
  validateSearch: (search: Record<string, unknown>): TeamSearch => validateTeamSearch(search),
  component: TeamPage,
});

// Invitations were a page of their own; they're now a tab of Members.
const invitationsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/invitations",
  beforeLoad: ({ params }) => {
    redirect({
      to: "/o/$orgSlug/members",
      params: { orgSlug: params.orgSlug },
      search: { tab: "invitations" },
      replace: true,
      throw: true,
    });
  },
});

const entraTenantsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/entra-tenants",
  staticData: { crumb: "Entra tenants" },
  component: EntraTenantsPage,
});

// The Organization's Key Vaults, for Organization admins (ADR-0013), in two
// routed tabs: the Registered vaults, and the connections that reach them.
const keyVaultsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/key-vaults",
  staticData: { crumb: "Key Vaults" },
  component: KeyVaultsLayout,
});

const vaultsRoute = createRoute({
  getParentRoute: () => keyVaultsRoute,
  path: "/",
  component: KeyVaultsPage,
});

const keyVaultConnectionsRoute = createRoute({
  getParentRoute: () => keyVaultsRoute,
  path: "/connections",
  staticData: { crumb: "Connections" },
  component: KeyVaultConnectionsPage,
});

const registeredVaultRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/key-vaults/$vaultId",
  staticData: { crumb: RegisteredVaultCrumb, crumbParent: keyVaultsRoute },
  component: RegisteredVaultPage,
});

const defaultsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/defaults",
  staticData: { crumb: "Defaults" },
  component: DefaultsPage,
});

// The Organization's email, for Organization admins, in three routed tabs:
// the Mail connection, the Deliveries, and the Organization digest's extra
// addresses.
const emailRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/email",
  staticData: { crumb: "Email" },
  component: EmailLayout,
});

const mailConnectionRoute = createRoute({
  getParentRoute: () => emailRoute,
  path: "/",
  component: MailConnectionPage,
});

const deliveriesRoute = createRoute({
  getParentRoute: () => emailRoute,
  path: "/deliveries",
  staticData: { crumb: "Deliveries" },
  component: DeliveriesPage,
});

const extraAddressesRoute = createRoute({
  getParentRoute: () => emailRoute,
  path: "/extra-addresses",
  staticData: { crumb: "Extra addresses" },
  component: ExtraAddressesPage,
});

// The Mail connection and Email deliveries were pages of their own; they're
// now the Email page's tabs. Emails sent before link to the old pages.
const oldMailConnectionRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/mail",
  beforeLoad: ({ params }) => {
    redirect({
      to: "/o/$orgSlug/email",
      params: { orgSlug: params.orgSlug },
      replace: true,
      throw: true,
    });
  },
});

const oldDeliveriesRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/deliveries",
  beforeLoad: ({ params }) => {
    redirect({
      to: "/o/$orgSlug/email/deliveries",
      params: { orgSlug: params.orgSlug },
      replace: true,
      throw: true,
    });
  },
});

// What Lookout emails the signed-in Account about the Organization: their
// digests and their own Subscriptions. Every email's footer links here, a
// Team member's with the Team and group to stop (StopSearch), which the
// page asks them to confirm; and a Subscribe shortcut puts a new
// Subscription in the URL to pre-fill.
const notificationsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/notifications",
  staticData: { crumb: "Notifications" },
  validateSearch: (search: Record<string, unknown>): SubscriptionDraft & StopSearch => ({
    ...validateSubscriptionDraft(search),
    ...validateStopSearch(search),
  }),
  component: NotificationsPage,
});

// Subscriptions were a page of their own; they're now part of
// Notifications. The redirect keeps a Subscribe shortcut's new Subscription,
// so old links and bookmarks open it pre-filled.
const subscriptionsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/subscriptions",
  validateSearch: (search: Record<string, unknown>): SubscriptionDraft =>
    validateSubscriptionDraft(search),
  beforeLoad: ({ params, search }) => {
    redirect({
      to: "/o/$orgSlug/notifications",
      params: { orgSlug: params.orgSlug },
      search,
      replace: true,
      throw: true,
    });
  },
});

// The Requests view, for every member. Its tab and filters live in the
// URL, so a link can open one Team's requests to join it.
const requestsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/requests",
  staticData: { crumb: "Requests" },
  validateSearch: (search: Record<string, unknown>): RequestsSearch =>
    validateRequestsSearch(search),
  component: RequestsPage,
});

// The audit log. Its filters live in the URL, so a filtered log can be
// shared.
const orgAuditRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/audit",
  staticData: { crumb: "Audit log" },
  validateSearch: (search: Record<string, unknown>): AuditFilters => validateAuditSearch(search),
  component: OrgAuditPage,
});

// The Platform operator console.
const platformRoute = createRoute({
  getParentRoute: () => signedInRoute,
  path: "/platform",
  staticData: { crumb: "Platform" },
  component: PlatformLayout,
});

const platformIndexRoute = createRoute({
  getParentRoute: () => platformRoute,
  path: "/",
  staticData: { crumb: "Organizations" },
  component: PlatformOrganizationsPage,
});

const platformOperatorsRoute = createRoute({
  getParentRoute: () => platformRoute,
  path: "/operators",
  staticData: { crumb: "Platform operators" },
  component: PlatformOperatorsPage,
});

const platformAuditRoute = createRoute({
  getParentRoute: () => platformRoute,
  path: "/audit",
  staticData: { crumb: "Audit log" },
  component: PlatformAuditPage,
});

// In development only: every UI component in every variant, for visual
// checks (e2e/components.spec.ts). The production build drops it: Vite
// replaces import.meta.env.DEV with false, so the route and the gallery's
// chunk go.
const devRoutes = import.meta.env.DEV
  ? [
      createRoute({
        getParentRoute: () => rootRoute,
        path: "/dev/components",
        component: lazyRouteComponent(() => import("./dev/ComponentGallery"), "ComponentGallery"),
      }),
    ]
  : [];

export const routeTree = rootRoute.addChildren([
  ...devRoutes,
  signInRoute,
  signedInRoute.addChildren([
    indexRoute,
    accountRoute,
    orgRoute.addChildren([
      orgIndexRoute,
      appRegistrationsRoute,
      appRegistrationRoute,
      rotationBindingRoute,
      membersRoute,
      memberRoute,
      teamsRoute,
      teamRoute,
      invitationsRoute,
      entraTenantsRoute,
      keyVaultsRoute.addChildren([vaultsRoute, keyVaultConnectionsRoute]),
      registeredVaultRoute,
      defaultsRoute,
      emailRoute.addChildren([mailConnectionRoute, deliveriesRoute, extraAddressesRoute]),
      oldMailConnectionRoute,
      oldDeliveriesRoute,
      notificationsRoute,
      subscriptionsRoute,
      requestsRoute,
      orgAuditRoute,
    ]),
    platformRoute.addChildren([platformIndexRoute, platformOperatorsRoute, platformAuditRoute]),
  ]),
]);

export function createAppRouter(queryClient: QueryClient) {
  return createRouter({ routeTree, context: { queryClient } });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }

  // What the breadcrumbs in the shell read from each route.
  interface StaticDataRouteOption {
    /** The route's breadcrumb: its name, or a component that names its object, such as the open Team. */
    crumb?: string | ComponentType;
    /** For a detail page that isn't nested under the page it belongs to, such as its list page, that page, whose crumbs come first. */
    crumbParent?: CrumbRoute;
  }
}

/**
 * The parts of a route the breadcrumbs read. Not AnyRoute: a route type
 * in a route option would make the router's own types circular.
 */
interface CrumbRoute {
  id: string;
  fullPath: string;
  options: { staticData?: { crumb?: string | ComponentType; crumbParent?: CrumbRoute } };
}
