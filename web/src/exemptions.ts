import { useRef, useState } from "react";

import type { ClientSecret } from "./api/client";

/** The longest an exemption's reason may be, as the API allows. */
export const EXEMPTION_REASON_MAX_LENGTH = 500;

/** A client secret's name, as a dialog or a menu names it. */
export function clientSecretName(secret: ClientSecret): string {
  return secret.displayName ?? "Unnamed client secret";
}

/**
 * Whether a client secret can be exempt by itself: an unmanaged one, which
 * no Rotation binding tracks, that isn't superseded or orphaned. One whose
 * exemption is its app registration's can have its own too, which then
 * holds.
 */
export function canBeExempt(secret: ClientSecret): boolean {
  return !secret.managed && !secret.superseded && !secret.orphaned;
}

/** Whether a client secret has expired, as of now. */
export function hasExpired(secret: ClientSecret, now = Date.now()): boolean {
  return secret.endAt !== null && new Date(secret.endAt).getTime() <= now;
}

/** Which exemption dialog is open. */
export type ExemptionMode = "exempt" | "remove" | null;

/**
 * The dialogs a menu opens for one exemption, and where focus goes back to
 * as one closes: the menu's trigger, which the menu returned focus to as
 * it closed.
 */
export function useExemptionDialogs() {
  const [mode, setMode] = useState<ExemptionMode>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const returnFocus = (event: Event) => {
    event.preventDefault();
    trigger.current?.focus({ preventScroll: true });
  };
  return { mode, setMode, trigger, returnFocus };
}
