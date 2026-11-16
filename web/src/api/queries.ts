import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import {
  ApiError,
  UnauthorizedError,
  api,
  setCsrfToken,
  type AuditPage,
  type MailConnection,
  type Role,
  type SetMailConnectionRequest,
} from "./client";

/**
 * Returns a response's data, or throws: UnauthorizedError for a 401, and
 * otherwise an ApiError carrying the API's explanation.
 */
function unwrap<T>(
  what: string,
  result: { data?: T; error?: { code: string; message: string }; response: Response },
): T {
  const { data, error, response } = result;
  if (response.status === 401) {
    setCsrfToken(undefined);
    throw new UnauthorizedError();
  }
  if (!response.ok || data === undefined) {
    throw new ApiError(
      response.status,
      error?.code ?? "unknown",
      error?.message ?? `${what} failed with HTTP ${String(response.status)}. Try again.`,
    );
  }
  return data;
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

/** Retries only failures that might go away. */
function retryTransient(failures: number, error: Error) {
  if (error instanceof UnauthorizedError) return false;
  if (error instanceof ApiError && error.status < 500) return false;
  return failures < 3;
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
  retry: retryTransient,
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
    retry: retryTransient,
  });

export const membersQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "members"],
    queryFn: async () =>
      unwrap(
        "Loading members",
        await api.GET("/api/v1/orgs/{orgSlug}/members", { params: { path: { orgSlug } } }),
      ).members,
    retry: retryTransient,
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

export async function removeMember(orgSlug: string, accountId: string) {
  check(
    "Removing the member",
    await api.DELETE("/api/v1/orgs/{orgSlug}/members/{accountId}", {
      params: { path: { orgSlug, accountId } },
    }),
  );
}

export const invitationsQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "invitations"],
    queryFn: async () =>
      unwrap(
        "Loading Invitations",
        await api.GET("/api/v1/orgs/{orgSlug}/invitations", { params: { path: { orgSlug } } }),
      ).invitations,
    retry: retryTransient,
  });

export async function createInvitation(orgSlug: string, email: string) {
  return unwrap(
    "Sending the Invitation",
    await api.POST("/api/v1/orgs/{orgSlug}/invitations", {
      params: { path: { orgSlug } },
      body: { email },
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

export async function revokeInvitation(orgSlug: string, invitationId: string) {
  return unwrap(
    "Revoking the Invitation",
    await api.POST("/api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke", {
      params: { path: { orgSlug, invitationId } },
    }),
  );
}

export const orgAuditQuery = (orgSlug: string) =>
  infiniteQueryOptions({
    queryKey: ["orgs", orgSlug, "audit"],
    queryFn: async ({ pageParam }): Promise<AuditPage> =>
      unwrap(
        "Loading the audit log",
        await api.GET("/api/v1/orgs/{orgSlug}/audit", {
          params: { path: { orgSlug }, query: pageParam ? { cursor: pageParam } : {} },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    retry: retryTransient,
  });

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
    retry: retryTransient,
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

export const deliveriesQuery = (orgSlug: string) =>
  queryOptions({
    queryKey: ["orgs", orgSlug, "notification-deliveries"],
    queryFn: async () =>
      unwrap(
        "Loading email deliveries",
        await api.GET("/api/v1/orgs/{orgSlug}/notification-deliveries", {
          params: { path: { orgSlug } },
        }),
      ).deliveries,
    retry: retryTransient,
  });

// --- The Platform operator console ------------------------------------------

export const allOrganizationsQuery = queryOptions({
  queryKey: ["platform", "organizations"],
  queryFn: async () =>
    unwrap("Loading Organizations", await api.GET("/api/v1/platform/organizations")).organizations,
  retry: retryTransient,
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
  retry: retryTransient,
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

export const platformAuditQuery = infiniteQueryOptions({
  queryKey: ["platform", "audit"],
  queryFn: async ({ pageParam }): Promise<AuditPage> =>
    unwrap(
      "Loading the platform audit log",
      await api.GET("/api/v1/platform/audit", {
        params: { query: pageParam ? { cursor: pageParam } : {} },
      }),
    ),
  initialPageParam: "",
  getNextPageParam: (last) => last.nextCursor ?? undefined,
  retry: retryTransient,
});
