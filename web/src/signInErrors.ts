/**
 * Explains each reason GET /api/v1/auth/callback gives for a failed sign-in
 * (see openapi.yaml), and what to do about it.
 */
const signInErrors: Record<string, string> = {
  tenant_not_registered:
    "Your Entra tenant isn’t registered to a Lookout Organization that lets its users sign in. Ask an Organization admin to register your Entra tenant, then sign in again.",
  personal_account:
    "Lookout doesn’t accept personal Microsoft accounts. Sign in with your work or school account.",
  expired: "Your sign-in took too long, or was started in another tab. Sign in again.",
  cancelled: "Sign-in was cancelled. Sign in again when you’re ready.",
  unavailable:
    "Lookout couldn’t reach Microsoft Entra. Try again in a minute. If it keeps happening, ask whoever runs Lookout to check that the server can reach login.microsoftonline.com.",
};

const genericSignInError =
  "Sign-in failed. Try again. If it keeps failing, ask whoever runs Lookout to check the server’s logs.";

export function signInErrorMessage(code: string): string {
  return signInErrors[code] ?? genericSignInError;
}
