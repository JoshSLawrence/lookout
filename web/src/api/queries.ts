import { QueryClient, infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import {
  ApiError,
  UnauthorizedError,
  ValidationFailedError,
  api,
  setCsrfToken,
  type AppRegistration,
  type AppRegistrationFilters,
  type AppRegistrationPage,
  type AuditPage,
  type BulkAction,
  type BulkActionItemPage,
  type BulkActionItemState,
  type BulkActionName,
  type BulkSelection,
  type DifferingBindingFilters,
  type DifferingBindingList,
  type RotationValueField,
  type AuditExportFormat,
  type AuditQuery,
  type CreateKeyVaultConnectionRequest,
  type CreateRotationBindingRequest,
  type DigestAudience,
  type Invitation,
  type InvitationList,
  type Member,
  type MemberList,
  type Note,
  type SetExtraAddressSettingsRequest,
  type SetOrganizationDigestRequest,
  type SetTeamDigestRequest,
  type SetTeamRotationDefaultsRequest,
  type UpdateRotationBindingRequest,
  type MailConnection,
  type NotificationDeliveryList,
  type RegisteredVaultBindingList,
  type UnregisteredVaultList,
  type RegisterEntraTenantRequest,
  type RegisterKeyVaultRequest,
  type RequestKind,
  type RequestList,
  type RequestListItem,
  type RequestTab,
  type OrganizationDefaults,
  type OrphanHandling,
  type OrganizationAdminEmailChoiceList,
  type OrganizationAdminEmailReceives,
  type OrganizationDigestExtraVersion,
  type Role,
  type SetMailConnectionRequest,
  type SubscriptionRequest,
  type SubscriptionRule,
  type UpdateEntraTenantRequest,
  type UpdateKeyVaultConnectionRequest,
  type UpdateKeyVaultSettingsRequest,
  type UpdateRegisteredVaultRequest,
  type Team,
  type TeamEmailReceives,
  type TeamList,
  type TeamListFilters,
  type TeamMember,
  type TeamMemberList,
  type TeamRole,
  type Violation,
} from "./client";
import { patchPagedLists, removeFromPagedLists, type PagedRows } from "../usePagedList";
import { defaultRows } from "../useRowsAtATime";

/**
 * Returns a response's data, or throws: UnauthorizedError for a 401, and
 * otherwise an ApiError carrying the API's explanation.
 */
function unwrap<T>(
  what: string,
  result: {
    data?: T;
    error?: { code: string; message: string; violations?: Violation[] };
    response: Response;
  },
): T {
  const { data, error, response } = result;
  if (response.status === 401) {
    setCsrfToken(undefined);
    throw new UnauthorizedError();
  }
  if (response.status === 422 && error?.violations) {
    throw new ValidationFailedError(error.code, error.message, error.violations);
  }
  if (!response.ok || data === undefined) {
    throw new ApiError(
      response.status,
      error?.code ?? "unknown",
      error?.message ?? `${what} failed with HTTP ${String(response.status)}. Try again.`,
      response.status === 429 ? retryAfterSeconds(response) : undefined,
    );
  }
  return data;
}

/** A response's Retry-After, in whole seconds, if it has one. */
function retryAfterSeconds(response: Response): number | undefined {
  const seconds = Number(response.headers.get("Retry-After") ?? "");
  return Number.isInteger(seconds) && seconds > 0 ? seconds : undefined;
}

/** Like unwrap, for responses with no body. */
function check(
  what: string,
  result: { error?: { code: string; message: string }; response: Response },
): void {
  unwrap(what, { ...result, data: result.response.ok ? true : undefined });
}

export const metaQuery = queryOptions({
  queryKey: ["meta"],
  queryFn: async () => {
    const { data, response } = await api.GET("/api/v1/meta");
    if (!data) {
      throw new Error(`GET /api/v1/meta failed with HTTP ${String(response.status)}`);
    }
    return data;
  },
});

/** The signed-in Account. Fails with UnauthorizedError when nobody is. */
export const meQuery = queryOptions({
  queryKey: ["me"],
  queryFn: async () => {
    const { data, response } = await api.GET("/api/v1/me");
    if (response.status === 401) {
      setCsrfToken(undefined);
      throw new UnauthorizedError();
    }
    if (!data) {
      throw new Error(`GET /api/v1/me failed with HTTP ${String(response.status)}`);
    }
    setCsrfToken(data.csrfToken);
    return data;
  },
  // Retrying won't sign anyone in.
  retry: (failures, error) => !(error instanceof UnauthorizedError) && failures < 3,
});

/**
 * Retries only failures that might go away. Every query takes it from the
 * app's QueryClient (newQueryClient), unless it has a policy of its own, so
 * a test's client, with retry: false, retries none.
 */
export function retryTransient(failures: number, error: Error) {
  if (error instanceof UnauthorizedError) return false;
  if (error instanceof ApiError && error.status < 500) return false;
  return failures < 3;
}

/** The app's QueryClient: a query retries only failures that might go away. */
export function newQueryClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: retryTransient } } });
}

/** Ends the session server-side. */
export async function signOut() {
  const { response } = await api.POST("/api/v1/auth/logout");
  // 401: the session had already ended.
  if (!response.ok && response.status !== 401) {
    throw new Error(
      `Sign-out failed with HTTP ${String(response.status)}. Reload the page and try again.`,
    );
  }
  setCsrfToken(undefined);
}

// --- The signed-in Account -------------------------------------------------

export const myInvitationsQuery = queryOptions({
  queryKey: ["me", "invitations"],
  queryFn: async () =>
    unwrap("Loading your Invitations", await api.GET("/api/v1/me/invitations")).invitations,
});

/** Every Team the Account is on, across its Organizations. */
export const myTeamsQuery = queryOptions({
  queryKey: ["me", "teams"],
  queryFn: async () => unwrap("Loading your Teams", await api.GET("/api/v1/me/teams")).teams,
});

export async function setDefaultOrganization(slug: string) {
  check(
    "Setting your Default Organization",
    await api.PUT("/api/v1/me/default-organization", { body: { slug } }),
  );
}

export async function acceptInvitation(invitationId: string) {
  return unwrap(
    "Accepting the Invitation",
    await api.POST("/api/v1/me/invitations/{invitationId}/accept", {
      params: { path: { invitationId } },
    }),
  );
}

export async function declineInvitation(invitationId: string) {
  check(
    "Declining the Invitation",
    await api.POST("/api/v1/me/invitations/{invitationId}/decline", {
      params: { path: { invitationId } },
    }),
  );
}

// --- An Organization ----------------------------------------------------------

export const orgQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug],
    queryFn: async () =>
      unwrap(
        "Loading the Organization",
        await api.GET("/api/v1/orgs/{orgSlug}", { params: { path: { orgSlug } } }),
      ),
  });

/** The Members page's search, as GET .../members takes it. */
export interface MemberFilters {
  q?: string;
}

/**
 * The member directory, limit at a time, for Organization admins
 * (ADR-0012): the members that match, by name, or best match first with a
 * search, and how many match; or, when nothing matches, the closest
 * (closeMatches).
 */
export const memberListQuery = (orgSlug: string, filters: MemberFilters, limit = defaultRows) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "members", "list", filters, limit],
    queryFn: async ({ pageParam }): Promise<MemberList> =>
      unwrap(
        "Loading members",
        await api.GET("/api/v1/orgs/{orgSlug}/members", {
          params: {
            path: { orgSlug },
            query: { ...filters, limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/** How many members match the search: the count alone, with no rows or close matches. */
export const memberCountQuery = (orgSlug: string, filters: MemberFilters) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "members", "count", filters],
    queryFn: async () =>
      unwrap(
        "Counting members",
        await api.GET("/api/v1/orgs/{orgSlug}/members", {
          params: { path: { orgSlug }, query: { ...filters, countOnly: true } },
        }),
      ).total,
  });

/** How patchPagedLists finds a member in the member directory's pages. */
const memberRows: PagedRows<MemberList, Member> = {
  items: (page) => page.members,
  withItems: (page, members) => ({ ...page, members }),
  id: (member) => member.account.id,
};

/**
 * Puts a member, as the API answered it, in place in every cached page of
 * the member directory that has them (patchPagedLists): after a change made
 * from the list, such as a role change, which is the person's own (own),
 * and whenever the member's own page loads them afresh, so a change made
 * there is in the list Back returns to (lists-at-scale.md §4.5).
 */
export function patchListedMember(
  queryClient: QueryClient,
  orgSlug: string,
  member: Member,
  { own }: { own: boolean },
) {
  patchPagedLists(queryClient, ["orgs", orgSlug, "members", "list"], member, memberRows, { own });
}

/**
 * Takes a member the person removed from the Organization out of every
 * cached page of the member directory at once (removeFromPagedLists), so
 * they go though more than one page is shown.
 */
export function removeListedMember(queryClient: QueryClient, orgSlug: string, accountId: string) {
  removeFromPagedLists(queryClient, ["orgs", orgSlug, "members", "list"], accountId, {
    ...memberRows,
    total: (page) => page.total,
  });
}

/** The fewest characters a member search takes, not counting spaces at either end. */
export const memberSearchMinLength = 2;

/**
 * Organization members whose name, email or username has every word of q,
 * by the one search's rules, best first, and then those close to it, at most
 * 20 in all: how anyone, not only Organization admins, finds a member
 * (ADR-0012).
 */
export const memberSearchQuery = (orgSlug: string, q: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "member-search", q.trim()],
    queryFn: async () =>
      unwrap(
        "Searching members",
        await api.GET("/api/v1/orgs/{orgSlug}/member-search", {
          params: { path: { orgSlug }, query: { q: q.trim() } },
        }),
      ),
    enabled: q.trim().length >= memberSearchMinLength,
  });

export async function setMemberRole(orgSlug: string, accountId: string, role: Role) {
  return unwrap(
    "Changing the role",
    await api.PUT("/api/v1/orgs/{orgSlug}/members/{accountId}/role", {
      params: { path: { orgSlug, accountId } },
      body: { role },
    }),
  );
}

/**
 * Removes a member from the Organization. replacements maps each Team where
 * they're the last Team owner to the member who takes over.
 */
export async function removeMember(
  orgSlug: string,
  accountId: string,
  replacements: Record<string, string> = {},
) {
  const replacementOwner = Object.entries(replacements).map(
    ([teamId, ownerId]) => `${teamId}:${ownerId}`,
  );
  check(
    "Removing the member",
    await api.DELETE("/api/v1/orgs/{orgSlug}/members/{accountId}", {
      params: {
        path: { orgSlug, accountId },
        query: replacementOwner.length > 0 ? { replacementOwner } : {},
      },
    }),
  );
}

export const memberQuery = (orgSlug: string, accountId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "members", accountId],
    queryFn: async () =>
      unwrap(
        "Loading the member",
        await api.GET("/api/v1/orgs/{orgSlug}/members/{accountId}", {
          params: { path: { orgSlug, accountId } },
        }),
      ),
  });

