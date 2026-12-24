import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Lock } from "lucide-react";
import { useId, useRef, useState, type ReactNode } from "react";

import {
  ApiError,
  type AppRegistration,
  type ClaimRequest,
  type RotationValues,
  type TransferBinding,
  type TransferPreview,
  type TransferRequest,
  type TransferValueChange,
} from "../api/client";
import {
  acceptTransferRequest,
  cancelClaimRequest,
  cancelTransferRequest,
  claimAppRegistration,
  createClaimRequest,
  patchListedAppRegistration,
  releaseAppRegistration,
  transferAppRegistration,
  transferPreviewQuery,
  transferRequestPreviewQuery,
} from "../api/queries";
import { bindingLabel, type NamedBinding } from "../bindingNames";
import { bindingStateLabel, bindingStateTone, canBeClaimed } from "../labels";
import { rotationValueName, valueText } from "../rotationValues";
import { transferSource, transferredThings } from "../transfers";
import { useManageableTeams } from "../useManageableTeams";
import { BindingName } from "./BindingName";
import { TeamSearch, type TeamRef } from "./TeamSearch";
import {
  ActionGroup,
  Button,
  Callout,
  Card,
  Cell,
  ConfirmDialog,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  ListStatus,
  Loading,
  Pill,
  Row,
  Table,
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
  /** How it's named, vault first (BindingName). */
  binding: NamedBinding;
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

type Mode = "claim" | "request" | "release" | "transfer" | null;

/**
 * Claim and Request, or Transfer… and Release, for one app registration, as
 * one nowrap action group. Each opens a dialog: claiming picks a Team,
 * requesting adds a justification, transferring picks the Team to give it
 * to and lists what that changes, and releasing asks to confirm, listing the
 * Rotation bindings it deletes. Only what the signed-in Account may do is
 * offered: claiming and requesting for the Teams it can manage, and
 * transferring and releasing a Team's it can manage.
 */
export function ClaimActions({
  orgSlug,
  app,
  bindings = [],
  transfer = false,
  pendingTransfer = null,
  size = "md",
  stacked = false,
}: {
  orgSlug: string;
  app: AppRegistration;
  bindings?: BindingToDelete[];
  /** Offers Transfer…, as the app registration's own page does; list rows don't. */
  transfer?: boolean;
  /**
   * Its pending Transfer request, on its own page: while there is one,
   * Transfer… becomes Cancel transfer…, for whoever may cancel it.
   */
  pendingTransfer?: TransferRequest | null;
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
  // One deleted in Entra is released, not transferred; one with a pending
  // Transfer request isn't transferred another way.
  const transferable = transfer && releasable && !app.deletedInEntraAt && !pendingTransfer;
  const cancelTransfer = transfer && pendingTransfer?.canCancel ? pendingTransfer : null;
  if (!claimable && !releasable && !cancelTransfer && mode === null) return null;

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
        {transferable && (
          <Button
            size={size}
            aria-label={`Transfer ${app.displayName}`}
            aria-haspopup="dialog"
            onClick={(e) => {
              show("transfer", e.currentTarget);
            }}
          >
            Transfer…
          </Button>
        )}
        {cancelTransfer && (
          <CancelTransferButton orgSlug={orgSlug} request={cancelTransfer} size={size} />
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
      {transfer && (
        <TransferDialog
          orgSlug={orgSlug}
          app={app}
          open={mode === "transfer"}
          onOpenChange={(open) => {
            openChange("transfer", open);
          }}
          onCloseAutoFocus={returnFocus}
        />
      )}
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
export function RequestDialog({
  orgSlug,
  app,
  open,
  onOpenChange,
  onCloseAutoFocus,
  team,
  onTeamChange,
}: DialogProps & TeamChoice) {
  const formId = useId();
  const toast = useToast();
  const reload = useReloadClaims(orgSlug);
  const [justification, setJustification] = useState("");
  const request = useMutation({
    mutationFn: (t: TeamRef) => createClaimRequest(orgSlug, app.id, t.id, justification),
    onSuccess: async (r) => {
      await reload();
      toast.show({
        title: `Requested ${app.displayName} for the ${r.team.name} Team.`,
        description:
          "Organization admins will approve or deny it, and the Team’s owners will be emailed.",
      });
      setJustification("");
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
        }
        onOpenChange(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      title="Request the app registration"
      subject={app.displayName}
      description="If you aren’t one of its Entra owners, ask the Organization admins to let your Team claim it."
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            disabled={!team || !justification.trim()}
            loading={request.isPending}
            loadingLabel="Sending…"
          >
            Send request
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
                <li key={b.id} className="[overflow-wrap:anywhere]">
                  <BindingName binding={b.binding} form="inline" />
                </li>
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

/** The Rotation binding's value that a transfer changes, by the API's name for it. */
const transferValueFields: Record<TransferValueChange["value"], keyof RotationValues> = {
  lifetime: "lifetimeDays",
  rotation_threshold: "rotationThresholdDays",
  heads_up_offset: "headsUpOffsetDays",
  deletion_warning_offset: "deletionWarningOffsetDays",
  grace_period: "gracePeriodDays",
};

/** One value that changes: as it will be and why, then as it was. */
function TransferChangeLine({
  change: c,
  from,
  to,
}: {
  change: TransferValueChange;
  from: string;
  to: string;
}) {
  const field = transferValueFields[c.value];
  const locked =
    c.to.lockedBy === "team"
      ? `Locked by ${to}`
      : c.to.lockedBy === "organization"
        ? "Locked by the Organization"
        : null;
  return (
    <>
      <dt className="text-xs text-fg-3">{rotationValueName(field)}</dt>
      <dd className="mb-1.5 last:mb-0">
        {valueText(field, c.to.days)}{" "}
        <span className="text-fg-2">
          ·{" "}
          {locked ? (
            <>
              <Lock aria-hidden size={12} className="mr-0.5 inline align-[-1px]" />
              {locked}
            </>
          ) : (
            transferSource(c.to, to)
          )}
        </span>
        <span className="block text-xs text-fg-3">
          was {valueText(field, c.from.days)} · {transferSource(c.from, from)}
          {c.ownValueCleared && ", which is cleared"}
        </span>
      </dd>
    </>
  );
}

/**
 * The bindings a transfer moves, each with what changes under the receiving
 * Team; or, for a Transfer request's sender, who may not see the receiving
 * Team's defaults, Locks and vault sharing, only that they may change.
 */
function TransferBindings({ preview: p }: { preview: TransferPreview }) {
  const from = p.fromTeam.name;
  const to = p.toTeam.name;
  if (p.bindings.length === 0) return <p className="text-fg-2">It has no Rotation bindings.</p>;
  const changed = p.bindings.filter((b) => b.changes.length > 0).length;
  const threshold = p.bindings.some((b) => b.changes.some((c) => c.value === "rotation_threshold"));
  return (
    <div>
      <ListStatus
        count={p.bindings.length}
        noun="Rotation binding"
        qualifiers={changed > 0 ? [`${String(changed)} with setting changes`] : []}
      />
      <Table
        head={
          p.settingsShown
            ? ["Rotation binding", "State", `Under ${to}`]
            : ["Rotation binding", "State"]
        }
        label="Rotation bindings that move"
        stack
      >
        {p.bindings.map((b) => (
          <TransferBindingRow
            key={b.id}
            binding={b}
            from={from}
            to={to}
            settings={p.settingsShown}
          />
        ))}
      </Table>
      {!p.settingsShown && (
        <p className="mt-2 text-xs text-fg-3">
          Their settings may change under the {to} Team’s defaults. Its Team owners see each change
          before they accept.
        </p>
      )}
      {threshold && (
        <p className="mt-2 text-xs text-fg-3">
          A change to the rotation applies from Lookout’s next check, so a binding can rotate sooner
          than it would have.
        </p>
      )}
    </div>
  );
}

function TransferBindingRow({
  binding: b,
  from,
  to,
  settings,
}: {
  binding: TransferBinding;
  from: string;
  to: string;
  /** Whether to show what changes under the receiving Team. */
  settings: boolean;
}) {
  return (
    <Row>
      <Cell className="w-[38%] max-w-0 align-top @max-[40rem]:w-auto @max-[40rem]:max-w-none">
        <BindingName binding={b} form="stacked">
          <span className="block font-mono text-[13px] [overflow-wrap:anywhere]">
            {b.keyVaultSecretName}
          </span>
        </BindingName>
        {b.vaultShared === false && (
          <Pill tone="outline" className="mt-1">
            Not shared with {to}
          </Pill>
        )}
      </Cell>
      <Cell className="align-top @max-[40rem]:mt-1.5">
        <Pill tone={bindingStateTone[b.state]} dot>
          {bindingStateLabel[b.state]}
        </Pill>
      </Cell>
      {settings && <TransferChangesCell binding={b} from={from} to={to} />}
    </Row>
  );
}

/** What changes for one binding under the receiving Team, and its vault's sharing. */
function TransferChangesCell({
  binding: b,
  from,
  to,
}: {
  binding: TransferBinding;
  from: string;
  to: string;
}) {
  return (
    <Cell className="align-top @max-[40rem]:mt-2">
      {b.changes.length === 0 ? (
        <p className="text-fg-2">No change.</p>
      ) : (
        <dl aria-label={`What changes for ${bindingLabel(b)}`}>
          {b.changes.map((c) => (
            <TransferChangeLine key={c.value} change={c} from={from} to={to} />
          ))}
        </dl>
      )}
      {b.vaultShared === false && (
        <p className="mt-1 text-xs text-fg-3">
          It keeps rotating into this vault; the {to} Team can’t move a binding there or add another
          on it.
        </p>
      )}
    </Cell>
  );
}

/**
 * Transfers the app registration to another Team, with its Rotation
 * bindings, exemptions and Notes, once the Team is chosen and what changes
 * is listed. To a Team the signed-in Account can manage too, it transfers
 * at once; to any other, it sends a Transfer request, with an optional
 * note, which one of that Team's Team owners, or an Organization admin,
 * accepts or declines, and the preview leaves out what that Team's
 * defaults would change (settingsShown).
 */
export function TransferDialog({
  orgSlug,
  app,
  open,
  onOpenChange,
  onCloseAutoFocus,
}: DialogProps) {
  const formId = useId();
  const toast = useToast();
  const reload = useReloadClaims(orgSlug);
  const [team, setTeam] = useState<TeamRef>();
  const [note, setNote] = useState("");
  const preview = useQuery({
    ...transferPreviewQuery(orgSlug, app.id, team?.id ?? ""),
    enabled: open && team !== undefined,
  });
  const p = team && preview.data?.toTeam.id === team.id ? preview.data : undefined;
  const transfer = useMutation({
    mutationFn: (q: TransferPreview) =>
      transferAppRegistration(orgSlug, app.id, q.toTeam.id, q.fingerprint, q.immediate ? "" : note),
    onSuccess: async (result, q) => {
      await reload(result.appRegistration.appRegistration);
      if (result.outcome === "requested") {
        toast.show({
          title: `Asked the ${q.toTeam.name} Team to take ${app.displayName}.`,
          description: "One of its Team owners, or an Organization admin, accepts or declines it.",
        });
      } else {
        toast.show({
          title: `Transferred ${app.displayName} to the ${q.toTeam.name} Team.`,
          ...(result.bindings > 0
            ? {
                description:
                  result.bindings === 1
                    ? "Its Rotation binding went with it."
                    : `Its ${String(result.bindings)} Rotation bindings went with it.`,
              }
            : {}),
        });
      }
      setTeam(undefined);
      setNote("");
      onOpenChange(false);
    },
    onError: (err) => {
      // What it does changed: show it as it is now, to confirm again.
      if (
        err instanceof ApiError &&
        (err.code === "transfer_changed" || err.code === "transfer_blocked")
      ) {
        void preview.refetch();
      }
    },
  });
  const from = app.teamName ?? "";
  const description = !p
    ? "Give it to another Team, with its Rotation bindings, exemptions and Notes. Nothing changes in Entra or Key Vault."
    : p.blocked.length > 0
      ? `It can’t go to the ${p.toTeam.name} Team as it is.`
      : p.immediate
        ? `Transfer it from the ${p.fromTeam.name} Team to the ${p.toTeam.name} Team? ${transferredThings(p)} with it, and the ${p.toTeam.name} Team gets its email from now on. Nothing changes in Entra or Key Vault.`
        : `Ask the ${p.toTeam.name} Team to take it from the ${p.fromTeam.name} Team? ${transferredThings(p, "would go")} with it. Nothing changes in Entra or Key Vault.`;
  const ready = p !== undefined && p.blocked.length === 0 && !preview.isFetching;
  const request = p !== undefined && !p.immediate;
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) {
          transfer.reset();
          setTeam(undefined);
          setNote("");
        }
        onOpenChange(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      className={p ? "w-[min(720px,calc(100vw-32px))]" : undefined}
      title="Transfer the app registration"
      subject={app.displayName}
      description={description}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            disabled={!ready}
            loading={transfer.isPending}
            loadingLabel={request ? "Sending…" : "Transferring…"}
          >
            {request ? "Send request" : "Transfer"}
          </Button>
        </>
      }
    >
      <DialogForm
        id={formId}
        onSubmit={() => {
          if (ready) transfer.mutate(p);
        }}
      >
        <div className="flex flex-col gap-1">
          <TeamSearch
            orgSlug={orgSlug}
            label="Team"
            exclude={app.teamId ? new Set([app.teamId]) : undefined}
            value={team}
            onChange={(t) => {
              transfer.reset();
              setTeam(t);
            }}
          />
          {from && <p className="text-xs text-fg-3">It’s claimed by the {from} Team now.</p>}
        </div>
        {team && !p && (preview.isPending || preview.isFetching) && (
          <Loading label="Working out the transfer" />
        )}
        <ErrorAlert error={preview.error} />
        {p && p.blocked.length > 0 && <TransferBlocked preview={p} />}
        {p && p.blocked.length === 0 && <TransferBindings preview={p} />}
        {request && (
          <>
            <Callout tone="info">
              You aren’t a Team owner of the {p.toTeam.name} Team, so one of its Team owners, or an
              Organization admin, accepts it. Until then nothing changes, and your Team keeps
              managing it.
            </Callout>
            <Field label={`Note for the ${p.toTeam.name} Team (optional)`}>
              <Textarea
                rows={3}
                maxLength={JUSTIFICATION_MAX_LENGTH}
                value={note}
                onChange={(e) => {
                  setNote(e.target.value);
                }}
              />
            </Field>
          </>
        )}
        <ErrorAlert error={transfer.error} />
      </DialogForm>
    </Dialog>
  );
}

/**
 * Cancel transfer…, for whoever may cancel the app registration's pending
 * Transfer request: its sender, a Team owner of the Team that claims it, or
 * an Organization admin.
 */
function CancelTransferButton({
  orgSlug,
  request: r,
  size,
}: {
  orgSlug: string;
  request: TransferRequest;
  size: ButtonSize;
}) {
  const toast = useToast();
  const reload = useReloadClaims(orgSlug);
  const cancel = useMutation({
    mutationFn: () => cancelTransferRequest(orgSlug, r.id),
    onSuccess: async () => {
      toast.show({ title: `Cancelled the transfer of ${r.appRegistration.displayName}.` });
      await reload();
    },
    // It may have been decided meanwhile: the page shows what's true now.
    onError: async (err) => {
      toast.show({ title: err.message, tone: "danger" });
      await reload();
    },
  });
  return (
    <ConfirmDialog
      size={size}
      triggerVariant="secondary"
      label="Cancel transfer…"
      triggerLabel={`Cancel the transfer of ${r.appRegistration.displayName}`}
      confirmLabel="Cancel transfer"
      dismissLabel="Keep request"
      title={`Cancel the transfer to the ${r.toTeam.name} Team?`}
      description={`The ${r.toTeam.name} Team’s owners won’t decide it any more, and the ${r.fromTeam.name} Team keeps the app registration. You can transfer it again later.`}
      disabled={cancel.isPending}
      onConfirm={() => {
        cancel.mutate();
      }}
    />
  );
}

/**
 * Accepts a Transfer request, once what it brings is listed as of now:
 * every Rotation binding, each setting that changes under the receiving
 * Team's defaults, and the bindings that stop it. Only whoever may accept
 * it opens it: a Team owner of the receiving Team, or an Organization
 * admin.
 */
export function AcceptTransferDialog({
  orgSlug,
  request: r,
  open,
  onOpenChange,
  onAccepted,
}: {
  orgSlug: string;
  request: TransferRequest;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** After it's accepted, as the dialog closes. */
  onAccepted?: () => Promise<unknown>;
}) {
  const formId = useId();
  const toast = useToast();
  const reload = useReloadClaims(orgSlug);
  const preview = useQuery({ ...transferRequestPreviewQuery(orgSlug, r.id), enabled: open });
  const p = preview.data;
  const accept = useMutation({
    mutationFn: (q: TransferPreview) => acceptTransferRequest(orgSlug, r.id, q.fingerprint),
    onSuccess: async (result, q) => {
      toast.show({
        title: `Accepted: the ${q.toTeam.name} Team manages ${r.appRegistration.displayName} now.`,
        ...(result.bindings > 0
          ? {
              description:
                result.bindings === 1
                  ? "Its Rotation binding came with it."
                  : `Its ${String(result.bindings)} Rotation bindings came with it.`,
            }
          : {}),
      });
      onOpenChange(false);
      await Promise.all([reload(result.appRegistration.appRegistration), onAccepted?.()]);
    },
    onError: (err) => {
      // What it does changed: show it as it is now, to accept again.
      if (
        err instanceof ApiError &&
        (err.code === "transfer_changed" || err.code === "transfer_blocked")
      ) {
        void preview.refetch();
      } else {
        void reload();
      }
    },
  });
  const from = r.fromTeam.name;
  const to = r.toTeam.name;
  const description =
    p && p.blocked.length > 0
      ? `It can’t come to the ${to} Team as it is.`
      : `Take it from the ${from} Team for the ${to} Team? ${p ? transferredThings(p, "come") : "Its Rotation bindings, exemptions and Notes come"} with it, and the ${to} Team manages it and gets its email from now on. Nothing changes in Entra or Key Vault.`;
  const ready = p !== undefined && p.blocked.length === 0 && !preview.isFetching;
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) accept.reset();
        onOpenChange(o);
      }}
      className={p ? "w-[min(720px,calc(100vw-32px))]" : undefined}
      title="Accept the app registration"
      subject={r.appRegistration.displayName}
      description={description}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            disabled={!ready}
            loading={accept.isPending}
            loadingLabel="Accepting…"
          >
            Accept
          </Button>
        </>
      }
    >
      <DialogForm
        id={formId}
        onSubmit={() => {
          if (ready) accept.mutate(p);
        }}
      >
        {r.note && (
          <figure>
            <figcaption className="text-xs font-medium text-fg-2">
              {r.requestedBy?.displayName ?? "A former member"}, <Time at={r.createdAt} />
            </figcaption>
            <blockquote className="mt-1 max-h-48 overflow-y-auto border-l-2 border-border-strong pl-3 whitespace-pre-wrap text-fg-2 [overflow-wrap:anywhere]">
              {r.note}
            </blockquote>
          </figure>
        )}
        {!p && preview.isPending && <Loading label="Working out the transfer" />}
        <ErrorAlert error={preview.error} />
        {p && p.blocked.length > 0 && <TransferBlocked preview={p} accepting />}
        {p && p.blocked.length === 0 && <TransferBindings preview={p} />}
        <ErrorAlert error={accept.error} />
      </DialogForm>
    </Dialog>
  );
}

/**
 * The bindings that stop a transfer, why, and what to do: as its sender
 * or, accepting, as the receiving Team.
 */
function TransferBlocked({
  preview: p,
  accepting = false,
}: {
  preview: TransferPreview;
  accepting?: boolean;
}) {
  const to = p.toTeam.name;
  const names = new Map(p.bindings.map((b) => [b.id, b]));
  return (
    <Callout tone="warning">
      <p className="font-medium">
        {p.blocked.length === 1
          ? `1 Rotation binding wouldn’t be able to rotate under the ${to} Team’s defaults:`
          : `${String(p.blocked.length)} Rotation bindings wouldn’t be able to rotate under the ${to} Team’s defaults:`}
      </p>
      <ul className="mt-1 list-disc pl-5">
        {p.blocked.map((x) => {
          const b = names.get(x.bindingId);
          return (
            <li key={x.bindingId} className="[overflow-wrap:anywhere]">
              {b && (
                <>
                  <BindingName binding={b} form="inline" />:{" "}
                </>
              )}
              {x.message}
            </li>
          );
        })}
      </ul>
      {accepting ? (
        <p className="mt-1">
          Ask the {p.fromTeam.name} Team to change the binding’s own values, or change the {to}{" "}
          Team’s defaults, then accept it.
        </p>
      ) : (
        <p className="mt-1">
          Change the binding’s own values, or ask a Team owner of the {to} Team to change its
          defaults, then transfer it.
        </p>
      )}
    </Callout>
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
