import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState, type ReactNode } from "react";

import { ApiError, type AppRegistration, type ClaimRequest } from "../api/client";
import {
  cancelClaimRequest,
  claimAppRegistration,
  createClaimRequest,
  patchListedAppRegistration,
  releaseAppRegistration,
} from "../api/queries";
import { canBeClaimed, counted } from "../labels";
import { useManageableTeams } from "../useManageableTeams";
import { TeamSearch, type TeamRef } from "./TeamSearch";
import {
  ActionGroup,
  Button,
  Callout,
  Card,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  Pill,
  Textarea,
  Time,
  linkStyles,
  useToast,
  type ButtonSize,
} from "./ui";

/** The longest a justification may be, as the API allows. */
export const JUSTIFICATION_MAX_LENGTH = 2000;

/**
 * A Rotation binding that releasing an app registration deletes, as the
 * release dialog lists it before releasing.
 */
export interface BindingToDelete {
  id: string;
  name: string;
}

/**
 * After a claim changes, reload what shows claims. Given the app
 * registration as the API answered, its row is put in place first in the
 * lists that page, so one that shows more than a page isn't refetched
 * whole (lists-at-scale.md §4.5).
 */
function useReloadClaims(orgSlug: string) {
  const queryClient = useQueryClient();
  return async (changed?: AppRegistration) => {
    if (changed) patchListedAppRegistration(queryClient, orgSlug, changed, { own: true });
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] }),
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "requests"] }),
    ]);
  };
}

type Mode = "claim" | "request" | "release" | null;

/**
 * Claim and Request, or Release, for one app registration, as one nowrap
 * action group. Each opens a dialog: claiming picks a Team, requesting adds
 * a justification, and releasing asks to confirm, listing the Rotation
 * bindings it deletes. Only what the signed-in Account may do is offered:
 * claiming and requesting for the Teams it can manage, and releasing a
 * Team's it can manage.
 */
export function ClaimActions({
  orgSlug,
  app,
  bindings = [],
  size = "md",
  stacked = false,
}: {
  orgSlug: string;
  app: AppRegistration;
  bindings?: BindingToDelete[];
  /** sm in a table row, md in a page header. */
  size?: ButtonSize;
  /** One over the other, for a row on a phone, which leaves its name more room. */
  stacked?: boolean;
}) {
  const manageable = useManageableTeams(orgSlug);
  const [mode, setMode] = useState<Mode>(null);
  const [team, setTeam] = useState<TeamRef>();
  // The Team being released from, as it was on opening: releasing clears it.
  const [releaseFrom, setReleaseFrom] = useState("");

  // The button that opened the dialog open now, and the group it's in.
  // Focus goes back to it on close or, when the action replaced it, to
  // what's in the group now, such as Release after a claim.
  const opener = useRef<HTMLElement | null>(null);
  const group = useRef<HTMLDivElement>(null);
  const modeRef = useRef<Mode>(null);
  const show = (m: Mode, from?: HTMLElement) => {
    modeRef.current = m;
    if (from) opener.current = from;
    if (m === "release" && app.teamName) setReleaseFrom(app.teamName);
    setMode(m);
    if (!team && manageable.first) setTeam(manageable.first);
  };
  const openChange = (m: Exclude<Mode, null>, open: boolean) => {
    if (open) show(m);
    else if (modeRef.current === m) show(null);
  };
  const returnFocus = (event: Event) => {
    event.preventDefault();
    // Another dialog took over, as Request it instead does.
    if (modeRef.current !== null) return;
    const target =
      (opener.current?.isConnected ? opener.current : null) ??
      group.current?.querySelector("button") ??
      document.querySelector<HTMLElement>("main h1, main h2");
    if (target && !target.hasAttribute("tabindex") && target.tagName.startsWith("H")) {
      target.tabIndex = -1;
    }
    target?.focus({ preventScroll: true });
  };

  const claimable = canBeClaimed(app) && manageable.first !== undefined;
  const releasable = !!app.teamId && manageable.canManage(app.teamId);
  if (!claimable && !releasable && mode === null) return null;

  return (
    <>
      <ActionGroup ref={group} stacked={stacked}>
        {claimable && (
          <>
            <Button
              variant="primary"
              size={size}
              aria-label={`Claim ${app.displayName}`}
              aria-haspopup="dialog"
              onClick={(e) => {
                show("claim", e.currentTarget);
              }}
            >
              Claim
            </Button>
            <Button
              size={size}
              aria-label={`Request ${app.displayName}`}
              aria-haspopup="dialog"
              onClick={(e) => {
                show("request", e.currentTarget);
              }}
            >
              Request
            </Button>
          </>
        )}
        {releasable && (
          <Button
            variant="danger"
            size={size}
            aria-label={`Release ${app.displayName}`}
            aria-haspopup="dialog"
            onClick={(e) => {
              show("release", e.currentTarget);
            }}
          >
            Release
          </Button>
        )}
      </ActionGroup>
      <ClaimDialog
        orgSlug={orgSlug}
        app={app}
        open={mode === "claim"}
        onOpenChange={(open) => {
          openChange("claim", open);
        }}
        onCloseAutoFocus={returnFocus}
        team={team}
        onTeamChange={setTeam}
        onRequestInstead={() => {
          show("request");
        }}
      />
      <RequestDialog
        orgSlug={orgSlug}
        app={app}
        open={mode === "request"}
        onOpenChange={(open) => {
          openChange("request", open);
        }}
        onCloseAutoFocus={returnFocus}
        team={team}
        onTeamChange={setTeam}
      />
      <ReleaseDialog
        orgSlug={orgSlug}
        app={app}
        teamName={releaseFrom}
        bindings={bindings}
        open={mode === "release"}
        onOpenChange={(open) => {
          openChange("release", open);
        }}
        onCloseAutoFocus={returnFocus}
      />
    </>
  );
}

