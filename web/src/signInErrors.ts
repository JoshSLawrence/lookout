/**
 * Explains each reason GET /api/v1/auth/callback gives for a failed sign-in
 * (see openapi.yaml), and what to do about it.
 */
const signInErrors: Record<string, string> = {
  tenant_not_registered:
    "Lookout doesn’t know you yet: you aren’t a member of an Organization, no pending Invitation is addressed to your UPN (user principal name), and your Entra tenant isn’t registered to an Organization that lets its users sign in. Ask an Organization admin to invite you, then sign in again.",
  personal_account:
    "Lookout doesn’t accept personal Microsoft accounts. Sign in with your work or school account.",
  guest_account:
    "You signed in as a guest of another organization. Sign in with your home organization’s work or school account: start from Lookout’s Sign in with Microsoft button, without changing the sign-in address.",
  expired: "Your sign-in took too long, or was started in another tab. Sign in again.",
  cancelled: "Sign-in was cancelled. Sign in again when you’re ready.",
  unavailable:
    "Lookout couldn’t reach Microsoft Entra. Try again in a minute. If it keeps happening, ask whoever runs Lookout to check that the server can reach login.microsoftonline.com.",
};

const genericSignInError =
  "Sign-in failed. Try again. If it keeps failing, ask whoever runs Lookout to check the server’s logs.";

/**
 * The callback found no sign-in attempt cookie: sign-in usually started at
 * an address other than the public base URL, which it names when known.
 */
function attemptCookieMissing(publicBaseUrl: string | undefined): string {
  const where = publicBaseUrl ? `at ${publicBaseUrl}` : "at the address you usually use";
  return `Lookout couldn’t finish signing you in, because your browser didn’t send back the cookie Lookout set when sign-in started. This usually means sign-in started at a different address. Open Lookout ${where} and sign in again. If that’s where you started, check that your browser allows cookies for it.`;
}

/** What some sign-in error messages say besides the code. */
export interface SignInErrorDetails {
  /** Seconds to wait, which comes with too_many_attempts. */
  retryAfter?: number;
  /** LOOKOUT_PUBLIC_BASE_URL, for attempt_cookie_missing. */
  publicBaseUrl?: string;
}

/**
 * The message for a sign-in error code. too_many_attempts is what GET
 * /api/v1/auth/login gives when this network started signing in too often.
 */
export function signInErrorMessage(code: string, details: SignInErrorDetails = {}): string {
  if (code === "attempt_cookie_missing") return attemptCookieMissing(details.publicBaseUrl);
  if (code === "too_many_attempts") {
    const { retryAfter } = details;
    const wait =
      retryAfter === undefined
        ? "a minute"
        : `${String(retryAfter)} ${retryAfter === 1 ? "second" : "seconds"}`;
    return `Too many sign-in attempts from your network in a short time. Wait ${wait}, then sign in again.`;
  }
  return signInErrors[code] ?? genericSignInError;
}
