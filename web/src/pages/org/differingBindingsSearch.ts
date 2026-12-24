import type { DifferingBindingFilters } from "../../api/client";
import { differsOptions } from "../../bulkBindings";
import { cutToMaxLength } from "../../search";

/**
 * The search and filters of the list of Rotation bindings that differ from
 * the current defaults, as they live in the URL, named as the API names
 * them. Without differs, any value.
 */
export type DifferingBindingsSearch = DifferingBindingFilters;

const uuid = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;

/**
 * Keeps only what the API would accept in a URL's search, and drops the
 * rest, so a mistyped link shows the list rather than an error.
 */
export function validateDifferingBindingsSearch(
  search: Record<string, unknown>,
): DifferingBindingsSearch {
  const out: DifferingBindingsSearch = {};
  if (typeof search.q === "string" || typeof search.q === "number") {
    const q = cutToMaxLength(String(search.q)).trim();
    if (q) out.q = q;
  }
  if (typeof search.teamId === "string" && uuid.test(search.teamId)) out.teamId = search.teamId;
  const differs = differsOptions.find(([d]) => d === search.differs)?.[0];
  if (differs !== undefined && differs !== "any") out.differs = differs;
  return out;
}