/** What the Claim, Request and Release dialogs take to open and close. */
interface DialogProps {
  orgSlug: string;
  app: AppRegistration;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Runs as focus is about to go back; preventDefault to send it elsewhere. */
  onCloseAutoFocus?: (event: Event) => void;
}

/** Which Team to claim or request for, of the Teams the Account can manage. */
interface TeamChoice {
  team: TeamRef | undefined;
  /** undefined once the Team's name is changed, until another is chosen. */
  onTeamChange: (team: TeamRef | undefined) => void;
}

/** Picks the Team to claim or request for, searching the Teams the Account can manage. */
function TeamPicker({ orgSlug, team, onTeamChange }: { orgSlug: string } & TeamChoice) {
  return (
    <TeamSearch orgSlug={orgSlug} label="Team" manageable value={team} onChange={onTeamChange} />
  );
}

/** A dialog's form, whose submit button is in the dialog's footer. */
function DialogForm({
  id,
  onSubmit,
  children,
}: {
  id: string;
  onSubmit: () => void;
  children: ReactNode;
}) {
  return (
    <form
      id={id}
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit();
      }}
    >
      {children}
    </form>
  );
}

/**
 * Claims the app registration for a Team: directly, if the Account is one
 * of its Entra owners or an Organization admin. When it isn't, it offers to
 * request it instead.
 */
export function ClaimDialog({
  orgSlug,
  app,
  open,
  onOpenChange,
  onCloseAutoFocus,
  team,
  onTeamChange,
  onRequestInstead,
}: DialogProps &
  TeamChoice & {
    /** Switches to the RequestDialog, when the Account isn't an Entra owner. */
    onRequestInstead?: () => void;
  }) {
  const formId = useId();
  const toast = useToast();
  const reload = useReloadClaims(orgSlug);
  const claim = useMutation({
    mutationFn: (t: TeamRef) => claimAppRegistration(orgSlug, app.id, t.id),
    onSuccess: async (result, t) => {
      await reload(result.appRegistration.appRegistration);
      const how =
        result.method === "entraOwner" ? " directly, as one of its Entra owners" : " directly";
      toast.show({
        title: `Claimed ${app.displayName} for the ${t.name} Team${how}.`,
        ...(result.ownerCheck.message ? { description: result.ownerCheck.message } : {}),
      });
      onOpenChange(false);
    },
  });
  const notOwner =
    claim.error instanceof ApiError && claim.error.code === "not_entra_owner" ? claim.error : null;
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) claim.reset();
        onOpenChange(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      title="Claim the app registration"
      subject={app.displayName}
      description="Team owners claim directly if they’re one of its Entra owners, which Lookout checks with Entra now. Organization admins can claim for any Team."
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            disabled={!team}
            loading={claim.isPending}
            loadingLabel="Claiming…"
          >
            Claim for this Team
          </Button>
        </>
      }
    >
      <DialogForm
        id={formId}
        onSubmit={() => {
          if (team) claim.mutate(team);
        }}
      >
        <TeamPicker orgSlug={orgSlug} team={team} onTeamChange={onTeamChange} />
        {notOwner ? (
          <Callout tone="warning">
            <p>
              {notOwner.message}
              {onRequestInstead && (
                <>
                  {" "}
                  <button
                    type="button"
                    onClick={() => {
                      claim.reset();
                      onRequestInstead();
                    }}
                    className={`cursor-pointer font-medium ${linkStyles}`}
                  >
                    Request it instead
                  </button>
                </>
              )}
            </p>
          </Callout>
        ) : (
          <ErrorAlert error={claim.error} />
        )}
      </DialogForm>
    </Dialog>
  );
}

