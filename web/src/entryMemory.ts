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
 *
 * A filter, which changes the entry it's on, gives the entry a new key:
 * EntryMemory.replaced moves each memory's value there, so it's still one
 * entry, and filters don't push older entries out.
 */
export class EntryMemory<V> {
  static readonly #all = new Set<EntryMemory<unknown>>();

  /** Moves every memory's value for an entry to the key it has once replaced. */
  static replaced(from: string, to: string) {
    if (from === to) return;
    for (const memory of EntryMemory.#all) memory.#move(from, to);
  }

  readonly #entries = new Map<string, V>();

  constructor() {
    EntryMemory.#all.add(this);
  }

  #move(from: string, to: string) {
    const value = this.#entries.get(from);
    if (value === undefined) return;
    this.#entries.delete(from);
    if (!this.#entries.has(to)) this.set(to, value);
  }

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
