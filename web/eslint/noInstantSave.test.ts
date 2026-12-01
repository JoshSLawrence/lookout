import { readFileSync } from "node:fs";
import { join } from "node:path";

import { ESLint } from "eslint";
import { describe, expect, it } from "vitest";

// lookout/no-instant-save (noInstantSave.js), through the app's own ESLint
// config, with type information, as `pnpm lint` runs it. Saving settings
// (docs/design/direction.md): no control saves as it's changed.

const web = join(import.meta.dirname, "..");
// A file that doesn't exist, in src/components, so its imports resolve as
// a component's do. The project service types it with the app's tsconfig.
const fixturePath = "src/components/NoInstantSaveFixture.tsx";
const fixture = join(web, fixturePath);
const eslint = new ESLint({
  cwd: web,
  overrideConfig: {
    files: [fixturePath],
    languageOptions: {
      parserOptions: {
        projectService: { allowDefaultProject: [fixturePath], defaultProject: "tsconfig.json" },
      },
    },
  },
});
const rule = "lookout/no-instant-save";

async function problems(code: string, filePath = fixture): Promise<string[]> {
  const [result] = await eslint.lintText(code, { filePath });
  const messages = result?.messages ?? [];
  // A fixture that doesn't parse, or isn't typed, would pass for nothing.
  expect(messages.filter((m) => m.fatal === true || m.ruleId === null)).toEqual([]);
  return messages.filter((m) => m.ruleId === rule).map((m) => m.message);
}

/** A component around some JSX, with the imports a settings page has. */
function component(body: string, jsx: string): string {
  return `
import { useMutation } from "@tanstack/react-query";
import { useCallback, useState } from "react";
import { api } from "../api/client";
import { patchListedTeam, setDefaultOrganization, teamEmailQuery } from "../api/queries";
import { Button, Checkbox, Dialog, Input, Radio, Select, Switch } from "./ui";
import { useSettingsForm } from "./ui/useSettingsForm";
import { useReplaceSearch } from "../useUrlSearch";

declare function VaultPicker(props: { onUriChange: (uri: string) => void }): React.ReactNode;

export function Fixture({ slug }: { slug: string }) {
  const save = useMutation({ mutationFn: (on: boolean) => api.PUT("/orgs/{org}/defaults", { params: { path: { org: slug } }, body: { on } as never }) });
  ${body}
  return <>${jsx}</>;
}
`;
}

