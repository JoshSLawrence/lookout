import { readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

import { bugReportURL, projectLinks } from "./projectLinks";

// The bug link opens a public GitHub issue, so it may carry the Lookout
// version and nothing else.

function queryKeys(url: string) {
  return [...new URL(url).searchParams.keys()].sort();
}

describe("bugReportURL", () => {
  it("opens the bug report form with the version filled in", () => {
    expect(bugReportURL("0.4.1")).toBe(
      "https://github.com/JoshSLawrence/lookout-v3/issues/new?template=bug_report.yml&version=0.4.1",
    );
  });

  it("carries the template and the version, and nothing else", () => {
    expect(queryKeys(bugReportURL("0.4.1"))).toEqual(["template", "version"]);
    expect(queryKeys(bugReportURL(undefined))).toEqual(["template"]);
    expect(bugReportURL(undefined)).toBe(
      "https://github.com/JoshSLawrence/lookout-v3/issues/new?template=bug_report.yml",
    );
  });

  it.each(["dev", "1.2.3-rc.1+build.5", "0.4.1", "a".repeat(40)])(
    "keeps the plain version %s",
    (version) => {
      expect(new URL(bugReportURL(version)).searchParams.get("version")).toBe(version);
    },
  );

  it.each([
    "https://lookout.contoso.example",
    "0.4.1&title=contoso",
    "0.4.1#contoso",
    "0.4.1?org=contoso",
    "a b",
    "",
    "a".repeat(41),
    "0.4.1\n",
  ])("leaves out %j, which isn't a plain version", (version) => {
    expect(queryKeys(bugReportURL(version))).toEqual(["template"]);
    expect(bugReportURL(version)).not.toContain("contoso");
  });

  it("is the same wherever it's built from", () => {
    // It reads nothing from the page: not its address, not the Organization.
    const before = bugReportURL("0.4.1");
    window.history.pushState(
      {},
      "",
      "/o/contoso-payments/app-registrations/2b7c1e8a-3f4d-4c5e-9a6b-7c8d9e0f1a2b?team=1",
    );
    try {
      expect(bugReportURL("0.4.1")).toBe(before);
      expect(bugReportURL("0.4.1")).not.toMatch(/contoso|2b7c1e8a|team/);
    } finally {
      window.history.pushState({}, "", "/");
    }
  });
});

describe("the bug report form", () => {
  const form = readFileSync(
    join(import.meta.dirname, "../../.github/ISSUE_TEMPLATE/bug_report.yml"),
    "utf8",
  );

  it("is the template the link names", () => {
    expect(new URL(bugReportURL("0.4.1")).searchParams.get("template")).toBe("bug_report.yml");
  });

  it("has a version input, which the link's version parameter fills in", () => {
    // GitHub fills an issue form's field from the query parameter named
    // after the field's id.
    expect(form).toMatch(/^ {2}- type: input\n {4}id: version\n/m);
  });
});

describe("projectLinks", () => {
  it("point at the Lookout repository on GitHub", () => {
    for (const url of Object.values(projectLinks)) {
      expect(url.startsWith("https://github.com/JoshSLawrence/lookout-v3")).toBe(true);
    }
  });
});
