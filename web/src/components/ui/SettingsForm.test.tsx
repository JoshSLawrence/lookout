import {
  Outlet,
  RouterProvider,
  createBrowserHistory,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createContext, use } from "react";
import { createPortal } from "react-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import { trackQueryClient } from "../../test/queryClients";
import { Field, Input } from "./Field";
import { SaveBar } from "./SaveBar";
import { SettingsForm } from "./SettingsForm";
import {
  LeaveGuards,
  LeaveGuardsContext,
  useSettingsForm,
  type SettingsPart,
} from "./useSettingsForm";

type Values = { a: string; b: string; c: string };

interface Setup {
  saved: Values;
  parts: SettingsPart<Values>[];
  onSettled?: () => Promise<unknown>;
  /** What the server holds, read through a query keyed sampleKey, in place of saved. */
  server?: () => Values;
  /**
   * Whether that query is in a parent, which gives the form what's saved
   * as a prop, as Defaults' page does, rather than in the form itself.
   */
  queryInParent?: boolean;
  /** How long the server takes to answer that query, after the first time. */
  serverMs?: number;
  /** useSettingsForm's refusal: what the API said of each setting it refused. */
  refusal?: (error: Error) => string[] | null;
  /** Whether each setting says under itself what refusal said of its part's last failure. */
  markRefused?: boolean;
  /** A value of B the form can't save, which B says under itself, as the form checks it. */
  bInvalid?: string;
  /**
   * A "Save A only" button after the form, which calls saveOnly with A as it is, and
   * gives onlyDone what it resolves with.
   */
  onlyDone?: (done: boolean) => void;
  /** What Save A only sets A to, as a stop link's Turn off sets its switch; else A as it is. */
  onlyA?: string;
  /** A form of its own inside it, portalled out, as a Dialog's is. */
  innerForm?: boolean;
  /**
   * A "Then save C" button after the form, which saves C as 9 alone, once
   * the save under way has ended, as a stop link's Turn off does.
   */
  thenSaveC?: boolean;
  /** The shell's questions, which Sign out asks, as the app's shell gives them. */
  guards?: LeaveGuards;
}

const sampleKey = ["sample"];

/** The browser's history, starting at path, put away after the test. */
function browserHistoryAt(path: string) {
  window.history.replaceState(null, "", path);
  const history = createBrowserHistory();
  browserHistories.push(history);
  return history;
}

const SetupContext = createContext<Setup | null>(null);

/** What the server holds, through sampleKey's query, when the setup has a server. */
function useSampleQuery(setup: Setup) {
  const { server, serverMs } = setup;
  return useQuery({
    queryKey: sampleKey,
    queryFn: async ({ client }) => {
      // Slow, except the first time, so the form can load.
      if (serverMs && client.getQueryData(sampleKey)) {
        await new Promise((resolve) => setTimeout(resolve, serverMs));
      }
      return server?.() ?? setup.saved;
    },
    enabled: server !== undefined,
  });
}

/** Sample, with what's saved read in the form, or in a parent that passes it down. */
function Sample() {
  const setup = use(SetupContext);
  if (!setup) throw new Error("Render Sample inside SetupContext.");
  return setup.queryInParent ? <SampleParent setup={setup} /> : <SampleOwnQuery setup={setup} />;
}

function SampleOwnQuery({ setup }: { setup: Setup }) {
  const query = useSampleQuery(setup);
  return <SampleForm setup={setup} saved={query.data ?? setup.saved} />;
}

/** As Defaults' page: the query in the parent, what's saved a prop of the form. */
function SampleParent({ setup }: { setup: Setup }) {
  const query = useSampleQuery(setup);
  if (!query.data) return <p>Loading</p>;
  return <SampleForm setup={setup} saved={query.data} />;
}

/** Three text settings, a, b and c, in one form. */
function SampleForm({ setup, saved: savedNow }: { setup: Setup; saved: Values }) {
  const { bInvalid } = setup;
  const form = useSettingsForm<Values>({
    ...setup,
    saved: savedNow,
    ...(bInvalid === undefined ? {} : { invalid: (v: Values) => v.b === bInvalid }),
  });
  return (
    <main>
      <h1>Sample</h1>
      <SettingsForm form={form} label="Sample settings">
        {(["a", "b", "c"] as const).map((key) => (
          <Field
            key={key}
            label={key.toUpperCase()}
            changed={form.isChanged(key)}
            error={
              key === "b" && bInvalid !== undefined && form.values.b === bInvalid
                ? "B can’t be that."
                : setup.markRefused
                  ? (() => {
                      const error = form.errorOf(`${key} part`);
                      return error ? setup.refusal?.(error)?.[0] : undefined;
                    })()
                  : undefined
            }
          >
            <Input
              value={form.values[key]}
              onChange={(e) => {
                form.set(key, e.target.value);
              }}
            />
          </Field>
        ))}
        {setup.innerForm &&
          createPortal(
            <form
              aria-label="Inner"
              onSubmit={(e) => {
                e.preventDefault();
              }}
            >
              <button type="submit">Inner submit</button>
            </form>,
            document.body,
          )}
      </SettingsForm>
      {setup.onlyDone && (
        <button
          type="button"
          onClick={() => {
            void form.saveOnly({ a: setup.onlyA ?? form.values.a }).then(setup.onlyDone);
          }}
        >
          Save A only
        </button>
      )}
      {setup.thenSaveC && (
        <button
          type="button"
          onClick={() => {
            void form.saveOnlyAfterSave({ c: "9" });
          }}
        >
          Then save C
        </button>
      )}
    </main>
  );
}

/** Browser histories made for a test, put away after it, as each patches pushState. */
const browserHistories: ReturnType<typeof createBrowserHistory>[] = [];
afterEach(() => {
  for (const history of browserHistories.splice(0)) history.destroy();
  window.history.replaceState(null, "", "/");
});

/**
 * Renders Sample at /, with /elsewhere, /later and /sign-in to leave for:
 * in a history in memory, or the browser's, for Back as a person presses
 * it, from /later.
 */
