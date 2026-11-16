import type { AppRegistration } from "../api/client";
import { describeExpiry, expiresWithin } from "../labels";
import { SelfRotationBadge } from "./SelfRotation";
import { Badge, Cell, Table } from "./ui";

/** Badges for what's notable about an app registration. */
export function AppRegistrationBadges({ app }: { app: AppRegistration }) {
  return (
    <>
      {app.isEntraConnection && <Badge>Entra connection</Badge>}
      {app.isMailConnection && <Badge>Mail connection</Badge>}
      {app.selfRotation && <SelfRotationBadge selfRotation={app.selfRotation} />}
      {app.deletedInEntraAt && (
        <span className="rounded-full bg-red-100 px-2 py-0.5 text-xs font-medium text-red-800">
          Deleted in Entra
        </span>
      )}
      <Badge>{app.managed ? "Managed" : "Unmanaged"}</Badge>
    </>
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
              <Cell className={expiresWithin(s.endAt, 30) ? "text-red-700" : ""}>
                {describeExpiry(s.endAt)}
              </Cell>
              <Cell>
                <Badge>{s.managed ? "Managed" : "Unmanaged"}</Badge>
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
