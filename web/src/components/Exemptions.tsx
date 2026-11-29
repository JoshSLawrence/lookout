import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Ellipsis } from "lucide-react";
import { useId, useState } from "react";

import type {
  AppRegistration,
  ClientSecret,
  ClientSecretExemption,
  Exemption,
} from "../api/client";
import { removeExemption, setExemption } from "../api/queries";
import {
  EXEMPTION_REASON_MAX_LENGTH,
  canBeExempt,
  clientSecretName,
  hasExpired,
  useExemptionDialogs,
  type ExemptionMode,
} from "../exemptions";
import {
  Button,
  Callout,
  Checkbox,
  Dialog,
  DialogClose,
  DropdownMenu,
  DropdownMenuItem,
  ErrorAlert,
  Field,
  Textarea,
  Time,
  useToast,
} from "./ui";

/** After an exemption changes, reload what shows it. */
function useReloadExemptions(orgSlug: string) {
  const queryClient = useQueryClient();
  // Its page, the lists and the summaries.
  return () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
}

interface DialogProps {
  orgSlug: string;
  app: AppRegistration;
  /** The client secret, or none for the whole app registration. */
  secret?: ClientSecret;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Runs as focus is about to go back; preventDefault to send it elsewhere. */
  onCloseAutoFocus?: (event: Event) => void;
}

/**
 * Exempts a client secret, or the whole app registration, from
 * management, with a required reason; or, given its exemption, edits it.
 * It isn't a danger action: removing the exemption undoes it.
 */
export function ExemptDialog({
  orgSlug,
  app,
  secret,
  exemption,
  open,
  onOpenChange,
  onCloseAutoFocus,
}: DialogProps & {
  /** Its own exemption, to edit. */
  exemption?: Exemption | null;
}) {
  const formId = useId();
  const toast = useToast();
  const reload = useReloadExemptions(orgSlug);
  const [reason, setReason] = useState(exemption?.reason ?? "");
  const [warnings, setWarnings] = useState(exemption?.expiryWarnings ?? true);
  const name = secret ? clientSecretName(secret) : app.displayName;
  const save = useMutation({
    mutationFn: () => setExemption(orgSlug, app.id, secret?.id, reason, warnings),
    onSuccess: async () => {
      await reload();
      toast.show({ title: exemption ? `Saved the exemption of ${name}.` : `Exempted ${name}.` });
      onOpenChange(false);
    },
  });
  const consequence = secret
    ? `Lookout stops counting it as unmanaged, so ${app.displayName} can read Managed once its other client secrets are covered. Lookout never rotates or deletes an exempt client secret.`
    : "Lookout stops counting its client secrets that have no Rotation binding as unmanaged, those added later too. Its Rotation bindings keep rotating, and Lookout never rotates or deletes an exempt client secret.";
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) {
          setReason(exemption?.reason ?? "");
          setWarnings(exemption?.expiryWarnings ?? true);
        } else {
          save.reset();
        }
        onOpenChange(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      title={
        exemption
          ? "Edit the exemption"
          : secret
            ? "Exempt the client secret"
            : "Exempt the app registration"
      }
      subject={name}
      description={consequence}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            disabled={!reason.trim()}
            loading={save.isPending}
            loadingLabel="Saving…"
          >
            {exemption ? "Save" : "Exempt"}
          </Button>
        </>
      }
    >
      <form
        id={formId}
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (reason.trim()) save.mutate();
        }}
      >
        <Field
          label="Reason"
          help={`Everyone who can see ${app.displayName} sees it, and it goes in the audit log. Never paste a client secret’s value.`}
        >
          <Textarea
            required
            rows={3}
            maxLength={EXEMPTION_REASON_MAX_LENGTH}
            value={reason}
            onChange={(e) => {
              setReason(e.target.value);
            }}
          />
        </Field>
        <Checkbox
          label="Keep expiry warnings"
          help={
            secret && hasExpired(secret)
              ? "Lookout still counts it as expired on the Overview and in a digest."
              : app.teamName
                ? `Lookout still emails the ${app.teamName} Team before ${secret ? "it expires" : "they expire"}, and counts ${secret ? "it" : "them"} as expiring or expired on the Overview.`
                : "Lookout still warns before it expires, and counts it as expiring or expired on the Overview."
          }
          checked={warnings}
          onChange={(e) => {
            setWarnings(e.target.checked);
          }}
        />
        {!warnings && (
          <Callout tone="warning" role="status">
            <p>
              <strong>
                {secret?.endAt && hasExpired(secret) ? (
                  <>
                    Lookout will say nothing more of it: it expired on{" "}
                    <Time at={secret.endAt} dateOnly />.
                  </>
                ) : secret?.endAt ? (
                  <>
                    Lookout will say nothing when it expires on <Time at={secret.endAt} dateOnly />.
                  </>
                ) : secret ? (
                  "Lookout will say nothing of its expiry."
                ) : (
                  "Lookout will say nothing when its exempt client secrets expire."
                )}
              </strong>{" "}
              {secret
                ? "No Expiry warning or Expired email, and it isn’t counted on the Overview or in a digest."
                : "No Expiry warning or Expired email, and they aren’t counted on the Overview or in a digest. Client secrets with a Rotation binding aren’t affected, and one whose own exemption keeps expiry warnings still gets them."}
            </p>
          </Callout>
        )}
        <ErrorAlert error={save.error} />
      </form>
    </Dialog>
  );
}

