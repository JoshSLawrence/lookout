import type { RotationBinding } from "../api/client";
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
  | "effective"
  | "currentClientSecret"
>;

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
 * The one line of detail under a binding's state in a table: what its
 * rotation is at, why it needs attention, or when it next rotates. Nothing if
 * its Pills say it all.
 */
export function BindingStateLine({ binding: b }: { binding: BindingState }) {
  // The Rotation queued Pill says it already.
  if (b.state === "active" && b.rotationQueued && !b.rotation) return null;
  const tone = !b.rotation && (b.state === "failing" || b.state === "broken");
  return (
    <span className={`mt-1 block text-xs ${tone ? "text-danger" : "text-fg-3"}`}>
      {b.rotation && (
        <span
          aria-hidden
          className="mr-1.5 inline-block size-1.5 animate-pulse rounded-full bg-info-soft-fg align-middle motion-reduce:animate-none"
        />
      )}
      <Line binding={b} />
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
              since <Time at={b.failingSince} />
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
      Next <Time at={at} />
    </>
  ) : (
    label
  );
}
