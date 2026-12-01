import { describe, expect, it } from "vitest";

import type { ExtraAddressSettings } from "./api/client";
import {
  narrowingTitle,
  narrows,
  orList,
  savedBlockedNote,
  sameDomains,
  settingsKeys,
  settingsValues,
} from "./extraAddressSettings";

const saved: ExtraAddressSettings = {
  anyDomain: false,
  domains: ["contoso.example", "fabrikam.example"],
  notificationContact: null,
  suggestions: [],
  senderDomain: "contoso.example",
  version: 4,
};

/** The form's values: what's saved, with these changes laid over it. */
function values(
  s: ExtraAddressSettings,
  change: { anyDomain?: boolean; domains?: string[]; contact?: string },
) {
  const k = settingsKeys;
  return {
    ...settingsValues(s),
    ...(change.anyDomain === undefined ? {} : { [k.anyDomain]: change.anyDomain }),
    ...(change.domains === undefined ? {} : { [k.domains]: change.domains }),
    ...(change.contact === undefined ? {} : { [k.contact]: change.contact }),
  };
}

describe("What a change to the Allowed domains narrows", () => {
  it("is nothing for an added domain, Any domain turned on, or the Notification contact", () => {
    expect(narrows(saved, values(saved, { domains: [...saved.domains, "tailspin.example"] }))).toBe(
      false,
    );
    expect(narrows(saved, values(saved, { anyDomain: true, domains: [] }))).toBe(false);
    expect(narrows(saved, values(saved, { contact: "lookout-admins@contoso.example" }))).toBe(
      false,
    );
  });

  it("is a removed domain, or Any domain turned off, however else the list changed", () => {
    expect(
      narrows(saved, values(saved, { domains: ["tailspin.example", "contoso.example"] })),
    ).toBe(true);
    const any = { ...saved, anyDomain: true };
    expect(narrows(any, values(any, { anyDomain: false }))).toBe(true);
  });

  it("names it in the question's title", () => {
    expect(narrowingTitle(saved, values(saved, { domains: ["contoso.example"] }))).toBe(
      "Remove fabrikam.example?",
    );
    expect(narrowingTitle(saved, values(saved, { domains: [] }))).toBe(
      "Remove contoso.example and fabrikam.example?",
    );
    const any = { ...saved, anyDomain: true };
    expect(narrowingTitle(any, values(any, { anyDomain: false }))).toBe("Turn off Any domain?");
    expect(narrowingTitle(any, values(any, { anyDomain: false, domains: [] }))).toBe(
      "Turn off Any domain and remove contoso.example and fabrikam.example?",
    );
    const four = { ...saved, domains: ["a.example", "b.example", "c.example", "d.example"] };
    expect(narrowingTitle(four, values(four, { domains: [] }))).toBe("Remove 4 domains?");
    const three = { ...saved, domains: ["a.example", "b.example", "c.example"] };
    expect(narrowingTitle(three, values(three, { domains: [] }))).toBe(
      "Remove a.example, b.example and c.example?",
    );
  });
});

describe("The helpers' words and comparisons", () => {
  it("compares domains as a set", () => {
    expect(sameDomains(["a", "b"], ["b", "a"])).toBe(true);
    expect(sameDomains(["a", "b"], ["a"])).toBe(false);
    expect(sameDomains(["a", "a"], ["a", "b"])).toBe(false);
    expect(sameDomains(["a", "b"], ["a", "a"])).toBe(false);
  });

  it("says how many extra addresses a save blocked, if any", () => {
    expect(savedBlockedNote(0)).toBeNull();
    expect(savedBlockedNote(1)).toBe(
      "1 extra address now gets nothing until their domains are allowed again.",
    );
    expect(savedBlockedNote(3)).toBe(
      "3 extra addresses now get nothing until their domains are allowed again.",
    );
  });

  it("lists addresses with or", () => {
    expect(orList(["a"])).toBe("a");
    expect(orList(["a", "b"])).toBe("a or b");
    expect(orList(["a", "b", "c"])).toBe("a, b or c");
  });
});
