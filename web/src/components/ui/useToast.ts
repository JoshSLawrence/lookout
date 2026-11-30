import { createContext, use } from "react";

export type ToastTone = "success" | "info" | "warning" | "danger";

/** A button in a toast that does something about it, such as Refresh list. */
export interface ToastAction {
  label: string;
  onClick: () => void;
}

export interface ToastOptions {
  /** A sentence, with its full stop. */
  title: string;
  /** One line. */
  description?: string;
  tone?: ToastTone;
  /** Under the text. Pressing it dismisses the toast too. */
  action?: ToastAction;
  /**
   * Stays until it's dismissed, with no timer: only for a list that has
   * changed since it loaded, which is the one notice that must stay on
   * screen wherever the window is (direction.md §3, Toasts).
   */
  persistent?: boolean;
  /** Called when the person dismisses it with its button, not when it goes by itself or by its action. */
  onDismiss?: () => void;
}

export interface Toaster {
  /**
   * Shows a toast for 6 seconds, longer while the pointer is on it, or a
   * persistent one until it's dismissed. Answers a function that dismisses
   * it, for one whose reason has gone.
   */
  show: (toast: ToastOptions) => () => void;
}

export const ToastContext = createContext<Toaster | null>(null);

/**
 * Shows toasts: for a success that doesn't change the page, such as
 * "Refreshed from Entra." Errors that need reading stay as Callouts near
 * their cause.
 */
export function useToast(): Toaster {
  const toaster = use(ToastContext);
  if (!toaster) {
    throw new Error("useToast needs a ToastProvider above it: App renders one around the router.");
  }
  return toaster;
}
