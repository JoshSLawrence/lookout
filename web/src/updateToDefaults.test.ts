import { describe, expect, it } from "vitest";

import type { ManagedClientSecret, RotationBinding } from "./api/client";
import type { TenantPolicy } from "./rotationPolicy";
import { bindingValues } from "./test/handlers";
import {
  differingValues,
  effectsOf,
  problemsOf,
  updatedSchedule,
  type ValueField,
} from "./updateToDefaults";

const now = new Date("2026-12-24T12:00:00Z").getTime();
const at = (days: number) => new Date(now + days * 24 * 60 * 60_000).toISOString();
const by = (days: number) => ({ days, lockedBy: null });

function secret(over: Partial<ManagedClientSecret> = {}): ManagedClientSecret {
  return {
    keyId: "7f7f7f7f-0000-4000-8000-000000000001",
    clientSecretId: "5c5c5c5c-0000-4000-8000-000000000001",
    displayName: "Lookout: payments-api-secret",
    hint: "b7T",
    endAt: at(41),
    cleanupAt: null,
    addedAt: at(-100),
    supersededAt: null,
    cleanupQueued: false,
    cleanupError: null,
    interruptedRotation: false,
    ...over,
  };
}

/** A superseded client secret that expires in days, deleted grace days after. */
const superseded = (days: number, grace: number, over: Partial<ManagedClientSecret> = {}) =>
  secret({ endAt: at(days), cleanupAt: at(days + grace), supersededAt: at(-1), ...over });

/** The spec's: 365, 40, 30, 15 and 3 days, where a new one gets 180, 60, 45, 15 and 0. */
const values = bindingValues(
  { lifetimeDays: 365, gracePeriodDays: 3 },
  { headsUpOffsetDays: by(60), rotationThresholdDays: by(45) },
);

function binding(over: Partial<RotationBinding> = {}): RotationBinding {
  return {
    id: "b1b1b1b1-0000-4000-8000-000000000001",
    appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
    registeredVault: null,
    vaultUri: "https://contoso-prod.vault.azure.net/",
    keyVaultSecretName: "payments-api-secret",
    ...values,
    extraRecipients: [],
    blockedExtraRecipients: [],
    state: "active",
    failingSince: null,
    brokenAt: null,
    pausedAt: null,
    consecutiveFailures: 0,
    lastError: null,
    lastAttemptAt: null,
    lastRotatedAt: at(-100),
    rotationQueued: false,
    rotation: null,
    currentClientSecret: secret(),
    awaitingFirstClientSecret: false,
    interruptedClientSecrets: 0,
    pendingClientSecrets: 0,
    keyVaultSecretWritten: true,
    supersededClientSecrets: [],
    note: { body: "", version: 0, updatedAt: null, updatedBy: null },
    warning: null,
    createdAt: at(-200),
    updatedAt: at(-100),
    ...over,
  };
}

const rotating = { startedAt: at(0), createdAt: null, writesAt: null, writeNow: null };

/** What updating every value that differs does, or only those named. */
function effects(over: Partial<RotationBinding>, fields?: ValueField[], policy: TenantPolicy = {}) {
  const b = binding(over);
  return effectsOf(b, updatedSchedule(b, new Set(fields ?? differingValues(b))), policy, now);
}

describe("the values that differ", () => {
  it("lists them in the rotation schedule's order, and takes the defaults of only those ticked", () => {
    expect(differingValues(values)).toEqual([
      "lifetimeDays",
      "headsUpOffsetDays",
      "rotationThresholdDays",
      "gracePeriodDays",
    ]);
    expect(differingValues(bindingValues())).toEqual([]);
    expect(updatedSchedule(values, new Set<ValueField>(["headsUpOffsetDays"]))).toEqual({
      ...values.schedule,
      headsUpOffsetDays: 60,
    });
  });
});