export async function previewOwnershipTransfer(
  orgSlug: string,
  accountId: string,
  targetAccountId: string,
  removeSource: boolean,
) {
  return unwrap(
    "Previewing the transfer",
    await api.GET("/api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer", {
      params: { path: { orgSlug, accountId }, query: { targetAccountId, removeSource } },
    }),
  );
}

export async function transferOwnership(
  orgSlug: string,
  accountId: string,
  targetAccountId: string,
  removeSource: boolean,
  teamIds: string[],
) {
  return unwrap(
    "Transferring Team ownership",
    await api.POST("/api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer", {
      params: { path: { orgSlug, accountId } },
      body: { targetAccountId, removeSource, teamIds },
    }),
  );
}

// --- Subscriptions ------------------------------------------------------------

/** The signed-in Account's own Subscriptions in the Organization. */
export const mySubscriptionsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "subscriptions", "mine"],
    queryFn: async () =>
      unwrap(
        "Loading your Subscriptions",
        await api.GET("/api/v1/orgs/{orgSlug}/subscriptions", { params: { path: { orgSlug } } }),
      ).subscriptions,
  });

/**
 * Up to 10 app registrations to choose from that match name by the one
 * search's rules, in their display name or application (client) ID, best
 * match first, or, when none does, the closest (closeMatches): with
 * teamId, only those that Team claims; with entraTenantId, only those in
 * that Entra tenant.
 */
export const appRegistrationSearchQuery = (
  orgSlug: string,
  name: string,
  teamId?: string,
  entraTenantId?: string,
) =>
  queryOptions({
    queryKey: [
      "orgs",
      orgSlug,
      "app-registrations",
      "search",
      name,
      teamId ?? null,
      entraTenantId ?? null,
    ],
    queryFn: async () =>
      unwrap(
        "Searching app registrations",
        await api.GET("/api/v1/orgs/{orgSlug}/app-registrations", {
          params: {
            path: { orgSlug },
            query: {
              name,
              limit: 10,
              ...(teamId !== undefined ? { teamId } : {}),
              ...(entraTenantId !== undefined ? { entraTenantId } : {}),
            },
          },
        }),
      ),
    enabled: name.trim() !== "",
    select: (page) => ({
      appRegistrations: page.appRegistrations,
      closeMatches: page.closeMatches === true,
    }),
  });

/** What an unsaved rule matches now. */
export const subscriptionPreviewQuery = (orgSlug: string, rule: SubscriptionRule) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "subscriptions", "preview", rule],
    queryFn: async () =>
      unwrap(
        "Counting what the rule matches",
        await api.POST("/api/v1/orgs/{orgSlug}/subscription-preview", {
          params: { path: { orgSlug } },
          body: rule,
        }),
      ),
  });

/**
 * Saves one of the signed-in Account's own Subscriptions. With
 * subscriptionId it replaces that one.
 */
export async function saveSubscription(
  orgSlug: string,
  body: SubscriptionRequest,
  subscriptionId?: string,
) {
  if (subscriptionId !== undefined) {
    return unwrap(
      "Saving the Subscription",
      await api.PUT("/api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}", {
        params: { path: { orgSlug, subscriptionId } },
        body,
      }),
    );
  }
  return unwrap(
    "Saving the Subscription",
    await api.POST("/api/v1/orgs/{orgSlug}/subscriptions", { params: { path: { orgSlug } }, body }),
  );
}

/** Deletes one of the signed-in Account's own Subscriptions. */
export async function deleteSubscription(orgSlug: string, subscriptionId: string) {
  check(
    "Deleting the Subscription",
    await api.DELETE("/api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}", {
      params: { path: { orgSlug, subscriptionId } },
    }),
  );
}

// --- Teams --------------------------------------------------------------------

/** The most Teams the API lists at once. */
export const TEAMS_API_LIMIT = 100;

/** The most Teams a picker reads, a page of TEAMS_API_LIMIT at a time. */
export const MAX_TEAMS = 500;

/** How many Teams a Team search offers at once. */
export const TEAM_SEARCH_LIMIT = 8;

/**
 * The first max of the Teams that query keeps, read a page of at most
 * TEAMS_API_LIMIT at a time, as one list, with the total of every match.
 * max is at most MAX_TEAMS. For pickers, which search what they hold whole.
 */
async function readTeams(
  what: string,
  orgSlug: string,
  query: TeamListFilters,
  max: number = MAX_TEAMS,
): Promise<TeamList> {
  const most = Math.min(max, MAX_TEAMS);
  const teams: TeamList["teams"] = [];
  let cursor: string | undefined;
  for (;;) {
    const limit = Math.min(TEAMS_API_LIMIT, most - teams.length);
    const page = unwrap(
      what,
      await api.GET("/api/v1/orgs/{orgSlug}/teams", {
        params: {
          path: { orgSlug },
          query: { ...query, limit, ...(cursor ? { cursor } : {}) },
        },
      }),
    );
    teams.push(...page.teams);
    cursor = page.nextCursor ?? undefined;
    if (cursor === undefined || teams.length >= most) {
      return { ...page, teams: teams.slice(0, most), nextCursor: null };
    }
  }
}

/**
 * The Teams the signed-in Account is on, up to MAX_TEAMS, which say which of
 * them it owns. An Organization can have more Teams than the API lists at
 * once, so pickers search its Teams rather than list them all.
 */
export const myOrgTeamsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", "mine"],
    queryFn: () => readTeams("Loading your Teams", orgSlug, { mine: true }),
  });

/**
 * The first limit of the Organization's Teams that match q, best match
 * first, and how many match: read a page of at most TEAMS_API_LIMIT at a
 * time, up to MAX_TEAMS. An empty q lists every Team, by name. When
 * nothing matches q of 4 characters or more, the closest instead
 * (closeMatches).
 */
export const teamSearchQuery = (orgSlug: string, q: string, limit = TEAM_SEARCH_LIMIT) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", "search", q.trim(), limit],
    queryFn: () => readTeams("Searching Teams", orgSlug, q.trim() ? { q: q.trim() } : {}, limit),
  });

/**
 * The Teams the signed-in Account is on that match q, best match first, up
 * to MAX_TEAMS, or the closest when none does: a Team search's for an
 * Account that can manage only the Teams it owns, which are among them.
 */
export const myTeamSearchQuery = (orgSlug: string, q: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", "mine", "search", q.trim()],
    queryFn: () =>
      readTeams("Searching your Teams", orgSlug, {
        ...(q.trim() ? { q: q.trim() } : {}),
        mine: true,
      }),
  });

/** The Teams page's filters, as GET .../teams takes them. */
export interface TeamFilters {
  q?: string;
  mine?: boolean;
}

/**
 * The Teams page's list, limit at a time: the Teams that match, by name, or
 * best match first with a search, and how many match; or, when nothing
 * matches, the closest (closeMatches).
 */
export const teamListQuery = (orgSlug: string, filters: TeamFilters, limit = defaultRows) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "teams", "list", filters, limit],
    queryFn: async ({ pageParam }): Promise<TeamList> =>
      unwrap(
        "Loading Teams",
        await api.GET("/api/v1/orgs/{orgSlug}/teams", {
          params: {
            path: { orgSlug },
            query: { ...filters, limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/** How patchPagedLists finds a Team in the Teams list's pages. */
const teamRows: PagedRows<TeamList, Team> = {
  items: (page) => page.teams,
  withItems: (page, teams) => ({ ...page, teams }),
  id: (team) => team.id,
};

/**
 * Puts a Team, as the API answered it, in place in every cached page of the
 * Teams list that has it (patchPagedLists): after a change made from the
 * list, such as a request to join, which is the person's own (own), and
 * whenever the Team's own page loads it afresh, so a change made there is
 * in the list Back returns to (lists-at-scale.md §4.5).
 */
export function patchListedTeam(
  queryClient: QueryClient,
  orgSlug: string,
  team: Team,
  { own }: { own: boolean },
) {
  patchPagedLists(queryClient, ["orgs", orgSlug, "teams", "list"], team, teamRows, { own });
}

/** How many Teams match the filters: the count alone, with no rows or close matches. */
export const teamCountQuery = (orgSlug: string, filters: TeamFilters) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", "count", filters],
    queryFn: async () =>
      unwrap(
        "Counting Teams",
        await api.GET("/api/v1/orgs/{orgSlug}/teams", {
          params: { path: { orgSlug }, query: { ...filters, countOnly: true } },
        }),
      ).total,
  });

/** How many of the Account's Teams the Overview lists. */
export const YOUR_TEAMS_LIMIT = 10;

/** The Overview's Your Teams: the first of the Account's Teams, by name, and how many it's on. */
export const yourTeamsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", "yours"],
    queryFn: async () =>
      unwrap(
        "Loading your Teams",
        await api.GET("/api/v1/orgs/{orgSlug}/teams", {
          params: { path: { orgSlug }, query: { mine: true, limit: YOUR_TEAMS_LIMIT } },
        }),
      ),
  });

export const teamQuery = (orgSlug: string, teamId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", teamId],
    queryFn: async () =>
      unwrap(
        "Loading the Team",
        await api.GET("/api/v1/orgs/{orgSlug}/teams/{teamId}", {
          params: { path: { orgSlug, teamId } },
        }),
      ),
  });

/** A Team's Members tab's search, as GET .../teams/{teamId}/members takes it. */
export interface TeamMemberFilters {
  q?: string;
}

/**
 * A Team's members, limit at a time, for its own members and Organization
 * admins (ADR-0012): the Team members that match, Team owners first and
 * then by name, or best match first with a search, and how many match; or,
 * when nothing matches, the closest (closeMatches).
 */
