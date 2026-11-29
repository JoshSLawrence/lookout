import { createContext } from "react";

/**
 * Where a popover inside this part of the page is portalled, such as a
 * Combobox's list: in a Dialog, an element of it that doesn't scroll, so the
 * dialog's scrolling body neither cuts the popover off nor locks its
 * scrolling, and its focus trap counts it in. null portals it into the body.
 */
export const PopoverContainer = createContext<HTMLElement | null>(null);
