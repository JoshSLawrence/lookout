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

/** The props that show and open a tab, on each component that shows tabs. */
const props: Record<string, { shown: string; opens: string }> = {
  Tabs: { shown: "value", opens: "onValueChange" },
  TabbedPage: { shown: "open", opens: "onOpen" },
};

/** A set of tabs in a file: where it is, and the source of the props that show and open its tab. */
interface TabSet {
  at: string;
  shown?: string;
  opens?: string;
  /** Whether what it shows comes from the tab in the URL, which useUrlTab gives. */
  fromUrl: boolean;
}

/** Whether node calls the function named name, anywhere within it. */
function calls(node: ts.Node, name: string): boolean {
  if (
    ts.isCallExpression(node) &&
    ts.isIdentifier(node.expression) &&
    node.expression.text === name
  ) {
    return true;
  }
  return ts.forEachChild(node, (child) => calls(child, name) || undefined) ?? false;
}

/** Whether the file declares a useOpenTab of its own that takes the tab from useUrlTab. */
function hasOwnUseOpenTab(source: ts.SourceFile): boolean {
  return source.statements.some(
    (s) => ts.isFunctionDeclaration(s) && s.name?.text === "useOpenTab" && calls(s, "useUrlTab"),
  );
}

/**
 * The names a component gives the tab in the URL, within scope, the
 * component: what it takes from useUrlTab, or from the file's own
 * useOpenTab, when it takes the tab from useUrlTab.
 */
function urlTabNames(scope: ts.Node, ownUseOpenTab: boolean): Set<string> {
  const names = new Set<string>();
  const visit = (node: ts.Node) => {
    if (
      ts.isVariableDeclaration(node) &&
      node.initializer &&
      ts.isCallExpression(node.initializer) &&
      ts.isIdentifier(node.initializer.expression)
    ) {
      const called = node.initializer.expression.text;
      if (called === "useUrlTab" || (called === "useOpenTab" && ownUseOpenTab)) {
        const [first] = ts.isArrayBindingPattern(node.name) ? node.name.elements : [];
        if (first && ts.isBindingElement(first) && ts.isIdentifier(first.name)) {
          names.add(first.name.text);
        }
        if (ts.isObjectBindingPattern(node.name)) {
          for (const element of node.name.elements) {
            const key = element.propertyName ?? element.name;
            if (ts.isIdentifier(key) && key.text === "tab" && ts.isIdentifier(element.name)) {
              names.add(element.name.text);
            }
          }
        }
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(scope);
  return names;
}

/** The component node is in: its outermost enclosing function, or the file. */
function componentOf(node: ts.Node): ts.Node {
  let component: ts.Node = node.getSourceFile();
  for (let up = node.parent as ts.Node | undefined; up; up = up.parent) {
    if (ts.isFunctionLike(up)) component = up;
  }
  return component;
}

/** Whether an expression reads any of names. */
function reads(node: ts.Node, names: Set<string>): boolean {
  if (ts.isIdentifier(node) && names.has(node.text)) return true;
  return ts.forEachChild(node, (child) => reads(child, names) || undefined) ?? false;
}

/** Each set of tabs in a file: Tabs, or a TabbedPage, with what shows and opens its tab. */
function tabSets(name: string, text: string): TabSet[] {
  const source = ts.createSourceFile(name, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  const ownUseOpenTab = hasOwnUseOpenTab(source);
  const found: TabSet[] = [];
  const visit = (node: ts.Node) => {
    if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
      const wanted = props[node.tagName.getText(source)];
      if (wanted) {
        const line = source.getLineAndCharacterOfPosition(node.getStart(source)).line + 1;
        const set: TabSet = { at: `${name}:${String(line)}`, fromUrl: false };
        for (const attribute of node.attributes.properties) {
          if (!ts.isJsxAttribute(attribute) || !attribute.initializer) continue;
          const prop = attribute.name.getText(source);
          if (prop === wanted.opens) set.opens = attribute.initializer.getText(source);
          if (prop === wanted.shown) {
            set.shown = attribute.initializer.getText(source);
            set.fromUrl = reads(
              attribute.initializer,
              urlTabNames(componentOf(node), ownUseOpenTab),
            );
          }
        }
        // A TabbedPage with no open tab of its own has routed tabs, links
        // that open entries as any link does.
        const routed = wanted === props.TabbedPage && set.shown === undefined;
        if (!routed) found.push(set);
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(source);
  return found;
}

/**
 * Whether a set of tabs keeps its tab in the URL: it shows the URL's tab,
 * from useUrlTab, and opens one with useUrlTab's openTab. A handler that
 * opens the tab with openTab and keeps something in the page's state too
 * passes: that's beyond what this reads.
 */
function inUrl(set: TabSet): boolean {
  return set.fromUrl && set.opens !== undefined && /\bopenTab\b/.test(set.opens);
}

describe("a page's own tabs", () => {
  const files = componentFiles(src).filter((f) => !f.endsWith("TabbedPage.tsx"));
  const sets = files.flatMap((f) => tabSets(relative(src, f), readFileSync(f, "utf8")));

  it("are found, so the check below checks something", () => {
    const pages = new Set(sets.map((t) => t.at.replace(/:\d+$/, "")));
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

  it.each(sets.map((t) => [t.at, t]))(
    "%s shows the tab in the URL, and opens one with useUrlTab's openTab",
    (_, set) => {
      expect(inUrl(set)).toBe(true);
    },
  );

  it("fails tabs kept in a page's state, opened or not", () => {
    const page = `
      function Page() {
        const [tab, openTab] = useUrlTab(search.tab, "members");
        const [view, setView] = useState("list");
        return (
          <>
            <Tabs value={tab} onValueChange={(v) => { openTab(v); }} tabs={[]} />
            <Tabs value={view} onValueChange={setView} tabs={[]} />
            <Tabs defaultValue="list" tabs={[]} />
            <Tabs value={view} onValueChange={(v) => { openTab(v); }} tabs={[]} />
            <TabbedPage title="Email" tabs={<Link to="/" />}><Outlet /></TabbedPage>
            <Dialog onOpen={() => undefined} />
          </>
        );
      }`;
    expect(tabSets("page.tsx", page).map(inUrl)).toEqual([true, false, false, false]);
  });

  it("reads each component's own names, not another's in the same file", () => {
    const file = `
      function Page() {
        const [tab, openTab] = useUrlTab(search.tab, "members");
        return <Tabs value={tab} onValueChange={(v) => { openTab(v); }} tabs={[]} />;
      }
      function Panel({ openTab }) {
        const [tab] = useState("list");
        return <Tabs value={tab} onValueChange={(v) => { openTab(v); }} tabs={[]} />;
      }`;
    expect(tabSets("page.tsx", file).map(inUrl)).toEqual([true, false]);
  });
});
