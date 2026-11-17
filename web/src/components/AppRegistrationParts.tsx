import type { AppRegistration, ClientSecret } from "../api/client";
import {
  clientSecretBadge,
  connectionKind,
  describeCleanup,
  describeExpiry,
  expiryTone,
} from "../labels";
import { SelfRotationBadge, SelfRotationSummary } from "./SelfRotation";
import { Cell, Pill, Table, type PillTone } from "./ui";

/** When something expires, as a pill whose tone says how soon. */
export function ExpiryPill({ endAt }: { endAt: string | null | undefined }) {
  const tone = expiryTone(endAt);
  return (
    <Pill tone={tone} dot={tone !== "outline"}>
      {describeExpiry(endAt)}
    </Pill>
  );
}

/**
 * Pills for what's notable about an app registration: one classification,
 * then its statuses. No Team can claim a connection's app registration, so
 * it's a Lookout connection rather than managed or unmanaged.
 */
export function AppRegistrationBadges({ app }: { app: AppRegistration }) {
  return (
    <>
      {app.isEntraConnection || app.isMailConnection ? (
        <ShrinkingPill tone="info">Lookout connection</ShrinkingPill>
      ) : app.managed ? (
        <ShrinkingPill tone="success">Managed</ShrinkingPill>
      ) : (
        <ShrinkingPill>Unmanaged</ShrinkingPill>
      )}
      {app.selfRotation && <SelfRotationBadge selfRotation={app.selfRotation} />}
      {app.deletedInEntraAt && (
        <ShrinkingPill tone="danger" dot>
          Deleted in Entra
        </ShrinkingPill>
      )}
    </>
  );
}

/**
 * A Pill that, short of room, such as beside a name in the master list,
 * shortens its text with an ellipsis rather than pushing what's beside it
 * out. Its title has the whole text.
 */
function ShrinkingPill({
  tone,
  dot,
  children,
}: {
  tone?: PillTone;
  dot?: boolean;
  children: string;
}) {
  return (
    <Pill tone={tone} dot={dot} className="min-w-0">
      <span title={children} className="truncate">
        {children}
      </span>
    </Pill>
  );
}

/**
 * When a client secret expires, as an ExpiryPill. A superseded one is
 * expected to expire, and is cleaned up when it does, so it says when that
 * is instead, as a value rather than a warning.
 */
export function ClientSecretExpiry({
  secret,
  className,
}: {
  secret: ClientSecret;
  className?: string;
}) {
  return (
    <span className={className}>
      {secret.superseded ? (
        <Pill tone="outline">{describeCleanup(secret.endAt)}</Pill>
      ) : (
        <ExpiryPill endAt={secret.endAt} />
      )}
    </span>
  );
}

const clientSecretBadgeTone: Record<string, PillTone> = {
  Managed: "success",
  "Self-rotated": "success",
  "Lookout connection": "info",
  Superseded: "warning",
};

/**
 * An app registration's client secrets, and its certificates, which Lookout
 * never changes. A connection's says first how Lookout rotates it.
 */
export function Credentials({ app }: { app: AppRegistration }) {
  return (
    <div className="space-y-3 text-[13px]">
      {app.selfRotation && (
        <SelfRotationSummary selfRotation={app.selfRotation} connection={connectionKind(app)} />
      )}
      {app.clientSecrets.length === 0 ? (
        <p className="text-fg-3">No client secrets.</p>
      ) : (
        <Table head={["Client secret", "Hint", "Expires", "Managed"]}>
          {app.clientSecrets.map((s) => {
            const badge = clientSecretBadge(s, app);
            return (
              <tr key={s.id}>
                <Cell>{s.displayName ?? <span className="text-fg-3">Unnamed</span>}</Cell>
                <Cell>
                  <code>{s.hint ? `${s.hint}…` : "—"}</code>
                </Cell>
                <Cell>
                  <ClientSecretExpiry secret={s} />
                </Cell>
                <Cell>
                  <Pill tone={clientSecretBadgeTone[badge] ?? "neutral"}>{badge}</Pill>
                </Cell>
              </tr>
            );
          })}
        </Table>
      )}
      {app.certificates.length > 0 && (
        <Table head={["Certificate (read-only)", "Expires"]}>
          {app.certificates.map((c) => (
            <tr key={c.id}>
              <Cell>{c.displayName ?? <span className="text-fg-3">Unnamed</span>}</Cell>
              <Cell>
                <ExpiryPill endAt={c.endAt} />
              </Cell>
            </tr>
          ))}
        </Table>
      )}
    </div>
  );
}
