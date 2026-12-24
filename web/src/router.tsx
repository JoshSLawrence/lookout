import type { QueryClient } from "@tanstack/react-query";
import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  lazyRouteComponent,
  redirect,
} from "@tanstack/react-router";

import type { ComponentType } from "react";

import { UnauthorizedError } from "./api/client";
import { meQuery } from "./api/queries";
import { validateAppRegistrationSearch, type AppRegistrationSearch } from "./appRegistrationSearch";
import { validateAuditSearch, type AuditFilters } from "./auditFilters";
import {
  validateEntraTenantSearch,
  validateEntraTenantsSearch,
  type EntraTenantSearch,
  type EntraTenantsSearch,
} from "./entraTenants";
import { AppShell } from "./components/AppShell";
import {
  AppRegistrationCrumb,
  EntraTenantCrumb,
  KeyVaultConnectionCrumb,
  MemberCrumb,
  OrganizationCrumb,
  RegisteredVaultCrumb,
  RotationBindingCrumb,
  TeamCrumb,
} from "./components/Breadcrumbs";
import { AccountPage } from "./pages/AccountPage";
import { ErrorCallout, ErrorPage } from "./pages/ErrorPage";
import { HomePage } from "./pages/HomePage";
import { NotFoundPage, UnmatchedNotFoundPage } from "./pages/NotFoundPage";
import { AppRegistrationPage } from "./pages/org/AppRegistrationPage";
import { AppRegistrationsPage } from "./pages/org/AppRegistrationsPage";
import { BulkActionCrumb, BulkActionPage } from "./pages/org/BulkActionPage";
import { validateBulkActionSearch, type BulkActionSearch } from "./pages/org/bulkActionSearch";
import { BindingPage } from "./pages/org/BindingPage";
import { DeliveriesPage } from "./pages/org/DeliveriesPage";
import { EntraTenantPage } from "./pages/org/EntraTenantPage";
import { EntraTenantsPage } from "./pages/org/EntraTenantsPage";
import { validateMasterListSearch, type MasterListSearch } from "./pages/org/masterListSearch";
import { DefaultsPage } from "./pages/org/DefaultsPage";
import { DifferingBindingsPage } from "./pages/org/DifferingBindingsPage";
import {
  validateDifferingBindingsSearch,
  type DifferingBindingsSearch,
} from "./pages/org/differingBindingsSearch";
import { EmailLayout } from "./pages/org/EmailLayout";
import { ExtraAddressesPage } from "./pages/org/ExtraAddressesPage";
import {
  linkedConnection,
  validateKeyVaultConnectionSearch,
  type KeyVaultConnectionSearch,
} from "./keyVaultConnectionSearch";
import { KeyVaultConnectionPage } from "./pages/org/KeyVaultConnectionPage";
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
import { OrganizationAdminEmailPage } from "./pages/org/OrganizationAdminEmailPage";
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
import { RouterRoot } from "./RouterRoot";
import { validateStopSearch, type StopSearch } from "./teamEmailStop";

export interface RouterContext {
  queryClient: QueryClient;
}

const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: RouterRoot,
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
// Organization, and anyone without one to their Account page, where they
// accept an Invitation. Only a Platform operator with no Organizations stays,
// as they can create one. It reloads the Account, whose Organizations may
// have changed.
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
    if (!me.isPlatformOperator) redirect({ to: "/account", replace: true, throw: true });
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

// The app registration page's open tab lives in the URL, so a link can open one.
const appRegistrationRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/app-registrations/$appRegistrationId",
  staticData: { crumb: AppRegistrationCrumb, crumbParent: appRegistrationsRoute },
  validateSearch: (search: Record<string, unknown>): AppRegistrationSearch =>
    validateAppRegistrationSearch(search),
  component: AppRegistrationPage,
});

// One of an app registration's Rotation bindings.
const rotationBindingRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/app-registrations/$appRegistrationId/bindings/$bindingId",
  staticData: { crumb: RotationBindingCrumb, crumbParent: appRegistrationRoute },
  component: BindingPage,
});

// A bulk action's result page (bulk-actions.md §9.3): its rows, filtered by
// outcome in the URL. Its crumb is the list it came from.
const bulkActionRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/bulk-actions/$bulkActionId",
  staticData: { crumb: BulkActionCrumb, crumbParent: appRegistrationsRoute },
  validateSearch: (search: Record<string, unknown>): BulkActionSearch =>
    validateBulkActionSearch(search),
  component: BulkActionPage,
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

