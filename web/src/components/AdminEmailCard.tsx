import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect, useEffectEvent, useRef, useState } from "react";

import type {
  MyOrganizationAdminEmail,
  OrganizationAdminEmailGroup,
  OrganizationAdminEmailReceives,
} from "../api/client";
import {
  myOrganizationAdminEmailQuery,
  organizationAdminEmailChoicesKey,
  organizationAdminEmailQuery,
  setMyOrganizationAdminEmail,
} from "../api/queries";
import { adminEmailGroupKinds, adminEmailGroupLabel, adminEmailGroups } from "../labels";
import {
  adminStopOutcome,
  myAdminEmailKey,
  myAdminEmailPartName,
  myAdminReceivesOf,
  type AdminStopOutcome,
} from "../organizationAdminEmail";
import type { StopSearch } from "../teamEmailStop";
import {
  Button,
  Callout,
  Card,
  Dialog,
  DialogClose,
  ErrorAlert,
  SAVE_TIMEOUT_MS,
  Skeleton,
  Switch,
  cx,
  linkStyles,
  useToast,
  withinTime,
  type SettingsFormState,
} from "./ui";

/** What each group is called in a sentence: "Turn off Needs attention emails as an Organization admin?" */
const groupInSentence: Record<OrganizationAdminEmailGroup, string> = {
  routine: "Routine updates",
  attention: "Needs attention emails",
  claimRequests: "Claim requests",
};

/** When a group's emails go, ending "…every Organization admin of Contoso when". */
const groupWhen: Record<OrganizationAdminEmailGroup, string> = {
  routine: "Lookout rotates a connection’s client secret itself",
  attention: "a connection, a Registered vault or a Rotation binding has a problem",
  claimRequests: "a Team asks to claim an app registration",
};

/**
 * The stop dialog's paragraph: what stops, and that they can turn it back
 * on. Only Needs attention can also come by a Team or a Subscription
 * (rotation_failed, orphan_reported), so only it says those still reach
 * them: nothing else brings a connection's rotation or a claim request.
 */
function stopDescription(group: OrganizationAdminEmailGroup, orgName: string): string {
  const also =
    group === "attention"
      ? " A Team you’re on, or one of your own Subscriptions, still reaches you."
      : "";
  return `You’ll stop getting the emails that go to every Organization admin of ${orgName} when ${groupWhen[group]}.${also} You can turn it back on here.`;
}

/**
 * The "As an Organization admin" card on the Notifications page, for
 * Organization admins only: a row for each group of Organization admin
 * email, with a Switch, settings of the page's form, saved with its one
 * Save, one request for all three.
 *
 * An email footer's stop link (stopLink) marks its group's row and asks,
 * in a Dialog, before it turns that group off; nothing changes until "Turn
 * off" is pressed, an action, which saves that group off at once, after
 * any save of the form under way, leaving the form's changes as they are.
 * A link it can't act on, for a group it doesn't know or one already off,
 * says why in a Callout instead. Once read, onStopLinkRead takes it out of
 * the URL. A reader who isn't an Organization admin gets AdminStopLinkNote
 * instead of the card.
 */
export function AsAnOrganizationAdmin({
  orgSlug,
  orgName,
  form,
  stopLink,
  onStopLinkRead,
}: {
  orgSlug: string;
  orgName: string;
  /** The Notifications page's settings form, which saves the switches. */
  form: SettingsFormState;
  stopLink?: StopSearch;
  onStopLinkRead?: () => void;
}) {
  const mine = useQuery(myOrganizationAdminEmailQuery(orgSlug));
  const saved = mine.data?.receives;
  // The link is read once, when what the admin gets has loaded, and what
  // it asked stays after it leaves the URL.
  const linkKey = stopLink ? JSON.stringify([stopLink.as, stopLink.stop]) : undefined;
  const [readLink, setReadLink] = useState<string>();
  const [outcome, setOutcome] = useState<AdminStopOutcome>();
  // The group the link named stays marked once the dialog closes, so the
  // switch it changed, or didn't, is easy to find.
  const [highlighted, setHighlighted] = useState<OrganizationAdminEmailGroup>();
  if (stopLink && linkKey !== readLink && saved) {
    const read = adminStopOutcome(stopLink, saved);
    setReadLink(linkKey);
    setOutcome(read);
    setHighlighted("group" in read ? read.group : undefined);
  }
  const linkRead = useEffectEvent(() => onStopLinkRead?.());
  useEffect(() => {
    if (readLink !== undefined) linkRead();
  }, [readLink]);
  return (
    <Card
      region
      title="As an Organization admin"
      description={`What Lookout emails every Organization admin of ${orgName}, and whether you get it.`}
      bodyClassName="p-0!"
      footer={
        <p className="text-[12.5px] text-fg-2">
          <Link
            to="/o/$orgSlug/email/organization-admins"
            params={{ orgSlug }}
            className={linkStyles}
          >
            Other Organization admins
          </Link>{" "}
          can see what you turn off. Your Teams and your own Subscriptions still reach you, and you
          get each email once.
        </p>
      }
    >
      {mine.error && (
        <div className="px-[18px] py-4">
          <ErrorAlert error={mine.error} />
        </div>
      )}
      {mine.isPending && (
        <div className="px-[18px] py-4">
          <span className="sr-only">Loading…</span>
          <Skeleton className="h-4 w-3/5" />
          <Skeleton className="mt-3 h-4 w-2/5" />
        </div>
      )}
      {outcome && outcome.kind !== "confirm" && (
        <div className="px-[18px] pt-4">
          <AdminStopLinkNote outcome={outcome} orgName={orgName} />
        </div>
      )}
      {mine.data && (
        <ul aria-label="Organization admin email you get">
          {adminEmailGroups.map((g) => (
            <GroupRow
              key={g}
              orgSlug={orgSlug}
              orgName={orgName}
              form={form}
              group={g}
              highlighted={g === highlighted}
              confirmStop={outcome?.kind === "confirm" && outcome.group === g}
              onStopClosed={() => {
                setOutcome(undefined);
              }}
            />
          ))}
        </ul>
      )}
      {mine.data && <SaveFailed form={form} />}
    </Card>
  );
}