/**
 * Asks the Organization admins to let a Team claim the app registration,
 * with a justification. The Team's owners are emailed.
 */
export function RequestDialog(props: DialogProps & TeamChoice) {
  return <RequestAppsDialog {...props} apps={[props.app]} />;
}

/** An app registration a Request is for: its ID and its name. */
export interface AppRef {
  id: string;
  displayName: string;
}

/** How many names the Request of several lists. */
const REQUEST_NAMES_SHOWN = 20;

/**
 * How many Requests an Account may send an hour, as the API allows
 * (tenancy.RequestsPerWindow): claim requests and Membership requests
 * together.
 */
export const REQUESTS_PER_HOUR = 10;

/**
 * A request's refusals that mean the row can't be requested any more, as
 * it changed meanwhile: passed over, and counted, rather than stopping the
 * rest. not_found is the app registration gone from Lookout, such as with
 * its Entra tenant. The Team having one pending already is passed over too.
 */
const CHANGED_MEANWHILE = new Set([
  "already_claimed",
  "deleted_in_entra",
  "connection_app_registration",
  "not_found",
]);

/** What the Request of several has done, over every attempt since it opened. */
interface Tally {
  /** Sent. */
  made: number;
  /** The Team had one pending already. */
  pending: number;
  /** Claimed or deleted meanwhile, gone from Lookout, or a connection's now. */
  gone: number;
}

const noTally: Tally = { made: 0, pending: 0, gone: 0 };

/**
 * The Request dialog, for one app registration or several, such as a bulk
 * Claim's rows skipped as the person isn't one of their Entra owners
 * (bulk-actions.md §9.2, "Request those 3…"). One Team and one
 * justification for all of them. Each is a claim request of its own, sent
 * one after another, as Request does one: the Organization admins are
 * emailed about each and decide each, and each counts against the 10
 * Requests an Account may send an hour, which it says before anything is
 * sent. Lookout can't tell how many of those are left, so it sends at most
 * 10 at a time ("Send the first 10"): it goes down the rows until it has
 * sent 10, and rows passed over don't count towards them. A row the Team has pending already,
 * or that was claimed or deleted meanwhile, is passed over and counted; any
 * other refusal, such as the hour's limit, stops it, naming the row and
 * saying how many were sent, and leaves the rest to send again. Bulk
 * Request (slice 5) replaces this.
 */
