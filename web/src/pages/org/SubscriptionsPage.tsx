import { useNavigate, useSearch } from "@tanstack/react-router";
import { useMemo } from "react";

import { SubscriptionsPanel, type NewSubscription } from "../../components/Subscriptions";
import {
  defaultEventKinds,
  isDraft,
  ruleFromDraft,
  validateSubscriptionDraft,
} from "../../subscriptions";
import { useOrgSlug } from "./useOrgSlug";
import { pageWidth } from "../../components/ui";

/**
 * The signed-in Account's own Subscriptions in this Organization: the same
 * page for Organization admins and everyone else. The Subscribe shortcuts
 * open it with a new Subscription in the URL, pre-filled.
 */
export function SubscriptionsPage() {
  const orgSlug = useOrgSlug();
  const draft = validateSubscriptionDraft(useSearch({ strict: false }));
  const navigate = useNavigate();
  const key = JSON.stringify(draft);
  const start = useMemo<NewSubscription | undefined>(() => {
    const d = JSON.parse(key) as typeof draft;
    if (!isDraft(d)) return undefined;
    return {
      eventKinds: d.eventKinds ?? defaultEventKinds(d.managed),
      rule: ruleFromDraft(d),
      unmapped: d.unmapped,
    };
  }, [key]);

  return (
    <main className={`${pageWidth} py-8`}>
      <h2 className="text-lg font-semibold text-stone-900">My Subscriptions</h2>
      <p className="mt-1 text-sm text-stone-600">
        Subscriptions email you about notification events in this Organization, as they happen, by
        Entra tenant, Team, app registration, client secret and whether something is managed. You
        get each event once, however many Subscriptions, Teams and recipient lists include you.
      </p>
      <SubscriptionsPanel
        orgSlug={orgSlug}
        start={start}
        onStarted={() => {
          if (start) {
            void navigate({
              to: "/o/$orgSlug/subscriptions",
              params: { orgSlug },
              search: {},
              replace: true,
            });
          }
        }}
      />
    </main>
  );
}