/**
 * Asks before removing an exemption. The way out keeps it; the verb is
 * primary, not danger, as exempting again undoes it.
 */
export function RemoveExemptionDialog({
  orgSlug,
  app,
  secret,
  open,
  onOpenChange,
  onCloseAutoFocus,
}: DialogProps) {
  const toast = useToast();
  const reload = useReloadExemptions(orgSlug);
  const name = secret ? clientSecretName(secret) : app.displayName;
  const remove = useMutation({
    mutationFn: () => removeExemption(orgSlug, app.id, secret?.id),
    onSuccess: async () => {
      await reload();
      toast.show({ title: `Removed the exemption of ${name}.` });
      onOpenChange(false);
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) remove.reset();
        onOpenChange(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      title="Remove the exemption"
      subject={name}
      description={
        secret
          ? app.exemption
            ? `${app.displayName}’s own exemption covers it from now on, with that exemption’s reason and expiry warnings. Its reason stays in the audit log.`
            : hasExpired(secret)
              ? "It counts as unmanaged again, and as an expired client secret until it’s deleted in Entra. Its reason stays in the audit log."
              : `It counts as unmanaged again, and ${app.displayName} reads Partially managed until it has a Rotation binding or is gone from Entra. Its reason stays in the audit log.`
          : "Its client secrets that have no Rotation binding, and no exemption of their own, count as unmanaged again. Its reason stays in the audit log."
      }
      footer={
        <>
          <DialogClose>
            <Button>Keep exemption</Button>
          </DialogClose>
          <Button
            variant="primary"
            loading={remove.isPending}
            loadingLabel="Removing…"
            onClick={() => {
              remove.mutate();
            }}
          >
            Remove exemption
          </Button>
        </>
      }
    >
      <ErrorAlert error={remove.error} />
    </Dialog>
  );
}

/**
 * A client secret's row actions for its exemption, behind a ghost ⋯ beside
 * Subscribe: Exempt…, or Edit exemption… and Remove exemption…. For those
 * who may exempt, on an unmanaged or exempt row; nothing on a bound,
 * superseded or orphaned one, which has nothing to exempt.
 */
export function ClientSecretExemptionMenu({
  orgSlug,
  app,
  secret,
}: {
  orgSlug: string;
  app: AppRegistration;
  secret: ClientSecret;
}) {
  const { mode, setMode, trigger, returnFocus } = useExemptionDialogs();
  const own = secret.exemption && !secret.exemption.inherited ? secret.exemption : null;
  if (!canBeExempt(secret) && !own) return null;
  const name = clientSecretName(secret);
  const label = `Actions for the ${secret.displayName ? `client secret ${name}` : "unnamed client secret"}`;
  return (
    <>
      <DropdownMenu
        align="end"
        label={label}
        trigger={
          <Button ref={trigger} variant="ghost" size="xs" icon={Ellipsis} aria-label={label} />
        }
      >
        {own ? (
          <>
            <DropdownMenuItem
              onSelect={() => {
                setMode("exempt");
              }}
            >
              Edit exemption…
            </DropdownMenuItem>
            <DropdownMenuItem
              onSelect={() => {
                setMode("remove");
              }}
            >
              Remove exemption…
            </DropdownMenuItem>
          </>
        ) : (
          <DropdownMenuItem
            onSelect={() => {
              setMode("exempt");
            }}
          >
            Exempt…
          </DropdownMenuItem>
        )}
      </DropdownMenu>
      <ExemptDialog
        orgSlug={orgSlug}
        app={app}
        secret={secret}
        exemption={own}
        open={mode === "exempt"}
        onOpenChange={(o) => {
          setMode(o ? "exempt" : null);
        }}
        onCloseAutoFocus={returnFocus}
      />
      <RemoveExemptionDialog
        orgSlug={orgSlug}
        app={app}
        secret={secret}
        open={mode === "remove"}
        onOpenChange={(o) => {
          setMode(o ? "remove" : null);
        }}
        onCloseAutoFocus={returnFocus}
      />
    </>
  );
}

/**
 * The dialogs the app registration header's ⋯ opens for its own exemption.
 * The menu's items are AppExemptionItems; focus goes back to its trigger.
 */
export function AppExemptionDialogs({
  orgSlug,
  app,
  mode,
  onModeChange,
  onCloseAutoFocus,
}: {
  orgSlug: string;
  app: AppRegistration;
  mode: ExemptionMode;
  onModeChange: (mode: ExemptionMode) => void;
  onCloseAutoFocus: (event: Event) => void;
}) {
  return (
    <>
      <ExemptDialog
        orgSlug={orgSlug}
        app={app}
        exemption={app.exemption}
        open={mode === "exempt"}
        onOpenChange={(o) => {
          onModeChange(o ? "exempt" : null);
        }}
        onCloseAutoFocus={onCloseAutoFocus}
      />
      <RemoveExemptionDialog
        orgSlug={orgSlug}
        app={app}
        open={mode === "remove"}
        onOpenChange={(o) => {
          onModeChange(o ? "remove" : null);
        }}
        onCloseAutoFocus={onCloseAutoFocus}
      />
    </>
  );
}

/**
 * Who exempted a client secret, when and why, under its Exempt Pill: "By
 * Alex Kim, 12 Nov 2026: “Rotated by hand.”", or, for one its app
 * registration's exemption covers, "With its app registration".
 */
export function ExemptionLine({ exemption }: { exemption: ClientSecretExemption }) {
  const off = !exemption.expiryWarnings && (
    <>
      {" "}
      <span className="block text-xs font-medium text-warning-soft-fg">Expiry warnings off</span>
    </>
  );
  if (exemption.inherited) {
    return (
      <span className="text-xs text-fg-2">
        With its app registration
        {off}
      </span>
    );
  }
  return (
    <span className="w-0 min-w-full text-xs text-fg-2 [overflow-wrap:anywhere]">
      {exemption.setBy ? `By ${exemption.setBy.displayName}, ` : "Set "}
      <Time at={exemption.setAt} dateOnly />: “{exemption.reason}”{off}
    </span>
  );
}

/**
 * The app registration's own exemption, between its header and its tabs,
 * as Deleted in Entra is: it holds whichever tab is open.
 */
export function AppExemptionCallout({ exemption }: { exemption: Exemption }) {
  return (
    <Callout tone="info" title="Exempt from management" className="mt-4">
      <p className="[overflow-wrap:anywhere]">
        Since <Time at={exemption.setAt} dateOnly />
        {exemption.setBy ? `, by ${exemption.setBy.displayName}` : ""}: “{exemption.reason}”
      </p>
      <p>
        Lookout doesn’t count its client secrets that have no Rotation binding as unmanaged. Expiry
        warnings are {exemption.expiryWarnings ? "on" : "off"}.
      </p>
    </Callout>
  );
}
