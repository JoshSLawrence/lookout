import js from "@eslint/js";
import prettier from "eslint-config-prettier";
import reactHooks from "eslint-plugin-react-hooks";
import reactRefresh from "eslint-plugin-react-refresh";
import { defineConfig, globalIgnores } from "eslint/config";
import globals from "globals";
import tseslint from "typescript-eslint";

import lookout from "./eslint/noInstantSave.js";

// A Tailwind colour utility with a palette colour, such as bg-stone-100 or
// text-white, as an esquery regex.
const rawPaletteClass =
  "/\\b(?:bg|text|border(?:-[xytrblse])?|ring(?:-offset)?|divide|outline|from|via|to|fill|stroke|decoration|placeholder|caret|accent)-(?:white|black|(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-\\d+)\\b/";

// An underline that only shows on hover hides a link from touch, and from
// anyone not hovering.
const hoverUnderline = "/\\bhover:underline\\b/";

// A name cut at a fixed or maximum width (docs/design/direction.md, Names):
// a class string with a width or maximum width, w-* or max-w-*, and
// truncate, text-ellipsis or line-clamp-* (or line-clamp-[N]), in either
// order, either with ! for important before or after. full, none, 0, auto,
// fit, min, max, screen, px, dvw, svw and lvw aren't a width of a name's
// own. It reads the code as written, so it doesn't catch the classes in
// separate strings, as in cx("max-w-32", "truncate").
const cutName =
  "/(?=.*(?:^|[\\s:])!?(?:max-)?w-(?!(?:full|none|0|auto|fit|min|max|screen|px|dvw|svw|lvw)\\b))(?=.*(?:^|[\\s:])!?(?:truncate|text-ellipsis|line-clamp-(?:\\d|\\[))\\b)/";

// The link colour as a class of its own, outside the link styles.
const linkColour = "/(?:^|\\s)(?:hover:)?text-link\\b/";

/**
 * Restricts a class, as an esquery regex, in strings and in templates, but
 * not inside an element where (an esquery selector) the class is allowed.
 */
function restrictClass(regex, message, allowedIn) {
  const outside = allowedIn ? `:not(${allowedIn} *)` : "";
  return [`Literal[value=${regex}]`, `TemplateElement[value.raw=${regex}]`].map((selector) => ({
    selector: `${selector}${outside}`,
    message,
  }));
}

// Back and Forward (docs/design/direction.md §3): a tab a person chooses
// opens a history entry, through useUrlTab, and anything else changes the
// entry it's on, through useReplaceSearch. Only those two navigate in place
// of an entry, or open a tab, so a page can't take another way by mistake.
// It reads the code as written, so it doesn't catch everything: navigate
// under another name, an options object built before the call, or the
// history itself (router.history.replace). backForward.test.ts checks the
// pages' tabs another way.
const navigateCall =
  ":matches(CallExpression[callee.name='navigate'], CallExpression[callee.property.name='navigate'])";
const historyRules = [
  {
    selector: `${navigateCall} > ObjectExpression > Property[key.name='replace']`,
    message:
      "A navigation in place of the history entry: change a filter, search or sort with useReplaceSearch, and open a tab with useUrlTab (docs/design/direction.md §3, Back and Forward).",
  },
  {
    selector: "JSXOpeningElement[name.name='Link'] > JSXAttribute[name.name='replace']",
    message:
      "A link opens a history entry. To change the one the page is on, use useReplaceSearch (docs/design/direction.md §3, Back and Forward).",
  },
  {
    selector: `${navigateCall} > ObjectExpression > Property[key.name='search'] > ObjectExpression > Property[key.name='tab']`,
    message:
      "A tab opens through useUrlTab, which opens a history entry for it and gives the first tab no parameter (docs/design/direction.md §3, Back and Forward).",
  },
  {
    selector:
      "CallExpression[callee.name='replaceSearch'] > ObjectExpression > Property[key.name='tab']",
    message:
      "A tab opens through useUrlTab, which opens a history entry for it; useReplaceSearch keeps the tab that's open (docs/design/direction.md §3, Back and Forward).",
  },
];

// The app's QueryClient retries every query with retryTransient
// (newQueryClient in src/api/queries.ts). A query that sets it itself
// overrides a test client's retry: false, and retries after a test ends.
// It reads the code as written, so it doesn't catch everything: an options
// object built outside the call, a wrapper such as
// retry: (n, e) => retryTransient(n, e), or a string key ("retry":).
const queryCall =
  "CallExpression[callee.name=/^(?:queryOptions|infiniteQueryOptions|useQuery|useQueries|useInfiniteQuery|useSuspenseQuery|useSuspenseInfiniteQuery)$/]";
