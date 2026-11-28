import { useSyncExternalStore } from "react";

import { defaultPalette, palettes, type PaletteId } from "./palettes";

/**
 * The colour scheme, a palette in the code, per browser: data-palette on
 * <html>, or the default's when it has none. The inline script in
 * index.html applies the stored one before first paint, with its favicon;
 * keep the two in step. Every component that asks sees the same one, and
 * changes with it.
 */

export const paletteStorageKey = "lookout-palette";

const listeners = new Set<() => void>();

export function isPalette(value: unknown): value is PaletteId {
  return palettes.some((p) => p.id === value);
}

/** The palette on the page: its own, or the default for none or an unknown one. */
export function currentPalette(): PaletteId {
  const shown = document.documentElement.dataset.palette;
  return isPalette(shown) ? shown : defaultPalette;
}

/** The browser tab's SVG icon, which index.html gives the default's mark. */
function favicon() {
  return document.querySelector<HTMLLinkElement>('link[rel="icon"][type="image/svg+xml"]');
}

/**
 * Shows the palette on the page, with its favicon, and stores it. The
 * default needs no attribute and nothing stored. Storage can be blocked, as
 * in some private windows; the choice then lasts until the page reloads.
 */
export function setPalette(id: PaletteId) {
  const root = document.documentElement;
  if (id === defaultPalette) delete root.dataset.palette;
  else root.dataset.palette = id;
  const icon = favicon();
  const href = palettes.find((p) => p.id === id)?.favicon;
  if (icon && href) icon.setAttribute("href", href);
  try {
    if (id === defaultPalette) localStorage.removeItem(paletteStorageKey);
    else localStorage.setItem(paletteStorageKey, id);
  } catch {
    // Nothing to do: the page already shows the choice.
  }
  listeners.forEach((listener) => {
    listener();
  });
}

/**
 * Forgets a stored name that isn't a palette, such as one left by a scheme
 * since removed. The no-flash script already ignored it, so the page shows
 * the default; this keeps it from being read again. Run as the app starts.
 */
export function forgetUnknownPalette() {
  try {
    const stored = localStorage.getItem(paletteStorageKey);
    if (stored !== null && (!isPalette(stored) || stored === defaultPalette)) {
      localStorage.removeItem(paletteStorageKey);
    }
  } catch {
    // Storage is blocked: there's nothing stored to forget.
  }
}

function subscribe(onChange: () => void) {
  listeners.add(onChange);
  return () => {
    listeners.delete(onChange);
  };
}

/** The palette on the page, and a setter that shows and stores another. */
export function usePalette() {
  const palette = useSyncExternalStore(subscribe, currentPalette);
  return { palette, setPalette };
}
