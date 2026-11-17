import { useMutation } from "@tanstack/react-query";
import type { ReactNode } from "react";

import type { SelfRotation } from "../api/client";
import { describeExpiry, selfRotationStatusLabel } from "../labels";
import { Badge, Button, ErrorAlert, Pill, Time, type PillTone } from "./ui";

function Item({ term, children }: { term: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-stone-500">{term}</dt>
      <dd className="text-stone-900">{children}</dd>
    </>
  );
}

/** How each self-rotation status's pill is toned. */
const selfRotationTone: Record<SelfRotation["status"], PillTone> = {
  scheduled: "success",
  pending: "neutral",
  disabled: "neutral",
  blocked: "warning",
  expiry_unknown: "warning",
  rotation_failing: "danger",
};

/** A one-line summary of how Lookout rotates a connection's client secret. */
export function SelfRotationBadge({ selfRotation }: { selfRotation: SelfRotation }) {
  const label = `Self-rotation: ${selfRotationStatusLabel[selfRotation.status]}`;
  // It shortens, rather than push the name out, short of room.
  return (
    <Pill tone={selfRotationTone[selfRotation.status]} dot className="min-w-0">
      <span title={label} className="truncate">
        {label}
      </span>
    </Pill>
  );
}

/**
 * A connection's self-rotation in one line, for the master list's expanded
 * row; the row's SelfRotationBadge says whether it's on. It says which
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
    <p className="mt-1 text-xs text-stone-600">
      {parts.join(" · ")}
      {sr.lastRotatedAt && (
        <>
          {" · last rotated "}
          <Time at={sr.lastRotatedAt} />
        </>
      )}
      {(sr.lastError ?? sr.problem) && (
        <span className="text-red-700">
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
        <h4 className="font-medium text-stone-900">Self-rotation</h4>
        {/* The heading already says what it's the status of. */}
        <Badge>{selfRotationStatusLabel[sr.status]}</Badge>
      </div>
      <dl className="mt-1 grid gap-x-6 gap-y-1 sm:grid-cols-[max-content_1fr]">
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
        <p className="mt-2 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-amber-900">
          {sr.problem}
        </p>
      )}
      {sr.lastError && (
        <p
          role="alert"
          className="mt-2 rounded-md border border-red-200 bg-red-50 px-3 py-2 text-red-800"
        >
          The last self-rotation failed
          {sr.consecutiveFailures > 1 && ` (${String(sr.consecutiveFailures)} in a row)`}:{" "}
          {sr.lastError}
        </p>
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
        {enabled ? "Turn self-rotation off" : "Turn self-rotation on"}
      </Button>
      {!enabled && (
        <p className="mt-1 text-xs text-stone-500">
          While it’s off, Lookout emails Organization admins Expiry warnings before the client
          secret expires instead.
        </p>
      )}
      <ErrorAlert error={toggle.error} />
    </div>
  );
}