function renderSample(setup: Setup, { browser = false }: { browser?: boolean } = {}) {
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
  const later = createRoute({
    getParentRoute: () => root,
    path: "/later",
    component: () => <h1>Later</h1>,
  });
  const router = createRouter({
    routeTree: root.addChildren([page, elsewhere, later, signIn]),
    history: browser ? browserHistoryAt("/later") : createMemoryHistory({ initialEntries: ["/"] }),
  });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  trackQueryClient(queryClient);
  const view = (s: Setup) => (
    <QueryClientProvider client={queryClient}>
      <LeaveGuardsContext value={s.guards ?? null}>
        <SetupContext value={s}>
          <RouterProvider router={router} />
        </SetupContext>
      </LeaveGuardsContext>
    </QueryClientProvider>
  );
  const result = render(view(setup));
  return {
    router,
    /** Shows what's saved now, as a query's reload would. */
    reload: (saved: Values) => {
      result.rerender(view({ ...setup, saved }));
    },
    /** Renders it again with other parts, as a page whose parts come with what it loads. */
    withParts: (parts: SettingsPart<Values>[]) => {
      result.rerender(view({ ...setup, parts }));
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

  it("fails only the part whose callback throws, says so plainly, logs it, and asks the way out waiting", async () => {
    const logged = vi.spyOn(console, "error").mockImplementation(() => undefined);
    let reloads = 0;
    const save = held();
    const parts: SettingsPart<Values>[] = [
      { name: "a part", keys: ["a"], save: () => Promise.resolve() },
      {
        name: "b part",
        keys: ["b"],
        save: () => save.promise,
        conflict: () => {
          throw new Error("The conflict callback broke.");
        },
      },
    ];
    try {
      const { router } = renderSample({
        saved,
        parts,
        onSettled: () => {
          reloads++;
          return Promise.resolve();
        },
      });
      await screen.findByRole("form", { name: "Sample settings" });
      await change("A", "2");
      await change("B", "2");
      await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
      await waitFor(() => {
        expect(theBar()).toHaveTextContent("Saving 2 changes…");
      });
      // A link waits on the save.
      router.history.push("/elsewhere");
      save.settle(new Error("version_conflict"));

      // The save ends: the settings come back, and the bar says what saved,
      // and plainly what didn't. The question opens over them, hiding them
      // from a screen reader.
      const under = { hidden: true };
      const barUnder = () => screen.getByRole("region", { name: "Unsaved changes", ...under });
      await waitFor(() => {
        expect(screen.getByRole("textbox", { name: /^B/, ...under })).toBeEnabled();
      });
      expect(barUnder()).not.toHaveTextContent("Saving 2 changes");
      expect(within(barUnder()).getByRole("alert", under)).toHaveTextContent(
        "Saved 1 of 2 changes.The b part didn’t save: something went wrong. Try again.",
      );
      expect(barUnder()).not.toHaveTextContent("conflict callback");
      expect(logged).toHaveBeenCalledWith(
        "The b part part's callback threw:",
        new Error("The conflict callback broke."),
      );
      // The save still ended as one: one reload.
      expect(reloads).toBe(1);
      // b is still unsaved, so the link's question opens.
      const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
      expect(dialog).toHaveTextContent("You have 1 unsaved change");
      await userEvent.click(within(dialog).getByRole("button", { name: "Discard changes" }));
      expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
    } finally {
      logged.mockRestore();
    }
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
      "Sam Rivera changed the Team defaults at 10:14, after you opened them.What they saved matches your changes, so nothing is left to save.",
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

  describe("with what's saved from a query in a parent, as on Defaults", () => {
    /** Records whether a question ever opened, however briefly. */
    function watchForQuestion() {
      let seen = false;
      const observer = new MutationObserver(() => {
        if (document.querySelector('[role="dialog"]')) seen = true;
      });
      observer.observe(document.body, { childList: true, subtree: true });
      return {
        get seen() {
          return seen;
        },
        stop: () => {
          observer.disconnect();
        },
      };
    }

    it("lets a way out waiting on a save go when theirs matches every change, never asking", async () => {
      const { save, parts, server } = sameAsMine();
      const { router } = renderSample({ saved, parts, server, queryInParent: true });
      await screen.findByRole("form", { name: "Sample settings" });
      await change("A", "2");
      await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
      router.history.push("/elsewhere");
      const question = watchForQuestion();
      save.settle();
      expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
      question.stop();
      expect(question.seen).toBe(false);
    });

    it("keeps the conflict's reason in view, with nothing to save", async () => {
      const { save, parts, server } = sameAsMine();
      renderSample({ saved, parts, server, queryInParent: true });
      await screen.findByRole("form", { name: "Sample settings" });
      await change("A", "2");
      await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
      save.settle();
      expect(await screen.findByRole("alert")).toHaveTextContent(
        "What they saved matches your changes, so nothing is left to save.",
      );
      expect(theBar()).not.toHaveTextContent(/unsaved change/);
    });

    it("leaves with Save and leave when theirs matches every change", async () => {
      const { save, parts, server } = sameAsMine();
      const { router } = renderSample({ saved, parts, server, queryInParent: true });
      await screen.findByRole("form", { name: "Sample settings" });
      await change("A", "2");
      router.history.push("/elsewhere");
      const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
      await userEvent.click(within(dialog).getByRole("button", { name: "Save and leave" }));
      save.settle();
      expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
    });
  });

  it("takes a failed save's bar away once a reload shows what the person chose", async () => {
    const parts: SettingsPart<Values>[] = [
      {
        name: "a part",
        keys: ["a"],
        save: () => Promise.reject(new Error("Lookout couldn’t be reached. Try again.")),
      },
    ];
    const { reload } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Nothing was saved.");
    // Someone saved the same: nothing is left, and no stale "Nothing was saved".
    reload({ a: "2", b: "1", c: "1" });
    expect(bar()).not.toBeInTheDocument();
  });

  it("lets a way out that comes just after a save join the ones waiting on it, so the later link goes last", async () => {
    // Theirs matches mine, so once the save has ended nothing is unsaved,
    // and its answer waits a timer, for what the save reloaded to render.
    const { save, parts, server } = sameAsMine();
    const { router } = renderSample({ saved, parts, server });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    router.history.push("/elsewhere");
    // A second link the moment the save has ended, before that timer.
    const observer = new MutationObserver(() => {
      if (document.body.textContent.includes("What they saved matches")) {
        observer.disconnect();
        router.history.push("/later");
      }
    });
    observer.observe(document.body, { childList: true, subtree: true, characterData: true });
    save.settle();
    expect(await screen.findByRole("heading", { name: "Later" })).toBeInTheDocument();
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/later");
    });
    observer.disconnect();
  });

  it("lets a way out that comes the moment a full save ends join the ones waiting, so the later link goes last", async () => {
    const save = held();
    const parts: SettingsPart<Values>[] = [
      { name: "a part", keys: ["a"], save: () => save.promise },
    ];
    const { router } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    router.history.push("/elsewhere");
    const observer = new MutationObserver(() => {
      if (document.body.textContent.includes("Saved 1 change.")) {
        observer.disconnect();
        router.history.push("/later");
      }
    });
    observer.observe(document.body, { childList: true, subtree: true, characterData: true });
    save.settle();
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/later");
    });
    expect(screen.getByRole("heading", { name: "Later" })).toBeInTheDocument();
    observer.disconnect();
  });

  it("waits for theirs to reload when onSettled fails, before it decides", async () => {
    const { save, parts, server } = sameAsMine();
    const { router } = renderSample({
      saved,
      parts,
      server,
      queryInParent: true,
      serverMs: 50,
      onSettled: () => Promise.reject(new Error("The overrides couldn’t reload.")),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Save and leave" }));
    save.settle();
    // Theirs, slow to reload, matches mine: it leaves.
    expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
  });

  it("keeps each part's own reason when onSettled throws", async () => {
    const parts: SettingsPart<Values>[] = [
      {
        name: "b part",
        keys: ["b"],
        save: () => Promise.reject(new Error("b is no longer allowed. Ask an admin to allow it.")),
      },
    ];
    renderSample({
      saved,
      parts,
      onSettled: () => {
        throw new Error("onSettled broke.");
      },
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Nothing was saved.The b part didn’t save: b is no longer allowed. Ask an admin to allow it.",
    );
    expect(theBar()).not.toHaveTextContent("something went wrong");
  });

  it("closes the question by itself when a reload, with no save, brings theirs matching every change", async () => {
    const { router, reload } = renderSample({ saved, parts: partsFor().parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    router.history.push("/elsewhere");
    expect(
      await screen.findByRole("dialog", { name: "Leave without saving?" }),
    ).toBeInTheDocument();
    // Someone saves the same, and the page reloads it under the question.
    reload({ a: "2", b: "1", c: "1" });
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

describe("SettingsForm, with parts that come and go", () => {
  it("doesn't count, or keep, a change to a setting no part holds any more", async () => {
    const { parts, sent } = partsFor();
    const { withParts } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    expect(bar()).toHaveTextContent("1 unsaved change");

    // b's part goes, as a Team the person has left does on Notifications.
    withParts(parts.filter((p) => !p.keys.includes("b")));
    await waitFor(() => {
      expect(bar()).not.toBeInTheDocument();
    });
    expect(input("B")).toHaveAccessibleName("B");
    expect(screen.getByRole("status")).toHaveTextContent(/^$/);

    // Back, its old change doesn't come back.
    withParts(parts);
    expect(input("B")).toHaveValue("1");
    expect(bar()).not.toBeInTheDocument();
    await change("C", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent("Saved 1 change.");
    });
    expect(sent).toEqual([{ part: "c", values: { a: "1", b: "1", c: "2" } }]);
  });

  it("no longer says why a part that has gone didn't save, and says the rest", async () => {
    const { parts } = partsFor((key) => Promise.reject(new Error(`${key} is no longer allowed.`)));
    const { withParts } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(within(theBar()).getByRole("alert").textContent).toBe(
        "Nothing was saved.The a part didn’t save: a is no longer allowed.The b part didn’t save: b is no longer allowed.Your changes are still here.",
      );
    });

    // b's part goes, as an extra address being removed does.
    withParts(parts.filter((p) => !p.keys.includes("b")));
    await waitFor(() => {
      expect(within(theBar()).getByRole("alert").textContent).toBe(
        "Nothing was saved.The a part didn’t save: a is no longer allowed.Your changes are still here.",
      );
    });
    expect(theBar()).toHaveTextContent("1 unsaved change");

    // And a's too: nothing is left to say, or to save.
    withParts(parts.filter((p) => p.keys.includes("c")));
    await waitFor(() => {
      expect(bar()).not.toBeInTheDocument();
    });
  });

  it("doesn't say it again when a part holding its settings comes back", async () => {
    const { parts } = partsFor((key) => Promise.reject(new Error(`${key} is no longer allowed.`)));
    const { withParts } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await within(theBar()).findByRole("alert");
    withParts(parts.filter((p) => !p.keys.includes("b")));
    await waitFor(() => {
      expect(theBar()).not.toHaveTextContent("The b part");
    });
    // b's part is back, as an extra address whose removal failed is: what
    // was said of it went with it, for good.
    withParts(parts);
    await act(() => new Promise((r) => setTimeout(r, 20)));
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "Nothing was saved.The a part didn’t save: a is no longer allowed.Your changes are still here.",
    );
    expect(input("B")).toHaveAccessibleName("B");
  });

  it("counts only what's left, once a part that didn't save has gone", async () => {
    const { parts } = partsFor((key) =>
      key === "a" ? Promise.resolve() : Promise.reject(new Error(`${key} is no longer allowed.`)),
    );
    const { withParts } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await change("C", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect(await within(theBar()).findByRole("alert")).toHaveTextContent("Saved 1 of 3 changes.");
    withParts(parts.filter((p) => !p.keys.includes("c")));
    await waitFor(() => {
      expect(within(theBar()).getByRole("alert").textContent).toBe(
        "Saved 1 of 2 changes.The b part didn’t save: b is no longer allowed.",
      );
    });
  });

  it("doesn't say nothing was saved when a saveOnly's own part has gone, after a Save that saved some", async () => {
    const { parts } = partsFor((key) =>
      key === "a" ? Promise.resolve() : Promise.reject(new Error(`${key} is no longer allowed.`)),
    );
    const { withParts } = renderSample({ saved, parts, thenSaveC: true });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect(await within(theBar()).findByRole("alert")).toHaveTextContent("Saved 1 of 2 changes.");
    // C saved alone, as a stop link's Turn off is, and refused too.
    await userEvent.click(screen.getByRole("button", { name: "Then save C" }));
    await waitFor(() => {
      expect(within(theBar()).getByRole("alert")).toHaveTextContent(
        /^The c part didn’t save: c is no longer allowed\./,
      );
    });
    withParts(parts.filter((p) => !p.keys.includes("c")));
    // A saved: the bar says what's still unsaved, not that nothing was.
    await waitFor(() => {
      expect(within(theBar()).getByRole("alert").textContent).toBe(
        "The b part didn’t save: b is no longer allowed.Your changes are still here.",
      );
    });
  });

  it("stops saying a renamed part didn't save once a saveOnly has saved it", async () => {
    let refuseC = true;
    const { parts } = partsFor((key) =>
      key === "a" || (key === "c" && refuseC)
        ? Promise.reject(new Error(`${key} is no longer allowed.`))
        : Promise.resolve(),
    );
    const { withParts } = renderSample({ saved, parts, thenSaveC: true });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("C", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(within(theBar()).getByRole("alert")).toHaveTextContent("The c part didn’t save");
    });
    // c's part is renamed, as a Team on Notifications is by a reload: it
    // holds the same settings.
    withParts(parts.map((p) => (p.name === "c part" ? { ...p, name: "c part, renamed" } : p)));
    // C saved alone, as a stop link's Turn off is, and saved this time.
    refuseC = false;
    await userEvent.click(screen.getByRole("button", { name: "Then save C" }));
    await waitFor(() => {
      expect(within(theBar()).getByRole("alert").textContent).toBe(
        "The a part didn’t save: a is no longer allowed.Your changes are still here.",
      );
    });
    // Saved, C is no longer marked.
    expect(input("C")).toHaveAccessibleName("C");
  });

  it("keeps saying a save that threw didn't save, whatever parts come and go", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const cancel = vi
      .spyOn(QueryClient.prototype, "cancelQueries")
      .mockRejectedValueOnce(new Error("The cache broke."));
    try {
      const { parts } = partsFor();
      const withQuery = parts.map((p) => ({ ...p, queryKey: [`${p.name} query`] }));
      const { withParts } = renderSample({ saved, parts: withQuery });
      await screen.findByRole("form", { name: "Sample settings" });
      await change("A", "2");
      await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
      const said =
        "Nothing was saved.The settings didn’t save: something went wrong. Try again.Your changes are still here.";
      await waitFor(() => {
        expect(within(theBar()).getByRole("alert").textContent).toBe(said);
      });
      expect(error).toHaveBeenCalledWith("A settings form's save threw:", expect.any(Error));
      // It's of no one part, so no part's going takes it away.
      withParts(withQuery.filter((p) => !p.keys.includes("c")));
      await act(() => new Promise((r) => setTimeout(r, 20)));
      expect(within(theBar()).getByRole("alert").textContent).toBe(said);
    } finally {
      cancel.mockRestore();
      error.mockRestore();
    }
  });
});

describe("SettingsForm's saveOnly", () => {
  it("sends only those settings' changes, and leaves the others unsaved", async () => {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const results: boolean[] = [];
    const { parts, sent } = partsFor((key) => (key === "a" ? held : Promise.resolve()));
    renderSample({ saved, parts, onlyDone: (done) => results.push(done) });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
    // It says what it's saving: one change, not both.
    await waitFor(() => {
      expect(theBar()).toHaveTextContent("Saving 1 change…");
    });
    expect(screen.getByRole("status")).toHaveTextContent("Saving 1 change…");
    // Another can't start while it runs.
    await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
    release();
    await waitFor(() => {
      expect(results).toEqual([false, true]);
    });
    expect(sent).toEqual([{ part: "a", values: { a: "2", b: "1", c: "1" } }]);
    // b is still a change, for the bar's Save.
    expect(input("A")).toHaveAccessibleName("A");
    expect(input("B")).toHaveAccessibleName("B not saved");
    expect(input("B")).toHaveValue("2");
    expect(theBar()).toHaveTextContent("1 unsaved change");

    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent("Saved 1 change.");
    });
    // Built on what's saved, which this sample moves only on a reload: b alone changes.
    expect(sent.at(-1)).toEqual({ part: "b", values: { a: "1", b: "2", c: "1" } });
  });

  it("resolves false when its change doesn't save, keeps it, and says only that it didn't", async () => {
    const results: boolean[] = [];
    const { parts } = partsFor(() => Promise.reject(new Error("a is no longer allowed.")));
    renderSample({ saved, parts, onlyDone: (done) => results.push(done) });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([false]);
    });
    // Only A was tried, so not "Nothing was saved."; A, the one change, has
    // its own line, so it ends as the others do.
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "The a part didn’t save: a is no longer allowed.Your changes are still here.",
    );
    expect(input("A")).toHaveAccessibleName("A not saved");

    // With another change left, it says that's still to save.
    await change("B", "2");
    await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([false, false]);
    });
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "The a part didn’t save: a is no longer allowed.Your other changes aren’t saved yet.",
    );
    expect(theBar()).toHaveTextContent("2 unsaved changes");
  });

  it("keeps what the last Save said of the parts it doesn't touch", async () => {
    const results: boolean[] = [];
    const { parts, sent } = partsFor((key) =>
      key === "b" ? Promise.reject(new Error("b is no longer allowed.")) : Promise.resolve(),
    );
    renderSample({ saved, parts, onlyA: "5", onlyDone: (done) => results.push(done) });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect(await within(theBar()).findByRole("alert")).toHaveTextContent(
      "The b part didn’t save: b is no longer allowed.",
    );
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "Nothing was saved.The b part didn’t save: b is no longer allowed.Your changes are still here.",
    );
    // A, set to 5 and saved alone, as Turn off does, and b's reason stays said.
    await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([true]);
    });
    expect(sent.map((x) => x.part)).toEqual(["b", "a"]);
    // Something has saved since, so not "Nothing was saved.": b's reason
    // heads the bar instead.
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "The b part didn’t save: b is no longer allowed.Your changes are still here.",
    );
    expect(input("B")).toHaveAccessibleName("B not saved");
  });

  it("holds a way out that came during a save until a saveOnly that started as it ended has ended too", async () => {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const { parts, sent } = partsFor((key) =>
      key === "a"
        ? held
        : key === "c"
          ? Promise.reject(new Error("c is no longer allowed."))
          : Promise.resolve(),
    );
    const { router } = renderSample({ saved, parts, thenSaveC: true });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    // C waits for the save, then saves alone; then a link, while A saves.
    await userEvent.click(screen.getByRole("button", { name: "Then save C" }));
    router.history.push("/elsewhere");
    release();
    // A saved, then C didn't: the link doesn't go, and the question asks.
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    expect(dialog).toHaveAccessibleDescription(
      "You have 1 unsaved change on Sample settings. If you leave, they’re discarded.",
    );
    expect(sent.map((x) => x.part)).toEqual(["a", "c"]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    expect(router.state.location.pathname).toBe("/");
    expect(input("C")).toHaveAccessibleName("C not saved");
  });
});