/**
 * An Organization admin's stop link, read by someone who isn't one: there's
 * no card, so where it would be, a note says why nothing changed. It's
 * read once, and what it said stays after onStopLinkRead takes it out of
 * the URL.
 */
export function AdminStopLinkForMember({
  stopLink,
  orgName,
  onStopLinkRead,
}: {
  stopLink?: StopSearch;
  orgName: string;
  onStopLinkRead?: () => void;
}) {
  const linkKey = stopLink ? JSON.stringify([stopLink.as, stopLink.stop]) : undefined;
  const [readLink, setReadLink] = useState<string>();
  const [outcome, setOutcome] = useState<AdminStopOutcome>();
  if (stopLink && linkKey !== readLink) {
    setReadLink(linkKey);
    setOutcome(adminStopOutcome(stopLink, null));
  }
  const linkRead = useEffectEvent(() => onStopLinkRead?.());
  useEffect(() => {
    if (readLink !== undefined) linkRead();
  }, [readLink]);
  if (!outcome || outcome.kind === "confirm") return null;
  return <AdminStopLinkNote outcome={outcome} orgName={orgName} standalone />;
}

/** Why the card's last Save didn't save it, under its rows, as the bar says too. */
function SaveFailed({ form }: { form: SettingsFormState }) {
  const failed = form.errorOf(myAdminEmailPartName);
  if (!failed) return null;
  return (
    <div className="px-[18px] pb-3">
      <ErrorAlert error={failed} />
    </div>
  );
}

/**
 * Why an Organization admin's stop link changed nothing: it isn't one
 * Lookout makes, the reader isn't an Organization admin, or the group is
 * off already. For a reader who isn't one, the page shows it where the
 * card would be, and scrolls to it.
 */
export function AdminStopLinkNote({
  outcome,
  orgName,
  standalone = false,
}: {
  outcome: Exclude<AdminStopOutcome, { kind: "confirm" }>;
  orgName: string;
  /**
   * Whether it's on the page where the card would be, for a reader who
   * isn't an Organization admin: it's brought into view, and has no
   * switches below it.
   */
  standalone?: boolean;
}) {
  const note = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (standalone) note.current?.scrollIntoView({ block: "center" });
  }, [standalone]);
  return (
    <div ref={note} className="scroll-mt-16">
      {outcome.kind === "invalid" ? (
        <Callout tone="warning" role="status" title="Lookout can’t read that link">
          <p>
            It isn’t a link Lookout’s emails use, so nothing was turned off.
            {standalone
              ? ""
              : " Use the switches below to choose which Organization admin email you get."}
          </p>
        </Callout>
      ) : outcome.kind === "not-admin" ? (
        <Callout tone="info" role="status" title={`You aren’t an Organization admin of ${orgName}`}>
          <p>
            So no Organization admin email comes to you, and nothing was turned off. What your Teams
            email you is above, and your own Subscriptions are below.
          </p>
        </Callout>
      ) : (
        <Callout
          tone="info"
          role="status"
          title={`You’ve already turned off ${groupInSentence[outcome.group]} as an Organization admin`}
        >
          <p>Nothing changed. Its switch is below, if you want them back.</p>
        </Callout>
      )}
    </div>
  );
}

