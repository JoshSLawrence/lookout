import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { beforeEach, describe, expect, it } from "vitest";

import type { AppRegistrationDetail, EntraTenant } from "../api/client";
import { CSRF_HEADER } from "../api/client";
import { meQuery, metaQuery } from "../api/queries";
import { bugReportURL, projectLinks } from "../projectLinks";
import { setPalette } from "../palette";
import { browser } from "../signIn";
import { themeStorageKey } from "../theme";
import {
  contoso,
  fabrikam,
  handlers,
  selfRotation,
  testMe,
  testMeWithOrgs,
} from "../test/handlers";
import { builtinDefaults } from "../rotationPolicy";
import { renderApp } from "../test/render";
import { server } from "../test/server";

// The pages these tests open behind the shell, with nothing in them: the
// Account page, the Overview, Teams and an app registration. A test that
// cares what's in them says so with server.use, which takes precedence.
beforeEach(() => {
  server.use(
    handlers.myInvitations(),
    handlers.myTeams(),
    handlers.teams({ teams: [] }),
    handlers.emptySummary(),
    handlers.orgDefaults(builtinDefaults()),
  );
});

/** Opens the Account menu in the sidebar, and returns it. */
async function openAccountMenu() {
  await userEvent.click(await screen.findByRole("button", { name: "Account menu" }));
  return screen.findByRole("menu", { name: "Account" });
}

async function signOutFromMenu() {
  const menu = await openAccountMenu();
  await userEvent.click(within(menu).getByRole("menuitem", { name: "Sign out" }));
}

const tenant: EntraTenant = {
  tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  displayName: "Contoso production",
  usersMaySignIn: true,
  connection: {
    clientId: "bbbbbbbb-2222-4222-8222-222222222222",
    clientSecretSetAt: "2026-11-10T09:00:00Z",
    clientSecretUnreadable: null,
  },
  writeMode: {
    mode: "owned_only",
    grantedPermissions: ["Application.Read.All", "Application.ReadWrite.OwnedBy"],
    checkedAt: "2026-11-15T12:00:00Z",
  },
  passwordLifetime: { status: "set", maxLifetime: "P180D", days: 180 },
  sync: {
    inProgress: false,
    lastStartedAt: "2026-11-15T12:00:00Z",
    lastFinishedAt: "2026-11-15T12:00:02Z",
    lastSucceededAt: "2026-11-15T12:00:02Z",
    lastFullSyncAt: "2026-11-15T02:00:05Z",
    lastError: null,
    lastErrorAt: null,
    failingSince: null,
    lagSeconds: 42,
    mode: "delta",
    intervalSeconds: 60,
    modeChangedAt: null,
  },
  selfRotation: selfRotation(),
  appRegistrationCount: 17,
  createdAt: "2026-11-10T09:00:00Z",
};

const payrollApi: AppRegistrationDetail = {
  appRegistration: {
    id: "c1c1c1c1-0000-4000-8000-000000000001",
    entraTenantId: tenant.tenantId,
    objectId: "d1d1d1d1-0000-4000-8000-000000000001",
    appId: "e1e1e1e1-0000-4000-8000-000000000001",
    displayName: "Payroll API",
    createdInEntraAt: null,
    ownerObjectIds: [],
    isEntraConnection: false,
    isMailConnection: false,
    isKeyVaultConnection: false,
    selfRotation: null,
    lookoutIsOwner: false,
    writeAccess: true,
    teamId: null,
    teamName: null,
    claimedAt: null,
    managed: false,
    management: "unmanaged",
    unmanagedClientSecrets: 0,
    exemptClientSecrets: 0,
    exemption: null,
    deletedInEntraAt: null,
    lastSyncedAt: "2026-11-15T12:00:00Z",
    refreshedAt: null,
    clientSecretCount: 0,
    rotationBindings: { total: 0, needingAttention: 0, rotating: 0 },
    nextExpiryAt: null,
    clientSecrets: [],
    certificates: [],
  },
  note: { body: "", version: 0, updatedAt: null, updatedBy: null },
  clientSecretNotes: [],
  clientSecretCleanups: [],
  canEditNotes: false,
  claimRequests: [],
  bindings: [],
  canManageBindings: false,
  canExempt: false,
  rotationPropagationWaitSeconds: 600,
  canSeeActivity: false,
};

