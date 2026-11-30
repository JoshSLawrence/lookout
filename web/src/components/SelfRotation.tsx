import { useMutation } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";

import type { SelfRotation } from "../api/client";
import { describeExpiry, selfRotationStatusLabel, selfRotationTone } from "../labels";
import { Badge, Button, Callout, Dialog, DialogClose, ErrorAlert, Pill, Time } from "./ui";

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
  rotatesItself = false,
  onToggle,
}: {
  selfRotation: SelfRotation;
  /** What the toggle names, such as "the Entra connection of Contoso". */
  label: string;
  /**
   * Whether it's an Entra connection, which rotates its own client secret,
   * rather than one rotated through its Entra tenant's Entra connection.
   */
  rotatesItself?: boolean;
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
      {onToggle && (
        <SelfRotationToggle
          enabled={sr.enabled}
          problem={sr.problem}
          label={label}
          rotatesItself={rotatesItself}
          onToggle={onToggle}
        />
      )}
    </div>
  );
}

/**
 * Turns a connection's self-rotation on or off, for an Organization admin.
 * It's an action, not a setting, so it asks first, in a dialog that says
 * what Lookout will then do; nothing is sent until the verb is pressed.
 */
function SelfRotationToggle({
  enabled,
  problem,
  label,
  rotatesItself,
  onToggle,
}: {
  enabled: boolean;
  /** What stops Lookout rotating it, if anything. */
  problem: string | null;
  label: string;
  rotatesItself: boolean;
  onToggle: (enabled: boolean) => Promise<unknown>;
}) {
  // What the open dialog turns it to, fixed as it opens, so a reload under
  // it can't change what's sent; null while it's closed. So is the problem
  // it shows.
  const [turnOn, setTurnOn] = useState<boolean | null>(null);
  const [shownProblem, setShownProblem] = useState<string | null>(null);
  const toggle = useMutation({
    mutationFn: onToggle,
    onSuccess: () => {
      setTurnOn(null);
    },
  });
  const shown = turnOn ?? !enabled;
  return (
    <div className="mt-2">
      <Dialog
        open={turnOn !== null}
        onOpenChange={(open) => {
          // Not while it's being sent: the dialog shows how that ends.
          if (toggle.isPending) return;
          if (open) {
            toggle.reset();
            setTurnOn(!enabled);
            setShownProblem(problem);
          } else {
            setTurnOn(null);
          }
        }}
        trigger={
          <Button
            disabled={toggle.isPending}
            aria-label={`${enabled ? "Turn off" : "Turn on"} self-rotation of ${label}`}
          >
            {enabled ? "Turn off self-rotation" : "Turn on self-rotation"}
          </Button>
        }
        title={shown ? "Turn on self-rotation?" : "Turn off self-rotation?"}
        description={
          shown
            ? `Lookout itself will replace the client secret of ${label} before it expires, ${rotatesItself ? "" : "when the Entra connection of its Entra tenant can, "}and remove the old one once it expires. Turn it off here at any time.`
            : `Lookout will stop replacing the client secret of ${label}, and email Organization admins Expiry warnings before it expires instead. Turn it back on here at any time.`
        }
        footer={
          <>
            <DialogClose>
              <Button disabled={toggle.isPending}>
                {shown ? "Cancel" : "Keep self-rotation on"}
              </Button>
            </DialogClose>
            <Button
              variant="primary"
              loading={toggle.isPending}
              loadingLabel={shown ? "Turning on…" : "Turning off…"}
              // Focus stays on it while it's sent, and after a failure.
              keepFocus
              onClick={() => {
                if (!toggle.isPending) toggle.mutate(shown);
              }}
            >
              {shown ? "Turn on self-rotation" : "Turn off self-rotation"}
            </Button>
          </>
        }
      >
        {/* Nothing unless there's a problem or a failure, so the dialog has no empty body. */}
        {shownProblem !== null || toggle.error ? (
          <>
            {shownProblem !== null && (
              <Callout tone="warning">
                <p>{shownProblem}</p>
              </Callout>
            )}
            <ErrorAlert error={toggle.error} />
          </>
        ) : undefined}
      </Dialog>
      {!enabled && (
        <p className="mt-1.5 text-xs text-fg-3">
          While it’s off, Lookout emails Organization admins Expiry warnings before the client
          secret expires instead.
        </p>
      )}
    </div>
  );
}
