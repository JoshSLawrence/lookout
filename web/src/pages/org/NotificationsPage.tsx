import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { useEffect, useMemo, useRef, useState } from "react";

import type { Role } from "../../api/client";
import {
  meQuery,
  myOrganizationAdminEmailQuery,
  myTeamEmailQuery,
  orgQuery,
  organizationAdminEmailChoicesKey,
  organizationAdminEmailQuery,
  organizationDigestQuery,
} from "../../api/queries";
import { AdminStopLinkForMember, AsAnOrganizationAdmin } from "../../components/AdminEmailCard";
import { OrganizationDigestCard } from "../../components/Digests";
import { SubscriptionsSection, type NewSubscription } from "../../components/Subscriptions";
import { YourTeamsEmail } from "../../components/TeamEmail";
import {
  PageHeader,
  SettingsForm,
  linkStyles,
  pageWidth,
  useSettingsForm,
  type SettingValues,
} from "../../components/ui";
import {
  organizationDigestInvalid,
  organizationDigestPart,
  organizationDigestSettings,
  teamEmailParts,
  teamEmailSettings,
} from "../../notificationSettings";
import { myAdminEmailPart, myAdminEmailSettings } from "../../organizationAdminEmail";
import type { StopSearch } from "../../teamEmailStop";
import {
  defaultEventKinds,
  isDraft,
  ruleFromDraft,
  validateSubscriptionDraft,
} from "../../subscriptions";
import { splitStopSearch, validateStopSearch } from "../../teamEmailStop";
import { useReplaceSearch } from "../../useUrlSearch";
import { useOrgSlug } from "./useOrgSlug";

/**
 * Everything Lookout emails the signed-in Account about this Organization,
 * on one page: their own Organization digest, which groups of each of their
 * Teams' email they get, for an Organization admin which Organization admin
 * email they get, and their own Subscriptions. The digest and the choices
 * are one settings form, with one Save (direction.md §3,
 * Saving settings); a Subscription has its own form. Settings live with
 * whoever owns them: a Team's on the Team, the Organization's under
 * Administration, which Organization admins are pointed to. The Subscribe
 * shortcuts open it with a new Subscription in the URL, pre-filled, and
 * the footer of every email to a member links here; a Team member's with
 * a group of a Team's email to stop, and an Organization admin's with a
 * group of Organization admin email to stop, which the page asks them to
 * confirm.
 */
export function NotificationsPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const me = useQuery(meQuery);
  const search = useSearch({ strict: false });
  const draft = validateSubscriptionDraft(search);
  // A Team email's stop link, or an Organization admin's.
  const stopLinks = splitStopSearch(validateStopSearch(search));
  const replaceSearch = useReplaceSearch();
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
        description={`The email Lookout sends you about ${name ?? "this Organization"}${email ? `, at ${email}` : ""}.`}
      />
      <NotificationSettings
        key={orgSlug}
        orgSlug={orgSlug}
        orgName={name}
        role={org.data?.role}
        stopLink={stopLinks.team}
        adminStopLink={stopLinks.admin}
        onStopLinkRead={() => {
          // Once read, the link leaves the URL, so a reload doesn't ask
          // again. That's the page's own clean-up, not leaving, so the
          // settings form doesn't ask about its changes.
          void replaceSearch(
            (prev) => ({ ...prev, as: undefined, team: undefined, stop: undefined }),
            { ignoreBlocker: true },
          );
        }}
      />
      <div ref={subscriptions} id="subscriptions" className="scroll-mt-16">
        <SubscriptionsSection
          orgSlug={orgSlug}
          start={start}
          onStarted={() => {
            // The draft leaves the URL: the page's own clean-up, as above.
            if (start) {
              void replaceSearch({}, { ignoreBlocker: true });
            }
          }}
        />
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