describe("AppShell", () => {
  it("signs in straight away someone who isn't signed in", async () => {
    server.use(handlers.getMeUnauthorized(), handlers.getMeta());
    renderApp("/account");
    expect(await screen.findByText("Signing you in…")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/sign-in");
    expect(window.location.search).toBe("?returnTo=%2Faccount");
    // Sign-in returns to the page.
    expect(browser.replace).toHaveBeenCalledExactlyOnceWith(
      "/api/v1/auth/login?returnTo=%2Faccount",
    );
  });

  it("returns to a deep link, query and all, once signed in", async () => {
    server.use(handlers.getMeUnauthorized(), handlers.getMeta());
    renderApp("/o/contoso/teams?tab=members");
    expect(await screen.findByText("Signing you in…")).toBeInTheDocument();
    expect(browser.replace).toHaveBeenCalledExactlyOnceWith(
      "/api/v1/auth/login?returnTo=%2Fo%2Fcontoso%2Fteams%3Ftab%3Dmembers",
    );
  });

  it("signs in from the home page to the Default Organization, without a return-to page", async () => {
    server.use(handlers.getMeUnauthorized(), handlers.getMeta());
    renderApp("/");
    expect(await screen.findByText("Signing you in…")).toBeInTheDocument();
    expect(window.location.search).toBe("");
    expect(browser.replace).toHaveBeenCalledExactlyOnceWith("/api/v1/auth/login");
  });

  it("returns to the page when the session ends while it's open", async () => {
    server.use(handlers.getMe(), handlers.getMeta(), handlers.myInvitations());
    const { queryClient } = renderApp("/account");
    expect(
      await screen.findByRole("heading", { level: 1, name: testMe.account.displayName }),
    ).toBeInTheDocument();

    server.use(handlers.getMeUnauthorized());
    await queryClient.refetchQueries({ queryKey: meQuery.queryKey });
    expect(await screen.findByText("Signing you in…")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/sign-in");
    expect(browser.replace).toHaveBeenCalledExactlyOnceWith(
      "/api/v1/auth/login?returnTo=%2Faccount",
    );
  });

  it("forgets the automatic sign-in once it has worked", async () => {
    server.use(handlers.getMe(), handlers.myInvitations());
    sessionStorage.setItem("lookout.autoSignInAt", String(Date.now()));
    renderApp("/account");
    expect(
      await screen.findByRole("heading", { level: 1, name: testMe.account.displayName }),
    ).toBeInTheDocument();
    expect(sessionStorage.length).toBe(0);
  });

  it("shows the Account page to someone signed in", async () => {
    server.use(handlers.getMe(), handlers.myInvitations());
    renderApp("/account");
    expect(
      await screen.findByRole("heading", { level: 1, name: testMe.account.displayName }),
    ).toBeInTheDocument();
    expect(screen.getByText(testMe.account.entraObjectId)).toBeInTheDocument();
    expect(screen.getByText("Platform operator")).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toHaveTextContent(
      testMe.account.displayName,
    );
  });

  it("shows the Lookout mark beside the wordmark, linking home", async () => {
    server.use(handlers.getMe());
    renderApp("/account");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    const home = within(nav).getByRole("link", { name: "Lookout" });
    expect(home).toHaveAttribute("href", "/");
    // Inlined, and coloured by the --mark-* tokens, so dark mode softens it.
    const mark = within(home).getByTestId("brand-mark");
    expect(mark.tagName.toLowerCase()).toBe("svg");
    expect(mark).toHaveAttribute("aria-hidden", "true");
    expect(mark.outerHTML).not.toMatch(/#[0-9a-f]{3,6}\b/i);
    for (const token of ["--mark-sky-1", "--mark-sky-2"]) {
      expect(mark.outerHTML).toContain(`var(${token})`);
    }
    expect(mark.querySelector(".fill-mark-sun")).not.toBeNull();
    expect(mark.querySelector(".fill-mark-ink")).not.toBeNull();
    // The default colour scheme's drawing, as no other is chosen.
    expect(mark).toHaveAttribute("data-palette-mark", "tidewater");
    expect(mark).not.toHaveAttribute("data-palette");
  });

  it("opens the Account page from the Account menu", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(contoso));
    renderApp("/o/contoso");
    const menu = await openAccountMenu();
    server.use(handlers.myInvitations());
    await userEvent.click(within(menu).getByRole("menuitem", { name: "Account" }));
    expect(
      await screen.findByRole("heading", { level: 1, name: testMe.account.displayName }),
    ).toBeInTheDocument();
    expect(window.location.pathname).toBe("/account");
  });

  it("links the account block to the Account page, beside the menu's own button", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(contoso));
    renderApp("/o/contoso");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    // What it shows, then what it does.
    const block = await within(nav).findByRole("link", {
      name: "Avery Operator, avery@contoso.example. Open your Account",
    });
    expect(block).toHaveAttribute("href", "/account");
    expect(block).not.toHaveAttribute("aria-current");
    // Two targets: the menu's button is beside the link, not in it.
    const button = within(nav).getByRole("button", { name: "Account menu" });
    expect(block).not.toContainElement(button);

    server.use(handlers.myInvitations());
    await userEvent.click(block);
    expect(
      await screen.findByRole("heading", { level: 1, name: testMe.account.displayName }),
    ).toBeInTheDocument();
    expect(window.location.pathname).toBe("/account");
    expect(block).toHaveAttribute("aria-current", "page");
  });

  it("lists Account, the theme, the colour scheme and Sign out in the Account menu", async () => {
    server.use(handlers.getMe(), handlers.myInvitations());
    renderApp("/account");
    const menu = await openAccountMenu();
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent),
    ).toEqual(["Account", "Colour scheme Tidewater", "Sign out"]);
    expect(
      within(within(menu).getByRole("group", { name: "Theme" }))
        .getAllByRole("menuitemradio")
        .map((item) => item.textContent),
    ).toEqual(["System", "Light", "Dark"]);
  });

  it("opens the Appearance card from the menu's Colour scheme, which names the scheme in use", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(contoso));
    renderApp("/o/contoso");
    let menu = await openAccountMenu();
    const item = within(menu).getByRole("menuitem", { name: "Colour scheme Tidewater" });
    expect(item).toHaveAttribute("href", "/account#appearance");
    await userEvent.keyboard("{Escape}");

    // It's a link, not a control: it says the scheme, and changes nothing.
    setPalette("dusk");
    menu = await openAccountMenu();
    server.use(handlers.myInvitations());
    await userEvent.click(within(menu).getByRole("menuitem", { name: "Colour scheme Dusk" }));
    expect(await screen.findByRole("region", { name: "Appearance" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/account");
    expect(window.location.hash).toBe("#appearance");
    const card = document.getElementById("appearance");
    expect(card).toContainElement(screen.getByRole("radiogroup", { name: "Colour scheme" }));
    // Focus goes to the card, not back to the dots, so the keyboard goes on
    // from there.
    await waitFor(() => {
      expect(card).toHaveFocus();
    });
    expect(document.documentElement.dataset.palette).toBe("dusk");

    // Already there, the address doesn't change, and it still shows the card.
    screen.getByRole("button", { name: "Account menu" }).focus();
    menu = await openAccountMenu();
    await userEvent.click(within(menu).getByRole("menuitem", { name: "Colour scheme Dusk" }));
    await waitFor(() => {
      expect(card).toHaveFocus();
    });
    expect(window.location.hash).toBe("#appearance");
  });

  it("switches the theme from the Account menu", async () => {
    localStorage.clear();
    server.use(handlers.getMe(), handlers.myInvitations());
    renderApp("/account");
    let menu = await openAccountMenu();
    const theme = within(menu).getByRole("group", { name: "Theme" });
    expect(within(theme).getByRole("menuitemradio", { name: "System" })).toBeChecked();

    await userEvent.click(within(theme).getByRole("menuitemradio", { name: "Dark" }));
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(localStorage.getItem(themeStorageKey)).toBe("dark");

    menu = await openAccountMenu();
    expect(within(menu).getByRole("menuitemradio", { name: "Dark" })).toBeChecked();
    await userEvent.click(within(menu).getByRole("menuitemradio", { name: "System" }));
    expect(document.documentElement.dataset.theme).toBeUndefined();
    expect(localStorage.getItem(themeStorageKey)).toBeNull();
  });

  it("signs out to the signed-out page, which doesn't sign straight back in", async () => {
    server.use(handlers.getMe(), handlers.getMeta(), handlers.myInvitations(), handlers.signOut());
    renderApp("/account");
    await signOutFromMenu();

    expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
    expect(window.location.search).toBe("?signedOut=true");
    expect(screen.getByRole("link", { name: "Sign in with Microsoft" })).toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
  });

  it("doesn't sign straight back in when a request finds the session gone during Sign out", async () => {
    let release = () => {};
    const released = new Promise<void>((resolve) => {
      release = resolve;
    });
    let signingOut = false;
    server.use(
      handlers.getMe(),
      handlers.getMeta(),
      handlers.myInvitations(),
      http.post("*/api/v1/auth/logout", async () => {
        signingOut = true;
        await released;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { queryClient } = renderApp("/account");
    await signOutFromMenu();
    await waitFor(() => {
      expect(signingOut).toBe(true);
    });

    // The API has ended the session, and a background refetch finds it
    // gone before sign-out's own navigation.
    server.use(handlers.getMeUnauthorized());
    await queryClient.refetchQueries({ queryKey: meQuery.queryKey });
    expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();

    release();
    await waitFor(() => {
      expect(window.location.search).toBe("?signedOut=true");
    });
    expect(screen.getByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
  });

  it("signs out with the session's CSRF token", async () => {
    const sent: (string | null)[] = [];
    server.use(
      handlers.getMe(),
      handlers.getMeta(),
      handlers.myInvitations(),
      handlers.signOut((request) => sent.push(request.headers.get(CSRF_HEADER))),
    );
    renderApp("/account");
    await signOutFromMenu();

    expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
    await waitFor(() => {
      expect(sent).toEqual([testMe.csrfToken]);
    });
  });
});

describe("the sidebar", () => {
  it("shows an Organization admin the Administration group", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      ...handlers.requests(),
    );
    renderApp("/o/contoso");
    const org = await screen.findByRole("navigation", { name: "Organization" });
    expect(
      within(org)
        .getAllByRole("link")
        .map((link) => link.textContent),
    ).toEqual([
      "Overview",
      "App registrations",
      "Teams",
      "Requests",
      "Notifications",
      "Members",
      "Entra tenants",
      "Key Vaults",
      "Defaults",
      "Email",
      "Audit log",
    ]);
    // Members, with its Invitations tab, is an Administration page.
    expect(
      within(within(org).getByRole("list", { name: "Administration" })).getByRole("link", {
        name: "Members",
      }),
    ).toHaveAttribute("href", "/o/contoso/members");
    expect(within(org).getByRole("link", { name: "Overview" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  it("shows a member no Administration group", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(fabrikam));
    renderApp("/o/fabrikam");
    const org = await screen.findByRole("navigation", { name: "Organization" });
    expect(within(org).getByRole("link", { name: "App registrations" })).toBeInTheDocument();
    expect(within(org).queryByRole("list", { name: "Administration" })).not.toBeInTheDocument();
    expect(within(org).queryByRole("link", { name: "Members" })).not.toBeInTheDocument();
    expect(within(org).queryByRole("link", { name: "Invitations" })).not.toBeInTheDocument();
  });

  it("shows only Platform operators the Platform group", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(fabrikam));
    renderApp("/o/fabrikam");
    const platform = await screen.findByRole("navigation", { name: "Platform" });
    expect(
      within(platform)
        .getAllByRole("link")
        .map((link) => link.textContent),
    ).toEqual(["Organizations", "Platform operators", "Audit log"]);
  });

  it("shows no Platform group to others", async () => {
    server.use(
      handlers.getMe({ ...testMeWithOrgs, isPlatformOperator: false }),
      handlers.getOrganization(fabrikam),
    );
    renderApp("/o/fabrikam");
    expect(await screen.findByRole("navigation", { name: "Organization" })).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Platform" })).not.toBeInTheDocument();
  });

  it("is for the Default Organization outside an Organization's pages", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.myInvitations());
    renderApp("/account");
    const org = await screen.findByRole("navigation", { name: "Organization" });
    expect(within(org).getByRole("link", { name: "Members" })).toHaveAttribute(
      "href",
      "/o/contoso/members",
    );
    expect(
      screen.getByRole("button", { name: "Contoso, Organization admin. Switch Organization" }),
    ).toBeInTheDocument();
  });

  it("counts on Requests only the pending requests the Account may decide", async () => {
    const claimRequest = {
      id: "5e5e5e5e-0000-4000-8000-000000000001",
      appRegistration: {
        id: payrollApi.appRegistration.id,
        displayName: payrollApi.appRegistration.displayName,
        appId: payrollApi.appRegistration.appId,
        entraTenantId: tenant.tenantId,
      },
      team: { id: "7e7e7e7e-0000-4000-8000-000000000001", name: "Payments" },
      requestedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
      justification: "Payments runs it.",
      status: "pending" as const,
      createdAt: "2026-11-15T12:00:00Z",
      decidedAt: null,
      decidedBy: null,
      reason: null,
      automatic: false,
      canDecide: true,
      canCancel: true,
    };
    const membershipRequest = {
      id: "6f6f6f6f-0000-4000-8000-000000000001",
      team: { id: "7e7e7e7e-0000-4000-8000-000000000001", name: "Payments" },
      requestedBy: { id: "99999999-0000-4000-8000-000000000009", displayName: "Blake Member" },
      message: null,
      status: "pending" as const,
      createdAt: "2026-11-15T13:00:00Z",
      decidedAt: null,
      decidedBy: null,
      reason: null,
      automatic: false,
      canDecide: true,
      canCancel: false,
    };
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      // A Team's claim request the Account may only see, and one to decide.
      ...handlers.requests({
        claims: [
          claimRequest,
          { ...claimRequest, id: "5e5e5e5e-0000-4000-8000-000000000002", canDecide: false },
        ],
        memberships: [membershipRequest],
      }),
    );
    renderApp("/o/contoso/teams");
    const requests = await screen.findByRole("link", { name: "Requests, 2 to decide" });
    expect(requests).toHaveTextContent("Requests 2");
  });

  it("shows a member Requests with no count when there's nothing to decide", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      ...handlers.requests({
        memberships: [
          {
            id: "6f6f6f6f-0000-4000-8000-000000000001",
            team: { id: "7e7e7e7e-0000-4000-8000-000000000001", name: "Payments" },
            requestedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
            message: "I run the payments batch.",
            status: "pending",
            createdAt: "2026-11-15T13:00:00Z",
            decidedAt: null,
            decidedBy: null,
            reason: null,
            automatic: false,
            canDecide: false,
            canCancel: true,
          },
        ],
      }),
    );
    const { queryClient } = renderApp("/o/fabrikam");
    const org = await screen.findByRole("navigation", { name: "Organization" });
    const requests = within(org).getByRole("link", { name: "Requests" });
    expect(requests).toHaveAttribute("href", "/o/fabrikam/requests");
    // Its own request counted, and there's still nothing to decide.
    await waitFor(() => {
      expect(queryClient.getQueryData(["orgs", "fabrikam", "requests", "counts", {}])).toEqual({
        toDecide: 0,
        yours: 1,
        teams: 0,
        decided: 0,
      });
    });
    expect(requests).not.toHaveAttribute("aria-label");
    expect(requests).toHaveTextContent(/^Requests$/);
  });
});