describe("SettingsForm's saveOnlyAfterSave", () => {
  /** A Save of A held, then a link, then C saved alone after it, failing or not. */
  async function linkThenC(cFails: boolean) {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const { parts, sent } = partsFor((key) =>
      key === "a"
        ? held
        : key === "c" && cFails
          ? Promise.reject(new Error("c is no longer allowed."))
          : Promise.resolve(),
    );
    const { router } = renderSample({ saved, parts, thenSaveC: true });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    // The link first, while A saves; then C, after the save.
    router.history.push("/elsewhere");
    await userEvent.click(screen.getByRole("button", { name: "Then save C" }));
    release();
    return { router, sent };
  }

  it("holds a way out that came before it until it has ended, and asks if it failed", async () => {
    const { router, sent } = await linkThenC(true);
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    expect(sent.map((x) => x.part)).toEqual(["a", "c"]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    expect(router.state.location.pathname).toBe("/");
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "The c part didn’t save: c is no longer allowed.Your changes are still here.",
    );
    expect(input("C")).toHaveAccessibleName("C not saved");
  });

  it("lets a way out that came before it go, without asking, once it has saved", async () => {
    const { router, sent } = await linkThenC(false);
    expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
    expect(router.state.location.pathname).toBe("/elsewhere");
    expect(sent.map((x) => x.part)).toEqual(["a", "c"]);
  });
});

