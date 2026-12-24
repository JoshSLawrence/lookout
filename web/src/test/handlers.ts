import { HttpResponse, http } from "msw/http";
import { delay } from "msw";

import type { components, paths } from "../api/schema.gen";
import { closeMatchesAllowed, matches, tier, words } from "../search";

type Method = "get" | "post" | "put" | "patch" | "delete";

/** The JSON body an operation returns with a given status, from openapi.yaml. */
export type ResponseBody<
  Path extends keyof paths,
  M extends Method,
  Status extends number,
> = paths[Path][M] extends {
  responses: { [S in Status]: { content: { "application/json": infer Body } } };
}
  ? Body
  : never;

/** The JSON body an operation takes, from openapi.yaml. */
export type RequestBody<Path extends keyof paths, M extends Method> = paths[Path][M] extends {
  requestBody: { content: { "application/json": infer Body } };
}
  ? Body
  : never;

/** Matches an API path, with its {params}, on any origin. */
function apiPath(path: keyof paths): string {
  return `*${path.replace(/\{(\w+)\}/g, ":$1")}`;
}

/** Answers one operation with a JSON body. */
function json<Path extends keyof paths, M extends Method, Status extends number>(
  method: M,
  path: Path,
  status: Status,
  body: ResponseBody<Path, M, Status>,
  onRequest: (request: Request, params: Record<string, string>) => void = () => undefined,
) {
  return http[method](apiPath(path), ({ request, params }) => {
    onRequest(request, params as Record<string, string>);
    return HttpResponse.json(body as object, { status });
  });
}

/** Answers one operation with 204 and no body. */
function noContent(
  method: Method,
  path: keyof paths,
  onRequest: (request: Request, params: Record<string, string>) => void = () => undefined,
) {
  return http[method](apiPath(path), ({ request, params }) => {
    onRequest(request, params as Record<string, string>);
    return new HttpResponse(null, { status: 204 });
  });
}

type Me = ResponseBody<"/api/v1/me", "get", 200>;

type RequestItemFixture = ResponseBody<
  "/api/v1/orgs/{orgSlug}/requests",
  "get",
  200
>["requests"][number];
type ClaimRequestFixture = NonNullable<RequestItemFixture["claimRequest"]>;
type MembershipRequestFixture = NonNullable<RequestItemFixture["membershipRequest"]>;
type TransferRequestFixture = NonNullable<RequestItemFixture["transferRequest"]>;

/** What handlers.requests serves: every kind, pending and decided, and the closest to a search. */
interface RequestFixtures {
  claims?: ClaimRequestFixture[];
  claimsDecided?: ClaimRequestFixture[];
  memberships?: MembershipRequestFixture[];
  membershipsDecided?: MembershipRequestFixture[];
  /** Transfer requests, pending or decided. */
  transfers?: TransferRequestFixture[];
  close?: (q: string) => RequestItemFixture[];
}
type MyOrganization = Me["organizations"][number];

type RotationValues = ResponseBody<
  "/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults",
  "get",
  200
>["effective"];

type Binding = ResponseBody<
  "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
  "get",
  200
>;

type TeamDefaultLocks = ResponseBody<
  "/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults",
  "get",
  200
>["locked"];

type SelfRotation = ResponseBody<
  "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation",
  "put",
  200
>;

/** A connection's self-rotation: on, with its client secret matched. */
export function selfRotation(overrides: Partial<SelfRotation> = {}): SelfRotation {
  return {
    enabled: true,
    status: "scheduled",
    expiryStatus: "known",
    clientSecretKeyId: "5e5e5e5e-0000-4000-8000-000000000001",
    expiresAt: "2027-05-01T00:00:00Z",
    lastRotatedAt: null,
    lastAttemptAt: null,
    consecutiveFailures: 0,
    failingSince: null,
    problem: null,
    lastError: null,
    supersededClientSecrets: [],
    ...overrides,
  };
}

type Team = ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}", "get", 200>;

/**
 * count Teams, "Team 0001" onward, that the signed-in Account isn't on:
 * more than the API lists at once when count is over 500.
 */
/**
 * Where a Rotation binding's values come from when nothing below the
 * Organization sets any, under the built-in defaults.
 */
export function organizationSources(): RotationValues {
  const org = (days: number) => ({ days, source: "organization" as const, lockedBy: null });
  return {
    lifetimeDays: org(180),
    rotationThresholdDays: org(30),
    headsUpOffsetDays: org(40),
    deletionWarningOffsetDays: org(15),
    gracePeriodDays: org(0),
  };
}

type DifferingBinding = ResponseBody<
  "/api/v1/orgs/{orgSlug}/rotation-bindings",
  "get",
  200
>["bindings"][number];

/**
 * A Rotation binding's own values, the built-in defaults but for own, and what
 * a new binding of its Team starts with, those defaults but for defaults.
 */
export function bindingValues(
  own: Partial<Binding["schedule"]> = {},
  defaults: Partial<Binding["defaults"]> = {},
): Pick<Binding, "schedule" | "defaults" | "invalidReason"> {
  const now = (days: number) => ({ days, lockedBy: null });
  return {
    schedule: {
      lifetimeDays: 180,
      rotationThresholdDays: 30,
      headsUpOffsetDays: 40,
      deletionWarningOffsetDays: 15,
      gracePeriodDays: 0,
      ...own,
    },
    defaults: {
      lifetimeDays: now(180),
      rotationThresholdDays: now(30),
      headsUpOffsetDays: now(40),
      deletionWarningOffsetDays: now(15),
      gracePeriodDays: now(0),
      maxLifetimeDays: 730,
      ...defaults,
    },
    invalidReason: null,
  };
}

/** A Team's Locks when it Locks none of its values. */
export function noLocks(): TeamDefaultLocks {
  return {
    lifetimeDays: false,
    rotationThresholdDays: false,
    headsUpOffsetDays: false,
    deletionWarningOffsetDays: false,
    gracePeriodDays: false,
  };
}

export function manyTeams(count: number): Team[] {
  return Array.from({ length: count }, (_, i) => {
    const n = String(i + 1).padStart(4, "0");
    return {
      id: `7e7e7e7e-0000-4000-9000-00000000${n}`,
      name: `Team ${n}`,
      createdAt: "2026-11-01T00:00:00Z",
      memberCount: 1,
      owners: [{ id: "99999999-0000-4000-8000-000000000009", displayName: "Blake Member" }],
      myRole: null,
      canManage: false,
      myMembershipRequest: null,
    };
  });
}

export const contoso: MyOrganization = {
  id: "c0c0c0c0-0000-4000-8000-000000000001",
  slug: "contoso",
  name: "Contoso",
  role: "admin",
};

export const fabrikam: MyOrganization = {
  id: "c0c0c0c0-0000-4000-8000-000000000002",
  slug: "fabrikam",
  name: "Fabrikam",
  role: "member",
};

/** A signed-in Platform operator with no Organizations, as GET /api/v1/me returns it. */
export const testMe: Me = {
  account: {
    id: "0e1d2c3b-4a59-4687-9a1b-2c3d4e5f6a7b",
    entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
    entraObjectId: "bbbbbbbb-2222-4222-8222-222222222222",
    displayName: "Avery Operator",
    email: "avery@contoso.example",
    username: "avery@contoso.example",
    upn: "avery@contoso.example",
    lastSignInAt: "2026-11-15T12:00:00Z",
  },
  isPlatformOperator: true,
  organizations: [],
  defaultOrganizationSlug: null,
  csrfToken: "test-csrf-token",
  lookoutVersion: "1.2.3",
};

/** testMe as an Organization admin of Contoso and a member of Fabrikam. */
export const testMeWithOrgs: Me = {
  ...testMe,
  organizations: [contoso, fabrikam],
  defaultOrganizationSlug: "contoso",
};