describe("the Organization switcher", () => {
  async function openSwitcher(name: string) {
    await userEvent.click(await screen.findByRole("button", { name }));
    return screen.findByRole("menu", { name: "Organizations" });
  }

  it("marks the Default Organization, and offers to make the open one the default", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.setDefaultOrganization((request) => {
        void request
          .clone()
          .json()
          .then((body: unknown) => sent.push(body));
        server.use(handlers.getMe({ ...testMeWithOrgs, defaultOrganizationSlug: "fabrikam" }));
      }),
    );
    renderApp("/o/fabrikam");
    let menu = await openSwitcher("Fabrikam, Member. Switch Organization");
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent),
    ).toEqual(["Contoso Default", "Fabrikam", "Make Fabrikam your default"]);

    await userEvent.click(
      within(menu).getByRole("menuitem", { name: "Make Fabrikam your default" }),
    );
    expect(
      await screen.findByText("Fabrikam is now your Default Organization."),
    ).toBeInTheDocument();
    expect(sent).toEqual([{ slug: "fabrikam" }]);
    // It's still Fabrikam's page.
    expect(window.location.pathname).toBe("/o/fabrikam");

    menu = await openSwitcher("Fabrikam, Member. Switch Organization");
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent),
    ).toEqual(["Contoso", "Fabrikam Default"]);
  });

  it("says why when it can't make the open one the default", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      http.put("*/api/v1/me/default-organization", () =>
        HttpResponse.json(
          { code: "not_found", message: "You aren't a member of that Organization." },
          { status: 404 },
        ),
      ),
    );
    renderApp("/o/fabrikam");
    const menu = await openSwitcher("Fabrikam, Member. Switch Organization");
    await userEvent.click(
      within(menu).getByRole("menuitem", { name: "Make Fabrikam your default" }),
    );
    expect(await screen.findByText("Couldn’t make Fabrikam your default.")).toBeInTheDocument();
    expect(screen.getByText(/aren't a member of that Organization/)).toBeInTheDocument();
  });

  it("offers nothing to someone in their Default Organization, or with one Organization", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(contoso));
    const { unmount } = renderApp("/o/contoso");
    let menu = await openSwitcher("Contoso, Organization admin. Switch Organization");
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent),
    ).toEqual(["Contoso Default", "Fabrikam"]);
    unmount();

    server.use(
      handlers.getMe({
        ...testMeWithOrgs,
        organizations: [fabrikam],
        defaultOrganizationSlug: "fabrikam",
      }),
      handlers.getOrganization(fabrikam),
    );
    renderApp("/o/fabrikam");
    menu = await openSwitcher("Fabrikam, Member. Switch Organization");
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent),
    ).toEqual(["Fabrikam"]);
  });
});