export function RequestAppsDialog({
  orgSlug,
  apps,
  open,
  onOpenChange,
  onCloseAutoFocus,
  team,
  onTeamChange,
}: Omit<DialogProps, "app"> & TeamChoice & { apps: AppRef[] }) {
  const formId = useId();
  const toast = useToast();
  const reload = useReloadClaims(orgSlug);
  const [justification, setJustification] = useState("");
  // Those sent, or passed over, so a refusal partway leaves only the rest
  // to send; and what came of them, over every attempt.
  const [sent, setSent] = useState<ReadonlySet<string>>(new Set());
  const [tally, setTally] = useState<Tally>(noTally);
  const left = apps.filter((a) => !sent.has(a.id));
  const one = apps.length === 1 ? apps[0] : undefined;
  // The most it sends at once; rows passed over don't count.
  const cap = one ? left.length : REQUESTS_PER_HOUR;
  const toSend = Math.min(left.length, cap);
  const request = useMutation({
    mutationFn: async (t: TeamRef) => {
      const done = new Set(sent);
      const now = { ...tally };
      let made = 0;
      let tried = 0;
      for (const a of left) {
        if (made >= cap) break;
        tried++;
        try {
          await createClaimRequest(orgSlug, a.id, t.id, justification);
          made++;
          now.made++;
        } catch (err) {
          const code = err instanceof ApiError ? err.code : undefined;
          if (code === "claim_request_pending") now.pending++;
          else if (code !== undefined && CHANGED_MEANWHILE.has(code)) now.gone++;
          else {
            setSent(done);
            setTally(now);
            if (one) throw err;
            throw new Error(
              `Sent ${String(made)} of these ${String(toSend)} requests, then Lookout stopped at ${a.displayName}: ${err instanceof Error ? err.message : String(err)}`,
              { cause: err },
            );
          }
        }
        done.add(a.id);
      }
      setSent(done);
      setTally(now);
      return { total: now, rest: left.length - tried, team: t };
    },
    onSuccess: async ({ total, rest, team: t }) => {
      await reload();
      const n = (k: number) => k.toLocaleString();
      toast.show({
        title: one
          ? `Requested ${one.displayName} for the ${t.name} Team.`
          : `Requested ${counted(total.made, "app registration")} for the ${t.name} Team.`,
        description: [
          total.pending > 0 &&
            `The Team already had ${total.pending === 1 ? "a pending request for 1" : `pending requests for ${n(total.pending)}`} of them.`,
          total.gone > 0 &&
            (total.gone === 1
              ? "1 was claimed or deleted meanwhile."
              : `${n(total.gone)} were claimed or deleted meanwhile.`),
          rest > 0 &&
            (rest === 1
              ? "1 is left: request it again in an hour."
              : `${n(rest)} are left: request them again in an hour.`),
          one
            ? "Organization admins will approve or deny it, and the Team’s owners will be emailed."
            : "Organization admins will approve or deny each one, and the Team’s owners will be emailed.",
        ]
          .filter(Boolean)
          .join(" "),
      });
      setJustification("");
      setSent(new Set());
      setTally(noTally);
      onOpenChange(false);
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) {
          request.reset();
          setJustification("");
          setSent(new Set());
          setTally(noTally);
        }
        onOpenChange(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      title={
        one ? "Request the app registration" : `Request ${counted(left.length, "app registration")}`
      }
      subject={one?.displayName}
      description={
        one
          ? "If you aren’t one of its Entra owners, ask the Organization admins to let your Team claim it."
          : `If you aren’t one of their Entra owners, ask the Organization admins to let your Team claim them. Each is a request of its own, emailed to the Organization admins. You can send ${String(REQUESTS_PER_HOUR)} an hour${
              left.length > REQUESTS_PER_HOUR
                ? `, and Lookout can’t tell how many of those you’ve sent already, so this sends the first ${String(REQUESTS_PER_HOUR)}.`
                : "."
            }`
      }
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            disabled={!team || !justification.trim() || left.length === 0}
            loading={request.isPending}
            loadingLabel="Sending…"
          >
            {one
              ? "Send request"
              : left.length > REQUESTS_PER_HOUR
                ? `Send the first ${String(REQUESTS_PER_HOUR)}`
                : `Send ${counted(left.length, "request")}`}
          </Button>
        </>
      }
    >
      <DialogForm
        id={formId}
        onSubmit={() => {
          if (team) request.mutate(team);
        }}
      >
        {!one && (
          <ul
            aria-label="The app registrations to request"
            className="max-h-40 overflow-y-auto rounded-md bg-surface-2 px-3 py-2 text-[13px] text-fg-2 [overflow-wrap:anywhere]"
          >
            {left.slice(0, REQUEST_NAMES_SHOWN).map((a) => (
              <li key={a.id}>{a.displayName}</li>
            ))}
            {left.length > REQUEST_NAMES_SHOWN && (
              <li>and {(left.length - REQUEST_NAMES_SHOWN).toLocaleString()} more</li>
            )}
          </ul>
        )}
        <TeamPicker orgSlug={orgSlug} team={team} onTeamChange={onTeamChange} />
        <Field label="Justification">
          <Textarea
            required
            rows={3}
            maxLength={JUSTIFICATION_MAX_LENGTH}
            value={justification}
            onChange={(e) => {
              setJustification(e.target.value);
            }}
          />
        </Field>
        <ErrorAlert error={request.error} />
      </DialogForm>
    </Dialog>
  );
}

/**
 * Releases the app registration from the Team that claims it, once
 * confirmed, saying which Rotation bindings that deletes and how many
 * exemptions it ends.
 */
export function ReleaseDialog({
  orgSlug,
  app,
  teamName,
  bindings,
  open,
  onOpenChange,
  onCloseAutoFocus,
}: DialogProps & { teamName: string; bindings: BindingToDelete[] }) {
  const formId = useId();
  const toast = useToast();
  const reload = useReloadClaims(orgSlug);
  // Its own, and its client secrets' own: those a release ends.
  const exemptions =
    (app.exemption ? 1 : 0) +
    app.clientSecrets.filter((s) => s.exemption && !s.exemption.inherited).length;
  const release = useMutation({
    mutationFn: () => releaseAppRegistration(orgSlug, app.id),
    onSuccess: async (result) => {
      await reload(result.appRegistration.appRegistration);
      toast.show({
        title: `Released ${app.displayName} from the ${teamName} Team.`,
        description: "It’s unclaimed now.",
      });
      onOpenChange(false);
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) release.reset();
        onOpenChange(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      title="Release the app registration"
      subject={app.displayName}
      description={`Release it from the ${teamName} Team? Nothing changes in Entra or Key Vault, and its Notes stay.`}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="danger-solid"
            loading={release.isPending}
            loadingLabel="Releasing…"
          >
            Release
          </Button>
        </>
      }
    >
      <DialogForm
        id={formId}
        onSubmit={() => {
          release.mutate();
        }}
      >
        {bindings.length === 0 ? (
          <p className="text-fg-2">It has no Rotation bindings, so releasing deletes none.</p>
        ) : (
          <div>
            <p>
              Releasing deletes these Rotation bindings. The client secrets they manage become
              unmanaged and stay valid until they expire:
            </p>
            <ul className="mt-1 list-disc pl-5">
              {bindings.map((b) => (
                <li key={b.id}>{b.name}</li>
              ))}
            </ul>
          </div>
        )}
        {exemptions > 0 && (
          <p>
            It also ends{" "}
            {exemptions === 1 ? "its exemption" : `its ${String(exemptions)} exemptions`}, whose
            reasons stay in the audit log.
          </p>
        )}
        <ErrorAlert error={release.error} />
      </DialogForm>
    </Dialog>
  );
}

/**
 * The pending claim requests for an app registration that the signed-in
 * Account may see, each cancellable by whoever submitted it, as the API
 * says.
 */
export function PendingClaimRequests({
  orgSlug,
  requests,
}: {
  orgSlug: string;
  requests: ClaimRequest[];
}) {
  const reload = useReloadClaims(orgSlug);
  const cancel = useMutation({
    mutationFn: (id: string) => cancelClaimRequest(orgSlug, id),
    onSuccess: () => reload(),
  });
  if (requests.length === 0) return null;
  return (
    <Card
      region
      title="Pending claim requests"
      pills={<Pill tone="warning">{requests.length}</Pill>}
      bodyClassName="p-0!"
    >
      <ul className="text-[13.5px] [&>li+li]:border-t [&>li+li]:border-border">
        {requests.map((r) => (
          <li key={r.id} className="px-[18px] py-3.5">
            <p>
              <span className="font-medium text-fg">{r.team.name}</span>{" "}
              <span className="text-fg-2">
                requested by {r.requestedBy?.displayName ?? "a former member"} on{" "}
                <Time at={r.createdAt} />
              </span>
            </p>
            <p className="mt-1 whitespace-pre-wrap text-fg-2 [overflow-wrap:anywhere]">
              {r.justification}
            </p>
            {r.canCancel && (
              <Button
                size="sm"
                className="mt-2.5"
                loading={cancel.isPending && cancel.variables === r.id}
                loadingLabel="Cancelling…"
                disabled={cancel.isPending}
                aria-label={`Cancel the claim request of the ${r.team.name} Team`}
                onClick={() => {
                  cancel.mutate(r.id);
                }}
              >
                Cancel request
              </Button>
            )}
          </li>
        ))}
      </ul>
      {cancel.error && (
        <div className="px-[18px] pb-3.5">
          <ErrorAlert error={cancel.error} />
        </div>
      )}
    </Card>
  );
}