type AppRegistrationSummary = ResponseBody<
  "/api/v1/orgs/{orgSlug}/app-registration-summary",
  "get",
  200
>;

/** An app registration summary with nothing in it, and with what's given instead. */
export function summary(
  counts: {
    [K in keyof AppRegistrationSummary]?: Partial<AppRegistrationSummary[K]>;
  } = {},
): AppRegistrationSummary {
  return {
    clientSecrets: {
      total: 0,
      expiredUnmanaged: 0,
      expiringUnmanaged: 0,
      active: 0,
      unmanagedActive: 0,
      exemptActive: 0,
      exemptWithoutWarnings: 0,
      orphaned: 0,
      superseded: 0,
      ...counts.clientSecrets,
    },
    appRegistrations: {
      total: 0,
      unmanaged: 0,
      partiallyManaged: 0,
      withUnmanagedActive: 0,
      exempt: 0,
      withExpiredUnmanaged: 0,
      withExpiringUnmanaged: 0,
      withOrphaned: 0,
      withBindingAttention: 0,
      withSuperseded: 0,
      withRotating: 0,
      ...counts.appRegistrations,
    },
    rotationBindings: {
      total: 0,
      broken: 0,
      failing: 0,
      paused: 0,
      rotating: 0,
      ...counts.rotationBindings,
    },
    entraTenants: { total: 0, ...counts.entraTenants },
    // Only an Organization admin's, when asked.
    ...(counts.connections && {
      connections: {
        total: 0,
        withProblems: 0,
        mailHasProblems: false,
        keyVaultWithProblems: 0,
        vaultsWithProblems: 0,
        ...counts.connections,
      },
    }),
  };
}

const unauthorized: ResponseBody<"/api/v1/me", "get", 401> = {
  code: "unauthorized",
  message: "You're not signed in, or your session has ended. Sign in and try again.",
};

type AuditPageBody = ResponseBody<"/api/v1/orgs/{orgSlug}/audit", "get", 200>;

/**
 * A page of audit entries, as a test gives it: with no objects unless it
 * says which the reader may open, as the API sends none it can't resolve.
 */
export type TestAuditPage = Omit<AuditPageBody, "objects"> &
  Partial<Pick<AuditPageBody, "objects">>;

/** The page a test gave, or an empty last one, with its objects. */
function auditPage(page: TestAuditPage | undefined): AuditPageBody {
  return { objects: [], ...(page ?? { entries: [], nextCursor: null }) };
}

