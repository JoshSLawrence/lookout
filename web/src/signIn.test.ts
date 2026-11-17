import { describe, expect, it, vi } from "vitest";

import {
  autoSignInGuardMs,
  claimAutoSignIn,
  clearAutoSignInGuard,
  clearSignedOut,
  markSignedOut,
  maxReturnToLength,
  publicOriginURL,
  returnToPath,
  signedOutHere,
  signInURL,
} from "./signIn";

const publicBaseUrl = "https://lookout.contoso.example";

describe("publicOriginURL", () => {
  it("keeps the path and query, and drops the fragment", () => {
    expect(publicOriginURL("http://127.0.0.1:8080/o/contoso/teams?x=1#top", publicBaseUrl)).toBe(
      "https://lookout.contoso.example/o/contoso/teams?x=1",
    );
  });

  it("stays on the public origin", () => {
    expect(publicOriginURL("https://lookout.contoso.example/account", publicBaseUrl)).toBe(
      undefined,
    );
  });

  it.each([
    ["another scheme", "http://lookout.contoso.example/account"],
    ["another port", "https://lookout.contoso.example:8443/account"],
    ["another host", "https://localhost/account"],
  ])("moves from %s", (_, current) => {
    expect(publicOriginURL(current, publicBaseUrl)).toBe("https://lookout.contoso.example/account");
  });

  it("never leaves the public origin, whatever the path", () => {
    for (const current of [
      "http://127.0.0.1:8080//evil.example/x",
      "http://127.0.0.1:8080/%2F%2Fevil.example",
      "http://127.0.0.1:8080/\\evil.example",
      "http://127.0.0.1:8080/@evil.example",
      "http://127.0.0.1:8080/?next=https://evil.example",
    ]) {
      const target = publicOriginURL(current, publicBaseUrl);
      expect(target, current).toBeDefined();
      expect(new URL(target ?? "").origin, current).toBe(publicBaseUrl);
    }
  });

  it("ignores a public base URL that isn't an http(s) URL", () => {
    expect(publicOriginURL("http://127.0.0.1:8080/", "")).toBe(undefined);
    expect(publicOriginURL("http://127.0.0.1:8080/", "javascript:alert(1)")).toBe(undefined);
  });
});

describe("claimAutoSignIn", () => {
  it("signs in automatically once, then not again within a minute", () => {
    expect(claimAutoSignIn({}, 1_000_000)).toBe(true);
    expect(claimAutoSignIn({}, 1_000_000 + autoSignInGuardMs - 1)).toBe(false);
  });

  it("signs in automatically again after a minute", () => {
    expect(claimAutoSignIn({}, 1_000_000)).toBe(true);
    expect(claimAutoSignIn({}, 1_000_000 + autoSignInGuardMs)).toBe(true);
  });

  it("signs in automatically again once sign-in has worked", () => {
    expect(claimAutoSignIn({}, 1_000_000)).toBe(true);
    clearAutoSignInGuard();
    expect(claimAutoSignIn({}, 1_000_001)).toBe(true);
  });

  it("doesn't after Sign out, or with an error to show", () => {
    expect(claimAutoSignIn({ signedOut: true })).toBe(false);
    expect(claimAutoSignIn({ error: "expired" })).toBe(false);
    expect(claimAutoSignIn({ notice: "sign_in_approved" })).toBe(false);
    // Neither used up the attempt.
    expect(claimAutoSignIn({})).toBe(true);
  });

  it("doesn't without sessionStorage, which guards against loops", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    expect(claimAutoSignIn({})).toBe(false);
  });

  it("doesn't when it can't record the attempt", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    expect(claimAutoSignIn({})).toBe(false);
  });

  it("doesn't once Sign out has started, until sign-in works again", () => {
    markSignedOut();
    expect(signedOutHere()).toBe(true);
    expect(claimAutoSignIn({})).toBe(false);
    clearAutoSignInGuard();
    expect(signedOutHere()).toBe(false);
    expect(claimAutoSignIn({})).toBe(true);
  });

  it("signs in automatically again when Sign out fails", () => {
    markSignedOut();
    clearSignedOut();
    expect(claimAutoSignIn({})).toBe(true);
  });

  it("ignores an attempt recorded in the future", () => {
    sessionStorage.setItem("lookout.autoSignInAt", String(2_000_000));
    expect(claimAutoSignIn({}, 1_000_000)).toBe(true);
  });
});

describe("returnToPath", () => {
  it.each([
    "/account",
    "/o/contoso",
    "/o/contoso/teams/0b6f3c1e-1d2a-4b5c-8d9e-0f1a2b3c4d5e",
    "/o/contoso/app-registrations?status=expiring&q=a%2Fb",
    "/apis",
    `/${"a".repeat(maxReturnToLength - 1)}`,
  ])("keeps %s", (path) => {
    expect(returnToPath(path)).toBe(path);
  });

  it.each([
    ["not a string", 42],
    ["empty", ""],
    ["the home page", "/"],
    ["the home page with a query", "/?x=1"],
    ["relative", "o/contoso"],
    ["too long", `/${"a".repeat(maxReturnToLength)}`],
    ["an absolute URL", "https://evil.example/"],
    ["a javascript URL", "javascript:alert(1)"],
    ["scheme-relative", "//evil.example"],
    ["slash backslash", "/\\evil.example"],
    ["a backslash", "/o\\contoso"],
    ["a double slash in the path", "/o//contoso"],
    ["a double slash in the query", "/o/contoso?next=//evil.example"],
    ["a tab", "/\t/evil.example"],
    ["a newline", "/o/contoso\n"],
    ["a space", "/o/con toso"],
    ["a Unicode slash", "/\u2215evil.example"],
    ["the API", "/api/v1/me"],
    ["the API, upper case", "/API"],
    ["the sign-in page", "/sign-in?error=failed"],
  ])("drops %s", (_, value) => {
    expect(returnToPath(value)).toBeUndefined();
  });
});

describe("signInURL", () => {
  it("adds the return-to page", () => {
    expect(signInURL("/o/contoso/teams?tab=1")).toBe(
      "/api/v1/auth/login?returnTo=%2Fo%2Fcontoso%2Fteams%3Ftab%3D1",
    );
  });

  it("starts sign-in without one it can't return to", () => {
    expect(signInURL()).toBe("/api/v1/auth/login");
    expect(signInURL("//evil.example")).toBe("/api/v1/auth/login");
  });
});
