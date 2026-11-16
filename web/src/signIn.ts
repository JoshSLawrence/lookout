/**
 * Starting sign-in, and when the web app may start it on its own.
 *
 * Sign-in must happen on the public base URL (LOOKOUT_PUBLIC_BASE_URL):
 * Entra always returns there, and the sign-in attempt cookie lives only on
 * the host that started the flow. So the app first moves to that origin
 * (publicOriginURL), and then, with no session, starts sign-in straight
 * away (claimAutoSignIn), so someone with an Entra session gets straight in.
 */

/** GET /api/v1/auth/login, which starts signing in. */
export const signInPath = "/api/v1/auth/login";

/**
 * Full-page navigations, which jsdom can't perform. Tests replace them.
 */
export const browser = {
  replace: (url: string) => {
    window.location.replace(url);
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
  /** The person just signed out. */
  signedOut?: true;
}

// sessionStorage, so the guard is per tab and ends with it.
const guardKey = "lookout.autoSignInAt";

/** How long after an automatic sign-in the app won't start another. */
export const autoSignInGuardMs = 60_000;

/**
 * Decides whether to start sign-in automatically, and if so records the
 * attempt. It won't after Sign out, when there's an error to show, or when
 * this tab already tried within autoSignInGuardMs, which stops redirect
 * loops. Without sessionStorage there's no loop guard, so it doesn't
 * either.
 */
export function claimAutoSignIn(search: SignInSearch, now = Date.now()): boolean {
  if (search.error !== undefined || search.signedOut) return false;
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
 * Forgets the last automatic sign-in, once it has worked, so a session that
 * ends later can start another.
 */
export function clearAutoSignInGuard() {
  try {
    window.sessionStorage.removeItem(guardKey);
  } catch {
    // Without sessionStorage there's nothing to clear.
  }
}