/** MSW handlers whose responses are typed from the generated client. */
export const handlers = {
  getMeta: (
    body: ResponseBody<"/api/v1/meta", "get", 200> = {
      publicBaseUrl: "http://localhost:3000",
      projectLinks: true,
    },
  ) => json("get", "/api/v1/meta", 200, body),

  getMetaFails: (status = 503) =>
    http.get(apiPath("/api/v1/meta"), () => new HttpResponse(null, { status })),

  getMe: (body: Me = testMe) => json("get", "/api/v1/me", 200, body),

  getMeUnauthorized: () =>
    http.get(apiPath("/api/v1/me"), () => HttpResponse.json(unauthorized, { status: 401 })),

  /** Calls onRequest with each sign-out request, then answers 204. */
  signOut: (onRequest: (request: Request) => void = () => undefined) =>
    noContent("post", "/api/v1/auth/logout", onRequest),

  myInvitations: (body: ResponseBody<"/api/v1/me/invitations", "get", 200> = { invitations: [] }) =>
    json("get", "/api/v1/me/invitations", 200, body),

  myTeams: (
    body: ResponseBody<"/api/v1/me/teams", "get", 200> = { teams: [] },
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("get", "/api/v1/me/teams", 200, body, onRequest),

  acceptInvitation: (
    org: MyOrganization,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("post", "/api/v1/me/invitations/{invitationId}/accept", 200, org, onRequest),

  setDefaultOrganization: (onRequest?: (r: Request) => void) =>
    noContent("put", "/api/v1/me/default-organization", onRequest),

  getOrganization: (org: MyOrganization) => json("get", "/api/v1/orgs/{orgSlug}", 200, org),

  getOrganizationNotFound: () =>
    json("get", "/api/v1/orgs/{orgSlug}", 404, {
      code: "organization_not_found",
      message: "There's no Organization with this slug that you're a member of.",
    }),

  /**
   * The member directory, as the API pages it: limit at a time (25, 1 to
   * 100), from cursor, with total counting every match and nextCursor the
   * next page. Without q, in the order given; q matches by the one search's
   * rules (search.ts) on the name, email and username, best match on the
   * name first. When nothing matches a q of 4 characters or more, close(q),
   * if given, says which members are the closest, listed with closeMatches.
   * countOnly answers with the total alone.
   */
  members: (
    {
      members,
      close,
    }: {
      members: ResponseBody<"/api/v1/orgs/{orgSlug}/members", "get", 200>["members"];
      close?: (q: string) => ResponseBody<"/api/v1/orgs/{orgSlug}/members", "get", 200>["members"];
    },
    onRequest: (request: Request) => void = () => undefined,
  ) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/members"), ({ request }) => {
      onRequest(request);
      const search = new URL(request.url).searchParams;
      const q = search.get("q") ?? "";
      const limit = Number(search.get("limit") ?? 25);
      if (!Number.isInteger(limit) || limit < 1 || limit > 100) {
        return HttpResponse.json(
          {
            code: "bad_request",
            message: "invalid member filter: limit must be between 1 and 100.",
          },
          { status: 400 },
        );
      }
      const searched = words(q).length > 0;
      const found = members
        .map((m, i) => ({ m, i }))
        .filter(
          ({ m }) =>
            !searched || matches([m.account.displayName, m.account.email, m.account.username], q),
        )
        .map((r) => ({ ...r, tier: searched ? tier(r.m.account.displayName, q) : 0 }))
        .sort((a, b) => a.tier - b.tier || a.i - b.i)
        .map(({ m }) => m);
      const countOnly = search.get("countOnly") === "true";
      if (found.length === 0 && !countOnly && closeMatchesAllowed(q) && close) {
        const near = close(q).slice(0, 20);
        return HttpResponse.json({
          members: near,
          total: 0,
          nextCursor: null,
          closeMatches: near.length > 0,
        });
      }
      if (countOnly) {
        return HttpResponse.json({
          members: [],
          total: found.length,
          nextCursor: null,
          closeMatches: false,
        });
      }
      const from = Number(/^at(\d+)$/.exec(search.get("cursor") ?? "")?.[1] ?? 0);
      const page = found.slice(from, from + limit);
      return HttpResponse.json({
        members: page,
        total: found.length,
        nextCursor: from + limit < found.length ? `at${String(from + limit)}` : null,
        closeMatches: false,
      });
    }),

  /**
   * Answers member searches, with no close matches unless it's given some.
   * Put it before member, whose path also matches.
   */
  searchMembers: (
    body: Omit<ResponseBody<"/api/v1/orgs/{orgSlug}/member-search", "get", 200>, "closeMatches"> &
      Partial<ResponseBody<"/api/v1/orgs/{orgSlug}/member-search", "get", 200>>,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "get",
      "/api/v1/orgs/{orgSlug}/member-search",
      200,
      { closeMatches: [], ...body },
      onRequest,
    ),

  /** Refuses member searches with 429, as once an Account has searched too often. */
  searchMembersRateLimited: (retryAfter: number) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/member-search"), () =>
      HttpResponse.json(
        {
          code: "member_search_rate_limited",
          message: "You've searched members too often in a short time.",
        } satisfies ResponseBody<"/api/v1/orgs/{orgSlug}/member-search", "get", 429>,
        { status: 429, headers: { "Retry-After": String(retryAfter) } },
      ),
    ),

  setMemberRoleConflict: (message: string) =>
    json("put", "/api/v1/orgs/{orgSlug}/members/{accountId}/role", 409, {
      code: "last_organization_admin",
      message,
    }),

  member: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/members/{accountId}", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/members/{accountId}", 200, body),

  memberError: (status: number, code: string, message: string) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/members/{accountId}"), () =>
      HttpResponse.json({ code, message }, { status }),
    ),

  removeMember: (onRequest?: (r: Request, p: Record<string, string>) => void) =>
    noContent("delete", "/api/v1/orgs/{orgSlug}/members/{accountId}", onRequest),

  previewOwnershipTransfer: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer", "get", 200>,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "get",
      "/api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer",
      200,
      body,
      onRequest,
    ),

  transferOwnership: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer",
      "post",
      200
    >,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer",
      200,
      body,
      onRequest,
    ),

  /**
   * The Organization's Teams, as the API pages them: limit at a time (25,
   * 1 to 100), from cursor, with total counting every match and nextCursor
   * the next page. q matches by the one search's rules (search.ts), best
   * match first; match is ignored. When nothing matches a q of 4
   * characters or more, close(q), if given, says which Teams are the
   * closest, listed with closeMatches. countOnly answers with the total
   * alone.
   */
  teams: (
    {
      teams,
      close,
    }: {
      teams: ResponseBody<"/api/v1/orgs/{orgSlug}/teams", "get", 200>["teams"];
      close?: (q: string) => ResponseBody<"/api/v1/orgs/{orgSlug}/teams", "get", 200>["teams"];
    },
    onRequest: (request: Request) => void = () => undefined,
  ) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/teams"), ({ request }) => {
      onRequest(request);
      const search = new URL(request.url).searchParams;
      const q = search.get("q") ?? "";
      const mine = search.get("mine") === "true";
      const limit = Number(search.get("limit") ?? 25);
      if (!Number.isInteger(limit) || limit < 1 || limit > 100) {
        return HttpResponse.json(
          { code: "bad_request", message: "invalid Team filter: limit must be between 1 and 100." },
          { status: 400 },
        );
      }
      const searched = words(q).length > 0;
      const rank = (name: string) => (!searched ? 0 : matches([name], q) ? tier(name, q) : -1);
      const mineOnly = teams.filter((t) => !mine || t.myRole !== null);
      const found = mineOnly
        .map((t, i) => ({ t, i, tier: rank(t.name) }))
        .filter((r) => r.tier >= 0)
        .sort((a, b) => a.tier - b.tier || a.i - b.i)
        .map(({ t }) => t);
      const countOnly = search.get("countOnly") === "true";
      if (found.length === 0 && !countOnly && closeMatchesAllowed(q) && close) {
        const ids = new Set(mineOnly.map((t) => t.id));
        const near = close(q)
          .filter((t) => ids.has(t.id))
          .slice(0, 20);
        return HttpResponse.json({
          teams: near,
          total: 0,
          nextCursor: null,
          closeMatches: near.length > 0,
        });
      }
      if (countOnly) {
        return HttpResponse.json({
          teams: [],
          total: found.length,
          nextCursor: null,
          closeMatches: false,
        });
      }
      const from = Number(/^at(\d+)$/.exec(search.get("cursor") ?? "")?.[1] ?? 0);
      const page = found.slice(from, from + limit);
      return HttpResponse.json({
        teams: page,
        total: found.length,
        nextCursor: from + limit < found.length ? `at${String(from + limit)}` : null,
        closeMatches: false,
      });
    }),

  /** Looks up each of these Teams by ID, as GET .../teams/{teamId} does; any other is not found. */
  teamsById: (
    teams: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}", "get", 200>[],
    onRequest: (teamId: string) => void = () => undefined,
  ) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/teams/{teamId}"), ({ params }) => {
      const teamId = String(params.teamId);
      onRequest(teamId);
      const team = teams.find((t) => t.id === teamId);
      return team
        ? HttpResponse.json(team)
        : HttpResponse.json(
            {
              code: "not_found",
              message: "This Organization has no Team with this ID. Reload the list of Teams.",
            },
            { status: 404 },
          );
    }),

  createTeam: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/teams", "post", 201>,
    onRequest?: (r: Request) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/teams", 201, body, onRequest),

  team: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/teams/{teamId}", 200, body),

  /**
   * A Team's members, as the API pages them: limit at a time (25, 1 to
   * 100), from cursor, with total counting every match and nextCursor the
   * next page. Without q, in the order given, which the tests give Team
   * owners first, as the API lists them; q matches by the one search's
   * rules (search.ts) on the name, email and username, best match on the
   * name first. When nothing matches a q of 4 characters or more, close(q),
   * if given, says which members are the closest, listed with
   * closeMatches. countOnly answers with the total alone.
   */
  teamMembers: (
    {
      members,
      close,
    }: {
      members: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/members", "get", 200>["members"];
      close?: (
        q: string,
      ) => ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/members", "get", 200>["members"];
    },
    onRequest: (request: Request) => void = () => undefined,
  ) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/teams/{teamId}/members"), ({ request }) => {
      onRequest(request);
      const search = new URL(request.url).searchParams;
      const q = search.get("q") ?? "";
      const limit = Number(search.get("limit") ?? 25);
      if (!Number.isInteger(limit) || limit < 1 || limit > 100) {
        return HttpResponse.json(
          {
            code: "bad_request",
            message: "invalid Team member filter: limit must be between 1 and 100.",
          },
          { status: 400 },
        );
      }
      const searched = words(q).length > 0;
      const found = members
        .map((m, i) => ({ m, i }))
        .filter(
          ({ m }) =>
            !searched || matches([m.account.displayName, m.account.email, m.account.username], q),
        )
        .map((r) => ({ ...r, tier: searched ? tier(r.m.account.displayName, q) : 0 }))
        .sort((a, b) => a.tier - b.tier || a.i - b.i)
        .map(({ m }) => m);
      const countOnly = search.get("countOnly") === "true";
      if (found.length === 0 && !countOnly && closeMatchesAllowed(q) && close) {
        const near = close(q).slice(0, 20);
        return HttpResponse.json({
          members: near,
          total: 0,
          nextCursor: null,
          closeMatches: near.length > 0,
        });
      }
      if (countOnly) {
        return HttpResponse.json({
          members: [],
          total: found.length,
          nextCursor: null,
          closeMatches: false,
        });
      }
      const from = Number(/^at(\d+)$/.exec(search.get("cursor") ?? "")?.[1] ?? 0);
      const page = found.slice(from, from + limit);
      return HttpResponse.json({
        members: page,
        total: found.length,
        nextCursor: from + limit < found.length ? `at${String(from + limit)}` : null,
        closeMatches: false,
      });
    }),

  setTeamMemberRole: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}/role",
      "put",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "put",
      "/api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}/role",
      200,
      body,
      onRequest,
    ),

  addTeamMember: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/members", "post", 201>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/teams/{teamId}/members", 201, body, onRequest),

  removeTeamMember: (onRequest?: (r: Request, p: Record<string, string>) => void) =>
    noContent("delete", "/api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}", onRequest),

  deleteTeam: (onRequest?: (r: Request, p: Record<string, string>) => void) =>
    noContent("post", "/api/v1/orgs/{orgSlug}/teams/{teamId}/delete", onRequest),

  /**
   * The Invitations, as the API pages and searches them: newest first as
   * given, limit at a time by the cursor at<n>, searched by email address
   * by the one search's rules, best tier first; counted, with those pending;
   * and close's when nothing matches.
   */
  invitations: (
    {
      invitations,
      close,
    }: {
      invitations: ResponseBody<"/api/v1/orgs/{orgSlug}/invitations", "get", 200>["invitations"];
      close?: (
        q: string,
      ) => ResponseBody<"/api/v1/orgs/{orgSlug}/invitations", "get", 200>["invitations"];
    },
    onRequest: (request: Request) => void = () => undefined,
  ) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/invitations"), ({ request }) => {
      onRequest(request);
      const search = new URL(request.url).searchParams;
      const q = search.get("q") ?? "";
      const limit = Number(search.get("limit") ?? 25);
      if (!Number.isInteger(limit) || limit < 1 || limit > 100) {
        return HttpResponse.json(
          {
            code: "bad_request",
            message: "invalid Invitation filter: limit must be between 1 and 100.",
          },
          { status: 400 },
        );
      }
      const pending = invitations.filter((i) => i.status === "pending").length;
      const searched = words(q).length > 0;
      const found = invitations
        .map((inv, i) => ({ inv, i }))
        .filter(({ inv }) => !searched || matches([inv.email], q))
        .map((r) => ({ ...r, tier: searched ? tier(r.inv.email, q) : 0 }))
        .sort((a, b) => a.tier - b.tier || a.i - b.i)
        .map(({ inv }) => inv);
      const countOnly = search.get("countOnly") === "true";
      if (found.length === 0 && !countOnly && closeMatchesAllowed(q) && close) {
        const near = close(q).slice(0, 20);
        return HttpResponse.json({
          invitations: near,
          total: 0,
          pending,
          nextCursor: null,
          closeMatches: near.length > 0,
        });
      }
      if (countOnly) {
        return HttpResponse.json({
          invitations: [],
          total: found.length,
          pending,
          nextCursor: null,
          closeMatches: false,
        });
      }
      const from = Number(/^at(\d+)$/.exec(search.get("cursor") ?? "")?.[1] ?? 0);
      return HttpResponse.json({
        invitations: found.slice(from, from + limit),
        total: found.length,
        pending,
        nextCursor: from + limit < found.length ? `at${String(from + limit)}` : null,
        closeMatches: false,
      });
    }),

  createInvitation: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/invitations", "post", 201>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/invitations", 201, body, onRequest),

  resendInvitation: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/invitations/{invitationId}/resend", "post", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json("post", "/api/v1/orgs/{orgSlug}/invitations/{invitationId}/resend", 200, body, onRequest),

  setInvitationRole: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/invitations/{invitationId}/role", "put", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("put", "/api/v1/orgs/{orgSlug}/invitations/{invitationId}/role", 200, body, onRequest),

  revokeInvitation: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke", "post", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json("post", "/api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke", 200, body, onRequest),

  entraTenants: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/entra-tenants", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/entra-tenants", 200, body),

  /** The Rotation bindings that differ from the current defaults, all on one page. */
  differingBindings: (
    bindings: DifferingBinding[],
    onRequest: (search: URLSearchParams) => void = () => undefined,
  ) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/rotation-bindings"), ({ request }) => {
      onRequest(new URL(request.url).searchParams);
      return HttpResponse.json({ bindings, total: bindings.length, closeMatches: false });
    }),

  /** How many differ, of how many: the Organization's, or teamId's. */
  differingBindingCounts: (differing: number, total: number, teamId?: string) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/rotation-bindings/counts"), ({ request }) =>
      new URL(request.url).searchParams.get("teamId") === (teamId ?? null)
        ? HttpResponse.json({ differing, total })
        : undefined,
    ),

  /** The signed-in Account's own bulk actions, which an app registration list shows the lines of. */
  myBulkActions: (
    bulkActions: ResponseBody<"/api/v1/orgs/{orgSlug}/bulk-actions", "get", 200>["bulkActions"],
  ) => json("get", "/api/v1/orgs/{orgSlug}/bulk-actions", 200, { bulkActions }),

  /** Answers the list of Entra tenants with body, but only after ms. */
  entraTenantsAfter: (
    ms: number,
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/entra-tenants", "get", 200>,
  ) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/entra-tenants"), async () => {
      await delay(ms);
      return HttpResponse.json(body, { status: 200 });
    }),

  entraTenantsFails: () =>
    json("get", "/api/v1/orgs/{orgSlug}/entra-tenants", 404, {
      code: "not_found",
      message: "Loading the Entra tenants failed.",
    }),

  entraTenant: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", "get", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", 200, body, onRequest),

  entraTenantError: (status: number, code: string, message: string) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}"), () =>
      HttpResponse.json({ code, message }, { status }),
    ),

  updateEntraTenant: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", "patch", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("patch", "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", 200, body, onRequest),

  registerEntraTenant: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/entra-tenants", "post", 201>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/entra-tenants", 201, body, onRequest),

  testEntraConnection: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/test", "post", 200>,
  ) => json("post", "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/test", 200, body),

  setEntraSelfRotation: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation", "put", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "put",
      "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation",
      200,
      body,
      onRequest,
    ),

  setKeyVaultConnectionSelfRotation: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/self-rotation",
      "put",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "put",
      "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/self-rotation",
      200,
      body,
      onRequest,
    ),

  setMailSelfRotation: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/mail-connection/self-rotation", "put", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("put", "/api/v1/orgs/{orgSlug}/mail-connection/self-rotation", 200, body, onRequest),

  removeEntraTenant: (onRequest?: (r: Request, p: Record<string, string>) => void) =>
    noContent("delete", "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", onRequest),

  removeEntraTenantFails: (code: string, message: string) =>
    json("delete", "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", 409, { code, message }),

  registeredVaults: (
    vaults: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vaults", "get", 200>["vaults"],
    onRequest?: () => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/key-vaults", 200, { vaults }, onRequest),

  /** Answers 403, which isn't retried. */
  registeredVaultsFails: (message: string) =>
    json("get", "/api/v1/orgs/{orgSlug}/key-vaults", 403, { code: "forbidden", message }),

  teamKeyVaults: (
    vaults: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/key-vaults", "get", 200>["vaults"],
    unregisteredVaultsAllowed = true,
    defaults: Partial<
      Pick<
        ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/key-vaults", "get", 200>,
        "defaultVault" | "vaultLocked"
      >
    > = {},
  ) =>
    json("get", "/api/v1/orgs/{orgSlug}/teams/{teamId}/key-vaults", 200, {
      vaults,
      unregisteredVaultsAllowed,
      defaultVault: null,
      vaultLocked: false,
      ...defaults,
    }),

  keyVaultSettings: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vault-settings", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/key-vault-settings", 200, body),

  updateKeyVaultSettings: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vault-settings", "patch", 200>,
    onRequest?: (r: Request) => void,
  ) => json("patch", "/api/v1/orgs/{orgSlug}/key-vault-settings", 200, body, onRequest),

  updateKeyVaultSettingsFails: (
    status: 404 | 409,
    code: string,
    message: string,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "patch",
      "/api/v1/orgs/{orgSlug}/key-vault-settings",
      status,
      { code, message },
      onRequest,
    ),

  /** The unregistered vaults in use, one page: by default with no next page. */
  unregisteredVaults: (
    body: Omit<
      ResponseBody<"/api/v1/orgs/{orgSlug}/unregistered-vaults", "get", 200>,
      "nextCursor"
    > &
      Partial<ResponseBody<"/api/v1/orgs/{orgSlug}/unregistered-vaults", "get", 200>>,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "get",
      "/api/v1/orgs/{orgSlug}/unregistered-vaults",
      200,
      { nextCursor: null, ...body },
      onRequest,
    ),

  /**
   * A Team's defaults: by default a Team that sets nothing, under the
   * built-in Organization defaults.
   */
  teamRotationDefaults: (
    body: Partial<
      ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults", "get", 200>
    > = {},
  ) =>
    json("get", "/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults", 200, {
      teamId: "d1d1d1d1-0000-4000-8000-000000000001",
      own: {},
      locked: noLocks(),
      vault: null,
      vaultLocked: false,
      effective: organizationSources(),
      version: 0,
      updatedAt: null,
      updatedBy: null,
      canManage: true,
      ...body,
    }),

  /** Answers each PUT with what it was sent, as the Team's own values. */
  setTeamRotationDefaults: (
    respond: (body: {
      own: Record<string, number | null | undefined>;
      locked?: TeamDefaultLocks;
      version: number;
    }) => ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults", "put", 200>,
    onRequest: (body: unknown) => void = () => undefined,
  ) =>
    http.put(
      apiPath("/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults"),
      async ({ request }) => {
        const body = (await request.clone().json()) as {
          own: Record<string, number | null | undefined>;
          locked?: TeamDefaultLocks;
          version: number;
        };
        onRequest(body);
        return HttpResponse.json(respond(body));
      },
    ),

  /** Refuses each PUT of a Team's defaults with body, such as a 422's violations. */
  setTeamRotationDefaultsFails: (status: 403 | 409 | 422, body: Record<string, unknown>) =>
    http.put(apiPath("/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults"), () =>
      HttpResponse.json(body, { status }),
    ),

  /** Answers 403, which isn't retried. */
  teamKeyVaultsFails: (message: string) =>
    json("get", "/api/v1/orgs/{orgSlug}/teams/{teamId}/key-vaults", 403, {
      code: "team_member_required",
      message,
    }),

  keyVaultConnections: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vault-connections", "get", 200>,
  ) => json("get", "/api/v1/orgs/{orgSlug}/key-vault-connections", 200, body),

  keyVaultConnection: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", "get", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "get",
      "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}",
      200,
      body,
      onRequest,
    ),

  keyVaultConnectionNotFound: () =>
    json("get", "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", 404, {
      code: "not_found",
      message: "There's no such Key Vault connection in this Organization.",
    }),

  createKeyVaultConnection: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vault-connections", "post", 201>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/key-vault-connections", 201, body, onRequest),

  createKeyVaultConnectionFails: (status: 400 | 409, code: string, message: string) =>
    json("post", "/api/v1/orgs/{orgSlug}/key-vault-connections", status, { code, message }),

  updateKeyVaultConnection: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", "patch", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "patch",
      "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}",
      200,
      body,
      onRequest,
    ),

  updateKeyVaultConnectionFails: (
    status: 400 | 409,
    code: string,
    message: string,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "patch",
      "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}",
      status,
      { code, message },
      onRequest,
    ),

  removeKeyVaultConnection: (onRequest?: (r: Request, p: Record<string, string>) => void) =>
    noContent("delete", "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", onRequest),

  removeKeyVaultConnectionFails: (code: string, message: string) =>
    json("delete", "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", 409, {
      code,
      message,
    }),

  testKeyVaultConnection: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test",
      "post",
      200
    >,
  ) => json("post", "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test", 200, body),

  /** Answers 403 or 429, which aren't retried. */
  testKeyVaultConnectionFails: (status: 403 | 429, code: string, message: string) =>
    json("post", "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test", status, {
      code,
      message,
    }),

  /** Answers 403, which isn't retried. */
  keyVaultConnectionFails: (message: string) =>
    json("get", "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", 403, {
      code: "forbidden",
      message,
    }),

  registerKeyVault: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vaults", "post", 201>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/key-vaults", 201, body, onRequest),

  registerKeyVaultFails: (code: string, message: string) =>
    json("post", "/api/v1/orgs/{orgSlug}/key-vaults", 502, { code, message }),

  registeredVault: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", "get", 200>,
    onRequest?: () => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", 200, body, onRequest),

  /**
   * A Registered vault's Rotation bindings, one page: by default every one
   * given, counted, with no next page.
   */
  registeredVaultBindings: (
    body: Pick<
      ResponseBody<"/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/bindings", "get", 200>,
      "bindings"
    > &
      Partial<ResponseBody<"/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/bindings", "get", 200>>,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "get",
      "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/bindings",
      200,
      { total: body.bindings.length, nextCursor: null, ...body },
      onRequest,
    ),

  registeredVaultError: (status: number, code: string, message: string) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}"), () =>
      HttpResponse.json({ code, message }, { status }),
    ),

  registeredVaultNotFound: () =>
    json("get", "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", 404, {
      code: "not_found",
      message: "This Organization has no Registered vault with this ID.",
    }),

  updateRegisteredVault: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", "patch", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("patch", "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", 200, body, onRequest),

  updateRegisteredVaultFails: (
    status: 409 | 502,
    code: string,
    message: string,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "patch",
      "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}",
      status,
      { code, message },
      onRequest,
    ),

  removeRegisteredVault: (onRequest?: (r: Request, p: Record<string, string>) => void) =>
    noContent("delete", "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", onRequest),

  removeRegisteredVaultFails: (code: string, message: string) =>
    json("delete", "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", 409, { code, message }),

  testRegisteredVault: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/test", "post", 200>,
  ) => json("post", "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/test", 200, body),

  mailConnection: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/mail-connection", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/mail-connection", 200, body),

  mailConnectionNotConfigured: () =>
    json("get", "/api/v1/orgs/{orgSlug}/mail-connection", 404, {
      code: "mail_connection_not_configured",
      message: "This Organization has no Mail connection yet.",
    }),

  setMailConnection: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/mail-connection", "put", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("put", "/api/v1/orgs/{orgSlug}/mail-connection", 200, body, onRequest),

  sendTestEmail: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/mail-connection/test", "post", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/mail-connection/test", 200, body, onRequest),

  /** The delivery log, as the API pages it: newest first as given, limit at a time by the cursor at<n>. */
  deliveries: (
    {
      deliveries,
    }: Pick<
      ResponseBody<"/api/v1/orgs/{orgSlug}/notification-deliveries", "get", 200>,
      "deliveries"
    >,
    onRequest: (request: Request) => void = () => undefined,
  ) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/notification-deliveries"), ({ request }) => {
      onRequest(request);
      const search = new URL(request.url).searchParams;
      const limit = Number(search.get("limit") ?? 25);
      const from = Number(/^at(\d+)$/.exec(search.get("cursor") ?? "")?.[1] ?? 0);
      return HttpResponse.json({
        deliveries: deliveries.slice(from, from + limit),
        total: deliveries.length,
        nextCursor: from + limit < deliveries.length ? `at${String(from + limit)}` : null,
      });
    }),

  mySubscriptions: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/subscriptions", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/subscriptions", 200, body),

  createMySubscription: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/subscriptions", "post", 201>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/subscriptions", 201, body, onRequest),

  subscriptionPreview: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/subscription-preview", "post", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/subscription-preview", 200, body, onRequest),

  allOrganizations: (
    body: ResponseBody<"/api/v1/platform/organizations", "get", 200> = { organizations: [] },
  ) => json("get", "/api/v1/platform/organizations", 200, body),

  createOrganization: (
    body: ResponseBody<"/api/v1/platform/organizations", "post", 201>,
    onRequest?: (r: Request) => void,
  ) => json("post", "/api/v1/platform/organizations", 201, body, onRequest),

  operators: (body: ResponseBody<"/api/v1/platform/operators", "get", 200>) =>
    json("get", "/api/v1/platform/operators", 200, body),

  orgDefaults: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/defaults", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/defaults", 200, body),

  /** The values Teams set of their own: by default, none. */
  teamDefaultOverrides: (
    teamDefaults: ResponseBody<
      "/api/v1/orgs/{orgSlug}/defaults/overrides",
      "get",
      200
    >["teamDefaults"] = [],
  ) => json("get", "/api/v1/orgs/{orgSlug}/defaults/overrides", 200, { teamDefaults }),

  /** Answers each PUT with the defaults it was sent. */
  setOrgDefaults: (onRequest: (body: unknown, request: Request) => void = () => undefined) =>
    http.put(apiPath("/api/v1/orgs/{orgSlug}/defaults"), async ({ request }) => {
      const body: unknown = await request.clone().json();
      onRequest(body, request);
      return HttpResponse.json(body as object, { status: 200 });
    }),

  setOrgDefaultsInvalid: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/defaults", "put", 422>) =>
    json("put", "/api/v1/orgs/{orgSlug}/defaults", 422, body),

  orgTimeZone: (timeZone: string) =>
    json("get", "/api/v1/orgs/{orgSlug}/time-zone", 200, { timeZone }),

  /** Answers each PUT with the time zone it was sent. */
  setOrgTimeZone: (onRequest: (body: unknown) => void = () => undefined) =>
    http.put(apiPath("/api/v1/orgs/{orgSlug}/time-zone"), async ({ request }) => {
      const body: unknown = await request.clone().json();
      onRequest(body);
      return HttpResponse.json(body as object, { status: 200 });
    }),

  orphanHandling: (handling: "delete" | "report_only") =>
    json("get", "/api/v1/orgs/{orgSlug}/orphan-handling", 200, { handling }),

  /** Answers each PUT with the Orphan handling it was sent. */
  setOrphanHandling: (onRequest: (body: unknown) => void = () => undefined) =>
    http.put(apiPath("/api/v1/orgs/{orgSlug}/orphan-handling"), async ({ request }) => {
      const body: unknown = await request.clone().json();
      onRequest(body);
      return HttpResponse.json(body as object, { status: 200 });
    }),

  teamDigest: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/digest", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/teams/{teamId}/digest", 200, body),

  setTeamDigest: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/digest", "put", 200>,
    onRequest?: (r: Request) => void,
  ) => json("put", "/api/v1/orgs/{orgSlug}/teams/{teamId}/digest", 200, body, onRequest),

  myTeamEmail: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/team-email", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/team-email", 200, body),

  teamEmail: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/email", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/teams/{teamId}/email", 200, body),

  addTeamExtraAddress: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses", "post", 201>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses", 201, body, onRequest),

  setTeamExtraAddress: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}",
      "patch",
      200
    >,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) =>
    json(
      "patch",
      "/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}",
      200,
      body,
      onRequest,
    ),

  removeTeamExtraAddress: (onRequest?: (r: Request, params: Record<string, string>) => void) =>
    noContent(
      "delete",
      "/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}",
      onRequest,
    ),

  organizationDigest: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-digest", "get", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/organization-digest", 200, body, onRequest),

  setOrganizationDigest: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-digest", "put", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("put", "/api/v1/orgs/{orgSlug}/organization-digest", 200, body, onRequest),

  sendTeamDigest: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send", "post", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send", 200, body, onRequest),

  sendOrganizationDigest: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-digest/send", "post", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("post", "/api/v1/orgs/{orgSlug}/organization-digest/send", 200, body, onRequest),

  organizationDigestExtra: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-digest/extra", "get", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/organization-digest/extra", 200, body, onRequest),

  extraAddressSettings: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/extra-address-settings", "get", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/extra-address-settings", 200, body, onRequest),

  /**
   * Answers PUT extra-address-settings with what it was sent, blocking
   * wouldBlock extra addresses, and passes each body to onBody.
   */
  setExtraAddressSettings: (
    wouldBlock: number,
    onBody?: (body: RequestBody<"/api/v1/orgs/{orgSlug}/extra-address-settings", "put">) => void,
  ) =>
    http.put(apiPath("/api/v1/orgs/{orgSlug}/extra-address-settings"), async ({ request }) => {
      const body = (await request.json()) as RequestBody<
        "/api/v1/orgs/{orgSlug}/extra-address-settings",
        "put"
      >;
      onBody?.(body);
      return HttpResponse.json({
        anyDomain: body.anyDomain,
        domains: body.domains,
        notificationContact: body.notificationContact || null,
        wouldBlock,
        version: body.dryRun ? body.version : body.version + 1,
      });
    }),

  /** Answers PUT extra-address-settings 409 settings_changed, passing each body to onBody. */
  setExtraAddressSettingsChanged: (
    onBody?: (body: RequestBody<"/api/v1/orgs/{orgSlug}/extra-address-settings", "put">) => void,
  ) =>
    http.put(apiPath("/api/v1/orgs/{orgSlug}/extra-address-settings"), async ({ request }) => {
      onBody?.(
        (await request.json()) as RequestBody<
          "/api/v1/orgs/{orgSlug}/extra-address-settings",
          "put"
        >,
      );
      return HttpResponse.json(
        {
          code: "settings_changed",
          message:
            "Another Organization admin changed these settings. Reload to see their changes, then try again.",
        },
        { status: 409 },
      );
    }),

  setOrganizationDigestExtraSchedule: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-digest/extra/schedule", "put", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) =>
    json("put", "/api/v1/orgs/{orgSlug}/organization-digest/extra/schedule", 200, body, onRequest),

  addOrganizationDigestExtraAddress: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses", "post", 201>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses",
      201,
      body,
      onRequest,
    ),

  setOrganizationDigestExtraAddress: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}",
      "patch",
      200
    >,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) =>
    json(
      "patch",
      "/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}",
      200,
      body,
      onRequest,
    ),

  removeOrganizationDigestExtraAddress: (
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) =>
    noContent(
      "delete",
      "/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}",
      onRequest,
    ),

  organizationAdminEmail: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-admin-email", "get", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/organization-admin-email", 200, body, onRequest),

  organizationAdminEmailChoices: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-admin-email/choices", "get", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/organization-admin-email/choices", 200, body, onRequest),

  myOrganizationAdminEmail: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-admin-email/me", "get", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/organization-admin-email/me", 200, body, onRequest),

  setMyOrganizationAdminEmail: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-admin-email/me", "put", 200>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) => json("put", "/api/v1/orgs/{orgSlug}/organization-admin-email/me", 200, body, onRequest),

  addOrganizationAdminExtraAddress: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/organization-admin-email/addresses", "post", 201>,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) =>
    json("post", "/api/v1/orgs/{orgSlug}/organization-admin-email/addresses", 201, body, onRequest),

  removeOrganizationAdminExtraAddress: (
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) =>
    noContent(
      "delete",
      "/api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}",
      onRequest,
    ),

  appRegistrations: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/app-registrations", "get", 200>,
    onRequest?: (r: Request) => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/app-registrations", 200, body, onRequest),

  appRegistrationSummary: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/app-registration-summary", "get", 200>,
    onRequest?: (r: Request) => void,
  ) => json("get", "/api/v1/orgs/{orgSlug}/app-registration-summary", 200, body, onRequest),

  /**
   * Counts nothing, for the Organization or any Team, as for an Organization
   * with no app registrations. It counts the connections only when asked for
   * the Organization's, as the API does for an Organization admin's
   * Overview: it ignores includeConnections with a teamId.
   */
  emptySummary: () =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/app-registration-summary"), ({ request }) => {
      const q = new URL(request.url).searchParams;
      const asked = q.get("includeConnections") === "true" && !q.has("teamId");
      return HttpResponse.json(summary(asked ? { connections: {} } : {}));
    }),

  appRegistration: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}", "get", 200>,
    onRequest?: () => void,
  ) =>
    json(
      "get",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}",
      200,
      body,
      onRequest,
    ),

  appRegistrationError: (status: number, code: string, message: string) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}"), () =>
      HttpResponse.json({ code, message }, { status }),
    ),

  rotationBinding: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
      "get",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "get",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
      200,
      body,
      onRequest,
    ),

  /** Never answers. */
  rotationBindingPending: () =>
    http.get(
      apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}"),
      () => new Promise<never>(() => undefined),
    ),

  setBindingNote: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/note",
      "put",
      200
    >,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "put",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/note",
      200,
      body,
      onRequest,
    ),

  rotationBindingError: (status: number, code: string, message: string) =>
    http.get(
      apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}"),
      () => HttpResponse.json({ code, message }, { status }),
    ),

  /** Deletes the binding, answering with what it left. */
  deleteRotationBinding: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
      "delete",
      200
    > = { leftInEntra: 0, exempt: false },
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "delete",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
      200,
      body,
      onRequest,
    ),

  deleteRotationBindingError: (status: number, code: string, message: string) =>
    http.delete(
      apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}"),
      () => HttpResponse.json({ code, message }, { status }),
    ),

  refreshAppRegistrationLimited: (message: string) =>
    http.post(apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/refresh"), () =>
      HttpResponse.json(
        { code: "rate_limited", message },
        { status: 429, headers: { "Retry-After": "7" } },
      ),
    ),

  claimAppRegistration: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim",
      "post",
      200
    >,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim",
      200,
      body,
      onRequest,
    ),

  claimNotEntraOwner: (message: string) =>
    json("post", "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim", 403, {
      code: "not_entra_owner",
      message,
    }),

  createClaimRequest: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim-requests",
      "post",
      201
    >,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim-requests",
      201,
      body,
      onRequest,
    ),

  setAppRegistrationExemption: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption",
      "put",
      200
    >,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "put",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption",
      200,
      body,
      onRequest,
    ),

  removeAppRegistrationExemption: (onRequest?: (r: Request) => void) =>
    noContent(
      "delete",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption",
      onRequest,
    ),

  setClientSecretExemption: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption",
      "put",
      200
    >,
    onRequest?: (r: Request, params: Record<string, string>) => void,
  ) =>
    json(
      "put",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption",
      200,
      body,
      onRequest,
    ),

  removeClientSecretExemption: (onRequest?: (r: Request, params: Record<string, string>) => void) =>
    noContent(
      "delete",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption",
      onRequest,
    ),

  releaseAppRegistration: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/release",
      "post",
      200
    >,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/release",
      200,
      body,
      onRequest,
    ),

  approveClaimRequest: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/approve",
      "post",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/approve",
      200,
      body,
      onRequest,
    ),

  createMembershipRequest: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/teams/{teamId}/membership-requests", "post", 201>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json("post", "/api/v1/orgs/{orgSlug}/teams/{teamId}/membership-requests", 201, body, onRequest),

  /** Refuses a Membership request: 409 for a duplicate, or 429, with Retry-After, past the budget. */
  createMembershipRequestFails: (status: 409 | 429, code: string, message: string) =>
    http.post(apiPath("/api/v1/orgs/{orgSlug}/teams/{teamId}/membership-requests"), () =>
      HttpResponse.json(
        { code, message },
        { status, headers: status === 429 ? { "Retry-After": "1800" } : {} },
      ),
    ),

  denyClaimRequest: (
    body: ResponseBody<"/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/deny", "post", 200>,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/deny",
      200,
      body,
      onRequest,
    ),

  cancelClaimRequest: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/cancel",
      "post",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/cancel",
      200,
      body,
      onRequest,
    ),

  /**
   * Answers GET requests and GET requests/counts from both kinds' pending
   * and decided requests, as the API splits them into tabs: To decide, the
   * pending ones canDecide; Yours, the pending ones canCancel; Teams, the
   * other pending ones; Decided, the rest. Pending ones are oldest first,
   * decided ones newest first, and kind, teamId and q filter them, q by the
   * one search's rules (search.ts) on who asked, the Team, and the app
   * registration's name and application ID. Each page is limit long, its
   * cursor "atN". When nothing matches a q of 4 characters or more,
   * close(q), if given, says which are the closest, listed with
   * closeMatches. countOnly answers with the total alone. onRequest sees
   * each list request, not the counts.
   */
  requests: (
    source: RequestFixtures | (() => RequestFixtures) = {},
    onRequest: (request: Request) => void = () => undefined,
  ) => {
    // Read afresh for each request, so a test can change what's served.
    const fixtures = () => (typeof source === "function" ? source() : source);
    const all = (): RequestItemFixture[] => {
      const {
        claims = [],
        claimsDecided = [],
        memberships = [],
        membershipsDecided = [],
        transfers = [],
      } = fixtures();
      return [
        ...claims.map((claimRequest) => ({ kind: "claim" as const, claimRequest })),
        ...memberships.map((membershipRequest) => ({
          kind: "membership" as const,
          membershipRequest,
        })),
        ...claimsDecided.map((claimRequest) => ({ kind: "claim" as const, claimRequest })),
        ...membershipsDecided.map((membershipRequest) => ({
          kind: "membership" as const,
          membershipRequest,
        })),
        ...transfers.map((transferRequest) => ({ kind: "transfer" as const, transferRequest })),
      ];
    };
    const of = (item: RequestItemFixture) => {
      const r = item.claimRequest ?? item.membershipRequest;
      if (r) return r;
      // A Transfer request's Team is the one it asks.
      const t = item.transferRequest;
      return t && { ...t, team: t.toTeam };
    };
    const onTab = (tab: string, item: RequestItemFixture) => {
      const r = of(item);
      if (!r) return false;
      if (tab === "decided") return r.status !== "pending";
      if (r.status !== "pending") return false;
      if (tab === "decide") return r.canDecide;
      // Yours is what the Account sent; a Transfer request's giving Team's
      // owners may cancel one they didn't send, under its Teams' others.
      const mine = item.transferRequest
        ? r.canCancel && r.requestedBy?.id === testMeWithOrgs.account.id
        : r.canCancel;
      if (tab === "yours") return mine;
      return !r.canDecide && !mine;
    };
    const time = (at: string | null | undefined) => (at ? Date.parse(at) : 0);
    const found = (tab: string, search: URLSearchParams) => {
      const kind = search.get("kind");
      const teamId = search.get("teamId");
      const q = search.get("q") ?? "";
      return all()
        .map((item, i) => ({ item, i }))
        .filter(({ item }) => {
          const r = of(item);
          if (!r || !onTab(tab, item)) return false;
          if (kind !== null && item.kind !== kind) return false;
          if (teamId !== null && r.team.id !== teamId) return false;
          return (
            words(q).length === 0 ||
            matches(
              [
                r.requestedBy?.displayName,
                r.team.name,
                item.claimRequest?.appRegistration.displayName,
                item.claimRequest?.appRegistration.appId,
                item.transferRequest?.fromTeam.name,
                item.transferRequest?.appRegistration.displayName,
              ],
              q,
            )
          );
        })
        .sort((a, b) => {
          const ra = of(a.item);
          const rb = of(b.item);
          const by =
            tab === "decided"
              ? time(rb?.decidedAt) - time(ra?.decidedAt)
              : time(ra?.createdAt) - time(rb?.createdAt);
          return by || a.i - b.i;
        })
        .map(({ item }) => item);
    };
    return [
      http.get(apiPath("/api/v1/orgs/{orgSlug}/requests/counts"), ({ request }) => {
        const search = new URL(request.url).searchParams;
        return HttpResponse.json({
          toDecide: found("decide", search).length,
          yours: found("yours", search).length,
          teams: found("teams", search).length,
          decided: found("decided", search).length,
        });
      }),
      http.get(apiPath("/api/v1/orgs/{orgSlug}/requests"), ({ request }) => {
        onRequest(request);
        const search = new URL(request.url).searchParams;
        const tab = search.get("tab") ?? "decide";
        const limit = Number(search.get("limit") ?? 25);
        if (!Number.isInteger(limit) || limit < 1 || limit > 100) {
          return HttpResponse.json(
            {
              code: "bad_request",
              message: "invalid request filter: limit must be between 1 and 100.",
            },
            { status: 400 },
          );
        }
        const rows = found(tab, search);
        const q = search.get("q") ?? "";
        const countOnly = search.get("countOnly") === "true";
        const close = fixtures().close;
        if (rows.length === 0 && !countOnly && closeMatchesAllowed(q) && close) {
          const near = close(q).slice(0, 20);
          return HttpResponse.json({
            requests: near,
            total: 0,
            nextCursor: null,
            closeMatches: near.length > 0,
          });
        }
        if (countOnly) {
          return HttpResponse.json({
            requests: [],
            total: rows.length,
            nextCursor: null,
            closeMatches: false,
          });
        }
        const from = Number(/^at(\d+)$/.exec(search.get("cursor") ?? "")?.[1] ?? 0);
        return HttpResponse.json({
          requests: rows.slice(from, from + limit),
          total: rows.length,
          nextCursor: from + limit < rows.length ? `at${String(from + limit)}` : null,
          closeMatches: false,
        });
      }),
    ];
  },

  approveMembershipRequest: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve",
      "post",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve",
      200,
      body,
      onRequest,
    ),

  /** Answers approving a Membership request with an error, such as 409 request_decided. */
  approveMembershipRequestFails: (status: 403 | 404 | 409, code: string, message: string) =>
    http.post(
      apiPath("/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve"),
      () => HttpResponse.json({ code, message }, { status }),
    ),

  denyMembershipRequest: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny",
      "post",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny",
      200,
      body,
      onRequest,
    ),

  cancelMembershipRequest: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/cancel",
      "post",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/cancel",
      200,
      body,
      onRequest,
    ),

  createRotationBinding: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings",
      "post",
      201
    >,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings",
      201,
      body,
      onRequest,
    ),

  createRotationBindingFails: (status: 400 | 403 | 409 | 502, code: string, message: string) =>
    http.post(
      apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings"),
      () => HttpResponse.json({ code, message }, { status }),
    ),

  saveRotationBinding: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
      "put",
      200
    >,
    onRequest?: (r: Request) => void,
  ) =>
    json(
      "put",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}",
      200,
      body,
      onRequest,
    ),

  saveRotationBindingFails: (status: 403 | 409 | 502, code: string, message: string) =>
    http.put(
      apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}"),
      () => HttpResponse.json({ code, message }, { status }),
    ),

  /** Refuses the next save of a Rotation binding, a new one or an edit, with these violations. */
  refuseRotationBindingOnce: (violations: components["schemas"]["Violation"][]) => {
    const path = "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings";
    const refuse = () =>
      HttpResponse.json(
        { code: "invalid_rotation_binding", message: "Fix the values and try again.", violations },
        { status: 422 },
      );
    return [
      http.post(apiPath(path), refuse, { once: true }),
      http.put(apiPath(`${path}/{bindingId}`), refuse, { once: true }),
    ];
  },

  /**
   * Answers 409 key_vault_secret_exists unless the request confirms
   * overwriteExisting, then 201 with body.
   */
  createRotationBindingOverExisting: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings",
      "post",
      201
    >,
    onRequest: (sent: unknown) => void,
  ) =>
    http.post(
      apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings"),
      async ({ request }) => {
        const sent = (await request.clone().json()) as { overwriteExisting?: boolean };
        onRequest(sent);
        if (!sent.overwriteExisting) {
          return HttpResponse.json(
            {
              code: "key_vault_secret_exists",
              message: "This Key Vault secret already exists, and Lookout didn't write it.",
            },
            { status: 409 },
          );
        }
        return HttpResponse.json(body, { status: 201 });
      },
    ),

  forceRotation: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate",
      "post",
      202
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate",
      202,
      body,
      onRequest,
    ),

  writeRotationNow: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now",
      "post",
      202
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now",
      202,
      body,
      onRequest,
    ),

  writeRotationNowError: (status: number, code: string, message: string) =>
    http.post(
      apiPath(
        "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now",
      ),
      () => HttpResponse.json({ code, message }, { status }),
    ),

  forceCleanup: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup",
      "post",
      202
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup",
      202,
      body,
      onRequest,
    ),

  cleanUpExpiredClientSecrets: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired",
      "post",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired",
      200,
      body,
      onRequest,
    ),

  cleanUpExpiredClientSecretsError: (status: number, code: string, message: string) =>
    http.post(
      apiPath(
        "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired",
      ),
      () => HttpResponse.json({ code, message }, { status }),
    ),

  repairRotationBinding: (
    body: ResponseBody<
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair",
      "post",
      200
    >,
    onRequest?: (r: Request, p: Record<string, string>) => void,
  ) =>
    json(
      "post",
      "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair",
      200,
      body,
      onRequest,
    ),

  /**
   * Answers the Organization audit log a page at a time: pages[0] for no
   * cursor, and pages[n] for cursor n. onRequest sees each request's URL.
   */
  orgAudit: (pages: TestAuditPage[], onRequest: (url: URL) => void = () => undefined) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/audit"), ({ request }) => {
      const url = new URL(request.url);
      onRequest(url);
      const page = pages[Number(url.searchParams.get("cursor") ?? "0")];
      return HttpResponse.json(auditPage(page), { status: 200 });
    }),

  /** Answers a download of the audit log as respond says, given its URL. */
  orgAuditExport: (respond: (url: URL) => Response | Promise<Response>) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/audit/export"), ({ request }) =>
      respond(new URL(request.url)),
    ),

  /** Answers a Team's Activity a page at a time, as orgAudit does. */
  teamActivity: (pages: TestAuditPage[], onRequest: (url: URL) => void = () => undefined) =>
    http.get(apiPath("/api/v1/orgs/{orgSlug}/teams/{teamId}/activity"), ({ request }) => {
      const url = new URL(request.url);
      onRequest(url);
      const page = pages[Number(url.searchParams.get("cursor") ?? "0")];
      return HttpResponse.json(auditPage(page), { status: 200 });
    }),

  /** Answers an app registration's Activity a page at a time, as orgAudit does. */
  appRegistrationActivity: (
    pages: TestAuditPage[],
    onRequest: (url: URL) => void = () => undefined,
  ) =>
    http.get(
      apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/activity"),
      ({ request }) => {
        const url = new URL(request.url);
        onRequest(url);
        const page = pages[Number(url.searchParams.get("cursor") ?? "0")];
        return HttpResponse.json(auditPage(page), { status: 200 });
      },
    ),

  auditActions: (body: ResponseBody<"/api/v1/orgs/{orgSlug}/audit/actions", "get", 200>) =>
    json("get", "/api/v1/orgs/{orgSlug}/audit/actions", 200, body),

  /** Answers each PUT of the app registration's Note with it saved, or 409 if conflict. */
  setAppRegistrationNote: (
    onRequest: (body: unknown, request: Request) => void = () => undefined,
    conflict = false,
  ) =>
    http.put(
      apiPath("/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/note"),
      async ({ request }) => {
        const body = (await request.clone().json()) as { body: string; version: number };
        onRequest(body, request);
        if (conflict) {
          return HttpResponse.json(
            { code: "note_changed", message: "Someone saved this Note since you opened it." },
            { status: 409 },
          );
        }
        return HttpResponse.json(
          {
            body: body.body,
            version: body.version + 1,
            updatedAt: "2026-11-16T10:00:00Z",
            updatedBy: { id: testMe.account.id, displayName: testMe.account.displayName },
          },
          { status: 200 },
        );
      },
    ),
};

/**
 * What every signed-in page asks for in the background, answered with
 * nothing to show: the Help menu's links, the Requests count in the sidebar
 * and the top bar's sync status, and the person's own bulk actions, whose
 * lines each app registration list shows. The test server answers these
 * unless a test says otherwise with server.use, so that a test needn't add
 * them to render a page (#375). Anything else without a handler fails the
 * test.
 */
export const appShellDefaults = [
  handlers.getMeta(),
  ...handlers.requests(),
  handlers.entraTenants({ entraTenants: [] }),
  handlers.myBulkActions([]),
  // The Organization's and a Team's defaults, which say nothing at zero.
  json("get", "/api/v1/orgs/{orgSlug}/rotation-bindings/counts", 200, { differing: 0, total: 0 }),
];
