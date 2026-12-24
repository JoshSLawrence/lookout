import { Link } from "@tanstack/react-router";
import { Popover } from "radix-ui";
import { Fragment, type ReactNode } from "react";

import type { AppRegistration, ClientSecret, Management } from "../api/client";
import { hasBindingsHint, needAttention } from "../bindings";
import {
  clientSecretBadge,
  connectionKind,
  describeCleanup,
  describeExpiry,
  describeManagement,
  expiryTone,
  inGracePeriod,
  isConnection,
  managementLabel,
  plural,
  selfRotationShortLabel,
  selfRotationStatusLabel,
  selfRotationTone,
} from "../labels";
import { SelfRotationBadge, SelfRotationSummary } from "./SelfRotation";
import { Cell, Pill, Table, Time, cx, dataLinkStyles, moreStyles, type PillTone } from "./ui";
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
 * Each management status's Pill tone: Managed in green, Partially managed
 * in a green outline, quieter and still on the managed side (D3), Exempt in
 * a plain outline, a decision rather than a status, and Unmanaged in grey.
 */
const managementTone: Record<Management, PillTone> = {
  managed: "success",
  partially_managed: "success-outline",
  exempt: "outline",
  unmanaged: "neutral",
};

/**
 * An app registration's management status, as its page's header shows it:
 * "Partially managed · 2 unmanaged", which a screen reader hears in full.
 */
export function ManagementPill({
  app,
}: {
  app: Pick<AppRegistration, "management" | "unmanagedClientSecrets">;
}) {
  const label = managementLabel[app.management];
  return (
    <Pill tone={managementTone[app.management]} className="shrink-0">
      {app.management === "partially_managed" ? (
        <>
          <span aria-hidden>
            {label} · {app.unmanagedClientSecrets.toLocaleString()} unmanaged
          </span>
          <span className="sr-only">{describeManagement(app)}</span>
        </>
      ) : (
        label
      )}
    </Pill>
  );
}

/**
 * Pills for what's notable about an app registration: its classifications,
 * then its statuses. No Team can claim a connection's, so a Lookout
 * connection is managed by its self-rotation instead.
 */
export function AppRegistrationBadges({ app }: { app: AppRegistration }) {
  return (
    <>
      {isConnection(app) && <Pill tone="info">Lookout connection</Pill>}
      <ManagementPill app={app} />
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
  /** What a master list row shows, where room is short. */
  short: string;
  tone: PillTone;
  dot: boolean;
  /** Lower comes first. */
  rank: number;
}

/**
 * The app registration's pills, most severe first: Deleted in Entra,
 * Self-rotation failing, any other danger or warning, Unmanaged or
 * Partially managed, Lookout connection or Self-rotation on, the other
 * self-rotation statuses, then Managed, or, for a connection, whose
 * self-rotation says why, Unmanaged.
 */
function statusPills(app: AppRegistration): StatusPill[] {
  const pills: StatusPill[] = [];
  const plain = (label: string) => ({ label, short: label });
  const connection = isConnection(app);
  if (connection) {
    pills.push({
      label: "Lookout connection",
      short: "Connection",
      tone: "info",
      dot: false,
      rank: 4,
    });
  }
  // A row's Pill is the two words, which never shorten, and its
  // accessible name says how many are unmanaged.
  pills.push({
    label: describeManagement(app),
    short: managementLabel[app.management],
    tone: managementTone[app.management],
    dot: false,
    // Exempt is a Team's decision, as quiet as Managed.
    rank: app.management === "managed" || app.management === "exempt" || connection ? 6 : 3,
  });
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
      short: selfRotationShortLabel[sr.status],
      tone,
      dot: true,
      rank,
    });
  }
  if (app.deletedInEntraAt) {
    pills.push({ ...plain("Deleted in Entra"), tone: "danger", dot: true, rank: 0 });
  }
  // A stable sort: a tie keeps the order above.
  return pills.sort((a, b) => a.rank - b.rank);
}

/**
 * A pill's text in a master list row: the short form, such as "Can’t
 * rotate", with the full label, such as "Self-rotation: Can’t rotate", on
 * hover and as what a screen reader reads.
 */
function RowPillText({ pill }: { pill: StatusPill }) {
  if (pill.short === pill.label) return <>{pill.label}</>;
  return (
    <>
      <span aria-hidden title={pill.label}>
        {pill.short}
      </span>
      <span className="sr-only">{pill.label}</span>
    </>
  );
}

