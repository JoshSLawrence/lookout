import { describe, expect, it } from "vitest";

import type { BulkAction } from "./api/client";
import { bulkActionPath, bulkActionTitles, bulkLine, rowNoun } from "./bulkActions";
import {
  UPDATE_TO_DEFAULTS,
  bindingsMatchWhat,
  differsOptions,
  differsSaid,
  rotationsFor,
  startingValues,
} from "./bulkBindings";
import type { ValueField } from "./updateToDefaults";

// The words and arithmetic of "Update many"
// (docs/design/proposals/defaults-grandfathering.md §2).

function bulk(
  over: Partial<BulkAction> = {},
  counts: Partial<BulkAction["counts"]> = {},
): BulkAction {
  return {
    id: "f1f1f1f1-0000-4000-8000-000000000001",
    action: UPDATE_TO_DEFAULTS,
    status: "finished",
    preparedAt: "2026-12-24T14:05:00Z",
    startedAt: "2026-12-24T14:05:00Z",
    endedAt: "2026-12-24T14:05:02Z",
    expiresAt: "2026-12-24T14:20:00Z",
    selection: { kind: "query", bindingQuery: {}, except: 0 },
    counts: {
      total: 1204,
      skipped: 0,
      waiting: 0,
      running: 0,
      done: 1204,
      failed: 0,
      notStarted: 0,
      ...counts,
    },
    skipped: [],
    clientSecretsToDelete: 0,
    clientSecretsDeleted: 0,
    estimatedSeconds: 0,
    ...over,
  };
}

const skip = (reason: string, count: number, message = "Left as it is. Why.") => ({
  reason,
  count,
  message,
  asItRan: true,
});

describe("the filter", () => {
  it("offers any value, each of the five, and a Lifetime over the longest allowed", () => {
    expect(differsOptions.map(([, label]) => label)).toEqual([
      "Any value",
      "Lifetime",
      "Lifetime over the longest allowed",
      "Heads-up email",
      "Rotation",
      "Deletion warning email",
      "Grace period",
    ]);
    expect(differsSaid("any")).toBe("any value differs");
    expect(differsSaid("rotationThresholdDays")).toBe("Rotation differs");
    expect(differsSaid("lifetimeOverLongest")).toBe("Lifetime over the longest allowed");
  });

  it("sets which values start ticked", () => {
    expect(startingValues("any")).toHaveLength(5);
    expect(startingValues("gracePeriodDays")).toEqual(["gracePeriodDays"]);
    expect(startingValues("lifetimeOverLongest")).toEqual(["lifetimeDays"]);
  });

  it("names those that match", () => {
    expect(bindingsMatchWhat({})).toBe("that match");
    expect(bindingsMatchWhat({ q: "etl" })).toBe("that match “etl”");
    expect(bindingsMatchWhat({ q: "etl", differs: "lifetimeDays" })).toBe("that match");
  });
});

it("counts those that rotate for exactly the values ticked", () => {
  const b = bulk({
    rotations: [
      { values: ["rotationThresholdDays"], count: 2 },
      { values: ["lifetimeDays", "rotationThresholdDays"], count: 212 },
    ],
  });
  const of = (...fields: ValueField[]) => rotationsFor(b, new Set(fields));
  expect(of("rotationThresholdDays", "lifetimeDays")).toBe(212);
  expect(of("rotationThresholdDays")).toBe(2);
  expect(of("lifetimeDays")).toBe(0);
  expect(of("rotationThresholdDays", "gracePeriodDays")).toBe(0);
  expect(of()).toBe(0);
});

describe("the line", () => {
  it("has its title, its rows' noun and its result page, under Defaults", () => {
    expect(bulkActionTitles[UPDATE_TO_DEFAULTS]).toBe(
      "Update Rotation bindings to current defaults",
    );
    expect(rowNoun(UPDATE_TO_DEFAULTS)).toBe("Rotation binding");
    expect(bulkActionPath(UPDATE_TO_DEFAULTS)).toBe(
      "/o/$orgSlug/defaults/rotation-bindings/bulk-actions/$bulkActionId",
    );
  });

  it("counts them as it runs, and says how many it updated", () => {
    const running = bulkLine(
      bulk({ status: "running" }, { done: 530, waiting: 674 }),
      new Date("2026-12-24T14:05:05Z").getTime(),
    );
    expect(running.lead).toBe("Updating Rotation bindings to current defaults.");
    expect(running.rest).toBe("530 of 1,204 Rotation bindings done.");
    expect(bulkLine(bulk())).toMatchObject({
      tone: "success",
      lead: "Updated 1,204 Rotation bindings to current defaults.",
      rest: "",
      see: "See each result",
    });
  });

  it("says how many were left as they are, whatever each one's reason", () => {
    const b = bulk(
      {
        skipped: [
          skip("left_as_it_is", 2),
          skip("left_as_it_is", 1, "Left as it is. Another why."),
          skip("nothing_to_update", 4, "Nothing to update."),
          skip("already_deleted", 1, "Already deleted."),
          { reason: "forbidden", count: 9, message: "Only…", asItRan: false },
        ],
      },
      { done: 1187, skipped: 17 },
    );
    expect(bulkLine(b)).toMatchObject({
      tone: "success",
      rest: "3 were left as they are, and each one’s result says why. 4 had nothing to update. 1 was already deleted by the time Lookout came to it.",
    });
  });

  it("says when nothing was updated, and when some failed", () => {
    const left = bulk({ skipped: [skip("left_as_it_is", 1)] }, { total: 1, done: 0, skipped: 1 });
    expect(bulkLine(left)).toMatchObject({
      tone: "info",
      lead: "Nothing was updated.",
      rest: "1 was left as it is, and its result says why.",
    });
    expect(bulkLine(bulk({}, { done: 1202, failed: 2 }))).toMatchObject({
      tone: "warning",
      rest: "2 failed.",
      see: "See the 2 that failed",
    });
  });
});
