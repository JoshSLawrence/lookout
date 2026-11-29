import { createContext, use } from "react";

export interface SignOut {
  /** Ends the session and opens the signed-out page. */
  signOut: () => void;
  /** Whether it's under way. */
  signingOut: boolean;
}

/** The shell's Sign out, for the Account menu and the Account page's header alike. */
export const SignOutContext = createContext<SignOut | null>(null);

export function useSignOut(): SignOut {
  const signOut = use(SignOutContext);
  if (!signOut) {
    throw new Error("useSignOut needs the AppShell above it: render the page inside the shell.");
  }
  return signOut;
}