describe("whether it rotates", () => {
  it("does straight away once its client secret is inside the new threshold", () => {
    expect(effects({}).rotates).toEqual({ when: "now", endAt: at(41) });
    // To the moment, as the server counts it.
    expect(effects({ currentClientSecret: secret({ endAt: at(45) }) }).rotates).not.toBeNull();
    expect(effects({ currentClientSecret: secret({ endAt: at(45.001) }) }).rotates).toBeNull();
    // Without the Rotation ticked, it's still 30.
    expect(effects({}, ["lifetimeDays", "headsUpOffsetDays"]).rotates).toBeNull();
  });

  it("is tried again within the hour while it's failing", () => {
    expect(effects({ state: "failing", failingSince: at(-1) }).rotates).toEqual({
      when: "hourly",
      endAt: at(41),
    });
  });

  it.each<[string, Partial<RotationBinding>]>([
    ["paused", { state: "paused", pausedAt: at(-1) }],
    ["Broken", { state: "broken", brokenAt: at(-1) }],
    ["rotating", { rotation: rotating }],
    ["already queued", { rotationQueued: true }],
    ["already due", { currentClientSecret: secret({ endAt: at(29) }) }],
    ["awaiting its first client secret", { currentClientSecret: null }],
    ["of no known expiry", { currentClientSecret: secret({ endAt: null }) }],
  ])("doesn't say so of one that's %s", (_, over) => {
    expect(effects(over).rotates).toBeNull();
  });

  describe("when its saved values stop it", () => {
    const stopped = { invalidReason: "The Lifetime is over the Entra tenant's limit." };
    const limit = { entraTenant: "Contoso", maxPasswordLifetimeDays: 180 };

    it("does once they no longer do, if it was due or asked for", () => {
      const due = { ...stopped, currentClientSecret: secret({ endAt: at(20) }) };
      expect(effects(due, undefined, limit).rotates).toEqual({ when: "now", endAt: at(20) });
      expect(
        effects(
          { ...stopped, rotationQueued: true, currentClientSecret: secret({ endAt: at(200) }) },
          undefined,
          limit,
        ).rotates,
      ).toEqual({ when: "now" });
    });

    it("repairs a Broken one once they no longer do, if that was asked for since it broke", () => {
      const repair = {
        ...stopped,
        state: "broken" as const,
        brokenAt: at(-2),
        lastAttemptAt: at(-1),
        rotationQueued: true,
      };
      // Not because of when its client secret, which is gone, expires.
      expect(effects(repair, undefined, limit).rotates).toEqual({ when: "now" });
      expect(effects({ ...repair, failingSince: at(-1) }, undefined, limit).rotates).toEqual({
        when: "hourly",
      });
      for (const over of [
        { rotationQueued: false },
        // The request is from before it broke, so nothing has been tried since.
        { lastAttemptAt: at(-3) },
        { lastAttemptAt: null },
      ]) {
        expect(effects({ ...repair, ...over }, undefined, limit).rotates).toBeNull();
      }
      // Its Lifetime stays over the limit.
      expect(effects(repair, ["gracePeriodDays"], limit).rotates).toBeNull();
    });

    it("doesn't while it keeps a Lifetime the Entra tenant refuses", () => {
      expect(
        effects(stopped, ["rotationThresholdDays", "headsUpOffsetDays"], limit).rotates,
      ).toBeNull();
    });
  });
});

