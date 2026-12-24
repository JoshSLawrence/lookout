import type { RotationBinding } from "../api/client";
import { lastRotationFailed } from "../bindings";
import { bindingStateLabel, bindingStateTone, nextRotation } from "../labels";
import { rotationPhase } from "../rotation";
import { Pill, Time } from "./ui";

/** What says how a binding's doing, wherever one is listed. */
type BindingState = Pick<
  RotationBinding,
  | "state"
  | "failingSince"
  | "consecutiveFailures"
  | "rotationQueued"
  | "rotation"
  | "schedule"
  | "invalidReason"
  | "currentClientSecret"
> &
  // Not where the API doesn't say, as of a Registered vault's bindings.
  Partial<Pick<RotationBinding, "lastError" | "warning">>;

/** A binding's state, and whether it's rotating, in Pills. */
export function BindingStatePills({
  binding: b,
}: {
  binding: Pick<BindingState, "state" | "rotation" | "rotationQueued">;
}) {
  return (
    <>
      <Pill tone={bindingStateTone[b.state]} dot className="shrink-0">
        {bindingStateLabel[b.state]}
      </Pill>
      {(b.rotation ?? b.rotationQueued) && (
        <Pill tone="info" dot className="shrink-0">
          {b.rotation ? "Rotating" : "Rotation queued"}
        </Pill>
      )}
    </>
  );
}

/**
 * The line of detail under a binding's state in a table: what its rotation is
 * at, why it needs attention, that its last rotation failed, or when it next
 * rotates, and whether a rotation has yet to prove that Lookout may write to its
 * vault. Nothing if its Pills say it all. It's a second line when a rotation is
 * in progress, or it needs attention, as well.
 */
export function BindingStateLine({ binding: b }: { binding: BindingState }) {
  const failed = lastRotationFailed(b);
  const idle = b.state === "active" && !b.rotation;
  // The Rotation queued Pill says it already, and a failure says more than
  // when it's next tried, but not than why it won't be.
  const line = !idle || whyNotScheduled(b) || !(b.rotationQueued || failed);
  const danger = !b.rotation && (b.state === "failing" || b.state === "broken");
  const unverified = b.warning && (
    <span title={b.warning} className="text-warning-soft-fg">
      Not yet verified
    </span>
  );
  if (!line && !failed && !unverified) return null;
  return (
    <span className="mt-1 block text-xs">
      {line && (
        <span className={`block ${danger ? "text-danger" : "text-fg-3"}`}>
          {b.rotation && (
            <span
              aria-hidden
              className="mr-1.5 inline-block size-1.5 animate-pulse rounded-full bg-info-soft-fg align-middle motion-reduce:animate-none"
            />
          )}
          <Line binding={b} />
          {idle && unverified && <> · {unverified}</>}
        </span>
      )}
      {failed && (
        <span
          title={b.lastError ?? undefined}
          className="line-clamp-2 [overflow-wrap:anywhere] text-warning-soft-fg"
        >
          Last rotation failed
          {b.consecutiveFailures > 1 && `, ${String(b.consecutiveFailures)} in a row`}
          {b.lastError && `: ${b.lastError}`}
        </span>
      )}
      {unverified && !(line && idle) && <span className="block">{unverified}</span>}
    </span>
  );
}

function Line({ binding: b }: { binding: BindingState }) {
  switch (rotationPhase(b)) {
    case "creating":
      return "Creating the new client secret";
    case "waiting":
      return (
        <>
          Writes to Key Vault at about <Time at={b.rotation?.writesAt ?? ""} timeOnly />
        </>
      );
    case "hurried":
    case "writing":
      return "Writing to Key Vault now";
    case null:
  }
  switch (b.state) {
    case "failing":
      return (
        <>
          {b.consecutiveFailures} in a row
          {b.failingSince && (
            <>
              {" "}
              since <Time at={b.failingSince} dateOnly />
            </>
          )}
        </>
      );
    case "broken":
      return "Current client secret gone from Entra";
    case "paused":
      return "App registration deleted in Entra";
    case "active":
  }
  const { at, label } = nextRotation(b);
  return at ? (
    <>
      Next <Time at={at} dateOnly />
    </>
  ) : (
    (whyNotScheduled(b) ?? label)
  );
}

/** Why an active binding won't rotate as it is, if it won't. */
function whyNotScheduled(b: BindingState): string | undefined {
  // Not even if it's asked to, while its values don't fit together.
  const { label } = nextRotation(b.invalidReason === null ? b : { ...b, rotationQueued: false });
  return label === "Queued" || label === "Due now" ? undefined : label;
}