/**
 * The one pill a master list row has room for, the most severe, in its
 * short form and never shortened further, and "+N" for the rest. +N's
 * accessible name lists them, and clicking or tapping it shows them.
 */
export function RowPills({ app }: { app: AppRegistration }) {
  const [first, ...rest] = statusPills(app);
  if (!first) return null;
  const others = rest.map((p) => p.label).join(", ");
  return (
    <>
      <Pill tone={first.tone} dot={first.dot} className="shrink-0">
        <RowPillText pill={first} />
      </Pill>
      {rest.length > 0 && (
        <PopoverButton
          label={`${String(rest.length)} more: ${others}`}
          popoverLabel={`More about ${app.displayName}`}
          className={cx(
            "h-[22px] shrink-0 rounded-pill bg-neutral-soft px-1.5 text-[11.5px] font-medium text-neutral-soft-fg hover:bg-surface-3",
            moreStyles,
          )}
          content={rest.map((p) => (
            <Pill key={p.label} tone={p.tone} dot={p.dot}>
              {p.label}
            </Pill>
          ))}
        >
          +{rest.length}
        </PopoverButton>
      )}
    </>
  );
}

/**
 * How many Rotation bindings an app registration has, as a line under its
 * name in a list: "6 Rotation bindings · 1 rotating", linking to them, or
 * "No Rotation bindings" if a Team claims it; for one that's Partially
 * managed, "2 unmanaged", as its page's header says it, linking to its
 * Client secrets and named "2 unmanaged client secrets of Payroll API";
 * and for one with exempt client secrets, "1 exempt", plain text, which a
 * screen reader hears as "1 exempt client secret". The short forms keep the
 * line short. Nothing for one that's unclaimed and has none.
 *
 * As `items`, for a flex line that has Pills and the Entra tenant before
 * it, its own box goes (`display: contents`), so each part is an item of
 * that line, and they pack onto it as words would. The spaces between them
 * are still there for a screen reader, and a flex line doesn't draw them.
 */
export function BindingsHint({
  orgSlug,
  app,
  items = false,
}: {
  orgSlug: string;
  app: AppRegistration;
  items?: boolean;
}) {
  const { total, needingAttention, rotating } = app.rotationBindings;
  if (!hasBindingsHint(app)) return null;
  const count = plural(total, "Rotation binding");
  // The one link to them in the row, whose name says it all out of context.
  const attention = needingAttention > 0 ? `, ${needAttention(needingAttention)}` : "";
  const parts: { key: string; node: ReactNode; nowrap?: boolean }[] = [
    {
      key: "bindings",
      node:
        total === 0 ? (
          "No Rotation bindings"
        ) : (
          <Link
            to="/o/$orgSlug/app-registrations/$appRegistrationId"
            params={{ orgSlug, appRegistrationId: app.id }}
            aria-label={`${count} of ${app.displayName}${attention}`}
            className={dataLinkStyles}
          >
            {count}
          </Link>
        ),
    },
  ];
  if (total > 0 && rotating > 0) {
    parts.push({ key: "rotating", node: `${String(rotating)} rotating`, nowrap: true });
  }
  if (app.management === "partially_managed") {
    parts.push({
      key: "unmanaged",
      nowrap: true,
      node: (
        <Link
          to="/o/$orgSlug/app-registrations/$appRegistrationId"
          params={{ orgSlug, appRegistrationId: app.id }}
          search={{ tab: "client-secrets" }}
          aria-label={`${plural(app.unmanagedClientSecrets, "unmanaged client secret")} of ${app.displayName}`}
          className={dataLinkStyles}
        >
          {app.unmanagedClientSecrets.toLocaleString()} unmanaged
        </Link>
      ),
    });
  }
  if (app.teamId && app.exemptClientSecrets > 0) {
    const n = app.exemptClientSecrets;
    parts.push({
      key: "exempt",
      nowrap: true,
      node: (
        <>
          {n.toLocaleString()} exempt
          <span className="sr-only"> client secret{n === 1 ? "" : "s"}</span>
        </>
      ),
    });
  }
  // Each part may wrap, on the narrowest phones; the "·" after it stays with it.
  const sep = "\u00a0·";
  return (
    <span
      className={cx(
        "text-xs text-fg-3",
        items ? "contents *:whitespace-nowrap" : "min-w-0 whitespace-normal",
      )}
    >
      {parts.map((p, i) => (
        <Fragment key={p.key}>
          {i > 0 && " "}
          <span className={p.nowrap ? "whitespace-nowrap" : undefined}>
            {p.node}
            {i < parts.length - 1 && sep}
          </span>
        </Fragment>
      ))}
    </span>
  );
}

