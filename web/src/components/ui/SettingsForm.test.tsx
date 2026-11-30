import {
  Outlet,
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createContext, use } from "react";
import { describe, expect, it } from "vitest";

import { trackQueryClient } from "../../test/queryClients";
import { Field, Input } from "./Field";
import { SaveBar } from "./SaveBar";
import { SettingsForm } from "./SettingsForm";
import { useSettingsForm, type SettingsPart } from "./useSettingsForm";

type Values = { a: string; b: string; c: string };

interface Setup {
  saved: Values;
  parts: SettingsPart<Values>[];
  onSettled?: () => Promise<unknown>;
  /** What the server holds, read through a query keyed sampleKey, in place of saved. */
  server?: () => Values;
}

const sampleKey = ["sample"];

const SetupContext = createContext<Setup | null>(null);

/** Three text settings, a, b and c, in one form. */
function Sample() {
  const setup = use(SetupContext);
  if (!setup) throw new Error("Render Sample inside SetupContext.");
  const { server } = setup;
  const query = useQuery({
    queryKey: sampleKey,
    queryFn: () => Promise.resolve(server?.() ?? setup.saved),
    enabled: server !== undefined,
  });
  const form = useSettingsForm<Values>({ ...setup, saved: query.data ?? setup.saved });
  return (
    <main>
      <h1>Sample</h1>
      <SettingsForm form={form} label="Sample settings">
        {(["a", "b", "c"] as const).map((key) => (
          <Field key={key} label={key.toUpperCase()} changed={form.isChanged(key)}>
            <Input
              value={form.values[key]}
              onChange={(e) => {
                form.set(key, e.target.value);
              }}
            />
          </Field>
        ))}
      </SettingsForm>
    </main>
  );
}

