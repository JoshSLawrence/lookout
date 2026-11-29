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