/**
 * How many of an app registration's Rotation bindings need attention, as the
 * Pill of its page's header. Nothing if none does. BindingsHint links to them.
 */
export function BindingsAttention({ app }: { app: AppRegistration }) {
  const { needingAttention } = app.rotationBindings;
  if (needingAttention === 0) return null;
  return (
    <Pill tone="danger" dot className="shrink-0">
      {needAttention(needingAttention)}
    </Pill>
  );
}

/**
 * A short answer that, clicked, tapped or pressed, shows more in a popover,
 * such as "+2" for the pills a row has no room for. Its accessible name
 * says what the popover does.
 */
export function PopoverButton({
  label,
  popoverLabel,
  className,
  content,
  children,
}: {
  /** The button's accessible name, the full answer. */
  label: string;
  /** The popover's accessible name. */
  popoverLabel: string;
  className?: string;
  content: ReactNode;
  children: ReactNode;
}) {
  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <button
          type="button"
          aria-label={label}
          className={cx(
            "cursor-pointer focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring",
            controlMotion,
            className,
          )}
        >
          {children}
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          side="bottom"
          align="start"
          sideOffset={6}
          collisionPadding={8}
          aria-label={popoverLabel}
          className="z-50 flex max-w-72 flex-col items-start gap-1.5 rounded-md border border-border bg-surface p-2.5 text-[13px] whitespace-normal text-fg shadow-md data-[state=open]:animate-fade-in"
        >
          {content}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

/**
 * When a client secret expires, as an ExpiryPill. A superseded one is
 * expected to expire, and is cleaned up then or once its grace period has
 * passed, so it says when that is instead, as a value rather than a warning.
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
        <Pill tone="outline">{describeCleanup(secret.cleanupAt)}</Pill>
      ) : secret.exemption && !secret.exemption.expiryWarnings ? (
        // A value, not a warning: Lookout says nothing of it.
        <Pill tone="outline">{describeExpiry(secret.endAt)}</Pill>
      ) : (
        <ExpiryPill endAt={secret.endAt} />
      )}
    </span>
  );
}

/**
 * The moment a client secret expires, under its pill. Of one waiting for its
 * grace period to pass, whose pill counts to its cleanup, it says it expired.
 */
export function ExpiryMoment({
  secret: s,
}: {
  secret: { endAt: string | null; cleanupAt: string | null };
}) {
  if (!s.endAt) return null;
  return (
    <div className="mt-0.5 text-xs whitespace-nowrap text-fg-3">
      {inGracePeriod(s) && "Expired "}
      <Time at={s.endAt} />
    </div>
  );
}

/** The Orphaned pill's full label, its tooltip and accessible name. */
export const orphanedLabel =
  "Orphaned client secret: Lookout created it but no longer has its value, so nothing holds it. Delete it in Entra.";

/**
 * Marks a client secret Lookout found orphaned and left in Entra: a short
 * word that never shrinks, with the full label on hover and as what a
 * screen reader reads.
 */
export function OrphanedPill({ secret }: { secret: ClientSecret }) {
  if (!secret.orphaned) return null;
  return (
    <Pill tone="warning" dot className="shrink-0">
      <span aria-hidden title={orphanedLabel}>
        Orphaned
      </span>
      <span className="sr-only">{orphanedLabel}</span>
    </Pill>
  );
}

const clientSecretBadgeTone: Record<string, PillTone> = {
  Managed: "success",
  Exempt: "outline",
  "Self-rotated": "success",
  "Lookout connection": "info",
  Superseded: "warning",
};

/** Whether Lookout manages a client secret, and how, as a pill. */
export function ClientSecretBadge({ secret, app }: { secret: ClientSecret; app: AppRegistration }) {
  const badge = clientSecretBadge(secret, app);
  return (
    <Pill tone={clientSecretBadgeTone[badge] ?? "neutral"} className="shrink-0">
      {badge}
    </Pill>
  );
}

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
          {app.clientSecrets.map((s) => (
            <tr key={s.id}>
              <Cell>{s.displayName ?? <span className="text-fg-3">Unnamed</span>}</Cell>
              <Cell>
                <code>{s.hint ? `${s.hint}…` : "—"}</code>
              </Cell>
              <Cell>
                <ClientSecretExpiry secret={s} />
              </Cell>
              <Cell>
                <span className="inline-flex items-center gap-1.5">
                  <ClientSecretBadge secret={s} app={app} />
                  <OrphanedPill secret={s} />
                </span>
              </Cell>
            </tr>
          ))}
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
