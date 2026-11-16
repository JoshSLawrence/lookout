import type { AppRegistration, ClientSecret } from "../api/client";
import {
  clientSecretBadge,
  describeCleanup,
  describeExpiry,
  expiresWithin,
  isConnection,
} from "../labels";
import { SelfRotationBadge } from "./SelfRotation";
import { Badge, Cell, Table } from "./ui";

/**
 * Badges for what's notable about an app registration. No Team can claim a
 * connection's app registration, so it's a Lookout connection rather than
 * managed or unmanaged.
 */
export function AppRegistrationBadges({ app }: { app: AppRegistration }) {
  return (
    <>
      <Badge>
        {isConnection(app) ? "Lookout connection" : app.managed ? "Managed" : "Unmanaged"}
      </Badge>
      {app.selfRotation && <SelfRotationBadge selfRotation={app.selfRotation} />}
      {app.deletedInEntraAt && (
        <span className="rounded-full bg-red-100 px-2 py-0.5 text-xs font-medium text-red-800">
          Deleted in Entra
        </span>
      )}
    </>
  );
}

/**
 * When a client secret expires, in red if it's soon. A superseded one is
 * expected to expire, and is cleaned up when it does, so it says when that
 * is instead.
 */
export function ClientSecretExpiry({
  secret,
  className = "",
}: {
  secret: ClientSecret;
  className?: string;
}) {
  if (secret.superseded) {
    return <span className={`text-stone-600 ${className}`}>{describeCleanup(secret.endAt)}</span>;
  }
  const soon = expiresWithin(secret.endAt, 30);
  return (
    <span className={`${soon ? "text-red-700" : "text-stone-600"} ${className}`}>
      {describeExpiry(secret.endAt)}
    </span>
  );
}

/** An app registration's client secrets, and its certificates, which Lookout never changes. */
export function Credentials({ app }: { app: AppRegistration }) {
  return (
    <div className="space-y-3 text-sm">
      {app.clientSecrets.length === 0 ? (
        <p className="text-stone-500">No client secrets.</p>
      ) : (
        <Table head={["Client secret", "Hint", "Expires", "Managed"]}>
          {app.clientSecrets.map((s) => (
            <tr key={s.id}>
              <Cell>{s.displayName ?? <span className="text-stone-500">Unnamed</span>}</Cell>
              <Cell>
                <code>{s.hint ? `${s.hint}…` : "—"}</code>
              </Cell>
              <Cell>
                <ClientSecretExpiry secret={s} />
              </Cell>
              <Cell>
                <Badge>{clientSecretBadge(s, app)}</Badge>
              </Cell>
            </tr>
          ))}
        </Table>
      )}
      {app.certificates.length > 0 && (
        <Table head={["Certificate (read-only)", "Expires"]}>
          {app.certificates.map((c) => (
            <tr key={c.id}>
              <Cell>{c.displayName ?? <span className="text-stone-500">Unnamed</span>}</Cell>
              <Cell>{describeExpiry(c.endAt)}</Cell>
            </tr>
          ))}
        </Table>
      )}
    </div>
  );
}
