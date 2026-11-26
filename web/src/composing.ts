import type { KeyboardEvent } from "react";

/**
 * Whether a key press is part of IME composition, as when typing Japanese
 * or Chinese: the Enter that confirms the composed text, or the arrow keys
 * that move through its candidates, are the input method's, not the page's
 * to act on. Safari sends the confirming Enter with isComposing false, but
 * with keyCode 229.
 */
export function isComposing(e: KeyboardEvent): boolean {
  // eslint-disable-next-line @typescript-eslint/no-deprecated -- Safari sends the composition-ending Enter with isComposing false and only keyCode 229; MDN's recommended check
  return e.nativeEvent.isComposing || e.keyCode === 229;
}
