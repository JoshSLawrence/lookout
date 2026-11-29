import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";

import ts from "typescript";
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

/** The prop that opens a tab, on each component that shows tabs. */
const opens: Record<string, string> = { Tabs: "onValueChange", TabbedPage: "onOpen" };

/**
 * Each place a file opens a tab of its own: the source of the handler it
 * gives Tabs or a TabbedPage, with where it is.
 */
function tabHandlers(name: string, text: string): { at: string; handler: string }[] {
  const source = ts.createSourceFile(name, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  const found: { at: string; handler: string }[] = [];
  const visit = (node: ts.Node) => {
    if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
      const prop = opens[node.tagName.getText(source)];
      for (const attribute of node.attributes.properties) {
        if (
          prop !== undefined &&
          ts.isJsxAttribute(attribute) &&
          attribute.name.getText(source) === prop &&
          attribute.initializer
        ) {
          const line = source.getLineAndCharacterOfPosition(attribute.getStart(source)).line + 1;
          found.push({
            at: `${name}:${String(line)}`,
            handler: attribute.initializer.getText(source),
          });
        }
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(source);
  return found;
}

describe("a page's own tabs", () => {
  const files = componentFiles(src).filter((f) => !f.endsWith("TabbedPage.tsx"));
  const handlers = files.flatMap((f) => tabHandlers(relative(src, f), readFileSync(f, "utf8")));

  it("are found, so the check below checks something", () => {
    const pages = new Set(handlers.map((h) => h.at.replace(/:\d+$/, "")));
    expect([...pages].sort()).toEqual(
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

  it.each(handlers.map((h) => [h.at, h.handler]))(
    "%s opens them through useUrlTab's openTab, which keeps them in the URL",
    (_, handler) => {
      expect(handler).toMatch(/\bopenTab\b/);
    },
  );

  it("finds each set of tabs in a file, so a second kept in a page's state fails", () => {
    const page = `
      <Tabs value={tab} onValueChange={(v) => { openTab(v); }} tabs={[]} />
      <Tabs value={view} onValueChange={setView} tabs={[]} />
      <Dialog onOpen={() => undefined} />`;
    const found = tabHandlers("page.tsx", page).map((h) => /\bopenTab\b/.test(h.handler));
    expect(found).toEqual([true, false]);
  });
});