/** Renders Sample at /, with /elsewhere and /sign-in to leave for. */
function renderSample(setup: Setup) {
  const root = createRootRoute({ component: Outlet });
  const page = createRoute({ getParentRoute: () => root, path: "/", component: Sample });
  const elsewhere = createRoute({
    getParentRoute: () => root,
    path: "/elsewhere",
    component: () => <h1>Elsewhere</h1>,
  });
  const signIn = createRoute({
    getParentRoute: () => root,
    path: "/sign-in",
    component: () => <h1>Sign in</h1>,
  });
  const router = createRouter({
    routeTree: root.addChildren([page, elsewhere, signIn]),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  trackQueryClient(queryClient);
  const view = (s: Setup) => (
    <QueryClientProvider client={queryClient}>
      <SetupContext value={s}>
        <RouterProvider router={router} />
      </SetupContext>
    </QueryClientProvider>
  );
  const result = render(view(setup));
  return {
    router,
    /** Shows what's saved now, as a query's reload would. */
    reload: (saved: Values) => {
      result.rerender(view({ ...setup, saved }));
    },
  };
}

const input = (name: string) => screen.getByRole("textbox", { name: new RegExp(`^${name}`) });
const bar = () => screen.queryByRole("region", { name: "Unsaved changes" });
/** The save bar, which must be showing. */
const theBar = () => screen.getByRole("region", { name: "Unsaved changes" });

async function change(name: string, to: string) {
  await userEvent.clear(input(name));
  await userEvent.type(input(name), to);
}

/** A part for each setting, which records what it sent and answers as answer says. */
function partsFor(answer: (key: keyof Values) => Promise<unknown> = () => Promise.resolve()) {
  const sent: { part: string; values: Values }[] = [];
  const parts = (["a", "b", "c"] as const).map((key): SettingsPart<Values> => ({
    name: `${key} part`,
    keys: [key],
    save: (values) => {
      sent.push({ part: key, values });
      return answer(key);
    },
  }));
  return { sent, parts };
}

const saved: Values = { a: "1", b: "1", c: "1" };

describe("SettingsForm", () => {
  it("lays the changes over what's saved, as it reloads", async () => {
    const { parts } = partsFor();
    const { reload } = renderSample({ saved, parts });
    expect(await screen.findByRole("form", { name: "Sample settings" })).toBeInTheDocument();
    await change("A", "2");
    expect(bar()).toHaveTextContent("1 unsaved change");

    // b moves, as nobody touched it here; a keeps the person's value.
    reload({ a: "1", b: "5", c: "1" });
    expect(input("B")).toHaveValue("5");
    expect(input("B")).toHaveAccessibleName("B");
    expect(input("A")).toHaveValue("2");
    expect(input("A")).toHaveAccessibleName("A not saved");

    // Reloaded to the value chosen, a is no longer a change.
    reload({ a: "2", b: "5", c: "1" });
    expect(input("A")).toHaveAccessibleName("A");
    expect(bar()).not.toBeInTheDocument();
  });

  it("drops an edit a reload has made the same, so it can't come back as a change", async () => {
    const { parts } = partsFor();
    const { reload } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    // Someone saves the same value.
    reload({ a: "2", b: "1", c: "1" });
    expect(bar()).not.toBeInTheDocument();
    // Then changes it again: the form follows them, with nothing unsaved.
    reload({ a: "3", b: "1", c: "1" });
    expect(input("A")).toHaveValue("3");
    expect(input("A")).toHaveAccessibleName("A");
    expect(bar()).not.toBeInTheDocument();
  });

  it("sends only the parts that changed, each built from the newest values saved", async () => {
    const { sent, parts } = partsFor();
    const { reload } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    reload({ a: "1", b: "7", c: "1" });
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([{ part: "a", values: { a: "2", b: "7", c: "1" } }]);
    });
  });

  it("keeps what didn't save, and reloads once, after the last request ends", async () => {
    const order: string[] = [];
    let bAllowed = false;
    const { sent, parts } = partsFor(async (key) => {
      await new Promise((r) => setTimeout(r, key === "c" ? 30 : 0));
      order.push(`${key} answered`);
      if (key === "b" && !bAllowed) {
        throw new Error("b is no longer allowed. Ask an admin to allow it.");
      }
    });
    renderSample({
      saved,
      parts,
      onSettled: () => {
        order.push("reloaded");
        return Promise.resolve();
      },
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await change("C", "2");
    expect(bar()).toHaveTextContent("3 unsaved changes");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(
      "Saved 2 of 3 changes.The b part didn’t save: b is no longer allowed. Ask an admin to allow it.",
    );
    expect(order).toEqual(["a answered", "b answered", "c answered", "reloaded"]);
    expect(input("A")).toHaveAccessibleName("A");
    expect(input("B")).toHaveAccessibleName("B not saved");
    expect(input("C")).toHaveAccessibleName("C");
    expect(bar()).toHaveTextContent("1 unsaved change");

    // Save sends only what's left: b again, laid over what's saved.
    sent.length = 0;
    bAllowed = true;
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent("Saved 1 change.");
    });
    expect(sent).toEqual([{ part: "b", values: { a: "1", b: "2", c: "1" } }]);
  });

  it("sends at most four requests at once", async () => {
    let open = 0;
    let most = 0;
    const keys = ["a", "b", "c"] as const;
    // Six parts, two for each setting.
    const parts: SettingsPart<Values>[] = [...keys, ...keys].map((key, i) => ({
      name: `part ${String(i)}`,
      keys: [key],
      save: async () => {
        open++;
        most = Math.max(most, open);
        await new Promise((r) => setTimeout(r, 10));
        open--;
      },
    }));
    renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await change("C", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent("Saved 3 changes.");
    });
    expect(most).toBe(4);
  });

  it("doesn't merge with what someone else saved first: it reloads theirs, and shows it", async () => {
    let reloads = 0;
    let held: Values = { a: "1", b: "1", c: "1" };
    const parts: SettingsPart<Values>[] = [
      {
        name: "Team defaults",
        keys: ["a", "b"],
        queryKey: sampleKey,
        save: () => {
          // Sam Rivera saved first.
          held = { a: "9", b: "9", c: "9" };
          return Promise.reject(new Error("version_conflict"));
        },
        conflict: (e) =>
          e.message === "version_conflict"
            ? "Sam Rivera changed the Team defaults at 10:14, after you opened them."
            : null,
      },
    ];
    renderSample({
      saved,
      parts,
      server: () => held,
      onSettled: () => {
        reloads++;
        return Promise.resolve();
      },
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(
      "Sam Rivera changed the Team defaults at 10:14, after you opened them.Your 2 changes weren’t saved.",
    );
    const region = theBar();
    expect(within(region).queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Discard" })).not.toBeInTheDocument();
    // Reloaded, theirs is what's saved, with mine still laid over it.
    await waitFor(() => {
      expect(input("C")).toHaveValue("9");
    });
    expect(input("A")).toHaveValue("2");
    // And they change it again before the person decides.
    held = { a: "7", b: "7", c: "7" };
    await userEvent.click(
      within(region).getByRole("button", { name: "Discard mine and show theirs" }),
    );
    expect(bar()).not.toBeInTheDocument();
    // Theirs as it is now, reloaded, not as the cache last had it.
    await waitFor(() => {
      expect(input("A")).toHaveValue("7");
    });
    expect(input("B")).toHaveValue("7");
    // Once after the save, and once to show theirs.
    await waitFor(() => {
      expect(reloads).toBe(2);
    });
  });

  /** A promise the test settles, for a save held until it does. */
  function held() {
    let settle: (fail?: Error) => void = () => {};
    const promise = new Promise<void>((resolve, reject) => {
      settle = (fail) => {
        if (fail) reject(fail);
        else resolve();
      };
    });
    return { promise, settle };
  }

  it("ends a save that throws, and asks the way out waiting on it", async () => {
    const save = held();
    const parts: SettingsPart<Values>[] = [
      {
        name: "Team defaults",
        keys: ["a"],
        save: () => save.promise,
        conflict: () => {
          throw new Error("The conflict callback broke.");
        },
      },
    ];
    const { router } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(theBar()).toHaveTextContent("Saving 1 change…");
    });
    // A link waits on the save.
    router.history.push("/elsewhere");
    save.settle(new Error("version_conflict"));

    // The save ends: the settings come back, and the bar says it failed.
    // The question opens over them, hiding them from a screen reader.
    const under = { hidden: true };
    const barUnder = () => screen.getByRole("region", { name: "Unsaved changes", ...under });
    await waitFor(() => {
      expect(screen.getByRole("textbox", { name: /^A/, ...under })).toBeEnabled();
    });
    expect(barUnder()).not.toHaveTextContent("Saving 1 change");
    expect(barUnder()).toHaveTextContent("The settings didn’t save: The conflict callback broke.");
    // The change is still unsaved, so the link's question opens.
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Discard changes" }));
    expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
  });

  /** A part whose save meets a conflict, after which the server holds theirs: the same as a's change. */
  function sameAsMine() {
    let server: Values = { a: "1", b: "1", c: "1" };
    const save = held();
    const parts: SettingsPart<Values>[] = [
      {
        name: "Team defaults",
        keys: ["a"],
        queryKey: sampleKey,
        save: async () => {
          await save.promise;
          server = { a: "2", b: "1", c: "1" };
          throw new Error("version_conflict");
        },
        conflict: () => "Sam Rivera changed the Team defaults at 10:14, after you opened them.",
      },
    ];
    return { save, parts, server: () => server };
  }

  it("keeps a conflict's reason in view when theirs matches every change, with nothing to save", async () => {
    const { save, parts, server } = sameAsMine();
    renderSample({ saved, parts, server });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    save.settle();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(
      "Sam Rivera changed the Team defaults at 10:14, after you opened them.They saved what you’d changed it to, so nothing is left to save.",
    );
    expect(theBar()).not.toHaveTextContent(/unsaved change/);
    expect(within(theBar()).queryByRole("button")).not.toBeInTheDocument();
    expect(input("A")).toHaveValue("2");
    expect(input("A")).toHaveAccessibleName("A");
  });

  it("lets a way out waiting on a save go when theirs matches every change, without asking about 0", async () => {
    const { save, parts, server } = sameAsMine();
    const { router } = renderSample({ saved, parts, server });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    router.history.push("/elsewhere");
    save.settle();
    expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("asks before leaving, but not on going to sign in, as the session has ended", async () => {
    const { parts } = partsFor();
    const { router } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");

    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    expect(router.state.location.pathname).toBe("/");

    router.history.push("/sign-in");
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("asks before another tab of the page, a change of its search, opens", async () => {
    const { parts } = partsFor();
    const { router } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    router.history.push("/?tab=activity");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    expect(router.state.location.searchStr).toBe("");
    expect(input("A")).toHaveValue("2");
  });

  it("doesn't ask once the changes are saved, or discarded", async () => {
    const { parts } = partsFor();
    const { router } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Discard" }));
    router.history.push("/elsewhere");
    expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

describe("SaveBar", () => {
  it("never greys out Save: while saving, Save keeps focus, marked aria-disabled", () => {
    render(
      <form>
        <SaveBar count={2} onDiscard={() => undefined} messageId="count" />
        <SaveBar count={2} saving onDiscard={() => undefined} />
        <SaveBar
          count={1}
          problem={{ tone: "danger", title: "Saved 2 of 3 changes." }}
          onDiscard={() => undefined}
        />
      </form>,
    );
    const saves = screen.getAllByRole("button", { name: /^(Save|Saving…)$/ });
    expect(saves).toHaveLength(3);
    for (const save of saves) expect(save).not.toBeDisabled();
    expect(saves[1]).toHaveAttribute("aria-disabled", "true");
    expect(saves[0]).toHaveAccessibleDescription("2 unsaved changes");
    expect(screen.getAllByRole("button", { name: "Discard" })[1]).toBeDisabled();
  });

  it("says what it saved, with no buttons", () => {
    render(<SaveBar count={0} saved={3} onDiscard={() => undefined} />);
    expect(screen.getByRole("region", { name: "Unsaved changes" })).toHaveTextContent(
      "Saved 3 changes.",
    );
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});
