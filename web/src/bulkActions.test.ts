import { describe, expect, it } from "vitest";

import type { BulkAction } from "./api/client";
import {
  aboutHowLong,
  announcementMoment,
  bulkLine,
  matchesWhat,
  pollEvery,
  progressAnnouncement,
  progressOf,
  samePhrase,
  selectionAnnouncement,
  selectionWords,
  timeLeft,
} from "./bulkActions";

/** A bulk action of 886 rows, 290 skipped as it was prepared, 596 to do. */
function action(
  over: Partial<BulkAction> = {},
  counts: Partial<BulkAction["counts"]> = {},
): BulkAction {
  return {
    id: "b0b0b0b0-0000-4000-8000-000000000001",
    action: "app_registrations.clean_up_expired",
    status: "running",
    preparedAt: "2026-11-29T14:05:00Z",
    startedAt: "2026-11-29T14:05:10Z",
    expiresAt: "2026-11-29T14:20:00Z",
    selection: { kind: "query", query: { hasExpiredUnmanagedClientSecrets: true }, except: 0 },
    counts: {
      total: 886,
      skipped: 290,
      waiting: 184,
      running: 0,
      done: 412,
      failed: 0,
      notStarted: 0,
      ...counts,
    },
    skipped: [
      { reason: "not_claimed", message: "Not claimed by a Team. Claim it first.", count: 274 },
      {
        reason: "no_write_access",
        message: "Lookout can only read Fabrikam (Read-only)",
        count: 16,
      },
    ],
    clientSecretsToDelete: 200,
    clientSecretsDeleted: 468,
    estimatedSeconds: 0,
    ...over,
  };
}

describe("the phrase", () => {
  it("matches whatever the capitals, spaces and the comma in a number", () => {
    expect(
      samePhrase("clean up 668 expired client secrets", "clean up 668 expired client secrets"),
    ).toBe(true);
    expect(
      samePhrase(
        "  Clean UP 9112   Expired client Secrets ",
        "clean up 9,112 expired client secrets",
      ),
    ).toBe(true);
    expect(
      samePhrase("clean up 9,112 expired client secrets", "clean up 9112 expired client secrets"),
    ).toBe(true);
  });

  it("doesn't match other words, another number, part of it, or nothing", () => {
    const phrase = "clean up 668 expired client secrets";
    expect(samePhrase("clean up 667 expired client secrets", phrase)).toBe(false);
    expect(samePhrase("delete 668 expired client secrets", phrase)).toBe(false);
    expect(samePhrase("clean up 668", phrase)).toBe(false);
    expect(samePhrase("", phrase)).toBe(false);
  });
});

describe("about how long", () => {
  it("says nothing under a minute, and rounds as a person would", () => {
    expect(aboutHowLong(30)).toBe("");
    expect(aboutHowLong(59)).toBe("");
    expect(aboutHowLong(70)).toBe("About a minute");
    expect(aboutHowLong(120)).toBe("About 2 minutes");
    expect(aboutHowLong(40 * 60)).toBe("About 40 minutes");
    expect(aboutHowLong(38 * 60)).toBe("About 40 minutes");
    expect(aboutHowLong(3 * 3600)).toBe("About 3 hours");
    expect(aboutHowLong(1.5 * 3600)).toBe("About 1½ hours");
  });
});

describe("what all that match names", () => {
  it("is the search alone in quotes, these filters with others, and nothing with none", () => {
    expect(matchesWhat({ name: "pay" }, {})).toBe("that match “pay”");
    expect(matchesWhat({ name: "pay", claimed: false }, {})).toBe("that match these filters");
    expect(matchesWhat({ hasExpiredUnmanagedClientSecrets: true }, {})).toBe(
      "that match these filters",
    );
    expect(matchesWhat({}, {})).toBe("");
    expect(matchesWhat({ sort: "nextExpiry", order: "desc" }, {})).toBe("");
  });

  it("leaves out the list's own scope, such as a Team's", () => {
    expect(matchesWhat({ teamId: "t" }, { teamId: "t" })).toBe("");
  });
});