describe("SettingsForm's saveOnly, after a Save", () => {
  it("still lets the bar's Saved line go after 4 seconds when it has nothing to send", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const { parts } = partsFor();
      renderSample({ saved, parts, onlyDone: () => undefined });
      await screen.findByRole("form", { name: "Sample settings" });
      await change("A", "2");
      await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
      await waitFor(() => {
        expect(bar()).toHaveTextContent("Saved 1 change.");
      });
      // A as it's saved: nothing to send.
      await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
      act(() => {
        vi.advanceTimersByTime(4100);
      });
      expect(bar()).not.toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps what the API refused of other parts in the last Save, when it fails", async () => {
    const results: boolean[] = [];
    const refused = new Error("refused");
    const { parts } = partsFor((key) =>
      key === "b"
        ? Promise.reject(refused)
        : key === "a"
          ? Promise.reject(new Error("a is no longer allowed."))
          : Promise.resolve(),
    );
    renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
      refusal: (e) => (e === refused ? ["b may not be 2."] : null),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect(await within(theBar()).findByRole("alert")).toHaveTextContent(
      "The b part didn’t save: b may not be 2.",
    );
    await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([false]);
    });
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      // Both unsaved changes have their own line: it ends as the others do.
      "The a part didn’t save: a is no longer allowed.The b part didn’t save: b may not be 2.Your changes are still here.",
    );
  });
});

describe("SettingsForm's saveOnlyAfterSave, after a Save the API refused", () => {
  /**
   * B changed and saved, held, then refused by the API, which says so of a
   * setting the page doesn't show; then C saved alone after it, failing or
   * not.
   */
  async function refusedThenC(cFails: boolean) {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const refused = new Error("refused");
    const { parts, sent } = partsFor((key) =>
      key === "b"
        ? held.then(() => Promise.reject(refused))
        : key === "c" && cFails
          ? Promise.reject(new Error("c is no longer allowed."))
          : Promise.resolve(),
    );
    renderSample({
      saved,
      parts,
      thenSaveC: true,
      refusal: (e) => (e === refused ? ["b may not be 2."] : null),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await userEvent.click(screen.getByRole("button", { name: "Then save C" }));
    release();
    await waitFor(() => {
      expect(sent.map((x) => x.part)).toEqual(["b", "c"]);
    });
    await waitFor(() => {
      expect(screen.getByRole("status").textContent).not.toMatch(/^Saving/);
    });
  }

  it("keeps the refusal, and counts nothing to fix, when C saves", async () => {
    await refusedThenC(false);
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "The b part didn’t save: b may not be 2.Your changes are still here.",
    );
    expect(theBar()).not.toHaveTextContent("0 settings");
  });

  it("keeps the refusal when C fails", async () => {
    await refusedThenC(true);
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      // Both unsaved changes have their own line: it ends as the others do.
      "The c part didn’t save: c is no longer allowed.The b part didn’t save: b may not be 2.Your changes are still here.",
    );
  });

  it("no longer lists a setting to fix whose part has saved since", async () => {
    const results: boolean[] = [];
    let allowA = false;
    const refused = new Error("refused");
    const { parts } = partsFor((key) =>
      key === "c" || (key === "a" && allowA) ? Promise.resolve() : Promise.reject(refused),
    );
    renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
      markRefused: true,
      refusal: (e) => (e === refused ? ["Not that one."] : null),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    const alert = await within(theBar()).findByRole("alert");
    expect(alert.textContent).toBe("2 settings need fixing before this can save.AB");
    // A, saved alone, as the API now allows it: only B is left to fix.
    allowA = true;
    await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([true]);
    });
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "1 setting needs fixing before this can save.B",
    );
    expect(input("A")).not.toHaveAttribute("aria-invalid");
    expect(input("B")).toHaveAttribute("aria-invalid", "true");
  });
});

