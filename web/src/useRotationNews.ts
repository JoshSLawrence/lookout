import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";

import type { RotationBinding } from "./api/client";
import { bindingLabel } from "./bindingNames";
import { formatTimeOfDay, rotationPhase, type RotationPhase } from "./rotation";
import { markChangedElsewhere } from "./usePagedList";

/**
 * What's new of a binding's rotation, for a screen reader, as the page updates
 * itself: nothing until something changes. When a rotation ends, it reloads
 * what else shows it, and calls onEnd.
 */
export function useRotationNews(orgSlug: string, b: RotationBinding, onEnd: () => void): string {
  const phase = rotationPhase(b);
  const [seen, setSeen] = useState({
    phase,
    queued: b.rotationQueued,
    rotatedAt: b.lastRotatedAt,
    failures: b.consecutiveFailures,
  });
  const [news, setNews] = useState("");
  const over = (seen.phase !== null || seen.queued) && phase === null && !b.rotationQueued;
  if (
    seen.phase !== phase ||
    seen.queued !== b.rotationQueued ||
    seen.rotatedAt !== b.lastRotatedAt ||
    seen.failures !== b.consecutiveFailures
  ) {
    setSeen({
      phase,
      queued: b.rotationQueued,
      rotatedAt: b.lastRotatedAt,
      failures: b.consecutiveFailures,
    });
    const said = rotationNews(b, phase, {
      rotated: seen.rotatedAt !== b.lastRotatedAt,
      failed: b.consecutiveFailures > seen.failures,
    });
    // Vault first, as two rows of a table can have the same name.
    if (said !== null) setNews(`${bindingLabel(b)}: ${said}`);
    if (over) onEnd();
  }

  // The rest of the page, such as its Activity, says the rotation ended too.
  const queryClient = useQueryClient();
  const idle = phase === null && !b.rotationQueued;
  const wasIdle = useRef(idle);
  useEffect(() => {
    if (idle && !wasIdle.current) {
      // A rotation may have been scheduled, not the person's doing: a paged
      // list, such as its Activity, may say it has changed.
      const lists = ["orgs", orgSlug, "app-registrations"];
      markChangedElsewhere(queryClient, lists);
      void queryClient.invalidateQueries({ queryKey: lists });
    }
    wasIdle.current = idle;
  }, [idle, orgSlug, queryClient]);
  return news;
}

/** What a screen reader hears of a binding's rotation, or null for nothing new. */
function rotationNews(
  b: RotationBinding,
  phase: RotationPhase | null,
  { rotated, failed }: { rotated: boolean; failed: boolean },
): string | null {
  if (phase === null) {
    if (failed) return `Rotation failed. ${b.lastError ?? ""}`.trim();
    return rotated ? "Rotated." : null;
  }
  switch (phase) {
    case "creating":
      return "Rotating. Creating the new client secret.";
    case "waiting":
      return `Created the new client secret. Writes it to Key Vault at about ${formatTimeOfDay(b.rotation?.writesAt ?? "")}.`;
    case "hurried":
    case "writing":
      return "Writing the new client secret to Key Vault now.";
  }
}
