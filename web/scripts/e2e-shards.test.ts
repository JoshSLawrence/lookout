import { describe, expect, it } from "vitest";

import {
  checkShards,
  fileSeconds,
  planShards,
  shardArguments,
  testsIn,
  type Report,
} from "./e2e-shards";

/** A test as a report has it, in the file a.spec.ts of the chromium project. */
function ran(title: string, status = "expected") {
  return {
    id: `[chromium] › a.spec.ts › ${title}`,
    project: "chromium",
    file: "a.spec.ts",
    status,
  };
}

/** A shard that listed the tests titled listed, and ran those in tests. */
function shard(name: string, listed: string[], tests: ReturnType<typeof ran>[]) {
  return { name, listed: listed.map((t) => ran(t, "skipped")), ran: tests, errors: [] as string[] };
}

describe("testsIn", () => {
  it("names each test by its project, file and titles", () => {
    const report: Report = {
      suites: [
        {
          title: "a.spec.ts",
          file: "a.spec.ts",
          specs: [
            {
              title: "one",
              file: "a.spec.ts",
              tests: [
                { projectName: "chromium", status: "expected" },
                { projectName: "visual", status: "skipped" },
              ],
            },
          ],
          suites: [
            {
              title: "in the dark theme",
              file: "a.spec.ts",
              specs: [
                {
                  title: "two",
                  file: "a.spec.ts",
                  tests: [{ projectName: "chromium", status: "flaky" }],
                },
              ],
            },
          ],
        },
      ],
    };
    expect(testsIn(report).map((t) => [t.id, t.status])).toEqual([
      ["[chromium] › a.spec.ts › one", "expected"],
      ["[visual] › a.spec.ts › one", "skipped"],
      ["[chromium] › a.spec.ts › in the dark theme › two", "flaky"],
    ]);
  });
});

describe("planShards", () => {
  const tests = ["a", "a", "b", "c", "d", "new", "new"].map((f) => ({ file: `${f}.spec.ts` }));
  const seconds = { "a.spec.ts": 50, "b.spec.ts": 30, "c.spec.ts": 20, "d.spec.ts": 5 };

  it("puts every file in exactly one shard, whatever the number of shards", () => {
    for (const n of [1, 2, 3, 4, 9]) {
      const files = planShards(tests, seconds, n).flatMap((s) => s.files);
      expect(files.toSorted()).toEqual([
        "a.spec.ts",
        "b.spec.ts",
        "c.spec.ts",
        "d.spec.ts",
        "new.spec.ts",
      ]);
    }
  });

  it("balances the shards by time, counting a file not timed yet by its tests", () => {
    expect(planShards(tests, seconds, 2)).toEqual([
      { files: ["a.spec.ts", "new.spec.ts"], seconds: 62 },
      { files: ["b.spec.ts", "c.spec.ts", "d.spec.ts"], seconds: 55 },
    ]);
  });
});

describe("shardArguments", () => {
  it("names the projects that have tests in the files, and matches just the files", () => {
    const args = shardArguments(
      [
        { file: "a.spec.ts", project: "chromium" },
        { file: "a.spec.ts", project: "visual" },
        { file: "b.spec.ts", project: "components" },
      ],
      ["a.spec.ts"],
    );
    expect(args).toEqual(["--project=chromium", "--project=visual", "/a\\.spec\\.ts$"]);
    const pattern = new RegExp(args.at(-1) ?? "");
    expect(pattern.test("/repo/web/e2e/a.spec.ts")).toBe(true);
    expect(pattern.test("/repo/web/e2e/extra-a.spec.ts")).toBe(false);
  });
});

