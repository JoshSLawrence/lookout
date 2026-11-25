import type { RotationBinding } from "./api/client";

/** How often a page reloads a rotation it shows that's running, or queued. */
export const ROTATION_REFRESH_MS = 3_000;
/**
 * How often, if a rotation is queued on a binding that's failing: Lookout may
 * leave it for an hour between tries.
 */
export const FAILING_REFRESH_MS = 30_000;

/**
 * How often to reload a page that shows bindings, or false not to: only while
 * one is rotating, or has a rotation queued that can run.
 */
export function rotationRefetchMs(bindings: RotationBinding[]): number | false {
  const waiting = bindings.filter((b) => b.rotation || (b.rotationQueued && b.state !== "paused"));
  if (waiting.length === 0) return false;
  return waiting.some((b) => b.rotation || b.state !== "failing")
    ? ROTATION_REFRESH_MS
    : FAILING_REFRESH_MS;
}

/** A propagation wait, in words: 10 minutes, 1 minute, 90 seconds. */
export function waitLabel(seconds: number): string {
  const [n, unit] = seconds % 60 === 0 ? [seconds / 60, "minute"] : [seconds, "second"];
  return `${String(n)} ${unit}${n === 1 ? "" : "s"}`;
}

/** A propagation wait, as an adjective: 10-minute, 90-second. */
export function waitAdjective(seconds: number): string {
  return seconds % 60 === 0 ? `${String(seconds / 60)}-minute` : `${String(seconds)}-second`;
}

/**
 * Why a rotation that created its client secret at from doesn't wait, for a
 * binding in its state: the application is failing, or would be by the end of
 * the wait. Null if it isn't so. Lookout decides; this only says so.
 */
export function whyNotWait(
  b: RotationBinding,
  waitSeconds: number,
  from = Date.now(),
): "broken" | "expired" | "expiring" | null {
  if (b.state === "broken") return "broken";
  const endAt = b.currentClientSecret?.endAt;
  if (!endAt) return null;
  const left = new Date(endAt).getTime() - from;
  if (left <= 0) return "expired";
  // Lookout wants a minute to spare.
  return left < (waitSeconds + 60) * 1000 ? "expiring" : null;
}

/** What a binding's rotation is at, if one is in progress. */
export type RotationPhase = "creating" | "waiting" | "hurried" | "writing";

export function rotationPhase(b: Pick<RotationBinding, "rotation">): RotationPhase | null {
  const r = b.rotation;
  if (!r) return null;
  if (r.createdAt === null) return "creating";
  if (r.writeNow) return "hurried";
  return r.writesAt === null ? "writing" : "waiting";
}

const timeOfDay = new Intl.DateTimeFormat(undefined, { timeStyle: "short" });

/** The time of day at, as Time's timeOnly shows it, where only text will do. */
export function formatTimeOfDay(at: string): string {
  return timeOfDay.format(new Date(at));
}