describe("whether a superseded client secret is deleted sooner", () => {
  it("is, by a shorter Grace period", () => {
    expect(effects({ supersededClientSecrets: [superseded(10, 3)] }).cleanup).toEqual({
      count: 1,
      at: at(10),
      was: at(13),
    });
    // Two, the first of which has expired: it goes straight away.
    expect(
      effects({ supersededClientSecrets: [superseded(10, 3), superseded(-1, 3)] }).cleanup,
    ).toEqual({ count: 2, at: null, was: at(2) });
  });

  it("isn't by a longer one, or one that isn't ticked", () => {
    const b = { supersededClientSecrets: [superseded(10, 3)] };
    expect(effects(b, ["lifetimeDays"]).cleanup).toBeNull();
    expect(
      effects({ ...b, ...bindingValues({ gracePeriodDays: 3 }, { gracePeriodDays: by(7) }) })
        .cleanup,
    ).toBeNull();
  });

  it.each<[string, Partial<RotationBinding>]>([
    ["paused", { state: "paused", supersededClientSecrets: [superseded(10, 3)] }],
    ["Broken", { state: "broken", brokenAt: at(-1), supersededClientSecrets: [superseded(10, 3)] }],
    [
      "being cleaned up already",
      { supersededClientSecrets: [superseded(10, 3, { cleanupQueued: true })] },
    ],
    [
      "of no known expiry",
      { supersededClientSecrets: [superseded(10, 3, { endAt: null, cleanupAt: null })] },
    ],
  ])("doesn't say so of one that's %s", (_, over) => {
    expect(effects(over).cleanup).toBeNull();
  });
});

describe("how long its next client secret lasts", () => {
  it("says so only if the Lifetime changes, with when the current one expires if it's still to", () => {
    expect(effects({}).lifetime).toEqual({ days: 180, rotating: false, currentEndAt: at(41) });
    expect(effects({}, ["gracePeriodDays"]).lifetime).toBeNull();
    for (const over of [
      { currentClientSecret: null },
      { currentClientSecret: secret({ endAt: null }) },
      { currentClientSecret: secret({ endAt: at(-1) }) },
      { state: "broken" as const, brokenAt: at(-1) },
    ]) {
      expect(effects(over).lifetime).toEqual({ days: 180, rotating: false, currentEndAt: null });
    }
  });

  it("isn't the one a rotation in progress is creating", () => {
    expect(effects({ rotation: rotating }).lifetime).toMatchObject({ days: 180, rotating: true });
  });
});

describe("numbers that don't fit together", () => {
  const problems = (fields: ValueField[], b = values, policy: TenantPolicy = {}) =>
    problemsOf(b, new Set(fields), policy);

  it("says which value to tick or untick", () => {
    expect(problems(["rotationThresholdDays"])).toEqual({
      misfits: [
        "The Heads-up email, 40 days, must go out before the rotation, 45 days before expiry. Tick Heads-up email too, or untick Rotation.",
      ],
      refusals: [],
    });
    expect(problems(["rotationThresholdDays", "headsUpOffsetDays"]).misfits).toEqual([]);
  });

  it("never says to tick a value that doesn't differ", () => {
    // The Lifetime goes under a Heads-up that's the same for a new binding.
    const b = bindingValues(
      { lifetimeDays: 365, headsUpOffsetDays: 90, rotationThresholdDays: 20 },
      { lifetimeDays: by(60), headsUpOffsetDays: by(90), rotationThresholdDays: by(10) },
    );
    expect(problems(["lifetimeDays"], b).misfits).toEqual([
      "The Heads-up email, 90 days, must go out after the client secret is created, 60 days before expiry. Untick Lifetime.",
    ]);
  });

  it("says so of each pair that's out of order, and of saved numbers that are", () => {
    const b = bindingValues(
      { lifetimeDays: 365, rotationThresholdDays: 10, deletionWarningOffsetDays: 15 },
      { lifetimeDays: by(180) },
    );
    expect(problems(["lifetimeDays"], b).misfits).toEqual([
      "The Deletion warning email, 15 days, must go out after the rotation, 10 days before expiry. Tick Rotation.",
    ]);
  });

  it("says when the Entra tenant would refuse the default Lifetime", () => {
    const policy = { entraTenant: "Contoso", maxPasswordLifetimeDays: 90 };
    expect(problems(["lifetimeDays"], values, policy)).toEqual({
      misfits: [],
      refusals: [
        "The Entra tenant Contoso limits client secrets to 90 days, so it would refuse a Lifetime of 180 days. Untick Lifetime, or ask an Entra admin to relax the policy.",
      ],
    });
    // Kept, its own is saved, whatever the limit.
    expect(problems(["gracePeriodDays"], values, policy).refusals).toEqual([]);
  });
});