// A Delete of Teams' result page (bulk-actions.md slice 7), the same page,
// whose crumb is the Teams list it came from.
const teamBulkActionRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/teams/bulk-actions/$bulkActionId",
  staticData: { crumb: BulkActionCrumb, crumbParent: teamsRoute },
  validateSearch: (search: Record<string, unknown>): BulkActionSearch =>
    validateBulkActionSearch(search),
  component: BulkActionPage,
});

const teamRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/teams/$teamId",
  staticData: { crumb: TeamCrumb, crumbParent: teamsRoute },
  validateSearch: (search: Record<string, unknown>): TeamSearch => validateTeamSearch(search),
  component: TeamPage,
});

// A Remove's, a Revoke's or a Resend's result page (bulk-actions.md slice
// 8), the same page: under Members, whose crumb it is, for the directory's
// and the Invitations'; under the Team, for a Team's members', as a Team
// owner who isn't an Organization admin can't open Members.
const membersBulkActionRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/members/bulk-actions/$bulkActionId",
  staticData: { crumb: BulkActionCrumb, crumbParent: membersRoute },
  validateSearch: (search: Record<string, unknown>): BulkActionSearch =>
    validateBulkActionSearch(search),
  component: BulkActionPage,
});

const teamMembersBulkActionRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/teams/$teamId/bulk-actions/$bulkActionId",
  staticData: { crumb: BulkActionCrumb, crumbParent: teamRoute },
  validateSearch: (search: Record<string, unknown>): BulkActionSearch =>
    validateBulkActionSearch(search),
  component: BulkActionPage,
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

// The Entra tenants. Its "can't sync" filter lives in the URL, so Back
// returns to it.
const entraTenantsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/entra-tenants",
  staticData: { crumb: "Entra tenants" },
  validateSearch: (search: Record<string, unknown>): EntraTenantsSearch =>
    validateEntraTenantsSearch(search),
  component: EntraTenantsPage,
});

// One Entra tenant, whose page is its Entra connection's too, for
// Organization admins. Its open tab lives in the URL, so a link can open
// one: /o/<slug>/entra-tenants/<tenant ID> opens the Connection tab.
const entraTenantRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/entra-tenants/$tenantId",
  staticData: { crumb: EntraTenantCrumb, crumbParent: entraTenantsRoute },
  validateSearch: (search: Record<string, unknown>): EntraTenantSearch =>
    validateEntraTenantSearch(search),
  component: EntraTenantPage,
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
  errorComponent: ErrorCallout,
});

// A link to one connection on it, #<id>, as emails sent before each
// connection had a page have, opens that connection's page.
const keyVaultConnectionsRoute = createRoute({
  getParentRoute: () => keyVaultsRoute,
  path: "/connections",
  staticData: { crumb: "Connections" },
  beforeLoad: ({ params, location }) => {
    const connectionId = linkedConnection(location.hash);
    if (connectionId === undefined) return;
    redirect({
      to: "/o/$orgSlug/key-vaults/connections/$connectionId",
      params: { orgSlug: params.orgSlug, connectionId },
      replace: true,
      throw: true,
    });
  },
  component: KeyVaultConnectionsPage,
  errorComponent: ErrorCallout,
});

// The Connections tab is Key Vaults' child, not its crumbParent, so a
// connection's page names it as one whose parent is Key Vaults. Getters, as a
// route's ID and path are known only once the router has built its tree.
const keyVaultConnectionsCrumb: CrumbRoute = {
  get id() {
    return keyVaultConnectionsRoute.id;
  },
  get fullPath() {
    return keyVaultConnectionsRoute.fullPath;
  },
  options: { staticData: { crumb: "Connections", crumbParent: keyVaultsRoute } },
};

// A Key Vault connection's page, with its open tab in the URL, so a link
// can open one.
const keyVaultConnectionRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/key-vaults/connections/$connectionId",
  staticData: { crumb: KeyVaultConnectionCrumb, crumbParent: keyVaultConnectionsCrumb },
  validateSearch: (search: Record<string, unknown>): KeyVaultConnectionSearch =>
    validateKeyVaultConnectionSearch(search),
  component: KeyVaultConnectionPage,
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

// The Rotation bindings that differ from the current defaults, for whoever
// may edit them, so also a Team owner, whom Defaults itself isn't for. Its
// search and filters live in the URL.
const differingBindingsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/defaults/rotation-bindings",
  staticData: { crumb: "Rotation bindings that differ", crumbParent: defaultsRoute },
  validateSearch: (search: Record<string, unknown>): DifferingBindingsSearch =>
    validateDifferingBindingsSearch(search),
  component: DifferingBindingsPage,
});

