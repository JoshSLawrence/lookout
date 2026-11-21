import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useEffect, useMemo, useRef } from "react";

import { meQuery, orgQuery } from "../../api/queries";
import { OrganizationDigestCard } from "../../components/Digests";
import { SubscriptionsPanel, type NewSubscription } from "../../components/Subscriptions";
import { YourTeamsEmail } from "../../components/TeamEmail";
import { PageHeader, Section, linkStyles, pageWidth } from "../../components/ui";
import {
  defaultEventKinds,
  isDraft,
  ruleFromDraft,
  validateSubscriptionDraft,
} from "../../subscriptions";
import { validateStopSearch } from "../../teamEmailStop";
import { useOrgSlug } from "./useOrgSlug";

/**
 * Everything Lookout emails the signed-in Account about this Organization,
 * on one page: their own Organization digest, which groups of each of their
 * Teams' email they get, and their own Subscriptions. Settings live with
 * whoever owns them: a Team's on the Team, the Organization's under
 * Administration, which Organization admins are pointed to. The Subscribe
 * shortcuts open it with a new Subscription in the URL, pre-filled, and
 * the footer of every email to a member links here; a Team member's with
 * a group of a Team's email to stop, which the page asks them to confirm.
 */
export function NotificationsPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const me = useQuery(meQuery);
  const search = useSearch({ strict: false });
  const draft = validateSubscriptionDraft(search);
  const stop = validateStopSearch(search);
  const stopLink = stop.team !== undefined || stop.stop !== undefined ? stop : undefined;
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
  // A Subscribe shortcut opens the new Subscription's form, below the
  // digests, so it's brought into view.
  const subscriptions = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (start) subscriptions.current?.scrollIntoView({ block: "start" });
  }, [start]);

  const email = me.data?.account.email;
  const name = org.data?.name;
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Notifications"
        description={`The email Lookout sends you about ${name ?? "this Organization"}${email ? `, at ${email}` : ""}: your Organization digest, what your Teams send you, and your Subscriptions. You get each event once, however many Subscriptions, Teams and recipient lists include you.`}
      />
      <div className="flex flex-col gap-4">
        <OrganizationDigestCard orgSlug={orgSlug} orgName={name} />
        <YourTeamsEmail
          orgSlug={orgSlug}
          stopLink={stopLink}
          onStopLinkRead={() => {
            // Once read, the link leaves the URL, so a reload doesn't ask
            // again.
            void navigate({
              to: "/o/$orgSlug/notifications",
              params: { orgSlug },
              search: (prev) => ({ ...prev, team: undefined, stop: undefined }),
              replace: true,
            });
          }}
        />
      </div>
      <div ref={subscriptions} id="subscriptions" className="scroll-mt-16">
        <Section
          title="Your Subscriptions"
          description="Subscriptions email you about notification events as they happen, by Entra tenant, Team, app registration, client secret and whether something is managed."
        >
          <SubscriptionsPanel
            orgSlug={orgSlug}
            start={start}
            onStarted={() => {
              if (start) {
                void navigate({
                  to: "/o/$orgSlug/notifications",
                  params: { orgSlug },
                  search: {},
                  replace: true,
                });
              }
            }}
          />
        </Section>
      </div>
      {org.data?.role === "admin" && (
        <p className="mt-8 border-t border-border pt-4 text-sm text-fg-2">
          As an Organization admin you also set when Lookout emails about expiring client secrets,
          in{" "}
          <Link
            to="/o/$orgSlug/defaults"
            params={{ orgSlug }}
            hash="notification-timing"
            className={linkStyles}
          >
            Defaults’ Notification timing
          </Link>
          , and how it sends email, on the{" "}
          <Link to="/o/$orgSlug/email" params={{ orgSlug }} className={linkStyles}>
            Email
          </Link>{" "}
          page.
        </p>
      )}
    </main>
  );
}