describe("SettingsForm's question, with a save it didn't start under way", () => {
  /**
   * B changed, a link asking, then A saved alone from behind the question,
   * as a stop link's Turn off is from a dialog over it, its save held until
   * settle is called, or for good.
   */
  async function questionOverASave() {
    let settle: (fail: boolean) => void = () => {};
    const held = new Promise<void>((resolve, reject) => {
      settle = (fail) => {
        if (fail) reject(new Error("a is no longer allowed."));
        else resolve();
      };
    });
    const results: boolean[] = [];
    const { parts } = partsFor((key) => (key === "a" ? held : Promise.resolve()));
    const { router } = renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    const keep = within(dialog).getByRole("button", { name: "Keep editing" });
    expect(keep).toHaveFocus();
    fireEvent.click(screen.getByRole("button", { name: "Save A only", hidden: true }));
    const status = within(dialog).getByRole("status");
    await waitFor(() => {
      expect(status).toHaveTextContent("Saving your change…");
    });
    return { dialog, keep, status, settle, results, router };
  }

  it("waits for it to answer Discard changes or Save and leave, and stays if it failed, saying why", async () => {
    const { dialog, keep, status, settle, results, router } = await questionOverASave();
    expect(within(dialog).getByRole("button", { name: "Discard changes" })).toBeDisabled();
    expect(within(dialog).getByRole("button", { name: "Save and leave" })).toBeDisabled();
    // Keep editing loses nothing, so it stays, with focus.
    expect(keep).toBeEnabled();
    expect(keep).toHaveFocus();

    settle(true);
    await waitFor(() => {
      expect(results).toEqual([false]);
    });
    await waitFor(() => {
      expect(within(dialog).getByRole("button", { name: "Discard changes" })).toBeEnabled();
    });
    // It failed: the question stays, says why, and keeps focus.
    expect(screen.getByRole("dialog", { name: "Leave without saving?" })).toBe(dialog);
    expect(status).toHaveTextContent("The a part didn’t save: a is no longer allowed.");
    expect(dialog).toHaveAccessibleDescription(
      "You have 2 unsaved changes on Sample settings. If you leave, they’re discarded.The a part didn’t save: a is no longer allowed.",
    );
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
    expect(router.state.location.pathname).toBe("/");
  });

  it("says nothing more once it has saved", async () => {
    const { dialog, keep, status, settle, results } = await questionOverASave();
    settle(false);
    await waitFor(() => {
      expect(results).toEqual([true]);
    });
    await waitFor(() => {
      expect(status).toHaveTextContent(/^$/);
    });
    expect(dialog).toHaveAccessibleDescription(
      "You have 1 unsaved change on Sample settings. If you leave, they’re discarded.",
    );
    expect(keep).toHaveFocus();
  });

  for (const how of ["Keep editing", "Escape"] as const) {
    it(`lets the person keep editing, with ${how}, while a save never answers`, async () => {
      const { keep, router } = await questionOverASave();
      if (how === "Escape") await userEvent.keyboard("{Escape}");
      else await userEvent.click(keep);
      await waitFor(() => {
        expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
      });
      expect(router.state.location.pathname).toBe("/");
      expect(theBar()).toHaveTextContent("Saving 1 change…");
    });
  }
});

describe("SettingsForm's saveOnly, with other settings", () => {
  it("doesn't list, or move focus to, a setting it didn't send that can't be saved", async () => {
    const results: boolean[] = [];
    const { parts } = partsFor((key) =>
      key === "a" ? Promise.reject(new Error("a is no longer allowed.")) : Promise.resolve(),
    );
    renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
      bInvalid: "x",
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "x");
    expect(input("B")).toHaveAttribute("aria-invalid", "true");
    await userEvent.click(input("A"));
    fireEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([false]);
    });
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "The a part didn’t save: a is no longer allowed.Your other changes aren’t saved yet.",
    );
    expect(input("A")).toHaveFocus();
  });

  it("doesn't move focus to a setting the last Save listed to fix, when it fails", async () => {
    const results: boolean[] = [];
    const refused = new Error("refused");
    const { parts } = partsFor((key) =>
      key === "b"
        ? Promise.reject(refused)
        : key === "a"
          ? Promise.reject(new Error("a is no longer allowed."))
          : Promise.resolve(),
    );
    renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
      markRefused: true,
      refusal: (e) => (e === refused ? ["Not that one."] : null),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect((await within(theBar()).findByRole("alert")).textContent).toBe(
      "1 setting needs fixing before this can save.B",
    );
    await userEvent.click(input("A"));
    fireEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([false]);
    });
    // B is still listed, but focus stays where it was.
    expect(within(theBar()).getByRole("alert")).toHaveTextContent(
      "1 setting needs fixing before this can save.",
    );
    expect(input("A")).toHaveFocus();
  });

  it("titles the bar when a saveOnly saves after one that failed", async () => {
    const results: boolean[] = [];
    let allowA = false;
    const { parts } = partsFor((key) =>
      key === "b"
        ? Promise.reject(new Error("b is no longer allowed."))
        : key === "a" && !allowA
          ? Promise.reject(new Error("a is no longer allowed."))
          : Promise.resolve(),
    );
    renderSample({ saved, parts, onlyA: "5", onlyDone: (done) => results.push(done) });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await within(theBar()).findByRole("alert");
    await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([false]);
    });
    allowA = true;
    await userEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([false, true]);
    });
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "The b part didn’t save: b is no longer allowed.Your changes are still here.",
    );
  });
});

describe("SettingsForm's question, over a saveOnly after a Save that failed", () => {
  it("says nothing of the earlier failure once the saveOnly over it has saved", async () => {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const results: boolean[] = [];
    const { parts } = partsFor((key) =>
      key === "b"
        ? Promise.reject(new Error("b is no longer allowed."))
        : key === "a"
          ? held
          : Promise.resolve(),
    );
    const { router } = renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await within(theBar()).findByRole("alert");
    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    fireEvent.click(screen.getByRole("button", { name: "Save A only", hidden: true }));
    const status = within(dialog).getByRole("status");
    await waitFor(() => {
      expect(status).toHaveTextContent("Saving your change…");
    });
    release();
    await waitFor(() => {
      expect(results).toEqual([true]);
    });
    // B's failure is still the bar's to say, not the question's: A saved.
    await waitFor(() => {
      expect(status).toHaveTextContent(/^$/);
    });
    expect(screen.getByRole("region", { name: "Unsaved changes", hidden: true })).toHaveTextContent(
      "The b part didn’t save: b is no longer allowed.",
    );
  });

  it("stops saying why a save it didn't start failed once Save and leave starts", async () => {
    let fail = () => {};
    const held = new Promise<void>((_, reject) => {
      fail = () => {
        reject(new Error("a is no longer allowed."));
      };
    });
    const results: boolean[] = [];
    const { parts } = partsFor((key) => (key === "a" ? held : new Promise<void>(() => {})));
    const { router } = renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    fireEvent.click(screen.getByRole("button", { name: "Save A only", hidden: true }));
    fail();
    const status = within(dialog).getByRole("status");
    await waitFor(() => {
      expect(status).toHaveTextContent("The a part didn’t save: a is no longer allowed.");
    });
    // Save and leave sends both again, and B's never answers.
    await userEvent.click(within(dialog).getByRole("button", { name: "Save and leave" }));
    await waitFor(() => {
      expect(status).toHaveTextContent(/^$/);
    });
  });
});

describe("SettingsForm's question, over a saveOnly that fails after a Save that failed", () => {
  it("says only what the saveOnly didn't save, not what it kept of the Save", async () => {
    const results: boolean[] = [];
    const { parts } = partsFor((key) =>
      key === "b"
        ? Promise.reject(new Error("b is no longer allowed."))
        : key === "a"
          ? Promise.reject(new Error("a is no longer allowed."))
          : Promise.resolve(),
    );
    const { router } = renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await within(theBar()).findByRole("alert");
    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    // Discard changes has focus as the save starts, and is disabled by it.
    const discard = within(dialog).getByRole("button", { name: "Discard changes" });
    discard.focus();
    fireEvent.click(screen.getByRole("button", { name: "Save A only", hidden: true }));
    await waitFor(() => {
      expect(discard).toBeDisabled();
    });
    // Focus goes to Keep editing, so it stays in the question.
    expect(within(dialog).getByRole("button", { name: "Keep editing" })).toHaveFocus();
    await waitFor(() => {
      expect(results).toEqual([false]);
    });
    expect(within(dialog).getByRole("status").textContent).toBe(
      "The a part didn’t save: a is no longer allowed.",
    );
  });
});

