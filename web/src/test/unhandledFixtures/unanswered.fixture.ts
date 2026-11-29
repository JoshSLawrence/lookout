import { describe, expect, it } from "vitest";

const ignore = () => undefined;

describe("unanswered", () => {
  it("leaves a request it doesn't wait for", () => {
    void fetch("https://lookout.example/api/v1/unanswered?from=test").catch(ignore);
  });

  it("makes none", () => {
    expect(true).toBe(true);
  });
});
