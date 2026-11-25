import { describe, expect, it } from "vitest";

import { validateAppRegistrationSearch } from "./appRegistrationSearch";

const binding = "b1b1b1b1-0000-4000-8000-000000000001";

describe("validateAppRegistrationSearch", () => {
  it.each(["client-secrets", "certificates", "details", "activity"])("keeps the tab %s", (tab) => {
    expect(validateAppRegistrationSearch({ tab, other: "x" })).toEqual({ tab });
  });

  it.each([{}, { tab: "bindings" }, { tab: "notes" }, { tab: 3 }, { binding: "" }, { binding: 3 }])(
    "opens Rotation bindings for %j",
    (search) => {
      expect(validateAppRegistrationSearch(search)).toEqual({});
    },
  );

  it("keeps a binding's ID, which opens its tab whatever the tab says", () => {
    expect(validateAppRegistrationSearch({ binding, tab: "details" })).toEqual({ binding });
  });
});
