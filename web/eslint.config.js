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

// The files that use only the design tokens, where the rule above is on.
const migratedToTokens = [
  "src/App.tsx",
  "src/components/ui/**",
  "src/dev/**",
  "src/components/Activity.tsx",
  "src/components/AppRegistrationActivity.tsx",
  "src/components/AppRegistrationParts.tsx",
  "src/auditFilters.ts",
  "src/components/AppShell.tsx",
  "src/components/AppShell.test.tsx",
  "src/components/AuditFilterBar.tsx",
  "src/components/AuditTable.tsx",
  "src/components/Bindings.tsx",
  "src/components/Breadcrumbs.tsx",
  "src/components/Claims.tsx",
  "src/components/Sidebar.tsx",
  "src/components/ThemeToggle.test.tsx",
  "src/components/ThemeToggle.tsx",
  "src/pages/SignInPage.tsx",
  "src/pages/org/AppRegistrationsPage.tsx",
  "src/components/ClientSecretUnreadable.tsx",
  "src/components/Digests.tsx",
  "src/components/NoteEditor.tsx",
  "src/components/RequestToJoin.tsx",
  "src/components/SelfRotation.tsx",
  "src/components/Subscriptions.tsx",
  "src/pages/AccountPage.tsx",
  "src/pages/org/AppRegistrationPage.tsx",
  "src/pages/org/AppRegistrations.test.tsx",
  "src/pages/org/Bindings.test.tsx",
  "src/pages/org/DefaultsPage.tsx",
  "src/pages/org/DeliveriesPage.tsx",
  "src/pages/org/EntraTenantsPage.tsx",
  "src/pages/org/InvitationsPage.tsx",
  "src/pages/org/MailConnectionPage.tsx",
  "src/pages/org/MemberPage.tsx",
  "src/pages/org/MembersPage.tsx",
  "src/pages/org/OrgAuditPage.tsx",
  "src/pages/org/OrgHomePage.tsx",
  "src/pages/org/OrgLayout.tsx",
  "src/pages/org/RequestsPage.tsx",
  "src/pages/org/SelfRotation.test.tsx",
  "src/pages/org/SubscriptionsPage.tsx",
  "src/pages/org/TeamPage.tsx",
  "src/pages/org/TeamsPage.tsx",
  "src/pages/platform/PlatformAuditPage.tsx",
  "src/pages/platform/PlatformLayout.tsx",
  "src/pages/platform/PlatformOperatorsPage.tsx",
  "src/pages/platform/PlatformOrganizationsPage.tsx",
  "src/router.tsx",
  "src/theme.ts",
  "src/theme.test.ts",
  "src/timeZones.ts",
  "src/tokens.test.ts",
  "src/useWidth.ts",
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
    // raw Tailwind palette classes. The rule applies only to files already
    // moved to the tokens, so a small fix elsewhere needn't migrate a whole
    // file: each migration (#64–#69) adds its files, and #71 applies it to
    // all of src.
    files: migratedToTokens,
    rules: {
      "no-restricted-syntax": [
        "error",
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
