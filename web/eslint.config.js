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
    // raw Tailwind palette classes. A warning until every page has moved to
    // the tokens (#64–#69); #71 makes it an error.
    files: ["src/**/*.{ts,tsx}"],
    rules: {
      "no-restricted-syntax": [
        "warn",
        ...[
          `Literal[value=${rawPaletteClass}]`,
          `TemplateElement[value.raw=${rawPaletteClass}]`,
        ].map((selector) => ({
          selector,
          message:
            "Raw palette class: use a semantic token class, such as bg-surface, text-fg-2 or border-border, from docs/design/direction.md.",
        })),
      ],
    },
  },
  {
    files: ["*.config.ts", "e2e/**/*.ts"],
    languageOptions: { globals: globals.node },
  },
  prettier,
]);
