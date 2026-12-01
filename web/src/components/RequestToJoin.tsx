import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";

import { ApiError, type Team } from "../api/client";
import {
  cancelMembershipRequest,
  createMembershipRequest,
  patchListedTeam,
  teamQuery,
} from "../api/queries";
import {
  Button,
  Callout,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  Pill,
  Textarea,
  useToast,
} from "./ui";

/** The longest message a Membership request takes, as the API allows. */
const MEMBERSHIP_REQUEST_MESSAGE_MAX_LENGTH = 2000;

/**
 * Joining a Team you aren't on: Request to join, which opens a dialog for
 * an optional message, or, once asked, a Request pending pill and Cancel
 * request. It shows nothing for the Team's own members and owners, and
 * nothing for Organization admins, who add themselves directly. In a Teams
 * list row it's small and secondary; in the Team page's header it's the
 * primary action.
 */
export function RequestToJoin({
  orgSlug,
  team,
  placement,
}: {
  orgSlug: string;
  team: Team;
  placement: "row" | "header";
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const requestButton = useRef<HTMLButtonElement>(null);
  const cancelButton = useRef<HTMLButtonElement>(null);
  // Once cancelled, Cancel request gives way to Request to join, which
  // takes focus so it isn't lost with the button that had it.
  const focusRequestButton = useRef(false);
  const pending = team.myMembershipRequest;
  // Not on the Team, and can't manage it: so not an Organization admin.
  const canAsk = pending === null && team.myRole === null && !team.canManage;
  const row = placement === "row";

  // The Teams, and the Requests view's lists and counts, which have the
  // request, or no longer do.
  const refresh = () =>
    Promise.all(
      ["teams", "requests"].map((key) =>
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, key] }),
      ),
    );
  // The Teams list pages, so it isn't refetched whole: its row is put in
  // place first, from what the API answered (lists-at-scale.md §4.5).
  const patch = (myMembershipRequest: Team["myMembershipRequest"]) => {
    patchListedTeam(queryClient, orgSlug, { ...team, myMembershipRequest }, { own: true });
  };
  // After a refusal, such as a request made or decided elsewhere meanwhile,
  // the Team as the server has it now, put in place too: with more than a
  // page shown, the list's invalidation only checks its first page.
  const reloadRow = async () => {
    try {
      const fresh = await queryClient.query({ ...teamQuery(orgSlug, team.id), staleTime: 0 });
      patchListedTeam(queryClient, orgSlug, fresh, { own: false });
    } catch {
      // Such as the Team deleted meanwhile: the list's check says so.
    }
  };
  const cancel = useMutation({
    mutationFn: (id: string) => cancelMembershipRequest(orgSlug, id),
    onSuccess: async () => {
      focusRequestButton.current = true;
      patch(null);
      await refresh();
      toast.show({
        title: `Cancelled your request to join the ${team.name} Team.`,
        description: "You can ask again at any time.",
      });
    },
    onError: async (error) => {
      // Such as a request decided meanwhile: show the Team as it is now.
      await reloadRow();
      await refresh();
      toast.show({
        title: "Couldn’t cancel the request.",
        description: error.message,
        tone: "danger",
      });
    },
  });

  useEffect(() => {
    if (canAsk && focusRequestButton.current) {
      focusRequestButton.current = false;
      requestButton.current?.focus();
    }
  }, [canAsk]);

  if (!canAsk && pending === null && !open) return null;

  return (
    <>
      {pending ? (
        <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
          <Pill tone="warning" dot>
            Request pending
          </Pill>
          <Button
            ref={cancelButton}
            variant="ghost"
            size={row ? "sm" : "md"}
            // The hidden part of its name stays inside it, not off the side of the page.
            className="relative"
            loading={cancel.isPending}
            loadingLabel="Cancelling…"
            onClick={() => {
              cancel.mutate(pending.id);
            }}
          >
            <span>
              Cancel request <span className="sr-only">to join the {team.name} Team</span>
            </span>
          </Button>
        </span>
      ) : (
        canAsk && (
          <Button
            ref={requestButton}
            variant={row ? "secondary" : "primary"}
            size={row ? "sm" : "md"}
            className="relative"
            onClick={() => {
              setOpen(true);
            }}
          >
            <span>
              Request to join <span className="sr-only">the {team.name} Team</span>
            </span>
          </Button>
        )
      )}
      <RequestToJoinDialog
        orgSlug={orgSlug}
        team={team}
        open={open}
        onOpenChange={setOpen}
        onRequested={async (created) => {
          // Made, from the API's answer; or refused as made already.
          if (created) patch({ id: created.id, createdAt: created.createdAt });
          else await reloadRow();
          await refresh();
        }}
        onCloseAutoFocus={(event) => {
          // Once asked, Request to join is gone: Cancel request takes focus.
          const target = cancelButton.current ?? requestButton.current;
          if (target?.isConnected) {
            event.preventDefault();
            target.focus();
          }
        }}
      />
    </>
  );
}

/**
 * Asks to join a Team, with an optional message for its Team owners. A
 * duplicate request (409) or one past the hourly budget (429) stays in the
 * dialog, saying why.
 */
function RequestToJoinDialog({
  orgSlug,
  team,
  open,
  onOpenChange,
  onRequested,
  onCloseAutoFocus,
}: {
  orgSlug: string;
  team: Team;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Reloads the Team, so the page shows the request: the one made, or one already made, as a 409 says. */
  onRequested: (created?: { id: string; createdAt: string }) => Promise<unknown>;
  onCloseAutoFocus: (event: Event) => void;
}) {
  const formId = useId();
  const toast = useToast();
  const [message, setMessage] = useState("");
  const request = useMutation({
    mutationFn: () => createMembershipRequest(orgSlug, team.id, message),
    onSuccess: async (created) => {
      await onRequested(created);
      toast.show({
        title: `Asked to join the ${team.name} Team.`,
        description: "Its Team owners decide, and you’ll get an email when they do.",
      });
      setMessage("");
      onOpenChange(false);
    },
    onError: async (error) => {
      // Already asked, or already on the Team: show the Team as it is now.
      if (error instanceof ApiError && error.status === 409) await onRequested();
    },
  });
  const refused =
    request.error instanceof ApiError &&
    (request.error.status === 409 || request.error.status === 429)
      ? request.error
      : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) {
          request.reset();
          setMessage("");
        }
        onOpenChange(o);
      }}
      onCloseAutoFocus={onCloseAutoFocus}
      title={`Request to join the ${team.name} Team`}
      description="One of its Team owners approves or denies it. As a Team member, you can edit its Notes and get its notification emails."
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            loading={request.isPending}
            loadingLabel="Sending…"
          >
            Send request
          </Button>
        </>
      }
    >
      <form
        id={formId}
        aria-label={`Request to join the ${team.name} Team`}
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          request.mutate();
        }}
      >
        <Field label="Message (optional)" help="Why you want to join, for its Team owners.">
          <Textarea
            rows={3}
            maxLength={MEMBERSHIP_REQUEST_MESSAGE_MAX_LENGTH}
            value={message}
            onChange={(e) => {
              setMessage(e.target.value);
            }}
          />
        </Field>
        {refused ? (
          <Callout tone="warning" role="alert">
            <p>{refused.message}</p>
          </Callout>
        ) : (
          <ErrorAlert error={request.error} />
        )}
      </form>
    </Dialog>
  );
}