describe("SettingsForm's Save and leave, with a saveOnly chained onto it", () => {
  /**
   * A changed, then a link asking; Save and leave, its save of A held; then
   * C saved alone after it, from behind the question, held too, then
   * failing or not. Waits until A has saved and C's save is out.
   */
  async function saveAndLeaveThenC(
    cFails: boolean,
    aFails = false,
    { holdC = false }: { holdC?: boolean } = {},
  ) {
    let releaseA = () => {};
    const a = new Promise<void>((resolve, reject) => {
      releaseA = () => {
        if (aFails) reject(new Error("a is no longer allowed."));
        else resolve();
      };
    });
    let releaseC = () => {};
    const c = new Promise<void>((resolve, reject) => {
      releaseC = () => {
        if (cFails) reject(new Error("c is no longer allowed."));
        else resolve();
      };
    });
    const { parts, sent } = partsFor((key) =>
      key === "a" ? a : key === "c" ? c : Promise.resolve(),
    );
    const { router } = renderSample({ saved, parts, thenSaveC: true });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Save and leave" }));
    fireEvent.click(screen.getByRole("button", { name: "Then save C", hidden: true }));
    releaseA();
    await waitFor(() => {
      expect(sent.map((x) => x.part)).toEqual(["a", "c"]);
    });
    // A's save has ended, but C's is still out: the question waits for it,
    // busy, saying so, with Keep editing to press.
    const status = within(dialog).getByRole("status");
    await waitFor(() => {
      expect(status).toHaveTextContent("Saving your change…");
    });
    expect(router.state.location.pathname).toBe("/");
    expect(within(dialog).getByRole("button", { name: "Keep editing" })).toHaveFocus();
    if (!holdC) releaseC();
    return { router, dialog, status, releaseC };
  }

  // After Keep editing on the question busy for C, a way out while C still
  // saves isn't swallowed by what Save and leave left behind (#388).
  for (const cFails of [false, true]) {
    // (Back: below, in the browser's history, as a history in memory
    // doesn't wait on the question for Back. Sign out: in
    // Notifications.test.tsx, which has the shell.)
    it(`lets a link go after Keep editing while C ${cFails ? "fails" : "saves"}, once it ends`, async () => {
      const { router, dialog, releaseC } = await saveAndLeaveThenC(cFails, true, {
        holdC: true,
      });
      await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
      await waitFor(() => {
        expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
      });
      // Something outside the form has focus as the next way out comes.
      const outside = screen.getByRole("button", { name: "Then save C" });
      outside.focus();
      router.history.push("/elsewhere");
      releaseC();
      // C ends; A is still unsaved, so the link asks, rather than being dropped.
      const next = await screen.findByRole("dialog", { name: "Leave without saving?" });
      expect(router.state.location.pathname).toBe("/");
      // Keep editing gives focus back to what had it as the question opened:
      // the button outside the form, as C's save, ending, left it there
      // rather than moving it to a setting (#434).
      await userEvent.click(within(next).getByRole("button", { name: "Keep editing" }));
      await waitFor(() => {
        expect(outside).toHaveFocus();
      });
      // And the link goes, on Discard changes.
      router.history.push("/elsewhere");
      const again = await screen.findByRole("dialog", { name: "Leave without saving?" });
      await userEvent.click(within(again).getByRole("button", { name: "Discard changes" }));
      expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
    });
  }

  it("waits for it, and stays, saying why, when it fails", async () => {
    const { router, dialog, status } = await saveAndLeaveThenC(true);
    await waitFor(() => {
      expect(status).toHaveTextContent("The c part didn’t save: c is no longer allowed.");
    });
    expect(screen.getByRole("dialog", { name: "Leave without saving?" })).toBe(dialog);
    expect(router.state.location.pathname).toBe("/");
    expect(within(dialog).getByRole("button", { name: "Discard changes" })).toBeEnabled();
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
  });

  it("closes once it ends, when its own save failed, and the bar says so, though C saved", async () => {
    const { router } = await saveAndLeaveThenC(false, true);
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
    });
    expect(router.state.location.pathname).toBe("/");
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "The a part didn’t save: a is no longer allowed.Your changes are still here.",
    );
    expect(input("A")).toHaveAccessibleName("A not saved");
    expect(input("C")).toHaveAccessibleName("C");
    expect(screen.getByRole("form", { name: "Sample settings" })).toContainElement(
      document.activeElement as HTMLElement,
    );
  });

  it("closes once it ends, when its own save failed, and the bar names both, when C failed too", async () => {
    const { router } = await saveAndLeaveThenC(true, true);
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
    });
    expect(router.state.location.pathname).toBe("/");
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      // Both unsaved changes have their own line: it ends as the others do.
      "The c part didn’t save: c is no longer allowed.The a part didn’t save: a is no longer allowed.Your changes are still here.",
    );
    expect(theBar()).toHaveTextContent("2 unsaved changes");
  });

  it("waits for it, then goes without asking again, when it saves", async () => {
    const { router } = await saveAndLeaveThenC(false);
    expect(await screen.findByRole("heading", { name: "Elsewhere" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/elsewhere");
    expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
  });
});

describe("SettingsForm's saveOnly, after a Save that sent nothing", () => {
  it("keeps saying which settings need fixing, whether it saves or not", async () => {
    const results: boolean[] = [];
    let aFails = false;
    const { parts } = partsFor((key) =>
      key === "a" && aFails
        ? Promise.reject(new Error("a is no longer allowed."))
        : Promise.resolve(),
    );
    renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
      bInvalid: "x",
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "x");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect((await within(theBar()).findByRole("alert")).textContent).toBe(
      "1 setting needs fixing before this can save.B",
    );
    // A, saved alone: B still can't be saved, and the bar still says so.
    fireEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([true]);
    });
    expect(within(theBar()).getByRole("alert").textContent).toBe(
      "1 setting needs fixing before this can save.B",
    );
    // And if A doesn't save, B is still named, with A's failure.
    aFails = true;
    fireEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([true, false]);
    });
    expect(within(theBar()).getByRole("alert")).toHaveTextContent(
      "The a part didn’t save: a is no longer allowed.",
    );
    expect(within(theBar()).getByRole("alert")).toHaveTextContent(
      "1 setting needs fixing before this can save.B",
    );
  });
});