describe("the phone drawer", () => {
  beforeEach(() => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(fabrikam));
  });

  it("opens from the menu button, and Escape closes it, back to the button", async () => {
    renderApp("/o/fabrikam");
    const button = await screen.findByRole("button", { name: "Open navigation" });
    await userEvent.click(button);
    const drawer = await screen.findByRole("dialog", { name: "Navigation" });
    expect(within(drawer).getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(button).toHaveAttribute("aria-expanded", "true");

    await userEvent.keyboard("{Escape}");
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "Navigation" })).not.toBeInTheDocument();
    });
    expect(button).toHaveFocus();
    expect(button).toHaveAttribute("aria-expanded", "false");
  });

  it("closes on the scrim, back to the button", async () => {
    renderApp("/o/fabrikam");
    const button = await screen.findByRole("button", { name: "Open navigation" });
    await userEvent.click(button);
    expect(await screen.findByRole("dialog", { name: "Navigation" })).toBeInTheDocument();

    await userEvent.click(screen.getByTestId("drawer-scrim"));
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "Navigation" })).not.toBeInTheDocument();
    });
    expect(button).toHaveFocus();
  });

  it("closes once a link in it is followed", async () => {
    server.use(handlers.teams({ teams: [] }));
    renderApp("/o/fabrikam");
    await userEvent.click(await screen.findByRole("button", { name: "Open navigation" }));
    const drawer = await screen.findByRole("dialog", { name: "Navigation" });
    await userEvent.click(within(drawer).getByRole("link", { name: "Teams" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "Navigation" })).not.toBeInTheDocument();
    });
    expect(window.location.pathname).toBe("/o/fabrikam/teams");
  });
});

