import js from "@eslint/js";
import prettier from "eslint-config-prettier";
import reactHooks from "eslint-plugin-react-hooks";
import reactRefresh from "eslint-plugin-react-refresh";
import { defineConfig, globalIgnores } from "eslint/config";
import globals from "globals";
import tseslint from "typescript-eslint";

// A Tailwind colour utility with a palette colour, such as bg-stone-100 or
// text-white, as an esquery regex.
const rawPaletteClass =
  "/\\b(?:bg|text|border(?:-[xytrblse])?|ring(?:-offset)?|divide|outline|from|via|to|fill|stroke|decoration|placeholder|caret|accent)-(?:white|black|(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-\\d+)\\b/";

// An underline that only shows on hover hides a link from touch, and from
// anyone not hovering.
const hoverUnderline = "/\\bhover:underline\\b/";

// The link colour as a class of its own, outside the link styles.
const linkColour = "/(?:^|\\s)(?:hover:)?text-link\\b/";

/** Restricts a class, as an esquery regex, in strings and in templates. */
function restrictClass(regex, message) {
  return [`Literal[value=${regex}]`, `TemplateElement[value.raw=${regex}]`].map((selector) => ({
    selector,
    message,
  }));
}

const restrictedClasses = [
  ...restrictClass(
    rawPaletteClass,
    "Raw palette class: use a semantic token class, such as bg-surface, text-fg-2 or border-border, from docs/design/direction.md.",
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
      ],
    },
  },
  {
    // Where the link styles are defined.
    files: ["src/components/ui/styles.ts"],
    rules: { "no-restricted-syntax": ["error", ...restrictedClasses] },
  },
  {
    files: ["*.config.ts", "e2e/**/*.ts", "scripts/**/*.ts"],
    languageOptions: { globals: globals.node },
  },
  prettier,
]);