describe("SettingsForm's saveOnly, refused again", () => {
  it("still lists, and focuses, the setting its own part's refusal marks", async () => {
    const results: boolean[] = [];
    const refused = new Error("refused");
    const { parts } = partsFor((key) =>
      key === "a" ? Promise.reject(refused) : Promise.resolve(),
    );
    renderSample({
      saved,
      parts,
      onlyA: "5",
      onlyDone: (done) => results.push(done),
      markRefused: true,
      refusal: (e) => (e === refused ? ["Not that one."] : null),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect((await within(theBar()).findByRole("alert")).textContent).toBe(
      "1 setting needs fixing before this can save.A",
    );
    await userEvent.click(input("C"));
    fireEvent.click(screen.getByRole("button", { name: "Save A only" }));
    await waitFor(() => {
      expect(results).toEqual([false]);
    });
    const alert = within(theBar()).getByRole("alert");
    expect(within(alert).getByRole("link", { name: "A" })).toBeInTheDocument();
    expect(input("A")).toHaveFocus();
  });
});

describe("SettingsForm, in the browser's history", () => {
  /** In the browser's history, from /later to the form, with A changed. */
  async function formFromLater(setup: Setup) {
    const { router } = renderSample(setup, { browser: true });
    await screen.findByRole("heading", { name: "Later" });
    act(() => {
      router.history.push("/");
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    return { router };
  }

  // Back after Keep editing on the question busy for C, chained onto a Save
  // and leave whose own save failed: a stale decision of that Save and
  // leave mustn't answer Back's question (#388).
  for (const cFails of [false, true]) {
    it(`lets Back go after Keep editing while C ${cFails ? "fails" : "saves"}, once it ends`, async () => {
      let releaseA = () => {};
      const a = new Promise<void>((_, reject) => {
        releaseA = () => {
          reject(new Error("a is no longer allowed."));
        };
      });
      let releaseC = () => {};
      const c = new Promise<void>((resolve, reject) => {
        releaseC = () => {
          if (cFails) reject(new Error("c is no longer allowed."));
          else resolve();
        };
      });
      const { parts, sent } = partsFor((key) =>
        key === "a" ? a : key === "c" ? c : Promise.resolve(),
      );
      const { router } = await formFromLater({ saved, parts, thenSaveC: true });
      router.history.push("/elsewhere");
      const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
      await userEvent.click(within(dialog).getByRole("button", { name: "Save and leave" }));
      fireEvent.click(screen.getByRole("button", { name: "Then save C", hidden: true }));
      releaseA();
      await waitFor(() => {
        expect(sent.map((x) => x.part)).toEqual(["a", "c"]);
      });
      await waitFor(() => {
        expect(within(dialog).getByRole("status")).toHaveTextContent("Saving your change…");
      });
      await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
      await waitFor(() => {
        expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
      });
      expect(window.location.pathname).toBe("/");
      act(() => {
        window.history.back();
      });
      await act(() => new Promise((r) => setTimeout(r, 20)));
      releaseC();
      // A is still unsaved, so Back asks, rather than being undone.
      const again = await screen.findByRole("dialog", { name: "Leave without saving?" });
      await userEvent.click(within(again).getByRole("button", { name: "Discard changes" }));
      expect(await screen.findByRole("heading", { name: "Later" })).toBeInTheDocument();
      expect(window.location.pathname).toBe("/later");
    });
  }

  it("decides nothing, and doesn't move the browser, once the form has gone mid Save and leave", async () => {
    let releaseA = () => {};
    const a = new Promise<void>((_, reject) => {
      releaseA = () => {
        reject(new Error("a is no longer allowed."));
      };
    });
    const { parts } = partsFor((key) => (key === "a" ? a : Promise.resolve()));
    const { router } = await formFromLater({ saved, parts });
    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Save and leave" }));
    // The session ends: the app goes to sign in, and the form with it.
    act(() => {
      router.history.push("/sign-in");
    });
    await waitFor(() => {
      expect(screen.queryByRole("form", { name: "Sample settings" })).toBeNull();
    });
    const go = vi.spyOn(window.history, "go");
    try {
      releaseA();
      await act(() => new Promise((r) => setTimeout(r, 300)));
      // Its failure decides nothing: the browser isn't moved back to it.
      expect(go).not.toHaveBeenCalled();
    } finally {
      go.mockRestore();
    }
  });

  it("lets every way out go once the form has gone while Keep editing brings the browser back (#434)", async () => {
    const guards = new LeaveGuards();
    const { parts } = partsFor();
    const { router } = await formFromLater({ saved, parts, guards });
    // Sign out asks, then Back joins it, which moves the browser to /later.
    let signedOut: boolean | undefined;
    void guards.confirm().then((go) => {
      signedOut = go;
    });
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    act(() => {
      window.history.back();
    });
    await waitFor(() => {
      expect(window.location.pathname).toBe("/later");
    });
    // The browser can't be brought back, so Keep editing waits up to 2 seconds.
    const go = vi.spyOn(window.history, "go").mockImplementation(() => undefined);
    try {
      await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
      expect(go).toHaveBeenCalled();
      // Meanwhile the session ends: the app goes to sign in, and the form with it.
      act(() => {
        router.history.push("/sign-in");
      });
      await waitFor(() => {
        expect(screen.queryByRole("form", { name: "Sample settings" })).toBeNull();
      });
      // Once the wait is over, Sign out isn't left waiting on the gone form.
      await waitFor(
        () => {
          expect(signedOut).toBe(true);
        },
        { timeout: 3000 },
      );
      expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
    } finally {
      go.mockRestore();
    }
  });
});

describe("SettingsForm, giving focus back as a save ends", () => {
  /** A changed, then saved from the bar, its save held until release is called. */
  async function savingA(fails = false) {
    let release = () => {};
    const held = new Promise<void>((resolve, reject) => {
      release = () => {
        if (fails) reject(new Error("a is no longer allowed."));
        else resolve();
      };
    });
    const { parts } = partsFor((key) => (key === "a" ? held : Promise.resolve()));
    renderSample({ saved, parts, thenSaveC: true });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    expect(theBar()).toHaveTextContent("Saving 1 change…");
    return { release };
  }

  for (const fails of [false, true]) {
    it(`leaves it on something live outside the form when the save ${fails ? "fails" : "saves"} (#434)`, async () => {
      const { release } = await savingA(fails);
      // Someone moves on, such as to a sidebar link, while it saves.
      const outside = screen.getByRole("button", { name: "Then save C" });
      outside.focus();
      release();
      await waitFor(() => {
        expect(theBar()).toHaveTextContent(fails ? "Nothing was saved." : "Saved 1 change.");
      });
      expect(outside).toHaveFocus();
    });
  }

  it("gives it to the setting that last had it when what had it has gone", async () => {
    const { release } = await savingA();
    // Save had it, and goes with the bar's buttons once it has saved.
    expect(within(theBar()).getByRole("button", { name: /Sav/ })).toHaveFocus();
    release();
    await waitFor(() => {
      expect(theBar()).toHaveTextContent("Saved 1 change.");
    });
    expect(input("A")).toHaveFocus();
  });
});

describe("SettingsForm's question, giving focus back as it closes", () => {
  it("gives it to the page's heading, not the page, when what had it is disabled by a save", async () => {
    let settle = () => {};
    const held = new Promise<void>((resolve) => {
      settle = resolve;
    });
    const { parts } = partsFor((key) => (key === "a" ? held : Promise.resolve()));
    const { router } = renderSample({ saved, parts, onlyA: "5", onlyDone: () => undefined });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    // B has focus, as after Back pressed with the mouse.
    expect(input("B")).toHaveFocus();
    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    fireEvent.click(screen.getByRole("button", { name: "Save A only", hidden: true }));
    await waitFor(() => {
      expect(within(dialog).getByRole("status")).toHaveTextContent("Saving your change…");
    });
    // B, and every setting, are disabled while A saves.
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
    });
    expect(screen.getByRole("heading", { level: 1, name: "Sample" })).toHaveFocus();
    settle();
  });

  it("gives it to the setting that last had it, not the page, when nothing had it", async () => {
    const { parts } = partsFor();
    const { router } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    input("B").blur();
    expect(document.activeElement).toBe(document.body);
    router.history.push("/elsewhere");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => {
      expect(input("B")).toHaveFocus();
    });
  });

  it("gives it to the setting the API refused, which had it as the question opened after the save", async () => {
    const refused = new Error("refused b");
    let releaseB = () => {};
    const b = new Promise<void>((_, reject) => {
      releaseB = () => {
        reject(refused);
      };
    });
    const { parts } = partsFor((key) => (key === "b" ? b : Promise.resolve()));
    const { router } = renderSample({
      saved,
      parts,
      markRefused: true,
      refusal: (e) => (e === refused ? ["Not that one."] : null),
    });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    // A link while B saves waits for it; B is refused, takes focus, and then
    // the question asks.
    router.history.push("/elsewhere");
    releaseB();
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    expect(screen.getByRole("textbox", { name: /^B/, hidden: true })).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => {
      expect(input("B")).toHaveFocus();
    });
  });
});

