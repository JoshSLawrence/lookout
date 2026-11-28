import { useCallback, useSyncExternalStore } from "react";

/**
 * The person's theme choice, per browser. System follows the browser's
 * prefers-color-scheme. The inline script in index.html reads the same
 * storage key before first paint; keep the two in step.
 */
export type ThemeChoice = "system" | "light" | "dark";

export const themeChoices: readonly ThemeChoice[] = ["system", "light", "dark"];

export const themeStorageKey = "lookout-theme";

const darkQuery = "(prefers-color-scheme: dark)";

/** The stored choice, or System when there's none or storage is blocked. */
export function readThemeChoice(): ThemeChoice {
  try {
    const stored = localStorage.getItem(themeStorageKey);
    return stored === "light" || stored === "dark" ? stored : "system";
  } catch {
    return "system";
  }
}

/**
 * Stores the choice and applies it to the page. Storage can be blocked, as
 * in some private windows; the choice then lasts until the page reloads.
 */
function applyThemeChoice(choice: ThemeChoice) {
  const root = document.documentElement;
  if (choice === "system") delete root.dataset.theme;
  else root.dataset.theme = choice;
  try {
    if (choice === "system") localStorage.removeItem(themeStorageKey);
    else localStorage.setItem(themeStorageKey, choice);
  } catch {
    // Nothing to do: the page already shows the choice.
  }
}

function darkMedia(): MediaQueryList | null {
  return typeof window.matchMedia === "function" ? window.matchMedia(darkQuery) : null;
}

function subscribeToSystemTheme(onChange: () => void) {
  const media = darkMedia();
  media?.addEventListener("change", onChange);
  return () => media?.removeEventListener("change", onChange);
}

function systemPrefersDark() {
  return darkMedia()?.matches ?? false;
}

// The choice every useTheme shares, read once, so that the Account menu's
// radios and the Account page's switch show the same one. Storage can be
// blocked, so it's kept here rather than read back.
let shared: ThemeChoice | undefined;
const listeners = new Set<() => void>();

function sharedChoice() {
  shared ??= readThemeChoice();
  return shared;
}

function subscribeToChoice(onChange: () => void) {
  listeners.add(onChange);
  return () => {
    listeners.delete(onChange);
  };
}

/** Forgets the shared choice, so the next read is from storage. For tests. */
export function resetThemeChoice() {
  shared = undefined;
}

/**
 * The theme choice, a setter that stores and applies it, and the theme it
 * resolves to, which follows the browser while the choice is System. Every
 * component that asks sees the same choice.
 */
export function useTheme() {
  const choice = useSyncExternalStore(subscribeToChoice, sharedChoice);
  const systemDark = useSyncExternalStore(subscribeToSystemTheme, systemPrefersDark);
  const setChoice = useCallback((next: ThemeChoice) => {
    applyThemeChoice(next);
    shared = next;
    listeners.forEach((listener) => {
      listener();
    });
  }, []);
  const resolved: "light" | "dark" = choice === "system" ? (systemDark ? "dark" : "light") : choice;
  return { choice, setChoice, resolved };
}