/**
 * The Organization digest, From your Teams and, for an Organization admin,
 * As an Organization admin: one form, whose Save sends the digest if it
 * changed, each Team's choices that changed and the admin's own choices if
 * they changed, a request for each, then reloads once.
 */
function NotificationSettings({
  orgSlug,
  orgName,
  role,
  stopLink,
  adminStopLink,
  onStopLinkRead,
}: {
  orgSlug: string;
  orgName: string | undefined;
  /** The Account's Organization role, undefined until the Organization loads. */
  role: Role | undefined;
  stopLink: StopSearch | undefined;
  adminStopLink: StopSearch | undefined;
  onStopLinkRead: () => void;
}) {
  const queryClient = useQueryClient();
  const admin = role === "admin";
  const digest = useQuery(organizationDigestQuery(orgSlug));
  const mine = useQuery(myTeamEmailQuery(orgSlug));
  // Only an Organization admin has choices of Organization admin email.
  const mineAsAdmin = useQuery({ ...myOrganizationAdminEmailQuery(orgSlug), enabled: admin });
  // The Teams whose choices the save under way has saved, and whether the
  // admin's own did, for the reload after: one for the form's life, added
  // to and read only by the save.
  const [savedTeams] = useState(() => new Set<string>());
  const [savedAsAdmin] = useState(() => new Set<"saved">());
  const form = useSettingsForm<SettingValues>({
    saved: {
      ...organizationDigestSettings(digest.data),
      ...teamEmailSettings(mine.data),
      ...(admin ? myAdminEmailSettings(mineAsAdmin.data) : {}),
    },
    parts: [
      organizationDigestPart(orgSlug),
      ...teamEmailParts(queryClient, orgSlug, mine.data, (teamId) => {
        savedTeams.add(teamId);
      }),
      ...(admin
        ? [
            myAdminEmailPart(orgSlug, () => {
              savedAsAdmin.add("saved");
            }),
          ]
        : []),
    ],
    invalid: organizationDigestInvalid,
    // Once, after the last request: the list of every Team, and, of each
    // Team whose choices saved, its counts of who gets its email and its
    // Team digest's recipients; and if the admin's own choices saved, the
    // Email page's counts and choices of Organization admin email.
    onSettled: () => {
      const teams = [...savedTeams];
      savedTeams.clear();
      const asAdmin = savedAsAdmin.has("saved");
      savedAsAdmin.clear();
      return Promise.all([
        queryClient.invalidateQueries({
          queryKey: myTeamEmailQuery(orgSlug).queryKey,
          exact: true,
        }),
        ...teams.map((teamId) =>
          queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams", teamId] }),
        ),
        ...(asAdmin
          ? [
              queryClient.invalidateQueries({
                queryKey: organizationAdminEmailQuery(orgSlug).queryKey,
                exact: true,
              }),
              queryClient.invalidateQueries({
                queryKey: organizationAdminEmailChoicesKey(orgSlug),
              }),
            ]
          : []),
      ]);
    },
  });
  const nameOrThis = orgName ?? "this Organization";
  return (
    <SettingsForm form={form} label="Notifications">
      <div className="flex flex-col gap-4">
        <OrganizationDigestCard orgSlug={orgSlug} orgName={orgName} form={form} />
        <YourTeamsEmail
          orgSlug={orgSlug}
          form={form}
          stopLink={stopLink}
          onStopLinkRead={onStopLinkRead}
        />
        {admin && (
          <AsAnOrganizationAdmin
            orgSlug={orgSlug}
            orgName={nameOrThis}
            form={form}
            stopLink={adminStopLink}
            onStopLinkRead={onStopLinkRead}
          />
        )}
        {/* Only once the Organization says who they are: an admin's link waits for their choices. */}
        {role !== undefined && !admin && (
          <AdminStopLinkForMember
            stopLink={adminStopLink}
            orgName={nameOrThis}
            onStopLinkRead={onStopLinkRead}
          />
        )}
      </div>
    </SettingsForm>
  );
}