export const teamMemberListQuery = (
  orgSlug: string,
  teamId: string,
  filters: TeamMemberFilters,
  limit = defaultRows,
) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "teams", teamId, "members", "list", filters, limit],
    queryFn: async ({ pageParam }): Promise<TeamMemberList> =>
      unwrap(
        "Loading the Team’s members",
        await api.GET("/api/v1/orgs/{orgSlug}/teams/{teamId}/members", {
          params: {
            path: { orgSlug, teamId },
            query: { ...filters, limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/** How many of a Team's members match the search: the count alone, with no rows or close matches. */
export const teamMemberCountQuery = (orgSlug: string, teamId: string, filters: TeamMemberFilters) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", teamId, "members", "count", filters],
    queryFn: async () =>
      unwrap(
        "Counting the Team’s members",
        await api.GET("/api/v1/orgs/{orgSlug}/teams/{teamId}/members", {
          params: { path: { orgSlug, teamId }, query: { ...filters, countOnly: true } },
        }),
      ).total,
  });

/** How patchPagedLists finds a Team member in a Team's member list's pages. */
const teamMemberRows: PagedRows<TeamMemberList, TeamMember> = {
  items: (page) => page.members,
  withItems: (page, members) => ({ ...page, members }),
  id: (member) => member.account.id,
};

/**
 * Puts a Team member, as the API answered it, in place in every cached
 * page of the Team's member list that has them (patchPagedLists): after a
 * change made from the list, such as a Team role change, which is the
 * person's own (lists-at-scale.md §4.5).
 */
export function patchListedTeamMember(
  queryClient: QueryClient,
  orgSlug: string,
  teamId: string,
  member: TeamMember,
) {
  patchPagedLists(
    queryClient,
    ["orgs", orgSlug, "teams", teamId, "members", "list"],
    member,
    teamMemberRows,
    { own: true },
  );
}

/**
 * Takes someone who left the Team, or was removed from it, out of every
 * cached page of its member list at once (removeFromPagedLists), so they go
 * though more than one page is shown.
 */
export function removeListedTeamMember(
  queryClient: QueryClient,
  orgSlug: string,
  teamId: string,
  accountId: string,
) {
  removeFromPagedLists(
    queryClient,
    ["orgs", orgSlug, "teams", teamId, "members", "list"],
    accountId,
    { ...teamMemberRows, total: (page) => page.total },
  );
}

export async function createTeam(orgSlug: string, name: string) {
  return unwrap(
    "Creating the Team",
    await api.POST("/api/v1/orgs/{orgSlug}/teams", {
      params: { path: { orgSlug } },
      body: { name },
    }),
  );
}

export async function deleteTeam(orgSlug: string, teamId: string, confirmName: string) {
  check(
    "Deleting the Team",
    await api.POST("/api/v1/orgs/{orgSlug}/teams/{teamId}/delete", {
      params: { path: { orgSlug, teamId } },
      body: { confirmName },
    }),
  );
}

export async function addTeamMember(
  orgSlug: string,
  teamId: string,
  accountId: string,
  role: TeamRole,
) {
  return unwrap(
    "Adding to the Team",
    await api.POST("/api/v1/orgs/{orgSlug}/teams/{teamId}/members", {
      params: { path: { orgSlug, teamId } },
      body: { accountId, role },
    }),
  );
}

export async function setTeamMemberRole(
  orgSlug: string,
  teamId: string,
  accountId: string,
  role: TeamRole,
  replacementOwnerId?: string,
) {
  return unwrap(
    "Changing the Team role",
    await api.PUT("/api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}/role", {
      params: { path: { orgSlug, teamId, accountId } },
      body: replacementOwnerId ? { role, replacementOwnerId } : { role },
    }),
  );
}

export async function removeTeamMember(
  orgSlug: string,
  teamId: string,
  accountId: string,
  replacementOwnerId?: string,
) {
  check(
    "Removing from the Team",
    await api.DELETE("/api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}", {
      params: {
        path: { orgSlug, teamId, accountId },
        query: replacementOwnerId ? { replacementOwnerId } : {},
      },
    }),
  );
}

/** The Invitations tab's search, as GET .../invitations takes it. */
export interface InvitationFilters {
  q?: string;
}

/**
 * The Organization's Invitations, limit at a time, for Organization admins:
 * newest first, or best match first with a search, and how many match, and
 * are pending; or, when nothing matches, the closest (closeMatches).
 */
export const invitationListQuery = (
  orgSlug: string,
  filters: InvitationFilters,
  limit = defaultRows,
) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "invitations", "list", filters, limit],
    queryFn: async ({ pageParam }): Promise<InvitationList> =>
      unwrap(
        "Loading Invitations",
        await api.GET("/api/v1/orgs/{orgSlug}/invitations", {
          params: {
            path: { orgSlug },
            query: { ...filters, limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/** How many Invitations match the search, and are pending: the counts alone. */
export const invitationCountQuery = (orgSlug: string, filters: InvitationFilters) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "invitations", "count", filters],
    queryFn: async () => {
      const { total, pending } = unwrap(
        "Counting Invitations",
        await api.GET("/api/v1/orgs/{orgSlug}/invitations", {
          params: { path: { orgSlug }, query: { ...filters, countOnly: true } },
        }),
      );
      return { total, pending };
    },
  });

/** How patchPagedLists finds an Invitation in the Invitations tab's pages. */
const invitationRows: PagedRows<InvitationList, Invitation> = {
  items: (page) => page.invitations,
  withItems: (page, invitations) => ({ ...page, invitations }),
  id: (invitation) => invitation.id,
};

/**
 * Puts an Invitation, as the API answered it, in place in every cached page
 * of the Invitations tab that has it (patchPagedLists): after Resend, a role
 * change or Revoke, which are the person's own changes.
 */
export function patchListedInvitation(
  queryClient: QueryClient,
  orgSlug: string,
  invitation: Invitation,
) {
  patchPagedLists(
    queryClient,
    ["orgs", orgSlug, "invitations", "list"],
    invitation,
    invitationRows,
    {
      own: true,
    },
  );
}

/** Invites email to join the Organization with role. */
export async function createInvitation(orgSlug: string, email: string, role: Role) {
  return unwrap(
    "Sending the Invitation",
    await api.POST("/api/v1/orgs/{orgSlug}/invitations", {
      params: { path: { orgSlug } },
      body: { email, role },
    }),
  );
}

export async function resendInvitation(orgSlug: string, invitationId: string) {
  return unwrap(
    "Resending the Invitation",
    await api.POST("/api/v1/orgs/{orgSlug}/invitations/{invitationId}/resend", {
      params: { path: { orgSlug, invitationId } },
    }),
  );
}

/** Changes the role an open Invitation gives. It emails no one. */
export async function setInvitationRole(orgSlug: string, invitationId: string, role: Role) {
  return unwrap(
    "Changing the Invitation’s role",
    await api.PUT("/api/v1/orgs/{orgSlug}/invitations/{invitationId}/role", {
      params: { path: { orgSlug, invitationId } },
      body: { role },
    }),
  );
}

export async function revokeInvitation(orgSlug: string, invitationId: string) {
  return unwrap(
    "Revoking the Invitation",
    await api.POST("/api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke", {
      params: { path: { orgSlug, invitationId } },
    }),
  );
}

/**
 * The Organization's audit log, newest first, limit entries at a time,
 * filtered. Each next page asks with the same filters.
 */
export const orgAuditQuery = (orgSlug: string, filters: AuditQuery = {}, limit = defaultRows) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "audit", filters, limit],
    queryFn: async ({ pageParam }): Promise<AuditPage> =>
      unwrap(
        "Loading the audit log",
        await api.GET("/api/v1/orgs/{orgSlug}/audit", {
          params: {
            path: { orgSlug },
            query: { ...filters, limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/** A file the API gave to download, and the name it suggested. */
export interface Download {
  blob: Blob;
  fileName: string;
}

/** The file name in a Content-Disposition header, if it names one. */
export function attachmentName(header: string | null): string | undefined {
  return header ? /filename="([^"]+)"/.exec(header)?.[1] : undefined;
}

/**
 * Downloads the Organization's audit log that the filters keep, as CSV or
 * JSON. Over the API's cap, it throws an ApiError that says how to narrow
 * it.
 */
export async function exportOrgAudit(
  orgSlug: string,
  filters: AuditQuery,
  format: AuditExportFormat,
): Promise<Download> {
  const result = await api.GET("/api/v1/orgs/{orgSlug}/audit/export", {
    params: { path: { orgSlug }, query: { ...filters, format } },
    parseAs: "blob",
  });
  const blob = unwrap("Downloading the audit log", result);
  const fileName =
    attachmentName(result.response.headers.get("Content-Disposition")) ??
    `lookout-audit-${orgSlug}.${format}`;
  return { blob, fileName };
}

/**
 * Whose Activity: a Team's, an app registration's, a Key Vault connection's,
 * or an Entra tenant's.
 */
export type ActivityOf =
  | { teamId: string }
  | { appRegistrationId: string }
  | { keyVaultConnectionId: string }
  | { entraTenantId: string };

/**
 * An Activity, newest first, a page at a time, filtered. A Team's holds its
 * audit entries, for its Team members and Organization admins. An app
 * registration's holds every audit entry related to it, for Team members of
 * the Team that claims it now and Organization admins. A Key Vault
 * connection's holds the entries about it, for Organization admins: the
 * Organization's audit log, filtered to it. An Entra tenant's is the audit
 * log's entries related to it, its Entra connection and its app
 * registrations, for Organization admins. Each fixes the filters for what
 * it's of: the Team, the app registration and so its Entra tenant, the Key
 * Vault connection, or the Entra tenant.
 */
export const activityQuery = (
  orgSlug: string,
  of: ActivityOf,
  filters: AuditQuery = {},
  limit = defaultRows,
) => {
  const query = { ...filters };
  // Each fixes only what it's of, and keeps every other filter: an Entra
  // tenant's may still be filtered by one of its app registrations.
  if ("entraTenantId" in of) {
    // The audit log's own, filtered to the Entra tenant: it's shared with
    // the audit log page's, as it's the same.
    return orgAuditQuery(orgSlug, { ...query, entraTenantId: of.entraTenantId }, limit);
  }
  if ("teamId" in of) {
    delete query.teamId;
  } else if ("appRegistrationId" in of) {
    // It fixes its Entra tenant too.
    delete query.appRegistrationId;
    delete query.entraTenantId;
  } else {
    query.keyVaultConnectionId = of.keyVaultConnectionId;
  }
  return infiniteQueryOptions({
    queryKey:
      "teamId" in of
        ? ["orgs", orgSlug, "teams", of.teamId, "activity", query, limit]
        : "appRegistrationId" in of
          ? ["orgs", orgSlug, "app-registrations", of.appRegistrationId, "activity", query, limit]
          : // Under the connection, so that what changes it loads its Activity again.
            [
              "orgs",
              orgSlug,
              "key-vaults",
              "connections",
              of.keyVaultConnectionId,
              "activity",
              query,
              limit,
            ],
    queryFn: async ({ pageParam }): Promise<AuditPage> => {
      const page = { ...query, limit, ...(pageParam ? { cursor: pageParam } : {}) };
      if ("keyVaultConnectionId" in of) {
        return unwrap(
          "Loading the Key Vault connection’s Activity",
          await api.GET("/api/v1/orgs/{orgSlug}/audit", {
            params: { path: { orgSlug }, query: page },
          }),
        );
      }
      if ("teamId" in of) {
        return unwrap(
          "Loading the Team’s Activity",
          await api.GET("/api/v1/orgs/{orgSlug}/teams/{teamId}/activity", {
            params: { path: { orgSlug, teamId: of.teamId }, query: page },
          }),
        );
      }
      return unwrap(
        "Loading the app registration’s Activity",
        await api.GET("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/activity", {
          params: { path: { orgSlug, appRegistrationId: of.appRegistrationId }, query: page },
        }),
      );
    },
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
};

/** The audit log's action groups and their actions, for its filter. */
export const auditActionsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "audit-actions"],
    queryFn: async () =>
      unwrap(
        "Loading the audit log’s actions",
        await api.GET("/api/v1/orgs/{orgSlug}/audit/actions", {
          params: { path: { orgSlug } },
        }),
      ).groups,
    // They change only with Lookout's version.
    staleTime: Infinity,
  });

// --- Entra tenants -----------------------------------------------------------

export const entraTenantsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "entra-tenants"],
    queryFn: async () =>
      unwrap(
        "Loading Entra tenants",
        await api.GET("/api/v1/orgs/{orgSlug}/entra-tenants", { params: { path: { orgSlug } } }),
      ).entraTenants,
  });

/** One Entra tenant. Its key is under the list's, so what reloads the list reloads it too. */
export const entraTenantQuery = (orgSlug: string, tenantId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "entra-tenants", tenantId],
    queryFn: async () =>
      unwrap(
        "Loading the Entra tenant",
        await api.GET("/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", {
          params: { path: { orgSlug, tenantId } },
        }),
      ),
  });

