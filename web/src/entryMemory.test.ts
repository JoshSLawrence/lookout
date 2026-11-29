import { describe, expect, it } from "vitest";

import { EntryMemory, REMEMBERED_ENTRIES, entryKey } from "./entryMemory";

describe("EntryMemory", () => {
  it("remembers the last entries only, forgetting the least recent first", () => {
    const memory = new EntryMemory<number>();
    for (let i = 0; i < REMEMBERED_ENTRIES + 10; i++) memory.set(`entry ${String(i)}`, i);
    expect(memory.size).toBe(REMEMBERED_ENTRIES);
    expect(memory.has("entry 9")).toBe(false);
    expect(memory.get("entry 10")).toBe(10);
    expect(memory.get(`entry ${String(REMEMBERED_ENTRIES + 9)}`)).toBe(REMEMBERED_ENTRIES + 9);
  });

  it("counts an entry set again as the most recent", () => {
    const memory = new EntryMemory<number>();
    for (let i = 0; i < REMEMBERED_ENTRIES; i++) memory.set(`entry ${String(i)}`, i);
    memory.set("entry 0", 100);
    memory.set("one more", 1);
    expect(memory.get("entry 0")).toBe(100);
    expect(memory.has("entry 1")).toBe(false);
  });

  it("moves an entry's value to its new key when it's replaced, in every memory, so filters take no room", () => {
    const scroll = new EntryMemory<number>();
    const rows = new EntryMemory<string>();
    scroll.set("list", 371);
    rows.set("list", "Payroll open");
    scroll.set("members 0", 0);
    // 55 changes of a search on the entry after the list, each a new key.
    for (let i = 1; i <= 55; i++) {
      EntryMemory.replaced(`members ${String(i - 1)}`, `members ${String(i)}`);
    }
    expect(scroll.get("list")).toBe(371);
    expect(scroll.get("members 55")).toBe(0);
    expect(scroll.has("members 54")).toBe(false);
    expect(scroll.size).toBe(2);

    // A filter on the list itself takes both its values with it.
    EntryMemory.replaced("list", "list, filtered");
    expect(scroll.get("list, filtered")).toBe(371);
    expect(rows.get("list, filtered")).toBe("Payroll open");
    expect(rows.has("list")).toBe(false);
  });

  it("keeps what the new key has, if it has anything, when replaced", () => {
    const memory = new EntryMemory<number>();
    memory.set("a", 1);
    memory.set("b", 2);
    EntryMemory.replaced("a", "b");
    expect(memory.get("b")).toBe(2);
    expect(memory.has("a")).toBe(false);
  });

  it("is never in browser storage", () => {
    const memory = new EntryMemory<number>();
    memory.set("entry", 1);
    expect(sessionStorage.length).toBe(0);
    expect(localStorage.length).toBe(0);
  });
});

describe("entryKey", () => {
  it("is the history's key for the entry, or its address before it has one", () => {
    expect(entryKey({ state: { __TSR_key: "abc", __TSR_index: 1 }, href: "/x" })).toBe("abc");
    expect(entryKey({ state: { __TSR_index: 0 }, href: "/x?y=1" })).toBe("/x?y=1");
  });
});
