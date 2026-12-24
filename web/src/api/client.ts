import createClient, { type Middleware } from "openapi-fetch";

import type { components, paths } from "./schema.gen";

type Schemas = components["schemas"];
export type Meta = Schemas["Meta"];
export type Me = Schemas["Me"];
export type Account = Schemas["Account"];
export type Role = Schemas["Role"];
export type Organization = Schemas["Organization"];
export type MyOrganization = Schemas["MyOrganization"];
export type Member = Schemas["Member"];
export type AccountSummary = Schemas["AccountSummary"];
export type Invitation = Schemas["Invitation"];
export type InvitationList = Schemas["InvitationList"];
export type MyInvitation = Schemas["MyInvitation"];
export type MyTeam = Schemas["MyTeam"];
export type PlatformOperator = Schemas["PlatformOperator"];
export type AuditEntry = Schemas["AuditEntry"];
export type AuditPage = Schemas["AuditPage"];
export type AuditObject = Schemas["AuditObject"];
export type AuditActionGroup = Schemas["AuditActionGroup"];
/** The audit log's filters, as GET .../audit takes them. */
export type AuditQuery = Omit<
  NonNullable<paths["/api/v1/orgs/{orgSlug}/audit"]["get"]["parameters"]["query"]>,
  "cursor" | "limit"
>;
/** A download's file format, as GET .../audit/export takes it. */
export type AuditExportFormat = NonNullable<
  paths["/api/v1/orgs/{orgSlug}/audit/export"]["get"]["parameters"]["query"]
>["format"];
export type EntraTenant = Schemas["EntraTenant"];
export type RegisterEntraTenantRequest = Schemas["RegisterEntraTenantRequest"];
export type UpdateEntraTenantRequest = Schemas["UpdateEntraTenantRequest"];
export type ConnectionTest = Schemas["ConnectionTest"];
export type RegisteredVault = Schemas["RegisteredVault"];
export type RegisteredVaultBinding = Schemas["RegisteredVaultBinding"];
export type RegisteredVaultDetail = Schemas["RegisteredVaultDetail"];
export type RegisteredVaultTest = Schemas["RegisteredVaultTest"];
export type VaultHealth = Schemas["VaultHealth"];
export type TeamKeyVault = Schemas["TeamKeyVault"];
export type TeamKeyVaultList = Schemas["TeamKeyVaultList"];
export type KeyVaultSettings = Schemas["KeyVaultSettings"];
export type UpdateKeyVaultSettingsRequest = Schemas["UpdateKeyVaultSettingsRequest"];
export type UnregisteredVault = Schemas["UnregisteredVault"];
export type RegisteredVaultBindingList = Schemas["RegisteredVaultBindingList"];
export type UnregisteredVaultList = Schemas["UnregisteredVaultList"];
export type RegisterKeyVaultRequest = Schemas["RegisterKeyVaultRequest"];
export type UpdateRegisteredVaultRequest = Schemas["UpdateRegisteredVaultRequest"];
export type VaultConnection = Schemas["VaultConnection"];
export type VaultConnectionRef = Schemas["VaultConnectionRef"];
export type VaultConnectionUses = Schemas["VaultConnectionUses"];
export type KeyVaultConnection = Schemas["KeyVaultConnection"];
export type EntraVaultConnection = Schemas["EntraVaultConnection"];
export type KeyVaultConnectionList = Schemas["KeyVaultConnectionList"];
export type KeyVaultConnectionTest = Schemas["KeyVaultConnectionTest"];
export type CreateKeyVaultConnectionRequest = Schemas["CreateKeyVaultConnectionRequest"];
export type UpdateKeyVaultConnectionRequest = Schemas["UpdateKeyVaultConnectionRequest"];
export type SelfRotation = Schemas["SelfRotation"];
export type SignInApproval = Schemas["SignInApproval"];
export type WriteMode = NonNullable<Schemas["WriteMode"]>;
export type AppRegistration = Schemas["AppRegistration"];
export type AppRegistrationPage = Schemas["AppRegistrationPage"];
export type AppRegistrationDetail = Schemas["AppRegistrationDetail"];
export type AppRegistrationSummary = Schemas["AppRegistrationSummary"];
/** How much of an app registration Lookout manages. */
export type Management = Schemas["Management"];
export type ConnectionCounts = Schemas["ConnectionCounts"];
export type ConnectionAttention = Schemas["ConnectionAttention"];
export type ClientSecret = Schemas["ClientSecret"];
/** What a Clean up expired did: what it deleted, left and couldn't delete, and why. */
export type ExpiredCleanupResult = Schemas["ExpiredCleanupResult"];
export type BulkAction = Schemas["BulkAction"];
export type BulkActionName = Schemas["BulkActionName"];
export type BulkActionItem = Schemas["BulkActionItem"];
export type BulkActionItemPage = Schemas["BulkActionItemPage"];
export type BulkActionItemState = Schemas["BulkActionItemState"];
export type BulkActionSkip = Schemas["BulkActionSkip"];
export type BulkSelection = Schemas["BulkSelection"];
export type AppRegistrationListQuery = Schemas["AppRegistrationListQuery"];
/** The Requests view's tab, filters and search, as a bulk action's selection of all that match. */
export type RequestListQuery = Schemas["RequestListQuery"];
export type Exemption = Schemas["Exemption"];
export type ClientSecretExemption = Schemas["ClientSecretExemption"];
export type Certificate = Schemas["Certificate"];
export type Note = Schemas["Note"];
/** The master list's filters and sort, as GET .../app-registrations takes them. */
export type AppRegistrationFilters = Omit<
  NonNullable<paths["/api/v1/orgs/{orgSlug}/app-registrations"]["get"]["parameters"]["query"]>,
  "cursor" | "limit"
