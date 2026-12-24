## What and why

<!-- What this changes, and why. Link the issue it closes, such as "Closes #123". -->

## How it was tested

<!-- The commands you ran and what you checked by hand. -->

## Checklist

- [ ] The title is a [Conventional Commit](https://www.conventionalcommits.org/), such as `feat(web): …` or `fix(api): …`
- [ ] `mise run lint` passes, and so do the tests this change affects ([which to run](../CONTRIBUTING.md#before-you-open-a-pull-request)); CI runs the rest
- [ ] Tests cover the change, and none were skipped or loosened to pass
- [ ] Generated code is up to date (`mise run gen`) if `openapi.yaml` or a SQL query changed
- [ ] UI changes use the design tokens and `web/src/components/ui/` components ([`docs/design/direction.md`](../docs/design/direction.md)), and new or changed components are on `/dev/components`
- [ ] UI changes follow the page rules in [`direction.md`](../docs/design/direction.md), with any exception explained above
- [ ] Docs are updated where the change affects them
- [ ] No secrets, real organization names or tenant IDs

See [`CONTRIBUTING.md`](../CONTRIBUTING.md) for details.
