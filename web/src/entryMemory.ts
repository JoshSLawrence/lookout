import type { ParsedLocation } from "@tanstack/react-router";

/** How many history entries' views are remembered; the least recent go first. */
export const REMEMBERED_ENTRIES = 50;

/**
 * The key of a history entry, as the router keys it: the one the router's
 * history gives each entry, or the address where there's none yet.
 */
export function entryKey(location: Pick<ParsedLocation, "state" | "href">): string {
  return location.state.__TSR_key ?? location.href;
}

/**
 * How a page was left, by its history entry's key, for the last
 * REMEMBERED_ENTRIES entries: in memory only, for as long as the tab's page
 * lives. Nothing goes in browser storage, so a reload, or a new tab, starts
 * afresh (direction.md §3, Back and Forward).
 */
export class EntryMemory<V> {
  readonly #entries = new Map<string, V>();

  get(key: string): V | undefined {
    return this.#entries.get(key);
  }

  has(key: string): boolean {
    return this.#entries.has(key);
  }

  /** Remembers value for the entry, as its most recent, forgetting the least recent past the limit. */
  set(key: string, value: V) {
    this.#entries.delete(key);
    this.#entries.set(key, value);
    for (const oldest of this.#entries.keys()) {
      if (this.#entries.size <= REMEMBERED_ENTRIES) break;
      this.#entries.delete(oldest);
    }
  }

  get size() {
    return this.#entries.size;
  }
}