const retryRules = [
  {
    selector: `${queryCall} Property[key.name='retry'][value.name='retryTransient']`,
    message:
      "retryTransient is the QueryClient's default (newQueryClient in src/api/queries.ts): leave retry out, so a test's client can turn retries off.",
  },
];

// The app makes its one QueryClient with newQueryClient, which gives it
// retryTransient. A plain new QueryClient() retries every failure three
// times, 401s and 4xx included. Tests make their own, with retry: false.
// It doesn't catch the class under another name, as in
// import { QueryClient as Client }.
const queryClientRules = [
  {
    selector:
      "NewExpression:matches([callee.name='QueryClient'], [callee.property.name='QueryClient'])",
    message:
      "Make the app's QueryClient with newQueryClient from src/api/queries.ts, which retries only failures that might go away.",
  },
];

const restrictedClasses = [
  ...restrictClass(
    rawPaletteClass,
    "Raw palette class: use a semantic token class, such as bg-surface, text-fg-2 or border-border, from docs/design/direction.md.",
  ),
  ...restrictClass(
    cutName,
    "A width or maximum width (w-*, max-w-*) with truncate, text-ellipsis or line-clamp-* cuts a name at a width of its own. Wrap the name in Name from components/ui, which gives it two lines, then an ellipsis and its title, and give its column the spare width (docs/design/direction.md, Names).",
    // A select, and each of its options, show one line, and aren't a
    // name's place.
    "JSXOpeningElement[name.name=/^(?:select|option)$/]",
  ),
  ...restrictClass(
    hoverUnderline,
    "Underline only on hover: a link is underlined at rest. Use dataLinkStyles, linkStyles or pillLinkStyles from components/ui (docs/design/direction.md, Links).",
  ),
];

export default defineConfig([
  globalIgnores(["dist", "coverage", "playwright-report", "test-results", "src/**/*.gen.ts"]),
  {
    files: ["**/*.{ts,tsx}"],
    extends: [
      js.configs.recommended,
      tseslint.configs.strictTypeChecked,
      reactHooks.configs.flat["recommended-latest"],
      reactRefresh.configs.vite,
    ],
    languageOptions: {
      globals: globals.browser,
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
  },
  {
    // Saving settings (docs/design/direction.md): no control saves as it's
    // changed. No file is exempt (eslint/noInstantSave.js).
    files: ["**/*.{ts,tsx}"],
    plugins: { lookout },
    rules: { "lookout/no-instant-save": "error" },
  },
  {
    // Colours come from the design tokens (docs/design/direction.md), never
    // raw Tailwind palette classes, and a link's look from the link styles.
    files: ["**/*.{ts,tsx}"],
    rules: {
      "no-restricted-syntax": [
        "error",
        ...restrictedClasses,
        ...restrictClass(
          linkColour,
          "Link colour: use linkStyles or dataLinkStyles from components/ui (docs/design/direction.md, Links).",
        ),
        ...historyRules,
        ...retryRules,
        ...queryClientRules,
      ],
    },
  },
  {
    // The two ways to navigate in place of an entry, and to open a tab.
    files: ["src/useUrlTab.ts", "src/useUrlSearch.ts"],
    rules: {
      "no-restricted-syntax": [
        "error",
        ...restrictedClasses,
        ...restrictClass(
          linkColour,
          "Link colour: use linkStyles or dataLinkStyles from components/ui (docs/design/direction.md, Links).",
        ),
        ...retryRules,
        ...queryClientRules,
      ],
    },
  },
  {
    // Where the link styles are defined.
    files: ["src/components/ui/styles.ts"],
    rules: {
      "no-restricted-syntax": ["error", ...restrictedClasses, ...retryRules, ...queryClientRules],
    },
  },
  {
    // Where the app's QueryClient is made, and tests, which make their own.
    files: ["src/api/queries.ts", "src/test/**", "**/*.test.{ts,tsx}"],
    rules: {
      "no-restricted-syntax": [
        "error",
        ...restrictedClasses,
        ...restrictClass(
          linkColour,
          "Link colour: use linkStyles or dataLinkStyles from components/ui (docs/design/direction.md, Links).",
        ),
        ...historyRules,
        ...retryRules,
      ],
    },
  },
  {
    files: ["*.config.ts", "e2e/**/*.ts", "scripts/**/*.ts"],
    languageOptions: { globals: globals.node },
  },
  prettier,
]);
