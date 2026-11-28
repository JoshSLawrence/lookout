import { useSyncExternalStore } from "react";

import { defaultPalette, palettes, type PaletteId } from "./palettes";

/**
 * The colour scheme the page shows, a palette in the code: data-palette on
 * <html>, or the default's when it has none. Every component that asks sees
 * the same one, and changes with it.
 */

const listeners = new Set<() => void>();

export function isPalette(value: unknown): value is PaletteId {
  return palettes.some((p) => p.id === value);
}

/** The palette on the page: its own, or the default for none or an unknown one. */
export function currentPalette(): PaletteId {
  const shown = document.documentElement.dataset.palette;
  return isPalette(shown) ? shown : defaultPalette;
}

/** Shows the palette on the page. The default needs no attribute. */
export function setPalette(id: PaletteId) {
  const root = document.documentElement;
  if (id === defaultPalette) delete root.dataset.palette;
  else root.dataset.palette = id;
  listeners.forEach((listener) => {
    listener();
  });
}

function subscribe(onChange: () => void) {
  listeners.add(onChange);
  return () => {
    listeners.delete(onChange);
  };
}

/** The palette on the page, and a setter that shows another. */
export function usePalette() {
  const palette = useSyncExternalStore(subscribe, currentPalette);
  return { palette, setPalette };
}