export async function registerEntraTenant(orgSlug: string, body: RegisterEntraTenantRequest) {
  return unwrap(
    "Registering the Entra tenant",
    await api.POST("/api/v1/orgs/{orgSlug}/entra-tenants", { params: { path: { orgSlug } }, body }),
  );
}

export async function updateEntraTenant(
  orgSlug: string,
  tenantId: string,
  body: UpdateEntraTenantRequest,
) {
  return unwrap(
    "Saving the Entra tenant",
    await api.PATCH("/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", {
      params: { path: { orgSlug, tenantId } },
      body,
    }),
  );
}

/** Removes an Entra tenant. confirm is its display name, as typed. */
export async function removeEntraTenant(orgSlug: string, tenantId: string, confirm: string) {
  check(
    "Removing the Entra tenant",
    await api.DELETE("/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", {
      params: { path: { orgSlug, tenantId }, query: { confirm } },
    }),
  );
}

/** Turns self-rotation of an Entra tenant's Entra connection on or off. */
export async function setEntraSelfRotation(orgSlug: string, tenantId: string, enabled: boolean) {
  return unwrap(
    enabled ? "Turning self-rotation on" : "Turning self-rotation off",
    await api.PUT("/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation", {
      params: { path: { orgSlug, tenantId } },
      body: { enabled },
    }),
  );
}

export async function testEntraConnection(orgSlug: string, tenantId: string) {
  return unwrap(
    "Testing the connection",
    await api.POST("/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/test", {
      params: { path: { orgSlug, tenantId } },
    }),
  );
}

// --- Key Vaults ---------------------------------------------------------------

/** The Organization's Registered vaults. Only Organization admins may load them. */
export const registeredVaultsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "key-vaults"],
    queryFn: async () =>
      unwrap(
        "Loading Key Vaults",
        await api.GET("/api/v1/orgs/{orgSlug}/key-vaults", { params: { path: { orgSlug } } }),
      ).vaults,
  });

/** A Registered vault, with the Teams whose Rotation bindings are on it, and whose default it is. */
export const registeredVaultQuery = (orgSlug: string, vaultId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "key-vaults", vaultId],
    queryFn: async () =>
      unwrap(
        "Loading the Registered vault",
        await api.GET("/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", {
          params: { path: { orgSlug, vaultId } },
        }),
      ),
  });

/**
 * The Rotation bindings that write to a Registered vault's URI, limit at a
 * time, for Organization admins: the unregistered first, then failing and
 * Broken ones, then by app registration; and how many there are. It's
 * among the Key Vaults, so whatever reloads them checks it.
 */
export const registeredVaultBindingsQuery = (
  orgSlug: string,
  vaultId: string,
  limit = defaultRows,
) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "key-vaults", vaultId, "bindings", limit],
    queryFn: async ({ pageParam }): Promise<RegisteredVaultBindingList> =>
      unwrap(
        "Loading the Rotation bindings",
        await api.GET("/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/bindings", {
          params: {
            path: { orgSlug, vaultId },
            query: { limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/**
 * The Registered vaults shared with a Team, without their connections, and
 * whether it may use unregistered ones. Its Team members and Organization
 * admins may load them. It's among the Key
 * Vaults, so a change to a vault's sharing reloads it.
 */
export const teamKeyVaultsQuery = (orgSlug: string, teamId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "key-vaults", "shared-with", teamId],
    queryFn: async () =>
      unwrap(
        "Loading the Key Vaults shared with the Team",
        await api.GET("/api/v1/orgs/{orgSlug}/teams/{teamId}/key-vaults", {
          params: { path: { orgSlug, teamId } },
        }),
      ),
  });

/**
 * The Organization's setting for unregistered vaults, for Organization
 * admins. It's under key-vaults so that whatever changes a vault, or the
 * setting, loads both again, and what Teams may choose from.
 */
export const keyVaultSettingsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "key-vaults", "settings"],
    queryFn: async () =>
      unwrap(
        "Loading the setting for unregistered vaults",
        await api.GET("/api/v1/orgs/{orgSlug}/key-vault-settings", {
          params: { path: { orgSlug } },
        }),
      ),
  });

export async function updateKeyVaultSettings(orgSlug: string, body: UpdateKeyVaultSettingsRequest) {
  return unwrap(
    "Saving the setting for unregistered vaults",
    await api.PATCH("/api/v1/orgs/{orgSlug}/key-vault-settings", {
      params: { path: { orgSlug } },
      body,
    }),
  );
}

/**
 * The unregistered vaults that Rotation bindings write to, limit at a time,
 * for Organization admins: the most used first, with how many there are,
 * and the bindings on them.
 */
export const unregisteredVaultsQuery = (orgSlug: string, limit = defaultRows) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "key-vaults", "unregistered", limit],
    queryFn: async ({ pageParam }): Promise<UnregisteredVaultList> =>
      unwrap(
        "Loading the unregistered vaults",
        await api.GET("/api/v1/orgs/{orgSlug}/unregistered-vaults", {
          params: {
            path: { orgSlug },
            query: { limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

export async function registerKeyVault(orgSlug: string, body: RegisterKeyVaultRequest) {
  return unwrap(
    "Registering the vault",
    await api.POST("/api/v1/orgs/{orgSlug}/key-vaults", { params: { path: { orgSlug } }, body }),
  );
}

export async function updateRegisteredVault(
  orgSlug: string,
  vaultId: string,
  body: UpdateRegisteredVaultRequest,
) {
  return unwrap(
    "Saving the Registered vault",
    await api.PATCH("/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", {
      params: { path: { orgSlug, vaultId } },
      body,
    }),
  );
}

/** Removes a Registered vault. confirm is its name, as typed. */
export async function removeRegisteredVault(orgSlug: string, vaultId: string, confirm: string) {
  check(
    "Removing the Registered vault",
    await api.DELETE("/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", {
      params: { path: { orgSlug, vaultId }, query: { confirm } },
    }),
  );
}

export async function testRegisteredVault(orgSlug: string, vaultId: string) {
  return unwrap(
    "Testing the vault",
    await api.POST("/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/test", {
      params: { path: { orgSlug, vaultId } },
    }),
  );
}

/**
 * The Organization's connections that may reach vaults, with what uses each:
 * its Key Vault connections, and its Entra tenants' Entra connections. Only
 * Organization admins may load them. It's under key-vaults, as what uses them
 * changes with a vault.
 */
export const keyVaultConnectionsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "key-vaults", "connections"],
    queryFn: async () =>
      unwrap(
        "Loading the connections",
        await api.GET("/api/v1/orgs/{orgSlug}/key-vault-connections", {
          params: { path: { orgSlug } },
        }),
      ),
  });

/** A Key Vault connection, with what uses it. Only Organization admins may load it. */
export const keyVaultConnectionQuery = (orgSlug: string, connectionId: string) =>
  queryOptions({
    // Under the list, so that whatever loads it again loads this too.
    queryKey: ["orgs", orgSlug, "key-vaults", "connections", connectionId],
    queryFn: async () =>
      unwrap(
        "Loading the Key Vault connection",
        await api.GET("/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", {
          params: { path: { orgSlug, connectionId } },
        }),
      ),
  });

export async function createKeyVaultConnection(
  orgSlug: string,
  body: CreateKeyVaultConnectionRequest,
) {
  return unwrap(
    "Adding the Key Vault connection",
    await api.POST("/api/v1/orgs/{orgSlug}/key-vault-connections", {
      params: { path: { orgSlug } },
      body,
    }),
  );
}

export async function updateKeyVaultConnection(
  orgSlug: string,
  connectionId: string,
  body: UpdateKeyVaultConnectionRequest,
) {
  return unwrap(
    "Saving the Key Vault connection",
    await api.PATCH("/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", {
      params: { path: { orgSlug, connectionId } },
      body,
    }),
  );
}

/** Removes a Key Vault connection. confirm is its display name, as typed. */
export async function removeKeyVaultConnection(
  orgSlug: string,
  connectionId: string,
  confirm: string,
) {
  check(
    "Removing the Key Vault connection",
    await api.DELETE("/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", {
      params: { path: { orgSlug, connectionId }, query: { confirm } },
    }),
  );
}

/** Turns self-rotation of a Key Vault connection on or off. */
export async function setKeyVaultConnectionSelfRotation(
  orgSlug: string,
  connectionId: string,
  enabled: boolean,
) {
  return unwrap(
    enabled ? "Turning self-rotation on" : "Turning self-rotation off",
    await api.PUT("/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/self-rotation", {
      params: { path: { orgSlug, connectionId } },
      body: { enabled },
    }),
  );
}

export async function testKeyVaultConnection(orgSlug: string, connectionId: string) {
  return unwrap(
    "Testing the Key Vault connection",
    await api.POST("/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test", {
      params: { path: { orgSlug, connectionId } },
    }),
  );
}

// --- The master list and app registrations -----------------------------------

/** The master list, filtered and sorted, limit at a time. */
export const appRegistrationsQuery = (
  orgSlug: string,
  filters: AppRegistrationFilters,
  limit = defaultRows,
) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "app-registrations", "list", filters, limit],
    queryFn: async ({ pageParam }): Promise<AppRegistrationPage> =>
      unwrap(
        "Loading app registrations",
        await api.GET("/api/v1/orgs/{orgSlug}/app-registrations", {
          params: {
            path: { orgSlug },
            query: {
              ...filters,
              limit,
              ...(pageParam ? { cursor: pageParam } : {}),
            },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/** How patchPagedLists finds an app registration in the master list's pages. */
const appRegistrationRows: PagedRows<AppRegistrationPage, AppRegistration> = {
  items: (page) => page.appRegistrations,
  withItems: (page, appRegistrations) => ({ ...page, appRegistrations }),
  id: (app) => app.id,
};

/**
 * Puts an app registration, as the API answered it, in place in every
 * cached page of the master list and its views that has it
 * (patchPagedLists): after a change made from a list, such as a claim,
 * which is the person's own (own), and whenever its own page loads it
 * afresh, so a change made there is in the list Back returns to
 * (lists-at-scale.md §4.5).
 */
export function patchListedAppRegistration(
  queryClient: QueryClient,
  orgSlug: string,
  app: AppRegistration,
  { own }: { own: boolean },
) {
  patchPagedLists(
    queryClient,
    ["orgs", orgSlug, "app-registrations", "list"],
    app,
    appRegistrationRows,
    { own },
  );
}

/** How many app registrations on the master list match the filters. */
export const appRegistrationCountQuery = (orgSlug: string, filters: AppRegistrationFilters) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "app-registrations", "count", filters],
    queryFn: async () =>
      unwrap(
        "Counting app registrations",
        await api.GET("/api/v1/orgs/{orgSlug}/app-registrations", {
          params: { path: { orgSlug }, query: { ...filters, limit: 1 } },
        }),
      ).total,
  });

/** How many days ahead the Overview and the Team page count a client secret as expiring. */
export const expiringWithinDays = 30;

/**
 * What the Overview counts, in the whole Organization or, with teamId, in
 * the app registrations the Team claims: client secrets, app registrations
 * and Rotation bindings, with expiring meaning within expiringWithinDays.
 * Its key is under app-registrations, so whatever refreshes the master
 * list's counts refreshes it too. With includeConnections, which only an
 * Organization admin's Overview asks for, it also counts what's wrong with
 * the connections; the server never says for anyone else.
 */
export const appRegistrationSummaryQuery = (
  orgSlug: string,
  { teamId, includeConnections = false }: { teamId?: string; includeConnections?: boolean },
) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "app-registrations", "summary", { teamId, includeConnections }],
    queryFn: async () =>
      unwrap(
        "Counting what needs attention",
        await api.GET("/api/v1/orgs/{orgSlug}/app-registration-summary", {
          params: {
            path: { orgSlug },
            // Left out unless asked, so a member's request doesn't name it.
            query: {
              teamId,
              expiringWithinDays,
              ...(includeConnections && { includeConnections }),
            },
          },
        }),
      ),
  });

