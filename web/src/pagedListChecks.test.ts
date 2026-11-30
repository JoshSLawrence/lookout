import { QueryClient, type QueryKey } from "@tanstack/react-query";
import { describe, expect, it, onTestFinished, vi } from "vitest";

import {
  attachCheckHost,
  onCheck,
  pagedListCheckDeadlineMs,
  pagedListMeta,
  requestCheck,
  type CheckAnswer,
  type CheckStart,
  type RowsState,
} from "./pagedListChecks";
import { trackQueryClient } from "./test/queryClients";

// onCheck, the table of what a check's answer means (lists-at-scale.md
// §4.5, As built), one row per case. A page is its rows, Item 01 and on,
// and its total; a row's ID is what it was before a change renamed it.

interface Page {
  items: string[];
  total: number;
}

const rules = {
  items: (page: Page) => page.items,
  total: (page: Page) => page.total,
  id: (item: string) => item.split(",")[0] ?? item,
  noun: { one: "item", many: "items" },
};

/** A first page of n rows, Item 01 and on, with renames, of total. */
function page(n: number, total: number, renamed: Record<number, string> = {}): Page {
  return {
    items: Array.from({ length: n }, (_, i) => {
      const name = `Item ${String(i + 1).padStart(2, "0")}`;
      const rename = renamed[i + 1];
      return rename === undefined ? name : `${name}, ${rename}`;
    }),
    total,
  };
}

const loadedAt = 1_000;

function rowsOf(over: Partial<RowsState> = {}): RowsState {
  return { loadedAt, outOfDate: true, own: new Set(), ...over };
}

function startOf(over: Partial<CheckStart<Page>> = {}): CheckStart<Page> {
  return { first: page(5, 60), loadedAt, ownIds: new Set(), ownCount: 0, ...over };
}

function answerOf(over: Partial<CheckAnswer<Page>> = {}): CheckAnswer<Page> {
  return {
    page: page(5, 60),
    loadedAt,
    ownCount: 0,
    shown: 1,
    fetching: false,
    at: 9_000,
    ...over,
  };
}

describe("onCheck", () => {
  it("is stale when the rows were loaded again since it was asked", () => {
    const rows = rowsOf();
    const { rows: after, outcome } = onCheck(
      rows,
      "return",
      startOf(),
      answerOf({ loadedAt: 2_000, page: page(5, 61) }),
      rules,
    );
    expect(outcome).toEqual({ kind: "stale" });
    expect(after).toBe(rows);
  });

  it("matches the rows on screen: nothing to say, even of a change found before, and the person's changes since are kept", () => {
    const notice = { change: "It has 5 more items now.", dismissed: false };
    const { rows: after, outcome } = onCheck(
      rowsOf({
        notice,
        checked: { first: page(5, 65), total: 65, changed: true },
        own: new Set(["Item 01", "Item 02"]),
      }),
      "return",
      startOf({ ownIds: new Set(["Item 01"]) }),
      answerOf(),
      rules,
    );
    expect(outcome).toEqual({ kind: "matched", total: 60 });
    expect(after.notice).toBeUndefined();
    expect(after.checked).toEqual({ first: page(5, 60), total: 60, changed: false });
    expect([...after.own]).toEqual(["Item 02"]);
    expect(after.outOfDate).toBe(false);
  });

  it("replaces the cached pages, quietly, on a new visit that finds another first page", () => {
    const { rows: after, outcome } = onCheck(
      rowsOf({ own: new Set(["Item 03"]) }),
      "visit",
      startOf({ ownIds: new Set(["Item 03"]), ownCount: 1 }),
      answerOf({ page: page(5, 60, { 2: "renamed" }), ownCount: 1 }),
      rules,
    );
    expect(outcome).toEqual({ kind: "replace", page: page(5, 60, { 2: "renamed" }) });
    expect(after).toEqual({ loadedAt: 9_000, outOfDate: false, own: new Set() });
  });

  for (const [what, over] of [
    ["once Show more has shown more", { shown: 2 }],
    ["while a page is being fetched", { fetching: true }],
    ["after another change of the person's own, even to a row already theirs", { ownCount: 2 }],
  ] as const) {
    it(`says a new visit's list has changed, rather than replacing it, ${what}`, () => {
      const { rows: after, outcome } = onCheck(
        rowsOf({ own: new Set(["Item 03"]) }),
        "visit",
        startOf({ ownIds: new Set(["Item 03"]), ownCount: 1 }),
        answerOf({ page: page(5, 60, { 2: "renamed" }), ownCount: 1, ...over }),
        rules,
      );
      expect(outcome).toEqual({ kind: "checked", total: 60, changed: true });
      expect(after.notice).toEqual({ change: undefined, dismissed: false });
    });
  }

  it("says another change, worded by its total", () => {
    const { rows: after, outcome } = onCheck(
      rowsOf(),
      "return",
      startOf(),
      answerOf({ page: page(5, 65) }),
      rules,
    );
    expect(outcome).toEqual({ kind: "checked", total: 65, changed: true });
    expect(after.notice).toEqual({ change: "It has 5 more items now.", dismissed: false });
    expect(after.checked).toEqual({ first: page(5, 65), total: 65, changed: true });
  });

  it("counts the person's own change quietly, as far as it could move the list", () => {
    // Their claim took Item 02 out: the total is one fewer, the rest move up.
    const own = new Set(["Item 02"]);
    const first = page(5, 60, { 2: "claimed" });
    const quiet = onCheck(
      rowsOf({ own }),
      "own",
      startOf({ first }),
      answerOf({
        page: { items: ["Item 01", "Item 03", "Item 04", "Item 05", "Item 06"], total: 59 },
      }),
      rules,
    );
    expect(quiet.outcome).toEqual({ kind: "checked", total: 59, changed: false });
    expect(quiet.rows.notice).toBeUndefined();
    // Three fewer is more than one change of theirs could do.
    const more = onCheck(
      rowsOf({ own }),
      "own",
      startOf({ first }),
      answerOf({
        page: { items: ["Item 01", "Item 03", "Item 04", "Item 05", "Item 06"], total: 57 },
      }),
      rules,
    );
    expect(more.outcome).toEqual({ kind: "checked", total: 57, changed: true });
  });

  it("compares with what the last check found, not the rows loaded", () => {
    const { outcome } = onCheck(
      rowsOf({ checked: { first: page(5, 65), total: 65, changed: true } }),
      "return",
      startOf(),
      answerOf({ page: page(5, 65) }),
      rules,
    );
    // Nothing since: still changed from the rows shown, found by the last.
    expect(outcome).toEqual({ kind: "checked", total: 65, changed: true });
  });

  it("keeps a notice the person dismissed when nothing new is found", () => {
    const notice = { change: "It has 5 more items now.", dismissed: true };
    const { rows: after } = onCheck(
      rowsOf({ notice, checked: { first: page(5, 65), total: 65, changed: true } }),
      "return",
      startOf(),
      answerOf({ page: page(5, 65) }),
      rules,
    );
    expect(after.notice).toBe(notice);
  });

  it("never brings back a dismissed notice from a check the person's own action started", () => {
    const notice = { change: "It has 5 more items now.", dismissed: true };
    const { rows: after, outcome } = onCheck(
      rowsOf({ notice, checked: { first: page(5, 65), total: 65, changed: true } }),
      "own",
      startOf(),
      answerOf({ page: page(5, 70) }),
      rules,
    );
    expect(outcome).toEqual({ kind: "checked", total: 70, changed: true });
    expect(after.notice).toBe(notice);
  });

  it("brings back a dismissed notice for another change found by any other check", () => {
    const notice = { change: "It has 5 more items now.", dismissed: true };
    const { rows: after } = onCheck(
      rowsOf({ notice, checked: { first: page(5, 65), total: 65, changed: true } }),
      "return",
      startOf(),
      answerOf({ page: page(5, 70) }),
      rules,
    );
    expect(after.notice).toEqual({ change: "It has 10 more items now.", dismissed: false });
  });
});

