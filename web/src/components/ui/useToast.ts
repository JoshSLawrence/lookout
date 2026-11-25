import { createContext, use } from "react";

export type ToastTone = "success" | "info" | "warning" | "danger";

export interface ToastOptions {
  /** A sentence, with its full stop. */
  title: string;
  /** One line. */
  description?: string;
  tone?: ToastTone;
}

export interface Toaster {
  /** Shows a toast for 6 seconds, longer while the pointer is on it. */
  show: (toast: ToastOptions) => void;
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
