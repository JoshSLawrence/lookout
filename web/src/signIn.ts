/**
 * Starting sign-in, and when the web app may start it on its own.
 *
 * Sign-in must happen on the public base URL (LOOKOUT_PUBLIC_BASE_URL):
 * Entra always returns there, and the sign-in attempt cookie lives only on
 * the host that started the flow. So the app first moves to that origin
 * (publicOriginURL), and then, with no session, starts sign-in straight
 * away (claimAutoSignIn), so someone with an Entra session gets straight in.
 * Sign-in returns to the page it started from (returnToPath, signInURL).
 */

/** GET /api/v1/auth/login, which starts signing in. */
export const signInPath = "/api/v1/auth/login";

/** The longest return-to path the API accepts. */
export const maxReturnToLength = 2048;

/**
 * value, if it may be the page to return to after sign-in: a path of this
 * app, other than the home page, where sign-in without a page to return to
 * lands anyway, and the sign-in page, which would only sign in again. Undefined
 * otherwise. The API checks it again, more strictly (openapi.yaml lists
 * its rules), and ignores anything it doesn't accept.
 */
export function returnToPath(value: unknown): string | undefined {
  if (typeof value !== "string" || value.length > maxReturnToLength) return undefined;
  // Exactly one leading slash, and nothing a browser might read as a host.
  if (!value.startsWith("/") || value.includes("//") || value.includes("\\")) return undefined;
  // Only printable ASCII: a page's own URL percent-encodes anything else.
  if (!/^[\x21-\x7e]+$/.test(value)) return undefined;
  const query = value.indexOf("?");
  const path = (query === -1 ? value : value.slice(0, query)).toLowerCase();
  if (path === "/") return undefined;
  for (const reserved of ["/api", "/sign-in"]) {
    if (path === reserved || path.startsWith(`${reserved}/`)) return undefined;
  }
  return value;
}

/**
 * GET /api/v1/auth/login, returning to returnTo once signed in, if
 * returnToPath accepts it.
 */
export function signInURL(returnTo?: string): string {
  const page = returnToPath(returnTo);
  return page === undefined
    ? signInPath
    : `${signInPath}?${new URLSearchParams({ returnTo: page })}`;
}

/**
 * Full-page navigations, which jsdom can't perform. Tests replace them.
 */
export const browser = {
  replace: (url: string) => {
    window.location.replace(url);
  },
  reload: () => {
    window.location.reload();
  },
};

/**
 * The URL to move to so the app runs on the public base URL's origin: the
 * same path and query on that origin, without the fragment. Undefined when
 * current is already there, or publicBaseUrl isn't an http(s) URL.
 *
 * Only the configured public base URL's origin is ever the target: the
 * origins are compared exactly, and only the path and query are kept.
 */
export function publicOriginURL(current: string, publicBaseUrl: string): string | undefined {
  let here: URL;
  let target: URL;
  try {
    here = new URL(current);
    target = new URL(publicBaseUrl);
  } catch {
    return undefined;
  }
  if (target.protocol !== "https:" && target.protocol !== "http:") return undefined;
  if (here.origin === target.origin) return undefined;
  // Concatenated, not resolved against the origin: a path such as
  // //evil.example/ would resolve to another host.
  const url = target.origin + here.pathname + here.search;
  try {
    return new URL(url).origin === target.origin ? url : target.origin + "/";
  } catch {
    return target.origin + "/";
  }
}

/** What the sign-in page's URL says. */
export interface SignInSearch {
  /** Why the last sign-in failed (openapi.yaml lists the reasons). */
  error?: string;
  /** Seconds to wait, with error=too_many_attempts. */
  retryAfter?: number;
  /** The person just signed out. */
  signedOut?: true;
  /**
   * Something to tell the person: sign_in_approved after Entra returns from
   * an Entra tenant's admin-consent link.
   */
  notice?: "sign_in_approved";
  /** The page to return to once signed in (returnToPath). */
  returnTo?: string;
}

// sessionStorage, so the guard is per tab and ends with it.
const guardKey = "lookout.autoSignInAt";

/** How long after an automatic sign-in the app won't start another. */
export const autoSignInGuardMs = 60_000;

// Set when Sign out starts, until the next successful sign-in.
const signedOutKey = "lookout.signedOut";

/**
 * Records that the person is signing out, before the API ends the session,
 * so a request that finds the session gone meanwhile can't sign them
 * straight back in.
 */
export function markSignedOut() {
  try {
    window.sessionStorage.setItem(signedOutKey, "1");
  } catch {
    // Without sessionStorage, the signed-out page's URL still says so.
  }
}

/** Whether this tab signed out, and hasn't signed in since. */
export function signedOutHere(): boolean {
  try {
    return window.sessionStorage.getItem(signedOutKey) !== null;
  } catch {
    return false;
  }
}

/** Forgets markSignedOut, as when sign-out fails. */
export function clearSignedOut() {
  try {
    window.sessionStorage.removeItem(signedOutKey);
  } catch {
    // Without sessionStorage there's nothing to clear.
  }
}

/**
 * Decides whether to start sign-in automatically, and if so records the
 * attempt. It won't after Sign out, when there's an error or a notice to
 * show, or when this tab already tried within autoSignInGuardMs, which
 * stops redirect loops. Without sessionStorage there's no loop guard, so it
 * doesn't either.
 */
export function claimAutoSignIn(search: SignInSearch, now = Date.now()): boolean {
  const hasMessage = search.error !== undefined || search.notice !== undefined;
  if (hasMessage || search.signedOut || signedOutHere()) return false;
  try {
    const last = Number(window.sessionStorage.getItem(guardKey) ?? Number.NaN);
    // A timestamp in the future means the clock moved: ignore it.
    if (Number.isFinite(last) && last <= now && now - last < autoSignInGuardMs) return false;
    window.sessionStorage.setItem(guardKey, String(now));
    return true;
  } catch {
    return false;
  }
}

/**
 * Once sign-in has worked, forgets the last automatic sign-in and any Sign
 * out, so a session that ends later can start another.
 */
export function clearAutoSignInGuard() {
  clearSignedOut();
  try {
    window.sessionStorage.removeItem(guardKey);
  } catch {
    // Without sessionStorage there's nothing to clear.
  }
}