describe("what the selection bar says", () => {
  const base = {
    total: 886,
    shown: 25,
    what: "that match these filters",
    plural: "app registrations",
  };
  const said = (w: ReturnType<typeof selectionWords>) => `${w.before}${String(w.count)}${w.after}`;

  it("counts rows ticked by hand", () => {
    const w = selectionWords({
      ...base,
      selection: { kind: "ids", ids: new Set(["a", "b", "c"]) },
      selected: 3,
      allShownTicked: false,
    });
    expect(said(w)).toBe("3 selected");
    expect(w.link).toBeUndefined();
    expect(selectionAnnouncement(w)).toBe("3 selected");
  });

  it("offers the rest by number once every row shown is ticked", () => {
    const w = selectionWords({
      ...base,
      selection: { kind: "ids", ids: new Set() },
      selected: 25,
      allShownTicked: true,
    });
    expect(said(w)).toBe("All 25 shown are selected.");
    expect(w.link).toBe("Select all 886 that match these filters");
    expect(selectionAnnouncement(w)).toBe("All 25 shown are selected");
  });

  it("names the search, or the whole list with none", () => {
    const ticked = {
      selection: { kind: "ids", ids: new Set<string>() } as const,
      selected: 25,
      allShownTicked: true,
    };
    expect(selectionWords({ ...base, ...ticked, total: 213, what: "that match “pay”" }).link).toBe(
      "Select all 213 that match “pay”",
    );
    expect(selectionWords({ ...base, ...ticked, total: 5000, what: "" }).link).toBe(
      "Select all 5,000 app registrations",
    );
  });

  it("offers nothing more when every row is shown", () => {
    const w = selectionWords({
      ...base,
      total: 12,
      shown: 12,
      selection: { kind: "ids", ids: new Set() },
      selected: 12,
      allShownTicked: true,
    });
    expect(said(w)).toBe("12 selected");
    expect(w.link).toBeUndefined();
  });

  it("says all that match, then how many of them, once some are unticked", () => {
    const all = selectionWords({
      ...base,
      selection: { kind: "all", except: new Set() },
      selected: 886,
      allShownTicked: true,
    });
    expect(said(all)).toBe("All 886 that match these filters are selected.");
    expect(all.link).toBeUndefined();
    const less = selectionWords({
      ...base,
      selection: { kind: "all", except: new Set(["a", "b"]) },
      selected: 884,
      allShownTicked: false,
    });
    expect(said(less)).toBe("884 of 886 that match these filters are selected.");
    expect(
      said(
        selectionWords({
          ...base,
          what: "",
          total: 5000,
          selection: { kind: "all", except: new Set() },
          selected: 5000,
          allShownTicked: true,
        }),
      ),
    ).toBe("All 5000 app registrations are selected.");
  });
});