export const appRegistrationQuery = (orgSlug: string, appRegistrationId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "app-registrations", appRegistrationId],
    queryFn: async () =>
      unwrap(
        "Loading the app registration",
        await api.GET("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}", {
          params: { path: { orgSlug, appRegistrationId } },
        }),
      ),
  });

/** Reads an app registration live from Entra. Too soon after the last time throws a 429 ApiError. */
export async function refreshAppRegistration(orgSlug: string, appRegistrationId: string) {
  return unwrap(
    "Refreshing the app registration",
    await api.POST("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/refresh", {
      params: { path: { orgSlug, appRegistrationId } },
    }),
  );
}

/**
 * Saves a Note on an app registration, or with clientSecretId on one of its
 * client secrets, or with bindingId on one of its Rotation bindings.
 * version is the Note's version when editing started; if someone saved
 * since, it throws a 409 ApiError.
 */
export async function setNote(
  orgSlug: string,
  appRegistrationId: string,
  clientSecretId: string | undefined,
  body: string,
  version: number,
  bindingId?: string,
): Promise<Note> {
  if (bindingId) {
    return unwrap(
      "Saving the Note",
      await api.PUT(
        "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/note",
        {
          params: { path: { orgSlug, appRegistrationId, bindingId } },
          body: { body, version },
        },
      ),
    );
  }
  if (clientSecretId) {
    return unwrap(
      "Saving the Note",
      await api.PUT(
        "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/note",
        {
          params: { path: { orgSlug, appRegistrationId, clientSecretId } },
          body: { body, version },
        },
      ),
    );
  }
  return unwrap(
    "Saving the Note",
    await api.PUT("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/note", {
      params: { path: { orgSlug, appRegistrationId } },
      body: { body, version },
    }),
  );
}

// --- Rotation bindings --------------------------------------------------------

/** Reads one Rotation binding from the API, as it is now. */
export async function getRotationBinding(
  orgSlug: string,
  appRegistrationId: string,
  bindingId: string,
) {
  return unwrap(
    "Loading the Rotation binding",
    await api.GET(
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
      { params: { path: { orgSlug, appRegistrationId, bindingId } } },
    ),
  );
}

/** One Rotation binding, under its app registration's key, so what reloads that reloads it. */
export const rotationBindingQuery = (
  orgSlug: string,
  appRegistrationId: string,
  bindingId: string,
) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "app-registrations", appRegistrationId, "bindings", bindingId],
    queryFn: () => getRotationBinding(orgSlug, appRegistrationId, bindingId),
  });

/**
 * Creates a Rotation binding. Broken rules throw ValidationFailedError; a
 * failed Key Vault pre-check throws a 502 ApiError saying what to fix.
 */
export async function createRotationBinding(
  orgSlug: string,
  appRegistrationId: string,
  body: CreateRotationBindingRequest,
) {
  return unwrap(
    "Creating the Rotation binding",
    await api.POST("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings", {
      params: { path: { orgSlug, appRegistrationId } },
      body,
    }),
  );
}

/** Saves a Rotation binding's settings, as createRotationBinding does. */
export async function updateRotationBinding(
  orgSlug: string,
  appRegistrationId: string,
  bindingId: string,
  body: UpdateRotationBindingRequest,
) {
  return unwrap(
    "Saving the Rotation binding",
    await api.PUT(
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
      { params: { path: { orgSlug, appRegistrationId, bindingId } }, body },
    ),
  );
}

/**
 * Queues a rotation of a Rotation binding now. With writeNow, it writes the new
 * client secret to Key Vault at once, without waiting for Entra.
 */
export async function forceRotation(
  orgSlug: string,
  appRegistrationId: string,
  bindingId: string,
  writeNow = false,
) {
  return unwrap(
    "Forcing a rotation",
    await api.POST(
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate",
      {
        params: { path: { orgSlug, appRegistrationId, bindingId } },
        body: writeNow ? { writeNow } : undefined,
      },
    ),
  );
}

/**
 * Asks the rotation of a Rotation binding that's waiting for Entra to write its
 * client secret to Key Vault now. With none waiting, it throws a 409 ApiError,
 * not_waiting.
 */
export async function writeRotationNow(
  orgSlug: string,
  appRegistrationId: string,
  bindingId: string,
) {
  return unwrap(
    "Writing to Key Vault now",
    await api.POST(
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now",
      { params: { path: { orgSlug, appRegistrationId, bindingId } } },
    ),
  );
}

/**
 * Forces the cleanup of one of a binding's superseded client secrets, by
 * key ID: the worker deletes it from Entra within a minute.
 * confirmAppRegistrationName is the app registration's name, as typed.
 */
export async function forceCleanup(
  orgSlug: string,
  appRegistrationId: string,
  bindingId: string,
  keyId: string,
  confirmAppRegistrationName: string,
) {
  return unwrap(
    "Forcing the cleanup",
    await api.POST(
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup",
      {
        params: { path: { orgSlug, appRegistrationId, bindingId, keyId } },
        body: { confirmAppRegistrationName },
      },
    ),
  );
}

/**
 * Deletes some of an app registration's Expired client secrets, by key ID,
 * from Entra, now: Lookout reads Entra live and deletes those that qualify,
 * and says which it deleted, which it left, which failed, and why.
 */
export async function cleanUpExpiredClientSecrets(
  orgSlug: string,
  appRegistrationId: string,
  keyIds: string[],
) {
  return unwrap(
    "Cleaning up the expired client secrets",
    await api.POST(
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired",
      {
        params: { path: { orgSlug, appRegistrationId } },
        body: { keyIds },
      },
    ),
  );
}

/**
 * Deletes one Rotation binding, and says what it left: nothing changes in
 * Entra or Key Vault, so the client secrets it tracked stay, unmanaged or
 * exempt.
 */
export async function deleteRotationBinding(
  orgSlug: string,
  appRegistrationId: string,
  bindingId: string,
) {
  return unwrap(
    "Deleting the Rotation binding",
    await api.DELETE(
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
      { params: { path: { orgSlug, appRegistrationId, bindingId } } },
    ),
  );
}

/** Repairs a Broken binding by adopting another client secret as current. */
export async function repairRotationBinding(
  orgSlug: string,
  appRegistrationId: string,
  bindingId: string,
  clientSecretId: string,
) {
  return unwrap(
    "Repairing the Rotation binding",
    await api.POST(
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair",
      {
        params: { path: { orgSlug, appRegistrationId, bindingId } },
        body: { clientSecretId },
      },
    ),
  );
}

// --- Claims and claim requests ----------------------------------------------

/**
 * Claims an app registration for a Team. A Team owner who isn't one of its
 * Entra owners gets a 403 ApiError with code not_entra_owner: they can
 * submit a claim request instead.
 */
export async function claimAppRegistration(
  orgSlug: string,
  appRegistrationId: string,
  teamId: string,
) {
  return unwrap(
    "Claiming the app registration",
    await api.POST("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim", {
      params: { path: { orgSlug, appRegistrationId } },
      body: { teamId },
    }),
  );
}

/**
 * Exempts an app registration, or one of its client secrets when
 * clientSecretId is given, from management, or changes its exemption.
 */
export async function setExemption(
  orgSlug: string,
  appRegistrationId: string,
  clientSecretId: string | undefined,
  reason: string,
  expiryWarnings: boolean,
) {
  const body = { reason, expiryWarnings };
  if (clientSecretId) {
    return unwrap(
      "Saving the exemption",
      await api.PUT(
        "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption",
        { params: { path: { orgSlug, appRegistrationId, clientSecretId } }, body },
      ),
    );
  }
  return unwrap(
    "Saving the exemption",
    await api.PUT("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption", {
      params: { path: { orgSlug, appRegistrationId } },
      body,
    }),
  );
}

/** Removes an app registration's own exemption, or a client secret's. */
export async function removeExemption(
  orgSlug: string,
  appRegistrationId: string,
  clientSecretId: string | undefined,
) {
  if (clientSecretId) {
    check(
      "Removing the exemption",
      await api.DELETE(
        "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption",
        { params: { path: { orgSlug, appRegistrationId, clientSecretId } } },
      ),
    );
    return;
  }
  check(
    "Removing the exemption",
    await api.DELETE("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption", {
      params: { path: { orgSlug, appRegistrationId } },
    }),
  );
}

/**
 * What transferring an app registration to the Team teamId would do, as of
 * now: the bindings that move, each value of theirs that changes, and those
 * that stop it.
 */
export const transferPreviewQuery = (orgSlug: string, appRegistrationId: string, teamId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "app-registrations", appRegistrationId, "transfer-preview", teamId],
    queryFn: async () =>
      unwrap(
        "Working out the transfer",
        await api.GET(
          "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer-preview",
          {
            params: { path: { orgSlug, appRegistrationId }, query: { teamId } },
          },
        ),
      ),
    // What it does depends on settings that change elsewhere.
    staleTime: 0,
  });

