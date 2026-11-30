import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SEARCH_DELAY_MS, useSearchBox } from "../../useSearchBox";
import { SearchBox } from "./SearchBox";

/**
 * A SearchBox whose search is held as a page's URL holds it: what's
 * searched for is in searches, and the box's search follows it.
 */
function renderBox({
  initial,
  active = true,
  searching = false,
}: { initial?: string; active?: boolean; searching?: boolean } = {}) {
  const searches: (string | undefined)[] = [];
  let setSearch: (q: string | undefined) => void = () => undefined;
  function Page() {
    const [search, set] = useState(initial);
    setSearch = set;
    const box = useSearchBox({
      search,
      onSearch: (q) => {
        searches.push(q);
        set(q);
      },
      active,
    });
    return (
      <SearchBox
        box={box}
        label="Search members"
        placeholder="Search members…"
        searching={searching}
      />
    );
  }
  const view = render(<Page />);
  const input = screen.getByRole("searchbox", { name: "Search members" });
  return {
    ...view,
    input: input as HTMLInputElement,
    searches,
    /** Changes the search under the box, as Back does. */
    goTo: (q: string | undefined) => {
      act(() => {
        setSearch(q);
      });
    },
  };
}

function type(input: HTMLElement, text: string) {
  fireEvent.change(input, { target: { value: text } });
}