describe("checkShards", () => {
  const all = ["one", "two", "three"];
  const good = () => [
    shard("1", all, [ran("one"), ran("two", "flaky")]),
    shard("2", all, [ran("three")]),
  ];

  it("passes when the shards ran every test once", () => {
    expect(checkShards(good())).toEqual([]);
  });

  it("fails when no shard, or no test, is there", () => {
    expect(checkShards([])).toEqual(["there are no shards to check"]);
    expect(checkShards([shard("1", [], [])])).toEqual(["1 listed no tests"]);
  });

  it("fails when a shard is missing", () => {
    expect(checkShards(good().slice(0, 1))).toEqual([
      "ran in no shard: [chromium] › a.spec.ts › three",
    ]);
  });

  it("with four shards planned from the tests, passes when each ran its own, and names a missing shard's tests", () => {
    // Eight files of one to three tests, timed unevenly, in CI's four shards.
    const files = { a: 3, b: 1, c: 2, d: 1, e: 2, f: 1, g: 3, h: 1 };
    const tests = Object.entries(files).flatMap(([f, n]) =>
      Array.from({ length: n }, (_, i) => ({
        id: `[chromium] › ${f}.spec.ts › ${String(i)}`,
        project: "chromium",
        file: `${f}.spec.ts`,
        status: "expected",
      })),
    );
    const seconds = { "a.spec.ts": 90, "b.spec.ts": 40, "c.spec.ts": 35, "g.spec.ts": 30 };
    const plan = planShards(tests, seconds, 4);
    expect(plan).toHaveLength(4);
    const listed = tests.map((t) => ({ ...t, status: "skipped" }));
    const shards = plan.map((p, i) => ({
      name: `e2e-results-${String(i + 1)}`,
      listed,
      ran: tests.filter((t) => p.files.includes(t.file)),
      errors: [] as string[],
    }));
    expect(shards.every((sh) => sh.ran.length > 0)).toBe(true);
    expect(checkShards(shards)).toEqual([]);
    for (const [i, missing] of shards.entries()) {
      const rest = shards.filter((_, j) => j !== i);
      expect(checkShards(rest).toSorted()).toEqual(
        missing.ran.map((t) => `ran in no shard: ${t.id}`).toSorted(),
      );
    }
    const [first, second] = shards;
    if (!first || !second) throw new Error("four shards");
    const again = { ...second, ran: [...second.ran, ...first.ran] };
    expect(checkShards([first, again, ...shards.slice(2)])).toEqual(
      first.ran.map((t) => `ran in e2e-results-1 and e2e-results-2: ${t.id}`),
    );
  });

  it("fails when a test was skipped, failed or ran twice", () => {
    expect(checkShards([shard("1", ["one"], [ran("one", "skipped")])])).toEqual([
      "skipped in 1: [chromium] › a.spec.ts › one",
    ]);
    expect(checkShards([shard("1", ["one"], [ran("one", "unexpected")])])).toEqual([
      "unexpected in 1: [chromium] › a.spec.ts › one",
    ]);
    const twice = [shard("1", ["one"], [ran("one")]), shard("2", ["one"], [ran("one")])];
    expect(checkShards(twice)).toEqual(["ran in 1 and 2: [chromium] › a.spec.ts › one"]);
  });

  it("fails when the shards listed different tests, or one ran a test not listed", () => {
    const [first, second] = good();
    if (!first || !second) throw new Error("two shards");
    second.listed.pop();
    expect(checkShards([first, second])).toContain("2 listed other tests than 1 did");
    expect(checkShards([shard("1", ["one"], [ran("one"), ran("two")])])).toEqual([
      "ran in 1, but isn't listed: [chromium] › a.spec.ts › two",
    ]);
  });

  it("fails when a shard listed a test twice", () => {
    expect(checkShards([shard("1", ["one", "one"], [ran("one")])])).toEqual([
      "1 listed a test twice, so its results can't be told apart",
    ]);
  });

  it("fails on an error outside a test, or a report that's missing", () => {
    const [first, second] = good();
    if (!first || !second) throw new Error("two shards");
    expect(checkShards([first, { ...second, errors: ["wrote no run.json"] }])).toEqual([
      "2: wrote no run.json",
    ]);
  });
});

/** A report of one shard: each file's tests, with how long each attempt took, in ms. */
function timed(files: Record<string, number[][]>): Report {
  return {
    suites: Object.entries(files).map(([file, tests]) => ({
      title: file,
      file,
      specs: tests.map((attempts, i) => ({
        title: `test ${String(i)}`,
        file,
        tests: [
          {
            projectName: "chromium",
            status: "expected",
            results: attempts.map((duration) => ({ duration })),
          },
        ],
      })),
    })),
  };
}

