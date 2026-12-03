import { describe, expect, it } from "vitest";

import { MAX_MEMBER_SEARCH_LENGTH, validateMembersSearch } from "./membersSearch";

describe("validateMembersSearch", () => {
  it("keeps Invitations, with its own search", () => {
    expect(validateMembersSearch({ tab: "invitations" })).toEqual({ tab: "invitations" });
    expect(validateMembersSearch({ tab: "invitations", q: " avery@contoso " })).toEqual({
      tab: "invitations",
      q: "avery@contoso",
    });
    expect(validateMembersSearch({ tab: "invitations", q: "  " })).toEqual({ tab: "invitations" });
  });

  it("keeps the Members tab's search, trimmed and cut to the box's length", () => {
    expect(validateMembersSearch({ q: "  Avery " })).toEqual({ q: "Avery" });
    expect(validateMembersSearch({ q: 2026 })).toEqual({ q: "2026" });
    expect(validateMembersSearch({ q: "a".repeat(300) }).q).toHaveLength(MAX_MEMBER_SEARCH_LENGTH);
  });

  it.each([{}, { q: "" }, { q: "   " }, { q: true }, { tab: "members" }, { tab: "x" }])(
    "opens Members without a search for %j",
    (search) => {
      expect(validateMembersSearch(search)).toEqual({});
    },
  );
});
