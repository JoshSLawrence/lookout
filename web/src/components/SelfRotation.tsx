import { useMutation } from "@tanstack/react-query";
import type { ReactNode } from "react";

import type { SelfRotation } from "../api/client";
import { describeExpiry, selfRotationStatusLabel, selfRotationTone } from "../labels";
import { Badge, Button, Callout, ErrorAlert, Pill, Time } from "./ui";

function Item({ term, children }: { term: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-fg-3">{term}</dt>
      <dd className="min-w-0 text-fg [overflow-wrap:anywhere]">{children}</dd>
    </>
  );
}

/** A one-line summary of how Lookout rotates a connection's client secret. */
export function SelfRotationBadge({ selfRotation }: { selfRotation: SelfRotation }) {
  return (
    <Pill tone={selfRotationTone[selfRotation.status]} dot>
      Self-rotation: {selfRotationStatusLabel[selfRotation.status]}
    </Pill>
  );
}

/**
 * A connection's self-rotation in one line, for the master list's expanded
 * row; the row's pills say whether it's on. It says which
 * connection it is, when the stored client secret expires, when Lookout
 * last rotated it, and whether something needs fixing.
 */
export function SelfRotationSummary({
  selfRotation: sr,
  connection,
}: {
  selfRotation: SelfRotation;
  /** Which connection it is, such as "Entra connection". */
  connection: string;
}) {
  const parts = [
    connection,
    sr.expiresAt ? `client secret ${describeExpiry(sr.expiresAt).toLowerCase()}` : null,
  ].filter(Boolean);
  return (
    <p className="mt-1 text-xs text-fg-2">
      {parts.join(" · ")}
      {sr.lastRotatedAt && (
        <>
          {" · last rotated "}
          <Time at={sr.lastRotatedAt} />
        </>
      )}
      {(sr.lastError ?? sr.problem) && (
        <span className="text-danger">
          {" "}
          · {sr.lastError ? "last rotation failed" : "needs attention"}
        </span>
      )}
    </p>
  );
}

/**
 * How Lookout rotates a connection's own client secret: whether it's on, when
 * the stored client secret expires, when Lookout last rotated it, and what's
 * wrong, if anything. With onToggle, an Organization admin can turn it on or
 * off.
 */
export function SelfRotationStatus({
  selfRotation: sr,
  label,
  onToggle,
}: {
  selfRotation: SelfRotation;
  /** What the toggle names, such as "the Entra connection of Contoso". */
  label: string;
  onToggle?: (enabled: boolean) => Promise<unknown>;
}) {
  return (
    <div role="group" aria-label={`Self-rotation of ${label}`} className="mt-3">
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-subheading">Self-rotation</h3>
        {/* The heading already says what it's the status of. */}
        <Badge>{selfRotationStatusLabel[sr.status]}</Badge>
      </div>
      <dl className="mt-2 grid gap-x-5 gap-y-1.5 text-[13.5px] sm:grid-cols-[max-content_minmax(0,1fr)]">
        <Item term="Client secret expires">
          {sr.expiresAt ? (
            <>
              <Time at={sr.expiresAt} /> ({describeExpiry(sr.expiresAt).toLowerCase()}
              {sr.expiryStatus === "ambiguous" && ", the soonest of several that may be it"})
            </>
          ) : sr.expiryStatus === "unchecked" ? (
            "Not checked yet"
          ) : (
            "Expiry unknown"
          )}
        </Item>
        <Item term="Last rotated by Lookout">
          {sr.lastRotatedAt ? <Time at={sr.lastRotatedAt} /> : "Never"}
        </Item>
        {sr.supersededClientSecrets.length > 0 && (
          <Item term="Superseded">
            {sr.supersededClientSecrets.map((s) => (
              <span key={s.keyId} className="block">
                <code>{s.keyId}</code>
                {s.expiresAt && <> — removed once it expires, {describeExpiry(s.expiresAt)}</>}
              </span>
            ))}
          </Item>
        )}
      </dl>
      {sr.problem && (
        <Callout tone="warning" className="mt-2">
          <p>{sr.problem}</p>
        </Callout>
      )}
      {sr.lastError && (
        <Callout tone="danger" className="mt-2">
          <p>
            The last self-rotation failed
            {sr.consecutiveFailures > 1 && ` (${String(sr.consecutiveFailures)} in a row)`}:{" "}
            {sr.lastError}
          </p>
        </Callout>
      )}
      {onToggle && <SelfRotationToggle enabled={sr.enabled} label={label} onToggle={onToggle} />}
    </div>
  );
}

/** Turns a connection's self-rotation on or off, for an Organization admin. */
function SelfRotationToggle({
  enabled,
  label,
  onToggle,
}: {
  enabled: boolean;
  label: string;
  onToggle: (enabled: boolean) => Promise<unknown>;
}) {
  const toggle = useMutation({ mutationFn: onToggle });
  return (
    <div className="mt-2">
      <Button
        disabled={toggle.isPending}
        onClick={() => {
          toggle.mutate(!enabled);
        }}
        aria-label={`${enabled ? "Turn off" : "Turn on"} self-rotation of ${label}`}
      >
        {enabled ? "Turn off self-rotation" : "Turn on self-rotation"}
      </Button>
      {!enabled && (
        <p className="mt-1.5 text-xs text-fg-3">
          While it’s off, Lookout emails Organization admins Expiry warnings before the client
          secret expires instead.
        </p>
      )}
      <ErrorAlert error={toggle.error} />
    </div>
  );
}