describe("SettingsForm, with a part that asks first (confirm)", () => {
  /** A confirm the test answers, which records each time it's asked. */
  function asking() {
    const asked: Values[] = [];
    let answer: (go: boolean | Error) => void = () => {};
    const confirm = (values: Values) => {
      asked.push(values);
      return new Promise<boolean>((resolve, reject) => {
        answer = (go) => {
          if (go instanceof Error) reject(go);
          else resolve(go);
        };
      });
    };
    return {
      asked,
      confirm,
      answer: (go: boolean | Error) => {
        answer(go);
      },
    };
  }

  /** a's part asks first; b's doesn't. */
  function setup() {
    const ask = asking();
    const { sent, parts } = partsFor();
    const [a, b, c] = parts;
    if (!a || !b || !c) throw new Error("no parts");
    return { ask, sent, parts: [{ ...a, confirm: ask.confirm }, b, c] };
  }

  it("asks before anything is sent, with the settings disabled, and sends every part once it says go", async () => {
    const { ask, sent, parts } = setup();
    renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(ask.asked).toEqual([{ a: "2", b: "2", c: "1" }]);
    });
    // Nothing is sent while it asks, not even the part that doesn't ask.
    expect(sent).toEqual([]);
    expect(input("B")).toBeDisabled();
    // Nothing is sent yet: it's checking, not saving.
    expect(theBar()).toHaveTextContent("Checking 2 changes…");
    expect(screen.getByRole("status")).toHaveTextContent("Checking 2 changes…");
    // Save, which keeps focus, says so too: nothing is being saved yet.
    const busySave = within(theBar()).getByRole("button", { name: "Checking…" });
    expect(busySave).toHaveFocus();
    expect(busySave).toHaveAttribute("aria-busy", "true");
    expect(within(theBar()).queryByRole("button", { name: "Saving…" })).toBeNull();
    act(() => {
      ask.answer(true);
    });
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(
        /^(Saving 2 changes…|Saved 2 changes\.)$/,
      );
    });
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent("Saved 2 changes.");
    });
    expect(sent.map((s) => s.part)).toEqual(["a", "b"]);
  });

  it("says it's saving, not checking, once it says go and the parts are sent", async () => {
    const ask = asking();
    let release = () => {};
    const { parts } = partsFor(
      () =>
        new Promise<void>((resolve) => {
          release = resolve;
        }),
    );
    const [a, b, c] = parts;
    if (!a || !b || !c) throw new Error("no parts");
    renderSample({ saved, parts: [{ ...a, confirm: ask.confirm }, b, c] });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(theBar()).toHaveTextContent("Checking 1 change…");
    });
    act(() => {
      ask.answer(true);
    });
    await waitFor(() => {
      expect(theBar()).toHaveTextContent("Saving 1 change…");
    });
    expect(screen.getByRole("status")).toHaveTextContent("Saving 1 change…");
    expect(within(theBar()).getByRole("button", { name: "Saving…" })).toHaveFocus();
    act(() => {
      release();
    });
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent("Saved 1 change.");
    });
  });

  it("sends nothing when it says no, and leaves every change, and the bar, as they were", async () => {
    const { ask, sent, parts } = setup();
    renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    const save = within(theBar()).getByRole("button", { name: "Save" });
    await userEvent.click(save);
    await waitFor(() => {
      expect(ask.asked).toHaveLength(1);
    });
    act(() => {
      ask.answer(false);
    });
    await waitFor(() => {
      expect(input("B")).toBeEnabled();
    });
    expect(sent).toEqual([]);
    expect(theBar()).toHaveTextContent("2 unsaved changes");
    expect(theBar()).not.toHaveTextContent("Saving 2 changes");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(input("A")).toHaveAccessibleName("A not saved");
    expect(input("B")).toHaveValue("2");
    // Save had focus, and keeps it.
    expect(within(theBar()).getByRole("button", { name: "Save" })).toHaveFocus();
  });

  it("keeps what the last Save said when it says no", async () => {
    const ask = asking();
    const { parts } = partsFor((key) =>
      key === "b"
        ? Promise.reject(new Error("b is no longer allowed. Ask an admin to allow it."))
        : Promise.resolve(),
    );
    const [a, b, c] = parts;
    if (!a || !b || !c) throw new Error("no parts");
    renderSample({ saved, parts: [a, { ...b, confirm: ask.confirm }, c] });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    const save = within(theBar()).getByRole("button", { name: "Save" });
    await userEvent.click(save);
    await waitFor(() => {
      expect(ask.asked).toHaveLength(1);
    });
    act(() => {
      ask.answer(true);
    });
    const said = "Nothing was saved.The b part didn’t save: b is no longer allowed.";
    expect(await screen.findByRole("alert")).toHaveTextContent(said);
    // Save again, with nothing changed since, and its confirm says no.
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(ask.asked).toHaveLength(2);
    });
    act(() => {
      ask.answer(false);
    });
    await waitFor(() => {
      expect(input("B")).toBeEnabled();
    });
    // What the last Save said of b is still said.
    expect(within(theBar()).getByRole("alert")).toHaveTextContent(said);
    expect(theBar()).toHaveTextContent("1 unsaved change");
    expect(input("B")).toHaveAccessibleName("B not saved");
  });

  it("fails only its own part when it throws, and sends the others", async () => {
    const { ask, sent, parts } = setup();
    renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(ask.asked).toHaveLength(1);
    });
    act(() => {
      ask.answer(new Error("Lookout couldn’t check what it blocks. Try again."));
    });
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Saved 1 of 2 changes.The a part didn’t save: Lookout couldn’t check what it blocks. Try again.",
    );
    expect(sent.map((s) => s.part)).toEqual(["b"]);
    expect(input("A")).toHaveAccessibleName("A not saved");
    expect(input("B")).toHaveAccessibleName("B");
  });

  it("holds a way out while it asks, then asks whether to leave once it says no", async () => {
    const { ask, parts } = setup();
    const { router } = renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(ask.asked).toHaveLength(1);
    });
    act(() => {
      router.history.push("/elsewhere");
    });
    expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
    act(() => {
      ask.answer(false);
    });
    const question = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await userEvent.click(within(question).getByRole("button", { name: "Keep editing" }));
    expect(router.state.location.pathname).toBe("/");
    expect(input("A")).toHaveValue("2");
  });

  it("isn't asked when its part has nothing to send", async () => {
    const { ask, sent, parts } = setup();
    renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent("Saved 1 change.");
    });
    expect(ask.asked).toEqual([]);
    expect(sent.map((s) => s.part)).toEqual(["b"]);
  });
});

describe("SettingsForm, with a part that adds to what the bar says it saved (savedNote)", () => {
  function setup(bFails: boolean) {
    const { sent, parts } = partsFor((key) =>
      key === "b" && bFails
        ? Promise.reject(new Error("b is no longer allowed. Ask an admin to allow it."))
        : Promise.resolve(),
    );
    const [a, b, c] = parts;
    if (!a || !b || !c) throw new Error("no parts");
    return {
      sent,
      parts: [
        { ...a, savedNote: () => "3 extra addresses now get nothing." },
        { ...b, savedNote: () => "b’s note, said only if it saved." },
        c,
      ],
    };
  }

  it("adds what a part that saved says after the count, in the bar and the status line", async () => {
    const { parts } = setup(false);
    renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("C", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent(
        "Saved 2 changes. 3 extra addresses now get nothing.",
      );
    });
    expect(theBar()).toHaveTextContent("Saved 2 changes. 3 extra addresses now get nothing.");
  });

  it("says it after Saved 1 of 2 changes, and not what a part that failed would have", async () => {
    const { parts } = setup(true);
    renderSample({ saved, parts });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await change("B", "2");
    await userEvent.click(within(theBar()).getByRole("button", { name: "Save" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(
      "Saved 1 of 2 changes.3 extra addresses now get nothing.The b part didn’t save: b is no longer allowed.",
    );
    expect(alert).not.toHaveTextContent("b’s note");
  });
});

describe("SettingsForm's submit", () => {
  it("saves only on a submit of its own, not one carried up from a form inside it", async () => {
    const { parts, sent } = partsFor();
    renderSample({ saved, parts, innerForm: true });
    await screen.findByRole("form", { name: "Sample settings" });
    await change("A", "2");
    await userEvent.click(screen.getByRole("button", { name: "Inner submit" }));
    expect(sent).toEqual([]);
    expect(theBar()).toHaveTextContent("1 unsaved change");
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