describe("the top bar", () => {
  it("shows the breadcrumbs of an app registration", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.appRegistration(payrollApi),
    );
    renderApp(`/o/fabrikam/app-registrations/${payrollApi.appRegistration.id}`);
    const crumbs = await screen.findByRole("navigation", { name: "Breadcrumb" });
    await waitFor(() => {
      expect(
        within(crumbs)
          .getAllByRole("listitem")
          .map((li) => li.textContent),
      ).toEqual(["Fabrikam", "/App registrations", "/Payroll API"]);
    });
    expect(within(crumbs).getByRole("link", { name: "Fabrikam" })).toHaveAttribute(
      "href",
      "/o/fabrikam",
    );
    expect(within(crumbs).getByRole("link", { name: "App registrations" })).toHaveAttribute(
      "href",
      "/o/fabrikam/app-registrations",
    );
    expect(within(crumbs).getByText("Payroll API")).toHaveAttribute("aria-current", "page");
  });

  it("shows when the Organization's Entra tenants last synced, the stalest first", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.entraTenants({
        entraTenants: [tenant, { ...tenant, sync: { ...tenant.sync, lagSeconds: 300 } }],
      }),
    );
    renderApp("/o/fabrikam");
    expect(await screen.findByText("Synced 5 min ago")).toBeInTheDocument();
  });

  it("says when the last sync failed", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.entraTenants({
        entraTenants: [
          tenant,
          {
            ...tenant,
            sync: { ...tenant.sync, lastError: "Entra rejected the client secret." },
          },
        ],
      }),
    );
    renderApp("/o/fabrikam");
    // Once: a warning, as the Overview doesn't count it.
    const status = await screen.findByText("Last sync failed");
    expect(status.querySelector("svg")?.getAttribute("class")).toMatch(/text-warning-soft-fg/);
    expect(status.querySelector("svg")?.getAttribute("class")).not.toMatch(/text-danger/);
  });

  it.each([
    ["its syncs are failing", { failingSince: "2026-11-15T11:40:00Z" }, null],
    ["its write mode is Insufficient", {}, "insufficient" as const],
  ])("says an Entra tenant can't sync when %s", async (_, sync, mode) => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.entraTenants({
        entraTenants: [
          tenant,
          {
            ...tenant,
            writeMode: { ...tenant.writeMode, mode },
            sync: { ...tenant.sync, lastError: "Entra rejected the client secret.", ...sync },
          },
        ],
      }),
    );
    renderApp("/o/fabrikam");
    const status = await screen.findByText("Can’t sync");
    expect(status.querySelector("svg")?.getAttribute("class")).toMatch(/text-danger/);
  });
});