describe("fileSeconds", () => {
  it("adds up each file's tests, and every attempt of a test that was retried", () => {
    const run = [timed({ "a.spec.ts": [[2000], [3000, 1000]], "b.spec.ts": [[500]] })];
    expect(fileSeconds([run])).toEqual({ "a.spec.ts": 6, "b.spec.ts": 1 });
  });

  it("adds up a file over the shards of a run", () => {
    const run = [timed({ "a.spec.ts": [[2000]] }), timed({ "a.spec.ts": [[4000]] })];
    expect(fileSeconds([run])).toEqual({ "a.spec.ts": 6 });
  });

  // Five files that run the same, one test each of ms milliseconds, which
  // set a run's speed; and what they come out as, at seconds each.
  const steady = (ms: number) =>
    Object.fromEntries(["p", "q", "r", "s", "t"].map((f) => [`${f}.spec.ts`, [[ms]]]));
  const steadyOut = (seconds: number) =>
    Object.fromEntries(["p", "q", "r", "s", "t"].map((f) => [`${f}.spec.ts`, seconds]));

  it("times each file as the newest run, at the slowest run's speed", () => {
    // Newest first. The second run was twice as slow as the newest, and the
    // third 1.2 times, so b.spec.ts, which only the newest ran, is timed at
    // twice its 3s.
    const one = [timed({ ...steady(10_000), "b.spec.ts": [[3000]] })];
    const two = [timed(steady(20_000))];
    const three = [timed(steady(12_000))];
    expect(fileSeconds([one, two, three])).toEqual({ ...steadyOut(20), "b.spec.ts": 6 });
  });

  it("never times a file under the newest run's time, when it's the slowest", () => {
    const newest = [timed({ ...steady(20_000), "a.spec.ts": [[20_000]] })];
    const fast = [timed({ ...steady(10_000), "a.spec.ts": [[10_000]] })];
    expect(fileSeconds([newest, fast])).toEqual({ ...steadyOut(20), "a.spec.ts": 20 });
  });

  it("takes the most a run with as many tests took, when the file varies more than its run", () => {
    // The newest is the slowest run by its median, but an older one, as
    // fast by its other files, took 1.7 times as long on a.spec.ts, with
    // the same tests: as components.spec.ts did, 789s against 1,380.
    const newest = [timed({ ...steady(10_000), "a.spec.ts": [[100_000]] })];
    const older = [timed({ ...steady(10_000), "a.spec.ts": [[170_000]] })];
    expect(fileSeconds([newest, older])).toEqual({ ...steadyOut(10), "a.spec.ts": 170 });
  });

  it("times a long test split into ten short ones at about the newest's, not ten times the old one", () => {
    // key-vaults.spec.ts's one test of 126s becomes ten of 13s.
    const split = { "k.spec.ts": Array.from({ length: 10 }, () => [13_000]) };
    const before = [timed({ ...steady(10_000), "k.spec.ts": [[126_000]] })];
    const sameSpeed = [timed({ ...steady(10_000), ...split })];
    expect(fileSeconds([sameSpeed, before])).toEqual({ ...steadyOut(10), "k.spec.ts": 130 });
    // And the run before was 1.8 times as slow: 234s, still not 1,260.
    const fast = [timed({ ...steady(5000), ...split })];
    const slow = [timed({ ...steady(9000), "k.spec.ts": [[126_000]] })];
    expect(fileSeconds([fast, slow])).toEqual({ ...steadyOut(9), "k.spec.ts": 234 });
  });

  it("times a file that gained tests on a fast newest run by a slow older run's speed", () => {
    // As components.spec.ts: only the newest run has its 158 tests, on a
    // fast runner, 790s; an older one had 154, on a runner 1.8 times as
    // slow.
    const newest = [
      timed({ ...steady(10_000), "a.spec.ts": Array.from({ length: 158 }, () => [5000]) }),
    ];
    const older = [
      timed({ ...steady(18_000), "a.spec.ts": Array.from({ length: 154 }, () => [9000]) }),
    ];
    expect(fileSeconds([newest, older])).toEqual({ ...steadyOut(18), "a.spec.ts": 1422 });
  });

  it("takes a run's speed as the median, in numeric order, of an odd number of files", () => {
    // The older run took 1.5, 1.8, 2, 2.2 and 6 times as long: its speed is
    // 2, so n.spec.ts, which only the newest ran, is timed at twice its 10s.
    const ratios = [1.5, 1.8, 2, 2.2, 6];
    const files = ["p", "q", "r", "s", "t"].map((f) => `${f}.spec.ts`);
    const newest = [timed({ ...steady(10_000), "n.spec.ts": [[10_000]] })];
    const older = [
      timed(Object.fromEntries(files.map((f, i) => [f, [[10_000 * (ratios[i] ?? 0)]]]))),
    ];
    expect(fileSeconds([newest, older])).toEqual({
      ...Object.fromEntries(files.map((f, i) => [f, Math.max(20, 10 * (ratios[i] ?? 0))])),
      "n.spec.ts": 20,
    });
  });

  it("takes a run's speed as the mean of the middle two of an even number, in numeric order", () => {
    // The older run took 1, 2, 3, 4, 10 and 20 times as long: its speed is
    // 3.5. An upper median would make it 4, a lower one 3, and sorting the
    // ratios as strings (1, 10, 2, 20, 3, 4) 11.
    const ratios = [1, 2, 3, 4, 10, 20];
    const files = ["p", "q", "r", "s", "t", "u"].map((f) => `${f}.spec.ts`);
    const newest = [
      timed({
        ...Object.fromEntries(files.map((f) => [f, [[10_000]]])),
        "n.spec.ts": [[10_000]],
      }),
    ];
    const older = [
      timed(Object.fromEntries(files.map((f, i) => [f, [[10_000 * (ratios[i] ?? 0)]]]))),
    ];
    expect(fileSeconds([newest, older])).toEqual({
      ...Object.fromEntries(files.map((f, i) => [f, Math.max(35, 10 * (ratios[i] ?? 0))])),
      "n.spec.ts": 35,
    });
  });

  it("times a file the newest run didn't run at the newest's speed, then the slowest's", () => {
    // The second run, twice as slow as the newest, is the newest with
    // z.spec.ts, at 40s: 20s at the newest's speed, and 60s at the third
    // run's, three times as slow.
    const newest = [timed(steady(10_000))];
    const second = [timed({ ...steady(20_000), "z.spec.ts": [[40_000]] })];
    const third = [timed(steady(30_000))];
    expect(fileSeconds([newest, second, third])).toEqual({ ...steadyOut(30), "z.spec.ts": 60 });
  });

  it("times a file only a run with no speed ran at the slowest speed, as if as fast as the newest", () => {
    // The third run ran only one file as the newest did, so has no speed;
    // it's the only one with z.spec.ts, at 50s. The second is twice as slow
    // as the newest, so z.spec.ts is timed at 100s.
    const newest = [timed(steady(10_000))];
    const second = [timed(steady(20_000))];
    const third = [timed({ "p.spec.ts": [[10_000]], "z.spec.ts": [[50_000]] })];
    expect(fileSeconds([newest, second, third])).toEqual({ ...steadyOut(20), "z.spec.ts": 100 });
  });

  it("gives no speed to a run that rests on fewer than five files", () => {
    // Four files took twice as long in the older run, which says too little
    // of its runner: n.spec.ts, which only the newest ran, stays at 10s.
    const four = (ms: number) =>
      Object.fromEntries(["p", "q", "r", "s"].map((f) => [`${f}.spec.ts`, [[ms]]]));
    const newest = [timed({ ...four(10_000), "n.spec.ts": [[10_000]] })];
    const older = [timed(four(20_000))];
    expect(fileSeconds([newest, older])).toEqual({
      ...Object.fromEntries(["p", "q", "r", "s"].map((f) => [`${f}.spec.ts`, 20])),
      "n.spec.ts": 10,
    });
  });

  it("gives no speed to a run whose files took no time, nor measures against the newest's that took none", () => {
    // The older run's files took no time: a speed of 0 would time
    // z.spec.ts, which only it ran, at Infinity, which JSON writes as null.
    const newest = [timed({ ...steady(10_000), "n.spec.ts": [[10_000]] })];
    const none = [timed({ ...steady(0), "z.spec.ts": [[40_000]] })];
    expect(fileSeconds([newest, none])).toEqual({
      ...steadyOut(10),
      "n.spec.ts": 10,
      "z.spec.ts": 40,
    });
    // The newest's files took no time: they can't say how slow the older
    // run was, so it has no speed, rather than an infinite one.
    const instant = [timed({ ...steady(0), "n.spec.ts": [[10_000]] })];
    const older = [timed({ ...steady(10_000), "n.spec.ts": [[10_000]] })];
    expect(fileSeconds([instant, older])).toEqual({ ...steadyOut(10), "n.spec.ts": 10 });
  });

  it("leaves out of the maximum a run that had more of a file's tests", () => {
    // The older run had three tests of a.spec.ts, 90s, where the newest has
    // two, 20s: what the third took says nothing of the newest's two.
    const newest = [timed({ "a.spec.ts": [[10_000], [10_000]] })];
    const older = [timed({ "a.spec.ts": [[30_000], [30_000], [30_000]] })];
    expect(fileSeconds([newest, older])).toEqual({ "a.spec.ts": 20 });
  });

  it("counts in the maximum a run that had fewer of a file's tests, as more take at least as long", () => {
    // The older run had one test of a.spec.ts, 90s; the newest's two can't
    // take less.
    const newest = [timed({ "a.spec.ts": [[10_000], [10_000]] })];
    const older = [timed({ "a.spec.ts": [[90_000]] })];
    expect(fileSeconds([newest, older])).toEqual({ "a.spec.ts": 90 });
  });

  it("times a file that gained tests on a fast newest run at least as an older run with fewer took it", () => {
    // As components.spec.ts: the newest run, on a fast runner, has four
    // more tests, 790s; an older one, as fast by its other files, took
    // 1,386s for its 154.
    const newest = [
      timed({ ...steady(10_000), "a.spec.ts": Array.from({ length: 158 }, () => [5000]) }),
    ];
    const older = [
      timed({ ...steady(10_000), "a.spec.ts": Array.from({ length: 154 }, () => [9000]) }),
    ];
    expect(fileSeconds([newest, older])).toEqual({ ...steadyOut(10), "a.spec.ts": 1386 });
  });

  it("sets a run's speed only by files it ran with as many tests as the newest", () => {
    // The older run took five times as long on five files, but ran two
    // tests of each where the newest ran one: it has no speed, so
    // n.spec.ts, which only the newest ran, stays at 10s, and having more
    // tests, the older times leave the five files at the newest's.
    const newest = [timed({ ...steady(10_000), "n.spec.ts": [[10_000]] })];
    const older = [
      timed(
        Object.fromEntries(
          ["p", "q", "r", "s", "t"].map((f) => [`${f}.spec.ts`, [[25_000], [25_000]]]),
        ),
      ),
    ];
    expect(fileSeconds([newest, older])).toEqual({ ...steadyOut(10), "n.spec.ts": 10 });
  });

  it("counts every attempt of a retried test", () => {
    // The older run's one test took two attempts, 30s in all, with as many
    // tests as the newest's 10s.
    const newest = [timed({ "a.spec.ts": [[10_000]] })];
    const older = [timed({ "a.spec.ts": [[20_000, 10_000]] })];
    expect(fileSeconds([newest, older])).toEqual({ "a.spec.ts": 30 });
  });

  it("counts a file that took no time at all as 1, so it's timed", () => {
    expect(fileSeconds([[timed({ "a.spec.ts": [[100]] })]])).toEqual({ "a.spec.ts": 1 });
  });

  it("finds tests in nested suites", () => {
    const [inner] = timed({ "a.spec.ts": [[7000]] }).suites;
    if (!inner) throw new Error("no suite");
    const report: Report = {
      suites: [
        {
          title: "a.spec.ts",
          file: "a.spec.ts",
          specs: [],
          suites: [{ ...inner, title: "a group" }],
        },
      ],
    };
    expect(fileSeconds([[report]])).toEqual({ "a.spec.ts": 7 });
  });
});
