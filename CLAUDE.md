# lookout-v3

## Agent skills

### Issue tracker

Issues are tracked in GitHub Issues on JoshSLawrence/lookout-v3, via the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Uses the five default triage labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

## Web UI

`docs/design/direction.md` is the design system: colour, type, spacing, components and motion, for light and dark themes. Colours come only from its semantic tokens, such as `bg-surface`, `text-fg-2` and `--accent`. Never use raw palette classes (`bg-stone-100`, `text-orange-600`) or hex values in components. To add a colour, add a token for both themes in `web/src/index.css` and in `direction.md` in the same change; `web/src/tokens.test.ts` fails if the two disagree. ESLint fails on raw palette classes in the files listed in `migratedToTokens` in `web/eslint.config.js`; when you move a file to the tokens, add it there.

Build pages from the components in `web/src/components/ui/` (`Button`, `Pill`, `Table`, `Field`, `Dialog` and the rest) rather than styling elements by hand. In development, `/dev/components` shows each one in every variant; when you add or change a component, add it there too. `web/e2e/components.spec.ts` screenshots that page and runs axe on it in both themes.
