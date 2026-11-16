import { useCallback, useState, useSyncExternalStore } from "react";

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

/**
 * The theme choice, a setter that stores and applies it, and the theme it
 * resolves to, which follows the browser while the choice is System.
 */
export function useTheme() {
  const [choice, setChoiceState] = useState(readThemeChoice);
  const systemDark = useSyncExternalStore(subscribeToSystemTheme, systemPrefersDark);
  const setChoice = useCallback((next: ThemeChoice) => {
    applyThemeChoice(next);
    setChoiceState(next);
  }, []);
  const resolved: "light" | "dark" = choice === "system" ? (systemDark ? "dark" : "light") : choice;
  return { choice, setChoice, resolved };
}
