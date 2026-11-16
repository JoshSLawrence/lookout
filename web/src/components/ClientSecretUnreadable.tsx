import type { ClientSecretUnreadable } from "../api/client";
import { Time } from "./ui";

/**
 * Says that Lookout can't decrypt a connection's stored client secret, so
 * the connection doesn't work, and what to do. Nothing while it can.
 */
export function ClientSecretUnreadableAlert({
  unreadable,
  label,
}: {
  unreadable: ClientSecretUnreadable | null;
  label: string;
}) {
  if (!unreadable) {
    return null;
  }
  return (
    <div
      role="alert"
      className="mt-3 rounded-md border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-800"
    >
      <p className="font-medium">
        Lookout can’t decrypt the client secret of {label}, so it doesn’t work (since{" "}
        <Time at={unreadable.since} />
        ).
      </p>
      <p className="mt-1">{unreadable.message}</p>
    </div>
  );
}
