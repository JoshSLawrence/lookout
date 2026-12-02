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
  claim,
  claimConsequence,
  request,
  requestConsequence,
  syncAgo,
  approveRequests,
  cancelConsequence,
  cancelRequests,
  decideConsequence,
  denyRequests,
  requestsMatchWhat,
  deleteTeams,
  deleteTeamsConsequence,
  bulkActionPath,
  rowNoun,
  teamsMatchWhat,
} from "./bulkActions";
import type { RequestItem } from "./requests";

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
      {
        reason: "not_claimed",
        asItRan: false,
        message: "Not claimed by a Team. Claim it first.",
        count: 274,
      },
      {
        reason: "no_write_access",
        asItRan: false,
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
          { reason: "asked_again", asItRan: true, message: "Asked for again.", count: 2 },
          { reason: "nothing_to_clean_up", asItRan: true, message: "Nothing left.", count: 1 },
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
          skipped: [
            { reason: "nothing_to_clean_up", asItRan: true, message: "Nothing left.", count: 1 },
          ],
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
          skipped: [
            { reason: "nothing_to_clean_up", asItRan: true, message: "Nothing left.", count: 2 },
          ],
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
      asItRan: true,
      message: "Asked for again.",
      count,
    });
    const nothing = (count: number) => ({
      reason: "nothing_to_clean_up",
      asItRan: true,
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

describe("a bulk Claim", () => {
  const claimed = (
    over: Partial<BulkAction> = {},
    counts: Partial<BulkAction["counts"]> = {},
    skipped: BulkAction["skipped"] = [],
  ) =>
    action(
      {
        action: "app_registrations.claim",
        status: "finished",
        endedAt: "2026-11-29T14:06:00Z",
        teamId: "7e7e7e7e-0000-4000-8000-000000000001",
        teamName: "Payments",
        clientSecretsToDelete: 0,
        clientSecretsDeleted: 0,
        skipped,
        ...over,
      },
      { total: 12, skipped: 0, waiting: 0, done: 12, failed: 0, ...counts },
    );
  const notOwner = (count: number, asItRan = false) => ({
    reason: "not_entra_owner",
    asItRan,
    message: "You aren't one of its Entra owners, as of the last sync. Request it instead.",
    count,
  });

  it("guesses it applies as the row's Claim button does, given a Team to claim for", () => {
    const can = { manage: () => true, claim: true };
    const app = {
      teamId: null,
      isEntraConnection: false,
      isMailConnection: false,
      isKeyVaultConnection: false,
      deletedInEntraAt: null,
    };
    const row = app as unknown as Parameters<typeof claim.applies>[0];
    expect(claim.applies(row, can)).toBe(true);
    expect(claim.applies(row, { ...can, claim: false })).toBe(false);
    expect(claim.applies({ ...row, teamId: "t" }, can)).toBe(false);
    expect(claim.applies({ ...row, isEntraConnection: true }, can)).toBe(false);
    expect(claim.applies({ ...row, deletedInEntraAt: "2026-11-01T00:00:00Z" }, can)).toBe(false);
    expect(claim.some(12, 15)).toBe("Claim 12 of 15");
  });

  it("says when Lookout's last sync read the owners, as a person would", () => {
    const now = Date.parse("2026-11-29T14:10:00Z");
    expect(syncAgo("2026-11-29T14:09:30Z", now)).toBe("less than a minute ago");
    expect(syncAgo("2026-11-29T14:09:00Z", now)).toBe("a minute ago");
    expect(syncAgo("2026-11-29T14:04:00Z", now)).toBe("6 minutes ago");
  });

  it("says why each is claimed directly, a Team owner's by the last sync", () => {
    const now = Date.parse("2026-11-29T14:10:00Z");
    const prepared = (
      over: Partial<BulkAction>,
      waiting: number,
      skipped: BulkAction["skipped"] = [],
    ) => claimed({ status: "prepared", ...over }, { waiting, done: 0 }, skipped);
    expect(
      claimConsequence(prepared({ ownersReadAt: "2026-11-29T14:04:00Z" }, 9, [notOwner(3)]), now),
    ).toBe(
      "Lookout’s last sync, 6 minutes ago, has you as an Entra owner of these 9, so they’re claimed for the Team directly. You can request the others afterwards.",
    );
    expect(claimConsequence(prepared({ ownersReadAt: "2026-11-29T14:09:00Z" }, 1), now)).toBe(
      "Lookout’s last sync, a minute ago, has you as an Entra owner of this one, so it’s claimed for the Team directly.",
    );
    expect(claimConsequence(prepared({}, 40), now)).toBe(
      "They’re claimed for the Team directly. Pending claim requests for them from other Teams are denied.",
    );
    expect(claimConsequence(prepared({}, 1), now)).toBe(
      "It’s claimed for the Team directly. Pending claim requests for it from other Teams are denied.",
    );
  });

  it("says it's claiming for the Team while it runs", () => {
    const b = claimed(
      { status: "running", endedAt: undefined },
      { total: 42, waiting: 30, done: 12 },
    );
    // Seconds in: too soon to say how long is left.
    const line = bulkLine(b, Date.parse(b.startedAt ?? "") + 5_000);
    expect(line.lead).toBe("Claiming for the Payments Team.");
    expect(line.rest).toBe("12 of 42 app registrations done.");
    expect(line.requestThose).toBeUndefined();
    expect(line.openTeam).toBeUndefined();
  });

  it("ends with the next step, or with Request those 3… for the rows not the person's", () => {
    const all = bulkLine(claimed({}, { total: 42, done: 42 }));
    expect([all.tone, all.lead, all.rest]).toEqual([
      "success",
      "Claimed 42 app registrations for the Payments Team.",
      "",
    ]);
    expect(all.openTeam).toBe("7e7e7e7e-0000-4000-8000-000000000001");
    expect(all.requestThose).toBeUndefined();

    // Skipped as it was prepared, and as it ran: both are offered.
    const some = bulkLine(
      claimed({}, { total: 12, skipped: 3, done: 9 }, [notOwner(2), notOwner(1, true)]),
    );
    expect([some.tone, some.lead, some.rest]).toEqual([
      "success",
      "Claimed 9 app registrations for the Payments Team.",
      "3 were skipped: you aren’t one of their Entra owners.",
    ]);
    expect(some.requestThose).toBe(3);
    expect(some.openTeam).toBeDefined();
    expect(
      progressOf(claimed({}, { total: 12, skipped: 3, done: 9 }, [notOwner(2), notOwner(1, true)])),
    ).toEqual({
      done: 10,
      of: 10,
    });

    const one = bulkLine(claimed({}, { total: 2, skipped: 1, done: 1 }, [notOwner(1)]));
    expect(one.rest).toBe("1 was skipped: you aren’t one of its Entra owners.");
  });

  it("says what came of rows skipped as it ran, and failures", () => {
    const ran = bulkLine(
      claimed({}, { total: 10, skipped: 4, done: 5, failed: 1 }, [
        {
          reason: "already_claimed",
          asItRan: true,
          message: "Already claimed by Billing.",
          count: 2,
        },
        { reason: "owners_out_of_date", asItRan: true, message: "Out of date.", count: 1 },
        { reason: "deleted_in_entra", asItRan: true, message: "Deleted in Entra.", count: 1 },
      ]),
    );
    expect([ran.tone, ran.lead, ran.rest, ran.see, ran.failed]).toEqual([
      "warning",
      "Claimed 5 app registrations for the Payments Team.",
      "1 failed. 2 were already claimed by the time Lookout came to them. 1 wasn’t claimed: Lookout’s copy of its Entra owners went out of date. Try again after the next sync. 1 more was skipped as Lookout came to it.",
      "See the 1 that failed",
      true,
    ]);

    const failed = bulkLine(claimed({}, { total: 3, done: 0, failed: 3 }));
    expect([failed.tone, failed.lead, failed.rest]).toEqual([
      "danger",
      "Nothing was claimed.",
      "All 3 failed.",
    ]);
    expect(failed.openTeam).toBeUndefined();

    const none = bulkLine(claimed({}, { total: 3, skipped: 3, done: 0 }, [notOwner(3, true)]));
    expect([none.tone, none.lead, none.rest, none.requestThose]).toEqual([
      "info",
      "Nothing was claimed.",
      "3 were skipped: you aren’t one of their Entra owners.",
      3,
    ]);
  });
});

describe("a bulk Request's words", () => {
  const requested = (
    over: Partial<BulkAction> = {},
    counts: Partial<BulkAction["counts"]> = {},
    skipped: BulkAction["skipped"] = [],
  ) =>
    action(
      {
        action: "app_registrations.request",
        status: "finished",
        endedAt: "2026-11-29T14:06:00Z",
        teamId: "7e7e7e7e-0000-4000-8000-000000000001",
        teamName: "Payments",
        clientSecretsToDelete: 0,
        clientSecretsDeleted: 0,
        skipped,
        ...over,
      },
      { total: 6, skipped: 0, waiting: 0, done: 6, failed: 0, ...counts },
    );
  const asItRan = (reason: string, count: number) => ({
    reason,
    asItRan: true,
    message: reason,
    count,
  });

  it("guesses it applies as the row's Request button does, given a Team to request for", () => {
    const can = { manage: () => true, claim: true };
    const row = {
      teamId: null,
      isEntraConnection: false,
      isMailConnection: false,
      isKeyVaultConnection: false,
      deletedInEntraAt: null,
    } as unknown as Parameters<typeof request.applies>[0];
    expect(request.applies(row, can)).toBe(true);
    expect(request.applies(row, { ...can, claim: false })).toBe(false);
    expect(request.applies({ ...row, teamId: "t" }, can)).toBe(false);
    expect(request.applies({ ...row, deletedInEntraAt: "2026-11-01T00:00:00Z" }, can)).toBe(false);
    expect(request.some(2, 3)).toBe("Request 2 of 3");
    expect(request.danger).toBe(false);
  });

  it("says the Organization admins get one email once it's done, and decide each one", () => {
    expect(requestConsequence(requested({ status: "prepared" }, { waiting: 6, done: 0 }))).toBe(
      "Organization admins get one email about them once it’s done, and decide each one.",
    );
    expect(requestConsequence(requested({ status: "prepared" }, { waiting: 1, done: 0 }))).toBe(
      "Organization admins get an email about it once it’s done, and decide it.",
    );
  });

  it("says it's requesting for the Team while it runs, then what it requested", () => {
    const running = bulkLine(
      requested({ status: "running", endedAt: undefined }, { waiting: 4, done: 2 }),
      // Seconds in: too soon to say how long is left.
      Date.parse("2026-11-29T14:05:15Z"),
    );
    expect([running.lead, running.rest]).toEqual([
      "Requesting for the Payments Team.",
      "2 of 6 app registrations done.",
    ]);
    const done = bulkLine(requested());
    expect([done.tone, done.lead, done.rest, done.requestThose, done.openTeam]).toEqual([
      "success",
      "Requested 6 app registrations for the Payments Team.",
      "",
      undefined,
      undefined,
    ]);
  });

  it("says what came of rows skipped as it ran, and failures", () => {
    const some = bulkLine(
      requested({}, { total: 7, skipped: 4, done: 2, failed: 1 }, [
        asItRan("request_pending", 2),
        asItRan("already_claimed", 1),
        asItRan("deleted_in_entra", 1),
      ]),
    );
    expect([some.tone, some.lead, some.rest, some.see, some.failed]).toEqual([
      "warning",
      "Requested 2 app registrations for the Payments Team.",
      "1 failed. 2 were skipped: the Payments Team already has pending requests for them. 1 was already claimed by the time Lookout came to it. 1 more was skipped as Lookout came to it.",
      "See the 1 that failed",
      true,
    ]);
    const one = bulkLine(
      requested({}, { total: 2, skipped: 1, done: 1 }, [asItRan("request_pending", 1)]),
    );
    expect(one.rest).toBe("1 was skipped: the Payments Team already has a pending request for it.");

    const none = bulkLine(
      requested({}, { total: 2, skipped: 2, done: 0 }, [asItRan("request_pending", 2)]),
    );
    expect([none.tone, none.lead, none.rest]).toEqual([
      "info",
      "Nothing was requested.",
      "2 were skipped: the Payments Team already has pending requests for them.",
    ]);
    const failed = bulkLine(requested({}, { total: 3, done: 0, failed: 3 }));
    expect([failed.tone, failed.lead, failed.rest]).toEqual([
      "danger",
      "Nothing was requested.",
      "All 3 failed.",
    ]);
  });
});

describe("a bulk Approve's, Deny's and Cancel's words", () => {
  const decided = (
    over: Partial<BulkAction> = {},
    counts: Partial<BulkAction["counts"]> = {},
    skipped: BulkAction["skipped"] = [],
  ) =>
    action(
      {
        action: "requests.approve",
        status: "finished",
        endedAt: "2026-11-29T14:06:00Z",
        selection: { kind: "query", requestQuery: { tab: "decide" }, except: 0 },
        clientSecretsToDelete: 0,
        clientSecretsDeleted: 0,
        waitingRequests: { claim: 0, membership: 0 },
        skipped,
        ...over,
      },
      { total: 40, skipped: 0, waiting: 0, done: 40, failed: 0, ...counts },
    );
  const prepared = (action: BulkAction["action"], claim: number, membership: number) =>
    decided(
      { action, status: "prepared", waitingRequests: { claim, membership } },
      { waiting: claim + membership, done: 0, total: claim + membership },
    );

  it("guesses each applies as the row's own buttons do", () => {
    const item = (canDecide: boolean, canCancel: boolean) =>
      ({ kind: "claim", request: { canDecide, canCancel } }) as unknown as RequestItem;
    expect(approveRequests.applies(item(true, false))).toBe(true);
    expect(approveRequests.applies(item(false, true))).toBe(false);
    expect(denyRequests.applies(item(true, false))).toBe(true);
    expect(cancelRequests.applies(item(false, true))).toBe(true);
    expect(cancelRequests.applies(item(true, false))).toBe(false);
    expect([approveRequests.danger, denyRequests.danger, cancelRequests.danger]).toEqual([
      false,
      true,
      true,
    ]);
    expect(approveRequests.some(12, 15)).toBe("Approve 12 of 15");
  });

  it("names what all that match are, as the tab's status line does", () => {
    expect(requestsMatchWhat({})).toBe("");
    expect(requestsMatchWhat({ q: "payroll" })).toBe("that match “payroll”");
    expect(requestsMatchWhat({ kind: "claim" })).toBe("that match these filters");
    expect(requestsMatchWhat({ q: "payroll", teamId: "t" })).toBe("that match these filters");
  });

  it("says what an Approve does to each kind, and who's emailed about what", () => {
    expect(decideConsequence(prepared("requests.approve", 40, 0))).toBe(
      "Each Team claims the app registration it asked for, and other Teams’ pending requests for those are denied. Each Team’s owners are emailed about their Team’s requests once it’s done.",
    );
    expect(decideConsequence(prepared("requests.approve", 1, 0))).toBe(
      "Its Team claims the app registration it asked for, and other Teams’ pending requests for it are denied. Each Team’s owners are emailed about their Team’s requests once it’s done.",
    );
    expect(decideConsequence(prepared("requests.approve", 0, 3))).toBe(
      "Each person who asked to join becomes a Team member. Each person who asked to join is emailed about it once it’s done.",
    );
    expect(decideConsequence(prepared("requests.approve", 2, 1))).toBe(
      "Each Team claims the app registration it asked for, and other Teams’ pending requests for those are denied. The person who asked to join becomes a Team member. Each Team’s owners are emailed about their Team’s requests, and each person who asked to join about theirs, once it’s done.",
    );
  });

  it("says a Deny only emails, and a Cancel emails no one", () => {
    expect(decideConsequence(prepared("requests.deny", 40, 0))).toBe(
      "Each Team’s owners are emailed about their Team’s requests once it’s done.",
    );
    expect(decideConsequence(prepared("requests.deny", 0, 1))).toBe(
      "The person who asked to join is emailed about it once it’s done.",
    );
    expect(cancelConsequence(prepared("requests.cancel", 4, 1))).toBe(
      "No one will decide them any more, and no one is emailed. You can ask again later.",
    );
    expect(cancelConsequence(prepared("requests.cancel", 1, 0))).toBe(
      "No one will decide it any more, and no one is emailed. You can ask again later.",
    );
  });

  it("says it's approving while it runs, counting requests, then what it did", () => {
    const running = bulkLine(
      decided({ status: "running", endedAt: undefined }, { waiting: 30, done: 10 }),
      Date.parse("2026-11-29T14:05:15Z"),
    );
    expect(running.lead).toBe("Approving requests.");
    expect(running.rest).toBe("10 of 40 requests done.");
    expect(bulkLine(decided()).lead).toBe("Approved 40 requests.");
    expect(bulkLine(decided({ action: "requests.deny" })).lead).toBe("Denied 40 requests.");
    expect(bulkLine(decided({ action: "requests.cancel" }, { total: 1, done: 1 })).lead).toBe(
      "Cancelled 1 request.",
    );
  });

  it("says which were decided by the time it came to them, and what failed", () => {
    const line = bulkLine(
      decided({}, { done: 36, failed: 1, skipped: 3 }, [
        {
          reason: "not_pending",
          message: "Already denied by Sam Rivera.",
          count: 2,
          asItRan: true,
        },
        {
          reason: "already_claimed",
          message: "Already claimed by Billing.",
          count: 1,
          asItRan: true,
        },
      ]),
    );
    expect(line.tone).toBe("warning");
    expect(line.lead).toBe("Approved 36 requests.");
    expect(line.rest).toBe(
      "1 failed. 2 were already decided or cancelled by the time Lookout came to them. 1 more was skipped as Lookout came to it.",
    );
    expect(line.see).toBe("See the 1 that failed");
    const none = bulkLine(
      decided({ action: "requests.deny" }, { total: 2, done: 0, skipped: 2 }, [
        { reason: "not_pending", message: "Already approved.", count: 2, asItRan: true },
      ]),
    );
    expect(none.tone).toBe("info");
    expect(none.lead).toBe("Nothing was denied.");
    expect(none.rest).toBe("2 were already decided or cancelled by the time Lookout came to them.");
  });
});

describe("a bulk Delete of Teams' words", () => {
  const del = (
    over: Partial<BulkAction> = {},
    counts: Partial<BulkAction["counts"]> = {},
  ): BulkAction =>
    action(
      {
        action: "teams.delete",
        skipped: [],
        clientSecretsToDelete: 0,
        estimatedSeconds: 0,
        confirmPhrase: "delete 3 Teams",
        teamsTake: { members: 16, claims: 61, bindings: 14, requests: 3 },
        ...over,
      },
      {
        total: 3,
        skipped: 0,
        waiting: 3,
        running: 0,
        done: 0,
        failed: 0,
        notStarted: 0,
        ...counts,
      },
    );

  it("says what the Teams take with them, summed, each part only when there's any", () => {
    expect(deleteTeamsConsequence(del())).toBe(
      "This ends their 16 memberships, releases the 61 app registrations they claim, deleting the 14 Rotation bindings on them, and cancels their 3 pending requests. Nothing changes in Entra or Key Vault. This can’t be undone.",
    );
    expect(
      deleteTeamsConsequence(
        del({ teamsTake: { members: 2, claims: 1, bindings: 1, requests: 0 } }),
      ),
    ).toBe(
      "This ends their 2 memberships, and releases the 1 app registration they claim, deleting the 1 Rotation binding on it. Nothing changes in Entra or Key Vault. This can’t be undone.",
    );
    expect(
      deleteTeamsConsequence(
        del({ teamsTake: { members: 1, claims: 0, bindings: 0, requests: 1 } }, { waiting: 1 }),
      ),
    ).toBe("This ends its 1 membership and cancels its 1 pending request. This can’t be undone.");
    expect(
      deleteTeamsConsequence(
        del({ teamsTake: { members: 0, claims: 0, bindings: 0, requests: 0 } }),
      ),
    ).toBe("This can’t be undone.");
  });

  it("guesses Delete applies to a Team the person manages", () => {
    const t = {
      id: "t",
      name: "Payments",
      createdAt: "",
      memberCount: 1,
      owners: [],
      myRole: null,
      myMembershipRequest: null,
    };
    expect(deleteTeams.applies({ ...t, canManage: true })).toBe(true);
    expect(deleteTeams.applies({ ...t, canManage: false })).toBe(false);
    expect(deleteTeams.some(2, 3)).toBe("Delete 2 of 3");
  });

  it("names its rows Teams, and its result page under Teams", () => {
    expect(rowNoun("teams.delete")).toBe("Team");
    expect(rowNoun("app_registrations.claim")).toBe("app registration");
    expect(bulkActionPath("teams.delete")).toBe("/o/$orgSlug/teams/bulk-actions/$bulkActionId");
    expect(bulkActionPath("app_registrations.claim")).toBe(
      "/o/$orgSlug/bulk-actions/$bulkActionId",
    );
    expect(teamsMatchWhat("pay")).toBe("that match “pay”");
    expect(teamsMatchWhat(undefined)).toBe("");
  });

  it("counts Teams as it runs, and says how it ended", () => {
    const words = (b: BulkAction) => {
      const l = bulkLine(b);
      return [l.tone, l.lead, l.rest, l.see];
    };
    expect(
      words(del({ status: "running", startedAt: undefined }, { waiting: 2, done: 1 })),
    ).toEqual(["info", "Deleting Teams.", "1 of 3 Teams done.", "See each result"]);
    expect(words(del({ status: "finished" }, { waiting: 0, done: 3 }))).toEqual([
      "success",
      "Deleted 3 Teams.",
      "",
      "See each result",
    ]);
    const raced = {
      skipped: [
        { reason: "already_deleted", asItRan: true, message: "Already deleted.", count: 1 },
      ],
    };
    expect(
      words(del({ status: "finished", ...raced }, { waiting: 0, skipped: 1, done: 1, failed: 1 })),
    ).toEqual([
      "warning",
      "Deleted 1 Team.",
      "1 failed. 1 was already deleted by the time Lookout came to it.",
      "See the 1 that failed",
    ]);
    expect(words(del({ status: "finished" }, { waiting: 0, failed: 3 }))).toEqual([
      "danger",
      "Nothing was deleted.",
      "All 3 failed.",
      "See the 3 that failed",
    ]);
    expect(
      words(
        del(
          {
            status: "finished",
            skipped: [
              { reason: "already_deleted", asItRan: true, message: "Already deleted.", count: 3 },
            ],
          },
          { waiting: 0, skipped: 3 },
        ),
      ),
    ).toEqual([
      "info",
      "Nothing was deleted.",
      "3 were already deleted by the time Lookout came to them.",
      "See each result",
    ]);
    expect(words(del({ status: "stopped" }, { waiting: 0, done: 1, notStarted: 2 }))).toEqual([
      "info",
      "Stopped.",
      "1 of 3 was done, and stays done. 2 weren’t started.",
      "See each result",
    ]);
  });
});