/**
 * Transfers an app registration as the preview whose fingerprint it names,
 * or, for someone who can't manage the receiving Team, sends it a Transfer
 * request with note.
 */
export async function transferAppRegistration(
  orgSlug: string,
  appRegistrationId: string,
  teamId: string,
  fingerprint: string,
  note = "",
) {
  return unwrap(
    "Transferring the app registration",
    await api.POST("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer", {
      params: { path: { orgSlug, appRegistrationId } },
      body: { teamId, fingerprint, ...(note.trim() ? { note: note.trim() } : {}) },
    }),
  );
}

/**
 * What accepting a Transfer request would do, as of now, with every
 * setting that changes under the receiving Team: for whoever may accept it.
 */
export const transferRequestPreviewQuery = (orgSlug: string, transferRequestId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "requests", "transfer-preview", transferRequestId],
    queryFn: async () =>
      unwrap(
        "Working out the transfer",
        await api.GET("/api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/preview", {
          params: { path: { orgSlug, transferRequestId } },
        }),
      ),
    // What it does depends on settings that change elsewhere.
    staleTime: 0,
  });

/** Accepts a Transfer request as the preview whose fingerprint it names. */
export async function acceptTransferRequest(
  orgSlug: string,
  transferRequestId: string,
  fingerprint: string,
) {
  return unwrap(
    "Accepting the transfer",
    await api.POST("/api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/accept", {
      params: { path: { orgSlug, transferRequestId } },
      body: { fingerprint },
    }),
  );
}

/** Declines a Transfer request, with an optional reason. */
export async function declineTransferRequest(
  orgSlug: string,
  transferRequestId: string,
  reason: string,
) {
  return unwrap(
    "Declining the transfer",
    await api.POST("/api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/decline", {
      params: { path: { orgSlug, transferRequestId } },
      body: reason.trim() ? { reason: reason.trim() } : {},
    }),
  );
}

/** Cancels a Transfer request. */
export async function cancelTransferRequest(orgSlug: string, transferRequestId: string) {
  return unwrap(
    "Cancelling the transfer",
    await api.POST("/api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/cancel", {
      params: { path: { orgSlug, transferRequestId } },
    }),
  );
}

export async function releaseAppRegistration(orgSlug: string, appRegistrationId: string) {
  return unwrap(
    "Releasing the app registration",
    await api.POST("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/release", {
      params: { path: { orgSlug, appRegistrationId } },
    }),
  );
}

export async function createClaimRequest(
  orgSlug: string,
  appRegistrationId: string,
  teamId: string,
  justification: string,
) {
  return unwrap(
    "Submitting the claim request",
    await api.POST("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim-requests", {
      params: { path: { orgSlug, appRegistrationId } },
      body: { teamId, justification },
    }),
  );
}

/** Approves or denies a claim request, as an Organization admin, with an optional reason. */
export async function decideClaimRequest(
  orgSlug: string,
  claimRequestId: string,
  decision: "approve" | "deny",
  reason: string,
) {
  const params = { path: { orgSlug, claimRequestId } };
  const body = reason.trim() ? { reason: reason.trim() } : {};
  return decision === "approve"
    ? unwrap(
        "Approving the claim request",
        await api.POST("/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/approve", {
          params,
          body,
        }),
      )
    : unwrap(
        "Denying the claim request",
        await api.POST("/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/deny", {
          params,
          body,
        }),
      );
}

/** Withdraws your own pending claim request. */
export async function cancelClaimRequest(orgSlug: string, claimRequestId: string) {
  return unwrap(
    "Cancelling the claim request",
    await api.POST("/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/cancel", {
      params: { path: { orgSlug, claimRequestId } },
    }),
  );
}

// --- Membership requests ------------------------------------------------------

/**
 * Asks to join a Team as a Team member, with an optional message for its
 * Team owners.
 */
export async function createMembershipRequest(orgSlug: string, teamId: string, message: string) {
  return unwrap(
    "Asking to join the Team",
    await api.POST("/api/v1/orgs/{orgSlug}/teams/{teamId}/membership-requests", {
      params: { path: { orgSlug, teamId } },
      body: message.trim() ? { message: message.trim() } : {},
    }),
  );
}

/**
 * Approves or denies a Membership request, as one of the Team's owners or
 * an Organization admin, with an optional reason for the requester.
 */
export async function decideMembershipRequest(
  orgSlug: string,
  membershipRequestId: string,
  decision: "approve" | "deny",
  reason: string,
) {
  const params = { path: { orgSlug, membershipRequestId } };
  const body = reason.trim() ? { reason: reason.trim() } : {};
  return decision === "approve"
    ? unwrap(
        "Approving the Membership request",
        await api.POST("/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve", {
          params,
          body,
        }),
      )
    : unwrap(
        "Denying the Membership request",
        await api.POST("/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny", {
          params,
          body,
        }),
      );
}

/** Withdraws your own pending Membership request. */
export async function cancelMembershipRequest(orgSlug: string, membershipRequestId: string) {
  return unwrap(
    "Cancelling the Membership request",
    await api.POST("/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/cancel", {
      params: { path: { orgSlug, membershipRequestId } },
    }),
  );
}

// --- Requests ----------------------------------------------------------------

/** The Requests view's filters and search, as GET .../requests takes them. */
export interface RequestFilters {
  kind?: RequestKind;
  teamId?: string;
  q?: string;
}

/**
 * One tab of the Requests view, limit at a time: claim requests and
 * Membership requests together, pending ones oldest first or decided ones
 * newest first, those the Account may see that match the filters, and how
 * many match; or, when nothing matches the search, the closest
 * (closeMatches).
 */
export const requestListQuery = (
  orgSlug: string,
  tab: RequestTab,
  filters: RequestFilters,
  limit = defaultRows,
) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "requests", "list", tab, filters, limit],
    queryFn: async ({ pageParam }): Promise<RequestList> =>
      unwrap(
        "Loading requests",
        await api.GET("/api/v1/orgs/{orgSlug}/requests", {
          params: {
            path: { orgSlug },
            query: { tab, ...filters, limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/**
 * How many requests the Account may see are on each tab, for the filters
 * and search: the tabs', the header's and the sidebar's counts, the
 * Overview's, and, with kind membership and a Team, the Team's join line.
 */
export const requestCountsQuery = (orgSlug: string, filters: RequestFilters = {}) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "requests", "counts", filters],
    queryFn: async () =>
      unwrap(
        "Counting requests",
        await api.GET("/api/v1/orgs/{orgSlug}/requests/counts", {
          params: { path: { orgSlug }, query: filters },
        }),
      ),
  });

/**
 * The Rotation bindings that differ from the current defaults, limit at a
 * time, of those the Account may edit: in order of their vault, or best
 * match first with a search, and how many match; or, when nothing matches,
 * the closest (closeMatches).
 */
export const differingBindingsQuery = (
  orgSlug: string,
  filters: DifferingBindingFilters,
  limit = defaultRows,
) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "rotation-bindings", "list", filters, limit],
    queryFn: async ({ pageParam }): Promise<DifferingBindingList> =>
      unwrap(
        "Loading the Rotation bindings that differ",
        await api.GET("/api/v1/orgs/{orgSlug}/rotation-bindings", {
          params: {
            path: { orgSlug },
            query: { ...filters, limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/** How many of them match the filters, for the list's status line while it's searched. */
export const differingBindingTotalQuery = (orgSlug: string, filters: DifferingBindingFilters) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "rotation-bindings", "total", filters],
    queryFn: async () =>
      unwrap(
        "Counting the Rotation bindings that differ",
        await api.GET("/api/v1/orgs/{orgSlug}/rotation-bindings", {
          params: { path: { orgSlug }, query: { ...filters, limit: 1 } },
        }),
      ).total,
  });

/** How many of the Organization's Rotation bindings, or of one Team's, differ from the current defaults, of how many. */
export const differingBindingCountsQuery = (orgSlug: string, teamId?: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "rotation-bindings", "counts", teamId ?? null],
    queryFn: async () =>
      unwrap(
        "Counting the Rotation bindings that differ",
        await api.GET("/api/v1/orgs/{orgSlug}/rotation-bindings/counts", {
          params: { path: { orgSlug }, query: teamId === undefined ? {} : { teamId } },
        }),
      ),
  });

/** A request's key in a list: its kind and ID, as the two kinds' IDs are apart. */
export function requestKey(item: RequestListItem): string {
  return `${item.kind}:${item.claimRequest?.id ?? item.membershipRequest?.id ?? item.transferRequest?.id ?? ""}`;
}

/** How removeFromPagedLists finds a request in the Requests view's pages. */
const requestRows: PagedRows<RequestList, RequestListItem> & {
  total: (page: RequestList) => number;
} = {
  items: (page) => page.requests,
  withItems: (page, requests) => ({ ...page, requests }),
  id: requestKey,
  total: (page) => page.total,
};

/**
 * Takes a request the person decided or cancelled out of every cached page
 * of the Requests view's lists at once (removeFromPagedLists), so it goes
 * though more than one page is shown, before they're checked.
 */
export function removeListedRequest(queryClient: QueryClient, orgSlug: string, key: string) {
  removeFromPagedLists(queryClient, ["orgs", orgSlug, "requests", "list"], key, requestRows);
}

// --- Organization defaults ---------------------------------------------------

export const orgDefaultsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "defaults"],
    queryFn: async () =>
      unwrap(
        "Loading the Organization defaults",
        await api.GET("/api/v1/orgs/{orgSlug}/defaults", { params: { path: { orgSlug } } }),
      ),
  });

/**
 * Every value a Team sets of its own: what locking an Organization default
 * would clear, or a lower longest Lifetime would lower. Organization admins
 * only.
 */
export const teamDefaultOverridesQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "defaults", "overrides"],
    queryFn: async () =>
      unwrap(
        "Loading the Teams’ own defaults",
        await api.GET("/api/v1/orgs/{orgSlug}/defaults/overrides", {
          params: { path: { orgSlug } },
        }),
      ),
  });

/**
 * A Team's defaults for its new Rotation bindings, for its Team members and
 * Organization admins: its own values, and what a new binding starts with.
 */
export const teamRotationDefaultsQuery = (orgSlug: string, teamId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", teamId, "rotation-defaults"],
    queryFn: async () =>
      unwrap(
        "Loading the Team’s defaults",
        await api.GET("/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults", {
          params: { path: { orgSlug, teamId } },
        }),
      ),
  });

/**
 * Saves a Team's own values and Locks over version, the version they were
 * read at. Broken rules throw ValidationFailedError.
 */