function GroupRow({
  orgSlug,
  orgName,
  form,
  group,
  highlighted,
  confirmStop,
  onStopClosed,
}: {
  orgSlug: string;
  orgName: string;
  form: SettingsFormState;
  group: OrganizationAdminEmailGroup;
  /** Whether a stop link named this group: its row is marked, and scrolled to. */
  highlighted: boolean;
  /** Whether a stop link asks to turn this group off, which a Dialog confirms first. */
  confirmStop: boolean;
  onStopClosed: () => void;
}) {
  const row = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (highlighted) row.current?.scrollIntoView({ block: "center" });
  }, [highlighted]);
  const toast = useToast();
  const queryClient = useQueryClient();
  const key = myAdminEmailKey(group);
  /** What the page shows: what's saved, with any change over it. */
  const receives = myAdminReceivesOf(form.values);
  const label = adminEmailGroupLabel[group];
  const switchOf = () => row.current?.querySelector<HTMLElement>('[role="switch"]');
  /**
   * Saves the stop link's group off at once, as the dialog was the
   * question: an action, not a change of the form's, whose other changes
   * on the page stay unsaved, for the bar. A save of the form under way
   * ends first, so the two don't race, and this one is built from what it
   * saved. The dialog stays open while it's sent, and says why if it
   * fails. The person came from an email, so a toast says what stopped.
   */
  const turnOff = useMutation({
    mutationFn: async () => {
      // Each wait has a save's time limit, so a hang becomes a failure the
      // dialog says, and it can be closed.
      const saving = form.afterSave();
      if (saving)
        await withinTime(
          saving.catch(() => false),
          SAVE_TIMEOUT_MS,
        );
      // What's saved now, after any save of the form, not the form's changes.
      const queryKey = myOrganizationAdminEmailQuery(orgSlug).queryKey;
      const now = queryClient.getQueryData<MyOrganizationAdminEmail>(queryKey);
      if (!now) throw new Error("Lookout hasn’t loaded what you get yet. Try again.");
      const receives: OrganizationAdminEmailReceives = { ...now.receives, [group]: false };
      const answer = await withinTime(
        setMyOrganizationAdminEmail(orgSlug, receives),
        SAVE_TIMEOUT_MS,
      );
      await queryClient.cancelQueries({ queryKey, exact: true });
      queryClient.setQueryData(queryKey, answer);
      return answer;
    },
    onSuccess: () => {
      // The counts and the choices on the Email page, as after the form's save.
      void queryClient.invalidateQueries({
        queryKey: organizationAdminEmailQuery(orgSlug).queryKey,
        exact: true,
      });
      void queryClient.invalidateQueries({
        queryKey: organizationAdminEmailChoicesKey(orgSlug),
      });
      onStopClosed();
      toast.show({ title: `${label} as an Organization admin turned off.`, tone: "success" });
    },
  });
  /** What had focus as the stop dialog opened, such as a dialog under it. */
  const openedFrom = useRef<Element | null>(null);
  /**
   * Focus goes to the switch the dialog was about, as it closes, unless
   * another dialog is open under it, such as "Leave without saving?": the
   * switch is then behind that one, so focus goes back where it was in it.
   */
  const focusSwitch = (event: Event) => {
    const target = switchOf();
    const from = openedFrom.current;
    openedFrom.current = null;
    if (target?.closest("[aria-hidden=true], [inert]")) {
      if (from instanceof HTMLElement && from.isConnected) {
        event.preventDefault();
        from.focus({ preventScroll: true });
      }
      return;
    }
    if (target) {
      event.preventDefault();
      target.focus({ preventScroll: true });
    }
  };
  return (
    <li
      ref={row}
      aria-label={label}
      data-highlighted={highlighted || undefined}
      className={cx(
        "grid scroll-mt-16 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 border-t border-border px-[18px] py-3 first:border-t-0",
        highlighted && "bg-surface-2 shadow-[inset_3px_0_0_var(--accent)]",
      )}
    >
      {confirmStop && (
        <Dialog
          open
          onOpenChange={(open) => {
            // Not while Turn off is sent: the dialog shows how that ends.
            if (!open && !turnOff.isPending) onStopClosed();
          }}
          onOpenAutoFocus={() => {
            openedFrom.current = document.activeElement;
          }}
          onCloseAutoFocus={focusSwitch}
          title={`Turn off ${groupInSentence[group]} as an Organization admin?`}
          description={stopDescription(group, orgName)}
          footer={
            <>
              <DialogClose>
                <Button disabled={turnOff.isPending}>Keep getting them</Button>
              </DialogClose>
              <Button
                variant="primary"
                loading={turnOff.isPending}
                loadingLabel="Turning off…"
                // Focus stays on it while it's sent, and after a failure.
                keepFocus
                onClick={() => {
                  if (!turnOff.isPending) turnOff.mutate();
                }}
              >
                Turn off
              </Button>
            </>
          }
        >
          {/* Nothing until a try fails, so the dialog has no empty body. */}
          {turnOff.error ? <ErrorAlert error={turnOff.error} /> : undefined}
        </Dialog>
      )}
      <div className="min-w-0">
        <span className="block text-[13.5px] font-semibold text-fg">{label}</span>
        <small className="block text-[12.5px] text-fg-2">{adminEmailGroupKinds[group]}</small>
      </div>
      <Switch
        label={`${label} as an Organization admin`}
        labelHidden
        checked={receives[group]}
        changed={form.isChanged(key)}
        onCheckedChange={(on) => {
          form.set(key, on);
        }}
      />
    </li>
  );
}
