import { describe, expect, it } from "vitest";

import type { KeyVaultConnection } from "./api/client";
import { sortConnections } from "./keyVaultConnections";
import { id, writer } from "./test/keyVaultConnections";

describe("the Key Vault connections table's order", () => {
  const named = (n: number, displayName: string, health: KeyVaultConnection["health"]) =>
    writer({ id: id(n), displayName, health });

  it("puts those failing or retrying first, then the rest, each by name", () => {
    const order = sortConnections([
      named(1, "contoso reader", "healthy"),
      named(2, "Adatum writer", "unknown"),
      named(3, "Wide World", "not_tested"),
      named(4, "Tailspin", "retrying"),
      named(5, "Northwind", "failing"),
      named(6, "alpine", "failing"),
      named(7, "Fabrikam", "healthy"),
    ]).map((c) => c.displayName);
    expect(order).toEqual([
      "alpine",
      "Northwind",
      "Tailspin",
      "Adatum writer",
      "contoso reader",
      "Fabrikam",
      "Wide World",
    ]);
  });

  it("leaves what it's given as it was", () => {
    const given = [named(1, "B", "healthy"), named(2, "A", "failing")];
    sortConnections(given);
    expect(given.map((c) => c.displayName)).toEqual(["B", "A"]);
  });
});