// The runner, with two lists whose keys overlap, as an audit log's and the
// same log filtered: a key's object parts match partly, so {} reaches
// {entraTenantId}. Each list's check must answer whatever the other's does.
describe("the check runner, for two lists whose keys overlap", () => {
  const all = ["orgs", "contoso", "audit", {}, 25];
  const filtered = ["orgs", "contoso", "audit", { entraTenantId: "t1" }, 25];

  /** A cached paged list, its check's page held until it's let go, and what its checks showed. */
  function list(client: QueryClient, queryKey: QueryKey) {
    const query = client
      .getQueryCache()
      .build(client, { queryKey, meta: { [pagedListMeta]: true } });
    query.setData({ pages: [page(5, 60)], pageParams: [""] });
    const held: (() => void)[] = [];
    const shown: string[] = [];
    attachCheckHost(client, query, {
      start: () => ({ first: page(5, 60), pageParams: [""], pages: 1, shown: 1 }),
      fetchPage: () =>
        new Promise<Page>((resolve) => {
          held.push(() => {
            resolve(page(5, 61));
          });
        }),
      shown: () => 1,
      rules: () => rules,
      show: (outcome) => {
        shown.push(outcome.kind);
      },
      invalidated: () => undefined,
    });
    return { query, held, shown };
  }

  function newClient() {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    trackQueryClient(client);
    return client;
  }

  it("lets one list's check end without taking the other's with it", async () => {
    const client = newClient();
    const a = list(client, all);
    const b = list(client, filtered);
    requestCheck(client, a.query, "return");
    requestCheck(client, b.query, "return");
    await vi.waitFor(() => {
      expect(a.held).toHaveLength(1);
      expect(b.held).toHaveLength(1);
    });
    // A answers and ends, which removes its queries, while B's is out.
    a.held[0]?.();
    await vi.waitFor(() => {
      expect(a.shown).toEqual(["checked"]);
    });
    b.held[0]?.();
    await vi.waitFor(() => {
      expect(b.shown).toEqual(["checked"]);
    });
  });

  it("gives up only its own check at its deadline", async () => {
    vi.useFakeTimers();
    onTestFinished(() => {
      vi.useRealTimers();
    });
    const client = newClient();
    const a = list(client, all);
    const b = list(client, filtered);
    requestCheck(client, a.query, "return");
    await vi.advanceTimersByTimeAsync(10_000);
    requestCheck(client, b.query, "return");
    await vi.advanceTimersByTimeAsync(0);
    expect(a.held).toHaveLength(1);
    expect(b.held).toHaveLength(1);
    // A's deadline passes: A is given up, and B is still out.
    await vi.advanceTimersByTimeAsync(pagedListCheckDeadlineMs - 10_000);
    a.held[0]?.();
    b.held[0]?.();
    await vi.advanceTimersByTimeAsync(0);
    expect(a.shown).toEqual([]);
    expect(b.shown).toEqual(["checked"]);
  });
});