// The first lint builds the app's TypeScript program from cold, which takes
// seconds, more on a slow CI runner than Vitest's 5-second default allows.
describe(rule, { timeout: 30_000 }, () => {
  const failing: [string, string, string][] = [
    [
      "a Switch whose onCheckedChange calls a mutation",
      "",
      `<Switch label="On" checked onCheckedChange={(on) => { save.mutate(on); }} />`,
    ],
    [
      "a Select whose onChange awaits mutateAsync",
      "",
      `<Select label="Version" onChange={async (e) => { await save.mutateAsync(e.target.value === "on"); }} />`,
    ],
    [
      "a mutation's mutate as the handler itself",
      "",
      `<Switch label="On" checked onCheckedChange={save.mutate} />`,
    ],
    [
      "a Checkbox whose handler is a function of the file that calls a mutation",
      `function toggle(on: boolean) { save.mutate(on); }`,
      `<Checkbox label="On" onCheckedChange={toggle} />`,
    ],
    [
      "a handler made with useCallback",
      `const toggle = useCallback((on: boolean) => { save.mutate(on); }, [save]);`,
      `<Switch label="On" checked onCheckedChange={toggle} />`,
    ],
    [
      "a handler that calls a function that calls one that saves",
      `const send = (on: boolean) => { save.mutate(on); };
       function toggle(on: boolean) { send(on); }`,
      `<Switch label="On" checked onCheckedChange={(on) => { toggle(on); }} />`,
    ],
    [
      "an Input whose onChange calls a request of src/api/queries",
      "",
      `<Input onChange={() => { void setDefaultOrganization(slug); }} />`,
    ],
    [
      "a Radio whose onChange calls the API client",
      "",
      `<Radio label="Member" onChange={() => { void api.PUT("/orgs/{org}/defaults", { params: { path: { org: slug } }, body: {} as never }); }} />`,
    ],
    [
      "a native select whose onChange calls fetch",
      "",
      `<select onChange={() => { void fetch("/api/save", { method: "PUT" }); }} />`,
    ],
    [
      "a Switch that saves its settings form alone",
      `const form = useSettingsForm({ saved: { on: false }, parts: [] });`,
      `<Switch label="On" checked onCheckedChange={(on) => { void form.saveOnly({ on }); }} />`,
    ],
    [
      "a Switch that saves its settings form after a save",
      `const form = useSettingsForm({ saved: { on: false }, parts: [] });`,
      `<Switch label="On" checked onCheckedChange={(on) => { void form.saveOnlyAfterSave({ on }); }} />`,
    ],
    [
      "an Input that submits its form",
      "",
      `<Input onInput={(e) => { e.currentTarget.form?.requestSubmit(); }} />`,
    ],
    [
      "a picker's own change handler that saves",
      "",
      `<VaultPicker onUriChange={(uri) => { save.mutate(uri !== ""); }} />`,
    ],
    [
      "a mutate destructured from its mutation",
      `const { mutate } = useMutation({ mutationFn: async (on: boolean) => on });`,
      `<Switch label="On" checked onCheckedChange={(on) => { mutate(on); }} />`,
    ],
    [
      "a mutate destructured under another name",
      `const { mutate: send } = useMutation({ mutationFn: async (on: boolean) => on });`,
      `<Switch label="On" checked onCheckedChange={(on) => { send(on); }} />`,
    ],
    [
      "a mutate destructured under another name, as the handler itself",
      `const { mutate: send } = useMutation({ mutationFn: async (on: boolean) => on });`,
      `<Switch label="On" checked onCheckedChange={send} />`,
    ],
    [
      "a saveOnly destructured from its settings form",
      `const { saveOnly } = useSettingsForm({ saved: { on: false }, parts: [] });`,
      `<Switch label="On" checked onCheckedChange={(on) => { void saveOnly({ on }); }} />`,
    ],
  ];

  it.each(failing)("fails on %s", async (_, body, jsx) => {
    const found = await problems(component(body, jsx));
    expect(found).toHaveLength(1);
    expect(found[0]).toMatch(/so this control saves as it's changed/);
  });

  const passing: [string, string, string][] = [
    [
      "a Switch that sets its settings form, whose parts save",
      `const form = useSettingsForm({ saved: { on: false }, parts: [{ name: "x", keys: ["on"], save: async (v) => api.PUT("/orgs/{org}/defaults", { params: { path: { org: slug } }, body: v as never }) }] });`,
      `<Switch label="On" checked={form.values.on} onCheckedChange={(on) => { form.set("on", on); }} />`,
    ],
    [
      "a Button whose press runs a mutation, as an action does",
      "",
      `<Button onClick={() => { save.mutate(true); }}>Turn on</Button>`,
    ],
    [
      "a Dialog's onOpenChange, which isn't a setting",
      "",
      `<Dialog title="Edit" open onOpenChange={(o) => { if (o) save.mutate(true); }} />`,
    ],
    [
      "a filter that changes the URL",
      `const replaceSearch = useReplaceSearch();`,
      `<Select label="Status" onChange={(e) => { replaceSearch({ status: e.target.value }); }} />`,
    ],
    [
      "a field of a dialog's own form, kept in state",
      `const [name, setName] = useState("");`,
      `<Input value={name} onChange={(e) => { setName(e.target.value); }} />`,
    ],
    [
      "a call into src/api/ that sends nothing",
      "",
      `<Input onChange={() => { void teamEmailQuery(slug, "t").queryKey; patchListedTeam as unknown; }} />`,
    ],
    [
      "a mutation's state read in a handler",
      `const [busy, setBusy] = useState(false);`,
      `<Switch label="On" checked onCheckedChange={() => { setBusy(save.isPending || busy); }} />`,
    ],
    [
      "something read from a save, which saves nothing",
      `const editing = { save };`,
      `<Input onChange={() => { editing.save.reset(); }} />`,
    ],
  ];

  it.each(passing)("passes %s", async (_, body, jsx) => {
    expect(await problems(component(body, jsx))).toEqual([]);
  });

  it("checks every file of the app", async () => {
    for (const file of ["src/pages/org/TeamPage.tsx", "src/components/ui/Switch.tsx", "e2e/a.ts"]) {
      const config = (await eslint.calculateConfigForFile(file)) as {
        rules: Record<string, unknown>;
      };
      expect(config.rules[rule], file).toEqual([2]);
    }
  });

  // From your Teams' extra addresses, as slice 3 left them, and as they'd
  // be with the per-control save back: a Switch that removes the address
  // on its change stands in for one that saves it.
  it("fails on TeamEmail.tsx with an extra address's Switch saving as it's pressed", async () => {
    const file = join(web, "src/components/TeamEmail.tsx");
    const source = readFileSync(file, "utf8");
    const setting = "form.set(extraAddressKey(address.id, g), on);";
    expect(source).toContain(setting);
    expect(await problems(source, file)).toEqual([]);

    const found = await problems(source.replace(setting, "void on; remove.mutate();"), file);
    expect(found).toEqual([
      expect.stringMatching(/^onCheckedChange uses mutate, so this control saves as it's changed/),
    ]);
  });
});
