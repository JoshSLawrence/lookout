import type { ClientSecretUnreadable } from "../api/client";
import { Callout, Time } from "./ui";

/**
 * Says that Lookout can't decrypt a connection's stored client secret, so
 * the connection doesn't work, and what to do. Nothing while it can.
 */
export function ClientSecretUnreadableAlert({
  unreadable,
  label,
  className = "mt-3",
}: {
  unreadable: ClientSecretUnreadable | null;
  label: string;
  className?: string;
}) {
  if (!unreadable) {
    return null;
  }
  return (
    <Callout tone="danger" className={className}>
      <p className="font-medium">
        Lookout can’t decrypt the client secret of {label}, so it doesn’t work (since{" "}
        <Time at={unreadable.since} />
        ).
      </p>
      <p className="mt-1">{unreadable.message}</p>
    </Callout>
  );
}