// The result page of an update of them to the defaults, the same page as
// every bulk action's, whose crumb is the list it came from.
const bindingBulkActionRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/defaults/rotation-bindings/bulk-actions/$bulkActionId",
  staticData: { crumb: BulkActionCrumb, crumbParent: differingBindingsRoute },
  validateSearch: (search: Record<string, unknown>): BulkActionSearch =>
    validateBulkActionSearch(search),
  component: BulkActionPage,
});

// The Organization's email, for Organization admins, in four routed tabs:
// the Mail connection, the Deliveries, the Organization digest's extra
// addresses, and who gets Organization admin email.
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
  errorComponent: ErrorCallout,
});

const deliveriesRoute = createRoute({
  getParentRoute: () => emailRoute,
  path: "/deliveries",
  staticData: { crumb: "Deliveries" },
  component: DeliveriesPage,
  errorComponent: ErrorCallout,
});

const extraAddressesRoute = createRoute({
  getParentRoute: () => emailRoute,
  path: "/extra-addresses",
  staticData: { crumb: "Extra addresses" },
  component: ExtraAddressesPage,
  errorComponent: ErrorCallout,
});

const organizationAdminEmailRoute = createRoute({
  getParentRoute: () => emailRoute,
  path: "/organization-admins",
  staticData: { crumb: "Organization admin email" },
  component: OrganizationAdminEmailPage,
  errorComponent: ErrorCallout,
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
// digests, their Teams' email, Organization admin email for an Organization
// admin, and their own Subscriptions. Every email's footer links here, a
// Team member's with the Team and group to stop, and an Organization
// admin's with as=organization-admin and the group to stop (StopSearch),
// which the page asks them to confirm; and a Subscribe shortcut puts a new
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

// An Approve's, a Deny's or a Cancel's result page (bulk-actions.md slice
// 6), the same page, whose crumb is the Requests view it came from.
const requestBulkActionRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/requests/bulk-actions/$bulkActionId",
  staticData: { crumb: BulkActionCrumb, crumbParent: requestsRoute },
  validateSearch: (search: Record<string, unknown>): BulkActionSearch =>
    validateBulkActionSearch(search),
  component: BulkActionPage,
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
  errorComponent: ErrorCallout,
});

const platformOperatorsRoute = createRoute({
  getParentRoute: () => platformRoute,
  path: "/operators",
  staticData: { crumb: "Platform operators" },
  component: PlatformOperatorsPage,
  errorComponent: ErrorCallout,
});

const platformAuditRoute = createRoute({
  getParentRoute: () => platformRoute,
  path: "/audit",
  staticData: { crumb: "Audit log" },
  component: PlatformAuditPage,
  errorComponent: ErrorCallout,
});

// Any other address, in the Organization's shell or in the Default
// Organization's. Routes, rather than a notFoundComponent, so that it's a
// page of its own, never inside another page's layout, such as Email's.
const orgNotFoundRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "$",
  staticData: { crumb: "Page not found" },
  component: NotFoundPage,
});

const notFoundRoute = createRoute({
  getParentRoute: () => signedInRoute,
  path: "$",
  staticData: { crumb: "Page not found" },
  component: NotFoundPage,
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
      bulkActionRoute,
      membersRoute,
      memberRoute,
      membersBulkActionRoute,
      teamsRoute,
      teamBulkActionRoute,
      teamRoute,
      teamMembersBulkActionRoute,
      invitationsRoute,
      entraTenantsRoute,
      entraTenantRoute,
      keyVaultsRoute.addChildren([vaultsRoute, keyVaultConnectionsRoute]),
      keyVaultConnectionRoute,
      registeredVaultRoute,
      defaultsRoute,
      differingBindingsRoute,
      bindingBulkActionRoute,
      emailRoute.addChildren([
        mailConnectionRoute,
        deliveriesRoute,
        extraAddressesRoute,
        organizationAdminEmailRoute,
      ]),
      oldMailConnectionRoute,
      oldDeliveriesRoute,
      notificationsRoute,
      subscriptionsRoute,
      requestsRoute,
      requestBulkActionRoute,
      orgAuditRoute,
      orgNotFoundRoute,
    ]),
    platformRoute.addChildren([platformIndexRoute, platformOperatorsRoute, platformAuditRoute]),
    notFoundRoute,
  ]),
]);

export function createAppRouter(queryClient: QueryClient) {
  return createRouter({
    routeTree,
    context: { queryClient },
    defaultErrorComponent: ErrorPage,
    // An address no route matches, as it can't be decoded. It's found at the
    // root, outside the shell.
    defaultNotFoundComponent: UnmatchedNotFoundPage,
  });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }

  // What a navigation can leave for the page it opens.
  interface HistoryState {
    /** Whether the Connections tab focuses its list, as a connection removed on its page has gone. */
    focusConnections?: boolean;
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