export async function setTeamRotationDefaults(
  orgSlug: string,
  teamId: string,
  change: Omit<SetTeamRotationDefaultsRequest, "version">,
  version: number,
) {
  return unwrap(
    "Saving the Team’s defaults",
    await api.PUT("/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults", {
      params: { path: { orgSlug, teamId } },
      body: { ...change, version },
    }),
  );
}

/** Saves the Organization defaults. Broken rules throw ValidationFailedError. */
export async function setOrgDefaults(orgSlug: string, defaults: OrganizationDefaults) {
  return unwrap(
    "Saving the Organization defaults",
    await api.PUT("/api/v1/orgs/{orgSlug}/defaults", {
      params: { path: { orgSlug } },
      body: defaults,
    }),
  );
}

// --- Digests and the Organization's time zone -------------------------------

/** The IANA time zone Team digests are scheduled in. Any member reads it. */
export const orgTimeZoneQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "time-zone"],
    queryFn: async () =>
      unwrap(
        "Loading the Organization’s time zone",
        await api.GET("/api/v1/orgs/{orgSlug}/time-zone", { params: { path: { orgSlug } } }),
      ).timeZone,
  });

/** Changes the Organization's time zone. Organization admins only. */
export async function setOrgTimeZone(orgSlug: string, timeZone: string) {
  return unwrap(
    "Saving the Organization’s time zone",
    await api.PUT("/api/v1/orgs/{orgSlug}/time-zone", {
      params: { path: { orgSlug } },
      body: { timeZone },
    }),
  ).timeZone;
}

// --- Orphan handling ----------------------------------------------------------

/**
 * What Lookout does with an orphaned client secret it finds: delete it, or
 * report it only. Any member reads it.
 */
export const orphanHandlingQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "orphan-handling"],
    queryFn: async () =>
      unwrap(
        "Loading the Organization’s Orphan handling",
        await api.GET("/api/v1/orgs/{orgSlug}/orphan-handling", { params: { path: { orgSlug } } }),
      ).handling,
  });

/** Changes the Organization's Orphan handling. Organization admins only. */
export async function setOrphanHandling(orgSlug: string, handling: OrphanHandling) {
  return unwrap(
    "Saving the Organization’s Orphan handling",
    await api.PUT("/api/v1/orgs/{orgSlug}/orphan-handling", {
      params: { path: { orgSlug } },
      body: { handling },
    }),
  ).handling;
}

/**
 * The signed-in Account's Teams in an Organization, and which groups of
 * each Team's email they get.
 */
export const myTeamEmailQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "team-email"],
    queryFn: async () =>
      unwrap(
        "Loading what you get of your Teams’ email",
        await api.GET("/api/v1/orgs/{orgSlug}/team-email", { params: { path: { orgSlug } } }),
      ),
  });

/**
 * Chooses which groups of a Team's email the signed-in Team member gets.
 * It always sends all three, so what's saved is exactly what they see.
 */
export async function setMyTeamEmail(orgSlug: string, teamId: string, receives: TeamEmailReceives) {
  return unwrap(
    "Saving what you get of the Team’s email",
    await api.PUT("/api/v1/orgs/{orgSlug}/teams/{teamId}/email/me", {
      params: { path: { orgSlug, teamId } },
      body: { digest: receives.digest, routine: receives.routine, attention: receives.attention },
    }),
  );
}

/**
 * Who gets a Team's email: counts for its Team members, and each member's
 * choices for its Team owners and Organization admins.
 */
export const teamEmailQuery = (orgSlug: string, teamId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", teamId, "email"],
    queryFn: async () =>
      unwrap(
        "Loading who gets the Team’s email",
        await api.GET("/api/v1/orgs/{orgSlug}/teams/{teamId}/email", {
          params: { path: { orgSlug, teamId } },
        }),
      ),
  });

/**
 * Adds an extra address to a Team's email, getting the groups in
 * receives. Only its Team owners and Organization admins can.
 */
export async function addTeamExtraAddress(
  orgSlug: string,
  teamId: string,
  address: string,
  receives: TeamEmailReceives,
) {
  return unwrap(
    "Adding the address",
    await api.POST("/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses", {
      params: { path: { orgSlug, teamId } },
      body: {
        address,
        receives: {
          digest: receives.digest,
          routine: receives.routine,
          attention: receives.attention,
        },
      },
    }),
  );
}

/**
 * Chooses which groups of a Team's email one of its extra addresses gets.
 * It always sends all three, so what's saved is exactly what's shown.
 */
export async function setTeamExtraAddress(
  orgSlug: string,
  teamId: string,
  addressId: string,
  receives: TeamEmailReceives,
) {
  return unwrap(
    "Saving what the address gets",
    await api.PATCH("/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}", {
      params: { path: { orgSlug, teamId, addressId } },
      body: { digest: receives.digest, routine: receives.routine, attention: receives.attention },
    }),
  );
}

/** Removes one of a Team's extra addresses. */
export async function removeTeamExtraAddress(orgSlug: string, teamId: string, addressId: string) {
  check(
    "Removing the address",
    await api.DELETE("/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}", {
      params: { path: { orgSlug, teamId, addressId } },
    }),
  );
}

export const teamDigestQuery = (orgSlug: string, teamId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "teams", teamId, "digest"],
    queryFn: async () =>
      unwrap(
        "Loading the Team digest settings",
        await api.GET("/api/v1/orgs/{orgSlug}/teams/{teamId}/digest", {
          params: { path: { orgSlug, teamId } },
        }),
      ),
  });

/** Changes a Team's Team digest. Team owners and Organization admins only. */
export async function setTeamDigest(orgSlug: string, teamId: string, body: SetTeamDigestRequest) {
  return unwrap(
    "Saving the Team digest settings",
    await api.PUT("/api/v1/orgs/{orgSlug}/teams/{teamId}/digest", {
      params: { path: { orgSlug, teamId } },
      body,
    }),
  );
}

/** The signed-in member's own Organization digest settings. */
export const organizationDigestQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "organization-digest"],
    queryFn: async () =>
      unwrap(
        "Loading your Organization digest settings",
        await api.GET("/api/v1/orgs/{orgSlug}/organization-digest", {
          params: { path: { orgSlug } },
        }),
      ),
  });

/** Opts in to or out of the Organization digest, or changes it. */
export async function setOrganizationDigest(orgSlug: string, body: SetOrganizationDigestRequest) {
  return unwrap(
    "Saving your Organization digest settings",
    await api.PUT("/api/v1/orgs/{orgSlug}/organization-digest", {
      params: { path: { orgSlug } },
      body,
    }),
  );
}

/**
 * Sends a Team's Team digest now, to its recipients, which Team owners and
 * Organization admins can, or only to the signed-in Account, which its Team
 * members can too.
 */
export async function sendTeamDigest(orgSlug: string, teamId: string, to: DigestAudience) {
  return unwrap(
    "Sending the Team digest",
    await api.POST("/api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send", {
      params: { path: { orgSlug, teamId } },
      body: { to },
    }),
  );
}

/**
 * Sends the Organization digest now: to the signed-in Account, or, for an
 * Organization admin, to everyone who receives it.
 */
export async function sendOrganizationDigest(orgSlug: string, to: DigestAudience) {
  return unwrap(
    "Sending the Organization digest",
    await api.POST("/api/v1/orgs/{orgSlug}/organization-digest/send", {
      params: { path: { orgSlug } },
      body: { to },
    }),
  );
}

/**
 * The Organization digest's extra addresses and the schedule they share,
 * for Organization admins only.
 */
export const organizationDigestExtraQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "organization-digest", "extra"],
    queryFn: async () =>
      unwrap(
        "Loading the Organization digest’s extra addresses",
        await api.GET("/api/v1/orgs/{orgSlug}/organization-digest/extra", {
          params: { path: { orgSlug } },
        }),
      ),
  });

/** Changes when the Organization digest goes to its extra addresses. */
export async function setOrganizationDigestExtraSchedule(
  orgSlug: string,
  body: SetTeamDigestRequest,
) {
  return unwrap(
    "Saving the extra addresses’ schedule",
    await api.PUT("/api/v1/orgs/{orgSlug}/organization-digest/extra/schedule", {
      params: { path: { orgSlug } },
      body,
    }),
  );
}

/** Adds an extra address to the Organization digest, getting version. */
export async function addOrganizationDigestExtraAddress(
  orgSlug: string,
  address: string,
  version: OrganizationDigestExtraVersion,
) {
  return unwrap(
    "Adding the address",
    await api.POST("/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses", {
      params: { path: { orgSlug } },
      body: { address, version },
    }),
  );
}

/** Chooses which version of the Organization digest an extra address gets. */
export async function setOrganizationDigestExtraAddress(
  orgSlug: string,
  addressId: string,
  version: OrganizationDigestExtraVersion,
) {
  return unwrap(
    "Saving the address’s version",
    await api.PATCH("/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}", {
      params: { path: { orgSlug, addressId } },
      body: { version },
    }),
  );
}

/** Removes one of the Organization digest's extra addresses. */
export async function removeOrganizationDigestExtraAddress(orgSlug: string, addressId: string) {
  check(
    "Removing the address",
    await api.DELETE("/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}", {
      params: { path: { orgSlug, addressId } },
    }),
  );
}

/**
 * Who gets Organization admin email: how many Organization admins get each
 * group, and its extra addresses, with the Allowed domains they must be
 * in. Organization admins only.
 */
export const organizationAdminEmailQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "organization-admin-email"],
    queryFn: async () =>
      unwrap(
        "Loading who gets Organization admin email",
        await api.GET("/api/v1/orgs/{orgSlug}/organization-admin-email", {
          params: { path: { orgSlug } },
        }),
      ),
  });

/** Where every page size of the Organization admins' choices is kept, to reload them all. */
export const organizationAdminEmailChoicesKey = (orgSlug: string) =>
  ["orgs", orgSlug, "organization-admin-email-choices"] as const;

/**
 * Each Organization admin's choices of Organization admin email, by name, a
 * page at a time. Organization admins only. Its key isn't under
 * organizationAdminEmailQuery's, so adding or removing an extra address,
 * which reloads that, doesn't mark these rows out of date.
 */