describe("the Help menu", () => {
  const meWithVersion = { ...testMeWithOrgs, lookoutVersion: "0.4.1" };

  /** Opens the top bar's Help menu, and returns it. */
  async function openHelpMenu() {
    await userEvent.click(await screen.findByRole("button", { name: "Help" }));
    return screen.findByRole("menu", { name: "Help" });
  }

  it("lets the bug report link carry nothing about this deployment", async () => {
    // A deep link, with an Organization, an object ID and a query, on a
    // deployment with its own address, by an Account with a name, an
    // email and a tenant ID.
    server.use(
      handlers.getMe(meWithVersion),
      handlers.getMeta({ publicBaseUrl: "https://lookout.contoso.example", projectLinks: true }),
      handlers.getOrganization(fabrikam),
      handlers.appRegistration(payrollApi),
    );
    const objectId = payrollApi.appRegistration.id;
    renderApp(
      `/o/fabrikam/app-registrations/${objectId}?team=7e7e7e7e-0000-4000-8000-000000000001`,
    );
    const menu = await openHelpMenu();

    expect(within(menu).getByRole("menuitem", { name: /^Report a bug/ })).toHaveAttribute(
      "href",
      bugReportURL("0.4.1"),
    );
    const hrefs = within(menu)
      .getAllByRole("menuitem")
      .map((item) => item.getAttribute("href"))
      .filter((href) => href !== null);
    expect(hrefs).toHaveLength(4);
    for (const href of hrefs) {
      for (const leak of [
        "fabrikam",
        "Fabrikam",
        objectId,
        "team=",
        "7e7e7e7e",
        meWithVersion.account.displayName,
        encodeURIComponent(meWithVersion.account.displayName),
        meWithVersion.account.email ?? "",
        encodeURIComponent(meWithVersion.account.email ?? ""),
        meWithVersion.account.entraTenantId,
        meWithVersion.account.entraObjectId,
        "lookout.contoso.example",
      ]) {
        expect(href).not.toContain(leak);
      }
    }
  });

  it("opens every link in a new tab, with no Referer and no way back", async () => {
    server.use(handlers.getMe(meWithVersion), handlers.getMeta(), handlers.myInvitations());
    renderApp("/account");
    const menu = await openHelpMenu();
    const items = within(menu)
      .getAllByRole("menuitem")
      .filter((item) => item.hasAttribute("href"));
    expect(items.map((item) => item.getAttribute("href"))).toEqual([
      projectLinks.docs,
      projectLinks.source,
      bugReportURL("0.4.1"),
      projectLinks.security,
    ]);
    for (const item of items) {
      expect(item).toHaveAttribute("target", "_blank");
      expect(item.getAttribute("rel")?.split(" ")).toEqual(
        expect.arrayContaining(["noreferrer", "noopener"]),
      );
      expect(item).toHaveAccessibleName(expect.stringMatching(/\(opens in a new tab\)$/));
    }
    expect(
      within(menu).getByRole("menuitem", { name: /^Report a bug/ }),
    ).toHaveAccessibleDescription("Opens a public GitHub issue. Leave out names, IDs and URLs.");
  });

  it("shows the running version, which the arrow keys reach", async () => {
    server.use(handlers.getMe(meWithVersion), handlers.getMeta(), handlers.myInvitations());
    renderApp("/account");
    const menu = await openHelpMenu();
    const version = within(menu).getByRole("menuitem", { name: "Lookout version 0.4.1" });
    // The last item, so a screen reader reads it on the way through.
    await userEvent.keyboard("{End}");
    expect(version).toHaveFocus();
    // Choosing it does nothing, and leaves the menu open.
    await userEvent.keyboard("{Enter}");
    expect(screen.getByRole("menu", { name: "Help" })).toBeInTheDocument();
  });

  it("is in the top bar, not in the phone drawer", async () => {
    server.use(handlers.getMe(meWithVersion), handlers.getMeta(), handlers.myInvitations());
    renderApp("/account");
    const help = await screen.findByRole("button", { name: "Help" });
    // Beside the drawer's menu button, and nothing hides it on a phone, as
    // the sync status is.
    const topBar = help.closest("header");
    if (topBar === null) throw new Error("the Help button isn't in the top bar");
    expect(help.className).not.toMatch(/hidden/);
    await userEvent.click(within(topBar).getByRole("button", { name: "Open navigation" }));
    const drawer = await screen.findByRole("dialog", { name: "Navigation" });
    expect(within(drawer).queryByRole("button", { name: "Help" })).not.toBeInTheDocument();
  });

  it("holds only the version when the deployment turns the project's links off", async () => {
    server.use(
      handlers.getMe(meWithVersion),
      handlers.getMeta({ publicBaseUrl: "http://localhost:3000", projectLinks: false }),
      handlers.myInvitations(),
    );
    const { queryClient } = renderApp("/account");
    expect(
      await screen.findByRole("heading", { level: 1, name: testMe.account.displayName }),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(queryClient.getQueryData(metaQuery.queryKey)).toBeDefined();
    });
    const menu = await openHelpMenu();
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent),
    ).toEqual(["Lookout version 0.4.1"]);
    expect(within(menu).queryByRole("link")).not.toBeInTheDocument();
    expect(menu.querySelector("[href]")).toBeNull();
  });
});