>;
export type MemberDetail = Schemas["MemberDetail"];
export type MemberList = Schemas["MemberList"];
export type Team = Schemas["Team"];
export type TeamList = Schemas["TeamList"];
/** What GET .../teams takes, but for the page: its search, match and toggle. */
export type TeamListFilters = Omit<
  NonNullable<paths["/api/v1/orgs/{orgSlug}/teams"]["get"]["parameters"]["query"]>,
  "cursor" | "limit"
>;
export type TeamRole = Schemas["TeamRole"];
export type TeamMember = Schemas["TeamMember"];
export type TeamMemberList = Schemas["TeamMemberList"];
export type OwnershipTransfer = Schemas["OwnershipTransfer"];
export type OrganizationDefaults = Schemas["OrganizationDefaults"];
/** What Lookout does with an orphaned client secret it finds. */
export type OrphanHandling = Schemas["OrphanHandling"]["handling"];
export type TeamDefaultOverride = Schemas["TeamDefaultOverride"];
export type TeamRotationDefaults = Schemas["TeamRotationDefaults"];
export type TeamDefaultValues = Schemas["TeamDefaultValues"];
export type TeamDefaultLocks = Schemas["TeamDefaultLocks"];
export type SetTeamRotationDefaultsRequest = Schemas["SetTeamRotationDefaultsRequest"];
export type RotationValues = Schemas["RotationValues"];
export type RotationValue = Schemas["RotationValue"];
export type Violation = Schemas["Violation"];
export type MailConnection = Schemas["MailConnection"];
export type ClientSecretUnreadable = Schemas["ClientSecretUnreadable"];
export type SetMailConnectionRequest = Schemas["SetMailConnectionRequest"];
export type NotificationDelivery = Schemas["NotificationDelivery"];
export type NotificationDeliveryList = Schemas["NotificationDeliveryList"];
export type ClaimRequest = Schemas["ClaimRequest"];
export type MembershipRequest = Schemas["MembershipRequest"];
export type RequestListItem = Schemas["RequestListItem"];
export type RequestList = Schemas["RequestList"];
export type RequestCounts = Schemas["RequestCounts"];
export type RequestTab = Schemas["RequestTab"];
export type RequestKind = Schemas["RequestKind"];
export type ClaimResult = Schemas["ClaimResult"];
export type ReleaseResult = Schemas["ReleaseResult"];
export type TransferPreview = Schemas["TransferPreview"];
export type TransferBinding = Schemas["TransferBinding"];
export type TransferRequest = Schemas["TransferRequest"];
export type RotationBinding = Schemas["RotationBinding"];
/** A Rotation binding with a value that differs from the current defaults. */
export type DifferingBinding = Schemas["DifferingBinding"];
export type DifferingBindingList = Schemas["DifferingBindingList"];
export type BindingDiffers = Schemas["BindingDiffers"];
/** The search and filters of the Rotation bindings that differ, as its list and a bulk action's selection take them. */
export type DifferingBindingFilters = Schemas["DifferingBindingListQuery"];
export type RotationValueField = Schemas["RotationValueField"];
export type ManagedClientSecret = Schemas["ManagedClientSecret"];
export type CreateRotationBindingRequest = Schemas["CreateRotationBindingRequest"];
export type UpdateRotationBindingRequest = Schemas["UpdateRotationBindingRequest"];
export type DigestCadence = Schemas["DigestCadence"];
export type DigestWeekday = Schemas["DigestWeekday"];
export type DigestMonthDay = Schemas["DigestMonthDay"];
export type TeamDigest = Schemas["TeamDigest"];
export type SetTeamDigestRequest = Schemas["SetTeamDigestRequest"];
export type OrganizationDigest = Schemas["OrganizationDigest"];
export type SetOrganizationDigestRequest = Schemas["SetOrganizationDigestRequest"];
export type DigestAudience = Schemas["DigestAudience"];
export type DigestSent = Schemas["DigestSent"];
export type TeamEmailReceives = Schemas["TeamEmailReceives"];
/** A group of a Team's email: the Team digest, Routine updates or Needs attention. */
export type TeamEmailGroup = keyof TeamEmailReceives;
export type MyTeamEmail = Schemas["MyTeamEmail"];
export type MyTeamEmailList = Schemas["MyTeamEmailList"];
export type TeamEmail = Schemas["TeamEmail"];
export type TeamEmailChoice = Schemas["TeamEmailChoice"];
export type TeamExtraAddress = Schemas["TeamExtraAddress"];
export type OrganizationDigestExtra = Schemas["OrganizationDigestExtra"];
export type OrganizationDigestExtraAddress = Schemas["OrganizationDigestExtraAddress"];
export type OrganizationDigestExtraVersion = Schemas["OrganizationDigestExtraVersion"];
export type OrganizationDigestExtraSchedule = Schemas["OrganizationDigestExtraSchedule"];
export type OrganizationAdminEmail = Schemas["OrganizationAdminEmail"];
export type OrganizationAdminExtraAddress = Schemas["OrganizationAdminExtraAddress"];
export type OrganizationAdminEmailReceives = Schemas["OrganizationAdminEmailReceives"];
/** A group of Organization admin email: Routine updates, Needs attention or Claim requests. */
export type OrganizationAdminEmailGroup = keyof OrganizationAdminEmailReceives;
export type MyOrganizationAdminEmail = Schemas["MyOrganizationAdminEmail"];
export type OrganizationAdminEmailChoice = Schemas["OrganizationAdminEmailChoice"];
export type OrganizationAdminEmailChoiceList = Schemas["OrganizationAdminEmailChoiceList"];
export type ExtraAddressAllowedDomains = Schemas["ExtraAddressAllowedDomains"];
export type ExtraAddressSettings = Schemas["ExtraAddressSettings"];
export type ExtraAddressSettingsChange = Schemas["ExtraAddressSettingsChange"];
export type SetExtraAddressSettingsRequest = Schemas["SetExtraAddressSettingsRequest"];
export type Subscription = Schemas["Subscription"];
export type SubscriptionRule = Schemas["SubscriptionRule"];
export type SubscriptionRequest = Schemas["SubscriptionRequest"];
export type SubscriptionEventKind = Schemas["SubscriptionEventKind"];
export type SubscriptionPreview = Schemas["SubscriptionPreview"];

