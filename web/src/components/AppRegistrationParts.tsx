import type { AppRegistration, ClientSecret } from "../api/client";
import {
  clientSecretBadge,
  connectionKind,
  describeCleanup,
  describeExpiry,
  expiryTone,
  selfRotationStatusLabel,
  selfRotationTone,
} from "../labels";
import { SelfRotationBadge, SelfRotationSummary } from "./SelfRotation";
import { Cell, Pill, Table, Tooltip, cx, type PillTone } from "./ui";
import { controlMotion } from "./ui/styles";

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
        <Pill tone="info">Lookout connection</Pill>
      ) : app.managed ? (
        <Pill tone="success">Managed</Pill>
      ) : (
        <Pill>Unmanaged</Pill>
      )}
      {app.selfRotation && <SelfRotationBadge selfRotation={app.selfRotation} />}
      {app.deletedInEntraAt && (
        <Pill tone="danger" dot>
          Deleted in Entra
        </Pill>
      )}
    </>
  );
}

interface StatusPill {
  label: string;
  tone: PillTone;
  dot: boolean;
  /** Lower comes first. */
  rank: number;
}

/**
 * The app registration's pills, most severe first: Deleted in Entra,
 * Self-rotation failing, any other danger or warning, Unmanaged, Lookout
 * connection or Self-rotation on, the other self-rotation statuses, then
 * Managed.
 */
function statusPills(app: AppRegistration): StatusPill[] {
  const pills: StatusPill[] = [];
  if (app.isEntraConnection || app.isMailConnection) {
    pills.push({ label: "Lookout connection", tone: "info", dot: false, rank: 4 });
  } else if (app.managed) {
    pills.push({ label: "Managed", tone: "success", dot: false, rank: 6 });
  } else {
    pills.push({ label: "Unmanaged", tone: "neutral", dot: false, rank: 3 });
  }
  const sr = app.selfRotation;
  if (sr) {
    const tone = selfRotationTone[sr.status];
    const rank =
      sr.status === "rotation_failing"
        ? 1
        : tone === "danger" || tone === "warning"
          ? 2
          : sr.status === "scheduled"
            ? 4
            : 5;
    pills.push({
      label: `Self-rotation: ${selfRotationStatusLabel[sr.status]}`,
      tone,
      dot: true,
      rank,
    });
  }
  if (app.deletedInEntraAt) {
    pills.push({ label: "Deleted in Entra", tone: "danger", dot: true, rank: 0 });
  }
  // A stable sort: a tie keeps the order above.
  return pills.sort((a, b) => a.rank - b.rank);
}

/**
 * The one pill a master list row has room for, the most severe, and "+N"
 * for the rest, which a tooltip lists and its accessible name says. Short
 * of room, the pill's text shortens before the name beside it does.
 */
export function RowPills({ app }: { app: AppRegistration }) {
  const [first, ...rest] = statusPills(app);
  if (!first) return null;
  const others = rest.map((p) => p.label).join(", ");
  return (
    <>
      <Pill tone={first.tone} dot={first.dot} className="min-w-16 shrink-[100]">
        <span title={first.label} className="truncate">
          {first.label}
        </span>
      </Pill>
      {rest.length > 0 && (
        <Tooltip content={others}>
          <button
            type="button"
            aria-label={`${String(rest.length)} more: ${others}`}
            className={cx(
              "h-[22px] shrink-0 cursor-default rounded-pill bg-neutral-soft px-1.5 text-[11.5px] font-medium text-neutral-soft-fg focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring",
              controlMotion,
            )}
          >
            +{rest.length}
          </button>
        </Tooltip>
      )}
    </>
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
