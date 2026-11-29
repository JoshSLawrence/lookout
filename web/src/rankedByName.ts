/**
 * The items by rank, lowest first, and by name within each rank, ignoring
 * case: the order of a table that lists what needs attention first, such
 * as the Entra tenants and the Key Vault connections.
 */
export function rankedByName<T>(
  items: readonly T[],
  rank: (item: T) => number,
  name: (item: T) => string,
): T[] {
  return [...items].sort(
    (a, b) =>
      rank(a) - rank(b) || name(a).localeCompare(name(b), undefined, { sensitivity: "base" }),
  );
}
