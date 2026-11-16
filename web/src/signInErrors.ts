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
 * The message for a sign-in error code. retryAfter, in seconds, comes with
 * too_many_attempts, which GET /api/v1/auth/login gives when this network
 * started signing in too often.
 */
export function signInErrorMessage(code: string, retryAfter?: number): string {
  if (code === "too_many_attempts") {
    const wait =
      retryAfter === undefined
        ? "a minute"
        : `${String(retryAfter)} ${retryAfter === 1 ? "second" : "seconds"}`;
    return `Too many sign-in attempts from your network in a short time. Wait ${wait}, then sign in again.`;
  }
  return signInErrors[code] ?? genericSignInError;
}
