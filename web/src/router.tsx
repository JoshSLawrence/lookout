import type { QueryClient } from "@tanstack/react-query";
import {
  Outlet,
  createRootRouteWithContext,
  createRoute,
  createRouter,
  lazyRouteComponent,
  redirect,
} from "@tanstack/react-router";

import { UnauthorizedError } from "./api/client";
import { meQuery } from "./api/queries";
import { AppShell } from "./components/AppShell";
import { AccountPage } from "./pages/AccountPage";
import { HomePage } from "./pages/HomePage";
import { AppRegistrationPage } from "./pages/org/AppRegistrationPage";
import { AppRegistrationsPage } from "./pages/org/AppRegistrationsPage";
import { DeliveriesPage } from "./pages/org/DeliveriesPage";
import { EntraTenantsPage } from "./pages/org/EntraTenantsPage";
import { validateMasterListSearch, type MasterListSearch } from "./pages/org/masterListSearch";
import { DefaultsPage } from "./pages/org/DefaultsPage";
import { InvitationsPage } from "./pages/org/InvitationsPage";
import { MailConnectionPage } from "./pages/org/MailConnectionPage";
import { MemberPage } from "./pages/org/MemberPage";
import { MembersPage } from "./pages/org/MembersPage";
import { OrgAuditPage } from "./pages/org/OrgAuditPage";
import { OrgHomePage } from "./pages/org/OrgHomePage";
import { RequestsPage } from "./pages/org/RequestsPage";
import { SubscriptionsPage } from "./pages/org/SubscriptionsPage";
import { OrgLayout } from "./pages/org/OrgLayout";
import { TeamPage } from "./pages/org/TeamPage";
import { TeamsPage } from "./pages/org/TeamsPage";
import { PlatformAuditPage } from "./pages/platform/PlatformAuditPage";
import { PlatformLayout } from "./pages/platform/PlatformLayout";
import { PlatformOperatorsPage } from "./pages/platform/PlatformOperatorsPage";
import { PlatformOrganizationsPage } from "./pages/platform/PlatformOrganizationsPage";
import { SignInPage } from "./pages/SignInPage";
import {
  browser,
  claimAutoSignIn,
  clearAutoSignInGuard,
  signedOutHere,
  signInPath,
  type SignInSearch,
} from "./signIn";
import { validateSubscriptionDraft, type SubscriptionDraft } from "./subscriptions";

export interface RouterContext {
  queryClient: QueryClient;
}

const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: Outlet,
});

// Without a session, every page lands here. It starts sign-in straight
// away, unless the person just signed out, there's an error to show, such
// as too_many_attempts, or this tab already tried a moment ago (see
// claimAutoSignIn).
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
    };
  },
  beforeLoad: ({ search }) => {
    const signingIn = claimAutoSignIn(search);
    if (signingIn) browser.replace(signInPath);
    return { signingIn };
  },
  component: SignInPage,
});

// Every route under this one needs a signed-in Account. Without one, it
// redirects to the sign-in page.
const signedInRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "signed-in",
  beforeLoad: async ({ context }) => {
    try {
      // Reuses the signed-in Account if it has already loaded.
      await context.queryClient.query({ ...meQuery, staleTime: "static" });
      clearAutoSignInGuard();
    } catch (error) {
      if (error instanceof UnauthorizedError) {
        redirect({
          to: "/sign-in",
          search: signedOutHere() ? { signedOut: true } : {},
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
  component: AccountPage,
});

// An Organization's pages. The API answers 404 for an Organization the
// Account isn't a member of, and OrgLayout says so.
const orgRoute = createRoute({
  getParentRoute: () => signedInRoute,
  path: "/o/$orgSlug",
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
  validateSearch: (search: Record<string, unknown>): MasterListSearch =>
    validateMasterListSearch(search),
  component: AppRegistrationsPage,
});

const appRegistrationRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/app-registrations/$appRegistrationId",
  component: AppRegistrationPage,
});

const membersRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/members",
  component: MembersPage,
});

const memberRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/members/$accountId",
  component: MemberPage,
});

const teamsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/teams",
  component: TeamsPage,
});

const teamRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/teams/$teamId",
  component: TeamPage,
});

const invitationsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/invitations",
  component: InvitationsPage,
});

const entraTenantsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/entra-tenants",
  component: EntraTenantsPage,
});

const defaultsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/defaults",
  component: DefaultsPage,
});

const mailConnectionRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/mail",
  component: MailConnectionPage,
});

const deliveriesRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/deliveries",
  component: DeliveriesPage,
});

// The signed-in Account's own Subscriptions. A Subscribe shortcut puts a
// new one in the URL to pre-fill.
const subscriptionsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/subscriptions",
  validateSearch: (search: Record<string, unknown>): SubscriptionDraft =>
    validateSubscriptionDraft(search),
  component: SubscriptionsPage,
});

// The Requests view, for Organization admins.
const requestsRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/requests",
  component: RequestsPage,
});

const orgAuditRoute = createRoute({
  getParentRoute: () => orgRoute,
  path: "/audit",
  component: OrgAuditPage,
});

// The Platform operator console.
const platformRoute = createRoute({
  getParentRoute: () => signedInRoute,
  path: "/platform",
  component: PlatformLayout,
});

const platformIndexRoute = createRoute({
  getParentRoute: () => platformRoute,
  path: "/",
  component: PlatformOrganizationsPage,
});

const platformOperatorsRoute = createRoute({
  getParentRoute: () => platformRoute,
  path: "/operators",
  component: PlatformOperatorsPage,
});

const platformAuditRoute = createRoute({
  getParentRoute: () => platformRoute,
  path: "/audit",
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
      membersRoute,
      memberRoute,
      teamsRoute,
      teamRoute,
      invitationsRoute,
      entraTenantsRoute,
      defaultsRoute,
      mailConnectionRoute,
      deliveriesRoute,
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
}
