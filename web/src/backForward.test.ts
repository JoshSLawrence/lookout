import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";

import { describe, expect, it } from "vitest";

// Back and Forward (docs/design/direction.md §3): a tab a person chooses
// opens a history entry. ESLint stops a navigation in place of an entry
// outside useUrlTab and useReplaceSearch; this stops a page's local tabs
// from being kept anywhere but the URL, as the Team page's once were.

const src = import.meta.dirname;

/** Every component file, less tests, the gallery and the components the pages build from. */
function componentFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) {
      return ["dev", "ui", "test"].includes(entry.name) ? [] : componentFiles(path);
    }
    return entry.name.endsWith(".tsx") && !entry.name.endsWith(".test.tsx") ? [path] : [];
  });
}

/** Whether a file opens a tab of its own: Tabs, or a TabbedPage, that it tells which to open. */
function opensTabs(source: string): boolean {
  return (
    (/<Tabs\b/.test(source) && /\bonValueChange=/.test(source)) ||
    (/<TabbedPage\b/.test(source) && /\bonOpen=/.test(source))
  );
}

describe("a page's own tabs", () => {
  const files = componentFiles(src).filter((f) => !f.endsWith("TabbedPage.tsx"));
  const withTabs = files.filter((f) => opensTabs(readFileSync(f, "utf8")));

  it("are found, so the check below checks something", () => {
    expect(withTabs.map((f) => relative(src, f)).sort()).toEqual(
      expect.arrayContaining([
        "pages/org/AppRegistrationPage.tsx",
        "pages/org/EntraTenantPage.tsx",
        "pages/org/KeyVaultConnectionPage.tsx",
        "pages/org/MembersPage.tsx",
        "pages/org/RequestsPage.tsx",
        "pages/org/TeamPage.tsx",
      ]),
    );
  });

  it.each(withTabs.map((f) => [relative(src, f), f]))(
    "%s opens them through useUrlTab, which keeps them in the URL",
    (_, file) => {
      expect(readFileSync(file, "utf8")).toMatch(/\buseUrlTab\(/);
    },
  );
});