function wait(ms: number) {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

describe("SearchBox", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("is a searchbox in a search landmark, both named for what it searches", () => {
    renderBox();
    expect(screen.getByRole("search", { name: "Search members" })).toContainElement(
      screen.getByRole("searchbox", { name: "Search members" }),
    );
  });

  it("searches 150ms after typing stops, once", () => {
    const { input, searches } = renderBox();
    type(input, "a");
    wait(SEARCH_DELAY_MS - 1);
    type(input, "an");
    wait(SEARCH_DELAY_MS - 1);
    expect(searches).toEqual([]);
    wait(1);
    expect(searches).toEqual(["an"]);
    wait(1000);
    expect(searches).toEqual(["an"]);
    expect(SEARCH_DELAY_MS).toBe(150);
  });

  it("searches at once on Enter, without submitting a form around it", () => {
    const submit = vi.fn();
    const { input, searches } = renderBox();
    input.form?.addEventListener("submit", submit);
    type(input, "anders");
    const enter = fireEvent.keyDown(input, { key: "Enter" });
    expect(searches).toEqual(["anders"]);
    expect(enter).toBe(false);
    wait(1000);
    expect(searches).toEqual(["anders"]);
    expect(submit).not.toHaveBeenCalled();
  });

  it("searches at once on leaving the box, and not again", () => {
    const { input, searches } = renderBox();
    type(input, "anders");
    fireEvent.blur(input);
    expect(searches).toEqual(["anders"]);
    fireEvent.blur(input);
    wait(1000);
    expect(searches).toEqual(["anders"]);
  });

  it("keeps what's typed, spaces and all, while the search is trimmed", () => {
    const { input, searches } = renderBox();
    type(input, "  ana  ");
    wait(SEARCH_DELAY_MS);
    expect(searches).toEqual(["ana"]);
    expect(input.value).toBe("  ana  ");
    type(input, "   ");
    wait(SEARCH_DELAY_MS);
    expect(searches).toEqual(["ana", undefined]);
  });

  it("follows the search when it changes under the box, as on Back", () => {
    const { input, goTo } = renderBox({ initial: "anders" });
    expect(input.value).toBe("anders");
    goTo("schmidt");
    expect(input.value).toBe("schmidt");
  });

  it("leaves the Enter and Escape of IME composition to the input method, and isn't rewritten while composing", () => {
    const { input, searches, goTo } = renderBox({ initial: "x" });
    fireEvent.compositionStart(input);
    type(input, "せ");
    // The Enter that confirms the composition, which Safari sends with
    // keyCode 229.
    fireEvent.keyDown(input, { key: "Enter", isComposing: true });
    fireEvent.keyDown(input, { key: "Enter", keyCode: 229 });
    expect(searches).toEqual([]);
    const escape = fireEvent.keyDown(input, { key: "Escape", isComposing: true });
    expect(escape).toBe(true);
    expect(input.value).toBe("せ");
    goTo("y");
    expect(input.value).toBe("せ");
    fireEvent.compositionEnd(input);
    type(input, "せき");
    wait(SEARCH_DELAY_MS);
    expect(searches.at(-1)).toBe("せき");
  });

  it("empties the box on Escape, and searches for nothing at once", () => {
    const { input, searches } = renderBox({ initial: "anders" });
    const escape = fireEvent.keyDown(input, { key: "Escape" });
    expect(escape).toBe(false);
    expect(input.value).toBe("");
    expect(searches).toEqual([undefined]);
  });

  it("leaves Escape to the page when the box is empty", () => {
    const { input, searches } = renderBox();
    expect(fireEvent.keyDown(input, { key: "Escape" })).toBe(true);
    expect(searches).toEqual([]);
  });

  it("empties the box with ✕, which gives focus back to it", () => {
    const { input, searches } = renderBox({ initial: "anders" });
    const clear = screen.getByRole("button", { name: "Clear search" });
    // Pressing it doesn't take focus from the box.
    expect(fireEvent.mouseDown(clear)).toBe(false);
    fireEvent.click(clear);
    expect(input.value).toBe("");
    expect(input).toHaveFocus();
    expect(searches).toEqual([undefined]);
    expect(screen.queryByRole("button", { name: "Clear search" })).not.toBeInTheDocument();
  });

  it("empties a box whose text isn't searched yet without searching", () => {
    const { input, searches } = renderBox();
    type(input, "and");
    fireEvent.click(screen.getByRole("button", { name: "Clear search" }));
    wait(1000);
    expect(input.value).toBe("");
    expect(searches).toEqual([]);
  });

  it("has no ✕ while empty, and a spinner named Searching in its place while a search is out", () => {
    const empty = renderBox();
    expect(screen.queryByRole("button", { name: "Clear search" })).not.toBeInTheDocument();
    empty.unmount();
    renderBox({ initial: "anders", searching: true });
    expect(screen.getByRole("img", { name: "Searching" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Clear search" })).not.toBeInTheDocument();
  });

  it("searches for at most 200 characters", () => {
    const { input, searches } = renderBox();
    expect(input.maxLength).toBe(200);
    type(input, "a".repeat(250));
    wait(SEARCH_DELAY_MS);
    expect(searches).toEqual(["a".repeat(200)]);
  });

  it("cuts at 200 characters, never inside one", () => {
    const { input, searches } = renderBox();
    // Each is two UTF-16 units: 200 units would be 100 of them.
    type(input, "😀".repeat(250));
    wait(SEARCH_DELAY_MS);
    expect(searches).toEqual(["😀".repeat(200)]);
  });

  // Keyboards that suggest words, such as Android's, compose every word, so
  // a search that waited for the composition to end would wait for a space
  // (#374).
  it("searches for what's typed while an input method composes, once typing stops", () => {
    const { input, searches } = renderBox();
    fireEvent.compositionStart(input);
    type(input, "ander");
    wait(SEARCH_DELAY_MS);
    expect(searches).toEqual(["ander"]);
    type(input, "anders");
    wait(SEARCH_DELAY_MS);
    expect(searches).toEqual(["ander", "anders"]);
  });

  it("doesn't search while it isn't active, as in a tab that's closed", () => {
    const { input, searches } = renderBox({ active: false });
    type(input, "anders");
    wait(1000);
    fireEvent.keyDown(input, { key: "Enter" });
    fireEvent.blur(input);
    expect(searches).toEqual([]);
  });

  it("aborts the search in flight when a newer one starts", () => {
    const signals = new Map<string, AbortSignal>();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    function Page() {
      const [search, setSearch] = useState<string>();
      const box = useSearchBox({ search, onSearch: setSearch });
      const list = useQuery({
        queryKey: ["members", search],
        queryFn: ({ signal }) => {
          signals.set(search ?? "", signal);
          // The server never answers.
          return new Promise<string[]>(() => undefined);
        },
        enabled: search !== undefined,
      });
      return <SearchBox box={box} label="Search members" searching={list.isFetching} />;
    }
    render(
      <QueryClientProvider client={client}>
        <Page />
      </QueryClientProvider>,
    );
    const input = screen.getByRole("searchbox", { name: "Search members" });
    type(input, "an");
    wait(SEARCH_DELAY_MS);
    expect(screen.getByRole("img", { name: "Searching" })).toBeInTheDocument();
    type(input, "and");
    wait(SEARCH_DELAY_MS);
    expect(signals.get("an")?.aborted).toBe(true);
    expect(signals.get("and")?.aborted).toBe(false);
    client.clear();
  });
});