describe("a bulk action's line", () => {
  const now = new Date("2026-11-29T14:06:10Z").getTime();

  it("counts the rows it set out to do, not those skipped as it was prepared", () => {
    expect(progressOf(action())).toEqual({ done: 412, of: 596 });
    // Rows skipped as it ran count as done.
    const ran = action(
      {
        skipped: [
          ...action().skipped,
          { reason: "asked_again", message: "Asked for again.", count: 2 },
          { reason: "nothing_to_clean_up", message: "Nothing left.", count: 1 },
        ],
      },
      { skipped: 293, waiting: 181 },
    );
    expect(progressOf(ran)).toEqual({ done: 415, of: 596 });
  });

  it("says how far it has got while it runs, and how long is left once that's long", () => {
    const line = bulkLine(action(), now);
    expect(line).toMatchObject({
      tone: "info",
      running: true,
      see: "See each result",
      failed: false,
    });
    expect(`${line.lead} ${line.rest}`).toBe(
      "Cleaning up expired client secrets. 412 of 596 app registrations done.",
    );
    // 412 in a minute, 184 to go: under a minute, which isn't said.
    expect(timeLeft(action(), now)).toBe("");
    const slow = action({}, { done: 4120, waiting: 4992, total: 9402, skipped: 290 });
    const later = new Date("2026-11-29T14:21:10Z").getTime();
    expect(timeLeft(slow, later)).toBe("About 20 minutes left.");
    expect(bulkLine(slow, later).rest).toBe(
      "4,120 of 9,112 app registrations done. About 20 minutes left.",
    );
  });

  it("says each ending (§9.2)", () => {
    const done = bulkLine(
      action({ status: "finished", clientSecretsDeleted: 668 }, { done: 596, waiting: 0 }),
    );
    expect(done).toMatchObject({
      tone: "success",
      running: false,
      see: "See each result",
      failed: false,
    });
    expect(`${done.lead} ${done.rest}`.trim()).toBe(
      "Cleaned up 668 expired client secrets on 596 app registrations.",
    );

    const some = bulkLine(
      action(
        { status: "finished", clientSecretsDeleted: 665 },
        { done: 593, failed: 3, waiting: 0 },
      ),
    );
    expect(some).toMatchObject({ tone: "warning", see: "See the 3 that failed", failed: true });
    expect(`${some.lead} ${some.rest}`).toBe(
      "Cleaned up 665 expired client secrets on 593 app registrations. 3 failed.",
    );

    const none = bulkLine(
      action({ status: "finished", clientSecretsDeleted: 0 }, { done: 0, failed: 596, waiting: 0 }),
    );
    expect(none).toMatchObject({ tone: "danger", see: "See the 596 that failed", failed: true });
    expect(`${none.lead} ${none.rest}`).toBe("Nothing was cleaned up. All 596 failed.");

    const stopped = bulkLine(action({ status: "stopped" }, { waiting: 0, notStarted: 184 }));
    expect(stopped).toMatchObject({ tone: "info", running: false, failed: false });
    expect(`${stopped.lead} ${stopped.rest}`).toBe(
      "Stopped. 412 of 596 were done, and stay done. 184 weren’t started.",
    );
  });

  it("calls only the rows done done once stopped, and names the rest", () => {
    // 5 rows: 3 failed, then Stop, and 2 weren't started. Nothing was deleted.
    const failedThenStopped = bulkLine(
      action(
        { status: "stopped", skipped: [], clientSecretsDeleted: 0 },
        { total: 5, skipped: 0, waiting: 0, done: 0, failed: 3, notStarted: 2 },
      ),
    );
    expect(failedThenStopped).toMatchObject({
      tone: "warning",
      see: "See the 3 that failed",
      failed: true,
    });
    expect(`${failedThenStopped.lead} ${failedThenStopped.rest}`).toBe(
      "Stopped. None of the 5 were done. 3 failed. 2 weren’t started.",
    );
    // A row running as Stop came is still finishing; one that had nothing
    // left to clean up says so, rather than done.
    const stillFinishing = bulkLine(
      action(
        {
          status: "stopped",
          skipped: [{ reason: "nothing_to_clean_up", message: "Nothing left.", count: 1 }],
        },
        { total: 10, skipped: 1, waiting: 0, running: 2, done: 1, failed: 0, notStarted: 6 },
      ),
    );
    expect(stillFinishing).toMatchObject({ tone: "info", see: "See each result", failed: false });
    expect(`${stillFinishing.lead} ${stillFinishing.rest}`).toBe(
      "Stopped. 1 of 10 was done, and stays done. 1 had nothing left to clean up. 2 are still finishing. 6 weren’t started.",
    );
  });

  it("says exactly what happened when nothing was cleaned up", () => {
    const one = bulkLine(
      action(
        { status: "finished", skipped: [] },
        { total: 1, skipped: 0, waiting: 0, done: 0, failed: 1 },
      ),
    );
    expect(`${one.lead} ${one.rest}`).toBe("Nothing was cleaned up. It failed.");
    // Some failed, and the others had nothing left as it ran: not "All".
    const mixed = bulkLine(
      action(
        {
          status: "finished",
          skipped: [{ reason: "nothing_to_clean_up", message: "Nothing left.", count: 2 }],
        },
        { total: 5, skipped: 2, waiting: 0, done: 0, failed: 3 },
      ),
    );
    expect(mixed).toMatchObject({ tone: "danger", see: "See the 3 that failed", failed: true });
    expect(`${mixed.lead} ${mixed.rest}`).toBe(
      "Nothing was cleaned up. 3 failed. 2 had nothing left to clean up.",
    );
  });

  it("says a row asked for again is cleaned up by that request, not that it had nothing left", () => {
    const asked = (count: number) => ({
      reason: "asked_again",
      message: "Asked for again.",
      count,
    });
    const nothing = (count: number) => ({
      reason: "nothing_to_clean_up",
      message: "Nothing left.",
      count,
    });
    const said = (l: ReturnType<typeof bulkLine>) => `${l.lead} ${l.rest}`;
    // Ended, none done, none failed: each kind as it was.
    expect(
      said(
        bulkLine(
          action(
            { status: "finished", skipped: [asked(3)] },
            { total: 3, skipped: 3, waiting: 0, done: 0 },
          ),
        ),
      ),
    ).toBe(
      "Nothing was cleaned up. Each one was asked for again, and is cleaned up by that request.",
    );
    expect(
      said(
        bulkLine(
          action(
            { status: "finished", skipped: [asked(1)] },
            { total: 1, skipped: 1, waiting: 0, done: 0 },
          ),
        ),
      ),
    ).toBe("Nothing was cleaned up. It was asked for again, and is cleaned up by that request.");
    expect(
      said(
        bulkLine(
          action(
            { status: "finished", skipped: [nothing(2), asked(1)] },
            { total: 3, skipped: 3, waiting: 0, done: 0 },
          ),
        ),
      ),
    ).toBe(
      "Nothing was cleaned up. 2 had nothing left to clean up. 1 was asked for again, and is cleaned up by that request.",
    );
    expect(
      said(
        bulkLine(
          action(
            { status: "finished", skipped: [nothing(4)] },
            { total: 4, skipped: 4, waiting: 0, done: 0 },
          ),
        ),
      ),
    ).toBe(
      "Nothing was cleaned up. Each one had nothing left to clean up by the time Lookout came to it.",
    );
    // Some failed, and others were asked for again.
    expect(
      said(
        bulkLine(
          action(
            { status: "finished", skipped: [asked(2)] },
            { total: 5, skipped: 2, waiting: 0, done: 0, failed: 3 },
          ),
        ),
      ),
    ).toBe(
      "Nothing was cleaned up. 3 failed. 2 were asked for again, and are cleaned up by that request.",
    );
    // Stopped, with both kinds, and none left not started: no "0 weren’t started".
    expect(
      said(
        bulkLine(
          action(
            { status: "stopped", skipped: [nothing(1), asked(2)] },
            { total: 10, skipped: 3, waiting: 0, done: 7, notStarted: 0 },
          ),
        ),
      ),
    ).toBe(
      "Stopped. 7 of 10 were done, and stay done. 1 had nothing left to clean up. 2 were asked for again, and are cleaned up by that request.",
    );
  });

  it("says a stopped one again whenever its words change, as when its last rows fail", () => {
    // 596 rows, stopped with 100 done and 2 still finishing; then both fail.
    const finishing = action(
      { status: "stopped", skipped: [] },
      { total: 596, skipped: 0, waiting: 0, done: 100, running: 2, notStarted: 494 },
    );
    const failedAfter = action(
      { status: "stopped", skipped: [] },
      { total: 596, skipped: 0, waiting: 0, done: 100, running: 0, failed: 2, notStarted: 494 },
    );
    expect(progressAnnouncement(finishing)).toContain("2 are still finishing.");
    expect(progressAnnouncement(failedAfter)).toContain("2 failed.");
    expect(announcementMoment(failedAfter)).not.toBe(announcementMoment(finishing));
  });

  it("says the true count to a screen reader, again only as it passes a tenth", () => {
    expect(progressAnnouncement(action(), now)).toBe(
      "Cleaning up expired client secrets. 412 of 596 app registrations done.",
    );
    // 412 and 415 of 596 are both past six tenths: not said again.
    expect(announcementMoment(action({}, { done: 415, waiting: 181 }))).toBe(
      announcementMoment(action()),
    );
    expect(announcementMoment(action({}, { done: 420, waiting: 176 }))).not.toBe(
      announcementMoment(action()),
    );
    // Its status changing is a moment of its own.
    expect(announcementMoment(action({ status: "stopped" }))).not.toBe(
      announcementMoment(action()),
    );
  });

  it("is read every 2 seconds for its first minute, then every 10, and not once it ends", () => {
    const started = new Date("2026-11-29T14:05:10Z").getTime();
    expect(pollEvery(action(), started + 30_000)).toBe(2_000);
    expect(pollEvery(action(), started + 61_000)).toBe(10_000);
    expect(pollEvery(action({ status: "finished" }), started)).toBe(false);
    expect(pollEvery(action({ status: "stopped" }, { running: 0 }), started)).toBe(false);
    // Stopped, it's read while rows it had started still finish.
    expect(pollEvery(action({ status: "stopped" }, { running: 2 }), started + 30_000)).toBe(2_000);
    expect(pollEvery(undefined)).toBe(false);
  });
});