export const organizationAdminEmailChoicesQuery = (orgSlug: string, limit = defaultRows) =>
  infiniteQueryOptions({
    queryKey: [...organizationAdminEmailChoicesKey(orgSlug), limit],
    queryFn: async ({ pageParam }): Promise<OrganizationAdminEmailChoiceList> =>
      unwrap(
        "Loading the Organization admins’ choices",
        await api.GET("/api/v1/orgs/{orgSlug}/organization-admin-email/choices", {
          params: {
            path: { orgSlug },
            query: { limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/**
 * Which groups of Organization admin email the signed-in Organization
 * admin gets. Organization admins only: anyone else is refused.
 */
export const myOrganizationAdminEmailQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "my-organization-admin-email"],
    queryFn: async () =>
      unwrap(
        "Loading what you get as an Organization admin",
        await api.GET("/api/v1/orgs/{orgSlug}/organization-admin-email/me", {
          params: { path: { orgSlug } },
        }),
      ),
  });

/** The three groups, and nothing else: the API refuses a property it doesn't know. */
function adminReceivesBody(r: OrganizationAdminEmailReceives): OrganizationAdminEmailReceives {
  return { routine: r.routine, attention: r.attention, claimRequests: r.claimRequests };
}

/**
 * Chooses which groups of Organization admin email the signed-in
 * Organization admin gets. It always sends all three, so what's saved is
 * exactly what they see.
 */
export async function setMyOrganizationAdminEmail(
  orgSlug: string,
  receives: OrganizationAdminEmailReceives,
) {
  return unwrap(
    "Saving what you get as an Organization admin",
    await api.PUT("/api/v1/orgs/{orgSlug}/organization-admin-email/me", {
      params: { path: { orgSlug } },
      body: adminReceivesBody(receives),
    }),
  );
}

/** Adds an extra address to Organization admin email, getting the groups in receives. */
export async function addOrganizationAdminExtraAddress(
  orgSlug: string,
  address: string,
  receives: OrganizationAdminEmailReceives,
) {
  return unwrap(
    "Adding the address",
    await api.POST("/api/v1/orgs/{orgSlug}/organization-admin-email/addresses", {
      params: { path: { orgSlug } },
      body: { address, receives: adminReceivesBody(receives) },
    }),
  );
}

/** Chooses which groups of Organization admin email an extra address gets, all three. */
export async function setOrganizationAdminExtraAddress(
  orgSlug: string,
  addressId: string,
  receives: OrganizationAdminEmailReceives,
) {
  return unwrap(
    "Saving what the address gets",
    await api.PATCH("/api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}", {
      params: { path: { orgSlug, addressId } },
      body: adminReceivesBody(receives),
    }),
  );
}

/** Removes one of Organization admin email's extra addresses. */
export async function removeOrganizationAdminExtraAddress(orgSlug: string, addressId: string) {
  check(
    "Removing the address",
    await api.DELETE("/api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}", {
      params: { path: { orgSlug, addressId } },
    }),
  );
}

/**
 * The Organization's Allowed domains and Notification contact, with the
 * domains its members use. Organization admins only.
 */
export const extraAddressSettingsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "extra-address-settings"],
    queryFn: async () =>
      unwrap(
        "Loading the allowed domains",
        await api.GET("/api/v1/orgs/{orgSlug}/extra-address-settings", {
          params: { path: { orgSlug } },
        }),
      ),
  });

/**
 * Saves the Organization's Allowed domains and Notification contact, or,
 * with dryRun, saves nothing and says how many extra addresses the change
 * would block.
 */
export async function setExtraAddressSettings(
  orgSlug: string,
  body: SetExtraAddressSettingsRequest,
) {
  return unwrap(
    body.dryRun ? "Checking what the change blocks" : "Saving the allowed domains",
    await api.PUT("/api/v1/orgs/{orgSlug}/extra-address-settings", {
      params: { path: { orgSlug } },
      body,
    }),
  );
}

// --- Mail connection and notification email --------------------------------

/**
 * The Organization's Mail connection, or null if it has none yet. Its
 * client secret is never returned.
 */
export const mailConnectionQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "mail-connection"],
    queryFn: async (): Promise<MailConnection | null> => {
      const result = await api.GET("/api/v1/orgs/{orgSlug}/mail-connection", {
        params: { path: { orgSlug } },
      });
      if (
        result.response.status === 404 &&
        result.error?.code === "mail_connection_not_configured"
      ) {
        return null;
      }
      return unwrap("Loading the Mail connection", result);
    },
  });

export async function setMailConnection(orgSlug: string, body: SetMailConnectionRequest) {
  return unwrap(
    "Saving the Mail connection",
    await api.PUT("/api/v1/orgs/{orgSlug}/mail-connection", {
      params: { path: { orgSlug } },
      body,
    }),
  );
}

/** Turns self-rotation of the Mail connection on or off. */
export async function setMailSelfRotation(orgSlug: string, enabled: boolean) {
  return unwrap(
    enabled ? "Turning self-rotation on" : "Turning self-rotation off",
    await api.PUT("/api/v1/orgs/{orgSlug}/mail-connection/self-rotation", {
      params: { path: { orgSlug } },
      body: { enabled },
    }),
  );
}

/** Sends a test email now. A failed send resolves with status "failed". */
export async function sendTestEmail(orgSlug: string, to: string) {
  return unwrap(
    "Sending the test email",
    await api.POST("/api/v1/orgs/{orgSlug}/mail-connection/test", {
      params: { path: { orgSlug } },
      body: { to },
    }),
  );
}

/** The Organization's notification emails, limit at a time, newest first, and how many there are. */
export const deliveriesQuery = (orgSlug: string, limit = defaultRows) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "notification-deliveries", limit],
    queryFn: async ({ pageParam }): Promise<NotificationDeliveryList> =>
      unwrap(
        "Loading email deliveries",
        await api.GET("/api/v1/orgs/{orgSlug}/notification-deliveries", {
          params: {
            path: { orgSlug },
            query: { limit, ...(pageParam ? { cursor: pageParam } : {}) },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

// --- The Platform operator console ------------------------------------------

export const allOrganizationsQuery = queryOptions({
  queryKey: ["platform", "organizations"],
  queryFn: async () =>
    unwrap("Loading Organizations", await api.GET("/api/v1/platform/organizations")).organizations,
});

export async function createOrganization(name: string, slug: string) {
  return unwrap(
    "Creating the Organization",
    await api.POST("/api/v1/platform/organizations", { body: { name, slug } }),
  );
}

export const operatorsQuery = queryOptions({
  queryKey: ["platform", "operators"],
  queryFn: async () =>
    unwrap("Loading Platform operators", await api.GET("/api/v1/platform/operators")).operators,
});

export async function grantPlatformOperator(upn: string) {
  return unwrap(
    "Granting the Platform operator role",
    await api.POST("/api/v1/platform/operators", { body: { upn } }),
  );
}

export async function revokePlatformOperator(accountId: string) {
  check(
    "Revoking the Platform operator role",
    await api.DELETE("/api/v1/platform/operators/{accountId}", {
      params: { path: { accountId } },
    }),
  );
}

/** The platform audit log, newest first, limit entries at a time. */
export const platformAuditQuery = (limit = defaultRows) =>
  infiniteQueryOptions({
    queryKey: ["platform", "audit", limit],
    queryFn: async ({ pageParam }): Promise<AuditPage> =>
      unwrap(
        "Loading the platform audit log",
        await api.GET("/api/v1/platform/audit", {
          params: { query: { limit, ...(pageParam ? { cursor: pageParam } : {}) } },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

// --- Bulk actions (bulk-actions.md §8.2) ---------------------------------

/**
 * A bulk action: its status and counts, which its progress line reads.
 * The line asks again every 2 seconds for its first minute, then every 10
 * (§9.1): the caller sets refetchInterval.
 */
export const bulkActionQuery = (orgSlug: string, bulkActionId: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "bulk-actions", "one", bulkActionId],
    queryFn: async (): Promise<BulkAction> =>
      unwrap(
        "Loading the bulk action",
        await api.GET("/api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}", {
          params: { path: { orgSlug, bulkActionId } },
        }),
      ),
  });

/**
 * The signed-in Account's own bulk actions, newest first, so a list can
 * show the progress line of one that runs, or the result of one that has
 * ended, after a reload (§9.1).
 */
export const myBulkActionsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "bulk-actions", "mine"],
    queryFn: async (): Promise<BulkAction[]> =>
      unwrap(
        "Loading your bulk actions",
        await api.GET("/api/v1/orgs/{orgSlug}/bulk-actions", {
          params: { path: { orgSlug } },
        }),
      ).bulkActions,
  });

/** A bulk action's rows, a page at a time, in the list's order: those in outcome, if it's set. */
export const bulkActionItemsQuery = (
  orgSlug: string,
  bulkActionId: string,
  outcome: BulkActionItemState | undefined,
  limit = defaultRows,
) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "bulk-actions", "items", bulkActionId, outcome ?? "all", limit],
    queryFn: async ({ pageParam }): Promise<BulkActionItemPage> =>
      unwrap(
        "Loading the bulk action's rows",
        await api.GET("/api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/items", {
          params: {
            path: { orgSlug, bulkActionId },
            query: {
              limit,
              ...(outcome ? { outcome } : {}),
              ...(pageParam ? { cursor: pageParam } : {}),
            },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

/** A page of a bulk action's rows in outcome, with reason, after cursor. */
export async function bulkActionItems(
  orgSlug: string,
  bulkActionId: string,
  filter: { outcome?: BulkActionItemState; reason?: string; cursor?: string; limit?: number },
) {
  return unwrap(
    "Loading the bulk action's rows",
    await api.GET("/api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/items", {
      params: {
        path: { orgSlug, bulkActionId },
        query: {
          limit: filter.limit ?? 100,
          ...(filter.outcome ? { outcome: filter.outcome } : {}),
          ...(filter.reason ? { reason: filter.reason } : {}),
          ...(filter.cursor ? { cursor: filter.cursor } : {}),
        },
      },
    }),
  );
}

/** Prepares a bulk action: the server works out and checks its rows. Nothing happens yet. */
export async function prepareBulkAction(
  orgSlug: string,
  action: BulkActionName,
  selection: BulkSelection,
) {
  return unwrap(
    "Preparing the bulk action",
    await api.POST("/api/v1/orgs/{orgSlug}/bulk-actions", {
      params: { path: { orgSlug } },
      body: { action, selection },
    }),
  );
}

/**
 * Starts a prepared bulk action, with the phrase the person typed, if it
 * asked for one, and what its dialog asked for: a Claim's or a Request's
 * Team, a Request's justification, an Approve's or a Deny's reason, or the
 * values an update to the defaults updates.
 */
export async function startBulkAction(
  orgSlug: string,
  bulkActionId: string,
  confirm?: string,
  teamId?: string,
  justification?: string,
  reason?: string,
  values?: RotationValueField[],
) {
  return unwrap(
    "Starting the bulk action",
    await api.POST("/api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start", {
      params: { path: { orgSlug, bulkActionId } },
      body: {
        ...(confirm === undefined ? {} : { confirm }),
        ...(teamId === undefined ? {} : { teamId }),
        ...(justification === undefined ? {} : { justification }),
        ...(reason === undefined ? {} : { reason }),
        ...(values === undefined ? {} : { values }),
      },
    }),
  );
}

/** Stops a running bulk action: rows not yet started aren't, and those done stay done. */
export async function stopBulkAction(orgSlug: string, bulkActionId: string) {
  return unwrap(
    "Stopping the bulk action",
    await api.POST("/api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/stop", {
      params: { path: { orgSlug, bulkActionId } },
    }),
  );
}