/**
 * Thrown when the API answers with an error. Its message is the API's,
 * which says what went wrong and what to do about it.
 */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  /** For a 429, the seconds its Retry-After header says to wait, if it had one. */
  readonly retryAfter: number | undefined;
  constructor(status: number, code: string, message: string, retryAfter?: number) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.retryAfter = retryAfter;
  }
}

/** Whether error is the API's 404: what was asked for isn't there, or isn't the reader's. */
export function isNotFound(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404;
}

/**
 * Whether a detail page shows why q failed in place of itself: when
 * nothing has loaded, or what had is gone (a 404). A reload that fails for
 * a moment otherwise leaves the page, and any dialog open on it, as it was,
 * with why under its header.
 */
export function loadFailed(q: { data: unknown; error: Error | null }): boolean {
  return q.error !== null && (q.data === undefined || isNotFound(q.error));
}

/**
 * Thrown when the API answers 422: the values break one or more rules. Each
 * violation names its field and rule, and says how to fix it.
 */
export class ValidationFailedError extends ApiError {
  readonly violations: Violation[];
  constructor(code: string, message: string, violations: Violation[]) {
    super(422, code, message);
    this.name = "ValidationFailedError";
    this.violations = violations;
  }
}

/** The header that every state-changing request must carry. */
export const CSRF_HEADER = "X-Lookout-CSRF";

/** Thrown when the API answers 401: nobody is signed in. */
export class UnauthorizedError extends Error {
  constructor() {
    super("You're not signed in, or your session has ended. Sign in and try again.");
    this.name = "UnauthorizedError";
  }
}

// The session's CSRF token, from GET /api/v1/me. It lives only in memory:
// never in a cookie scripts can read, or in browser storage.
let csrfToken: string | undefined;

/** Records the session's CSRF token, or forgets it when given undefined. */
export function setCsrfToken(token: string | undefined) {
  csrfToken = token;
}

const safeMethods = new Set(["GET", "HEAD", "OPTIONS"]);

// Through api, so typed: csrfMiddleware, its only middleware, passes a GET
// straight on, so fetching the token can't call it back.
async function fetchCsrfToken(): Promise<string | undefined> {
  const { data } = await api.GET("/api/v1/me");
  if (!data) return undefined;
  csrfToken = data.csrfToken;
  return csrfToken;
}

/**
 * Adds the CSRF header to every request that isn't GET, HEAD or OPTIONS,
 * fetching the token first if the app hasn't loaded GET /api/v1/me yet.
 */
export const csrfMiddleware: Middleware = {
  async onRequest({ request }) {
    if (safeMethods.has(request.method)) return undefined;
    const token = csrfToken ?? (await fetchCsrfToken());
    if (token) request.headers.set(CSRF_HEADER, token);
    return request;
  },
};

/**
 * The typed API client, generated from openapi.yaml. The browser only talks
 * to its own origin; the web server proxies /api to the API. The session
 * cookie is HttpOnly, so the browser sends it without scripts ever seeing it.
 */
export const api = createClient<paths>({
  baseUrl: window.location.origin,
  // Look fetch up on each call rather than capturing it now, so test
  // interceptors installed after this module loads still apply.
  fetch: (request) => globalThis.fetch(request),
});
api.use(csrfMiddleware);
