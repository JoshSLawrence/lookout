import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { ApiError, type AppRegistration, type ClaimRequest, type Team } from "../api/client";
import {
  cancelClaimRequest,
  claimAppRegistration,
  createClaimRequest,
  meQuery,
  releaseAppRegistration,
  teamsQuery,
} from "../api/queries";
import { Button, ErrorAlert, Notice, Time, inputStyles } from "./ui";

/** The longest a justification may be, as the API allows. */
export const JUSTIFICATION_MAX_LENGTH = 2000;

/**
 * A Rotation binding that releasing an app registration deletes. Releasing
 * lists them first; until the Rotation bindings slice adds them, there are
 * none.
 */
export interface BindingToDelete {
  id: string;
  name: string;
}

/** Whether a Team may claim, or request, the app registration now. */
function canBeClaimed(app: AppRegistration): boolean {
  return !app.teamId && !app.isEntraConnection && !app.isMailConnection && !app.deletedInEntraAt;
}

/** After a claim changes, reload what shows claims. */
function useReloadClaims(orgSlug: string) {
  const queryClient = useQueryClient();
  return async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] }),
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "claim-requests"] }),
    ]);
  };
}

type Mode = "claim" | "request" | "release" | null;

/**
 * Claim, Request and Release for one app registration, each opening a
 * small form: claiming picks a Team, requesting adds a justification, and
 * releasing asks to confirm, listing the Rotation bindings it deletes.
 * Only what the signed-in Account may do is offered: claiming and
 * requesting for the Teams it can manage, and releasing a Team's it can
 * manage.
 */
export function ClaimActions({
  orgSlug,
  app,
  bindings = [],
}: {
  orgSlug: string;
  app: AppRegistration;
  bindings?: BindingToDelete[];
}) {
  const teams = useQuery(teamsQuery(orgSlug));
  const [mode, setMode] = useState<Mode>(null);
  const [teamId, setTeamId] = useState("");
  const [message, setMessage] = useState<string | null>(null);
  const manageable = (teams.data ?? []).filter((t) => t.canManage);
  const claimingTeam = app.teamId ? teams.data?.find((t) => t.id === app.teamId) : undefined;

  const open = (m: Mode) => {
    setMessage(null);
    setMode(m);
    const first = manageable.at(0);
    if (!teamId && first) setTeamId(first.id);
  };
  const done = (text: string) => {
    setMode(null);
    setMessage(text);
  };

  const claimable = canBeClaimed(app) && manageable.length > 0;
  const releasable = !!claimingTeam?.canManage;
  if (!claimable && !releasable && !message) return null;

  return (
    <div className="text-sm">
      <div className="flex flex-wrap gap-2">
        {claimable && (
          <>
            <Button
              variant="primary"
              aria-label={`Claim ${app.displayName}`}
              aria-expanded={mode === "claim"}
              onClick={() => {
                open("claim");
              }}
            >
              Claim
            </Button>
            <Button
              aria-label={`Request ${app.displayName}`}
              aria-expanded={mode === "request"}
              onClick={() => {
                open("request");
              }}
            >
              Request
            </Button>
          </>
        )}
        {releasable && (
          <Button
            variant="danger"
            aria-label={`Release ${app.displayName}`}
            aria-expanded={mode === "release"}
            onClick={() => {
              open("release");
            }}
          >
            Release
          </Button>
        )}
      </div>
      {message && (
        <p role="status" className="mt-2 text-green-800">
          {message}
        </p>
      )}
      {mode === "claim" && (
        <ClaimForm
          orgSlug={orgSlug}
          app={app}
          teams={manageable}
          teamId={teamId}
          setTeamId={setTeamId}
          onDone={done}
          onRequestInstead={() => {
            setMode("request");
          }}
          onCancel={() => {
            setMode(null);
          }}
        />
      )}
      {mode === "request" && (
        <RequestForm
          orgSlug={orgSlug}
          app={app}
          teams={manageable}
          teamId={teamId}
          setTeamId={setTeamId}
          onDone={done}
          onCancel={() => {
            setMode(null);
          }}
        />
      )}
      {mode === "release" && claimingTeam && (
        <ReleaseForm
          orgSlug={orgSlug}
          app={app}
          team={claimingTeam}
          bindings={bindings}
          onDone={done}
          onCancel={() => {
            setMode(null);
          }}
        />
      )}
    </div>
  );
}

function TeamSelect({
  teams,
  teamId,
  setTeamId,
}: {
  teams: Team[];
  teamId: string;
  setTeamId: (id: string) => void;
}) {
  return (
    <label className="flex flex-col gap-1 text-xs font-medium text-stone-600">
      Team
      <select
        required
        value={teamId}
        onChange={(e) => {
          setTeamId(e.target.value);
        }}
        className={inputStyles}
      >
        {teams.map((t) => (
          <option key={t.id} value={t.id}>
            {t.name}
          </option>
        ))}
      </select>
    </label>
  );
}

const formStyles = "mt-3 flex flex-col gap-3 rounded-md border border-stone-200 bg-white p-4";

function ClaimForm({
  orgSlug,
  app,
  teams,
  teamId,
  setTeamId,
  onDone,
  onRequestInstead,
  onCancel,
}: {
  orgSlug: string;
  app: AppRegistration;
  teams: Team[];
  teamId: string;
  setTeamId: (id: string) => void;
  onDone: (message: string) => void;
  onRequestInstead: () => void;
  onCancel: () => void;
}) {
  const reload = useReloadClaims(orgSlug);
  const claim = useMutation({
    mutationFn: () => claimAppRegistration(orgSlug, app.id, teamId),
    onSuccess: async (result) => {
      await reload();
      const team = teams.find((t) => t.id === teamId)?.name ?? "the Team";
      const how =
        result.method === "entraOwner" ? " directly, as one of its Entra owners" : " directly";
      onDone(
        `Claimed ${app.displayName} for ${team}${how}.` +
          (result.ownerCheck.message ? ` ${result.ownerCheck.message}` : ""),
      );
    },
  });
  const notOwner =
    claim.error instanceof ApiError && claim.error.code === "not_entra_owner" ? claim.error : null;
  return (
    <form
      aria-label={`Claim ${app.displayName}`}
      className={formStyles}
      onSubmit={(e) => {
        e.preventDefault();
        claim.mutate();
      }}
    >
      <p className="text-stone-600">
        Team owners claim directly if they’re one of its Entra owners, which Lookout checks with
        Entra now. Organization admins can claim for any Team.
      </p>
      <TeamSelect teams={teams} teamId={teamId} setTeamId={setTeamId} />
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" disabled={claim.isPending || !teamId}>
          {claim.isPending ? "Claiming…" : "Claim for this Team"}
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
      {notOwner ? (
        <Notice>
          {notOwner.message}{" "}
          <button
            type="button"
            onClick={onRequestInstead}
            className="font-medium text-orange-700 underline"
          >
            Request it instead
          </button>
        </Notice>
      ) : (
        <ErrorAlert error={claim.error} />
      )}
    </form>
  );
}

function RequestForm({
  orgSlug,
  app,
  teams,
  teamId,
  setTeamId,
  onDone,
  onCancel,
}: {
  orgSlug: string;
  app: AppRegistration;
  teams: Team[];
  teamId: string;
  setTeamId: (id: string) => void;
  onDone: (message: string) => void;
  onCancel: () => void;
}) {
  const reload = useReloadClaims(orgSlug);
  const [justification, setJustification] = useState("");
  const request = useMutation({
    mutationFn: () => createClaimRequest(orgSlug, app.id, teamId, justification),
    onSuccess: async (r) => {
      await reload();
      onDone(
        `Requested ${app.displayName} for ${r.team.name}. Organization admins will approve or deny it, and the Team’s owners will be emailed.`,
      );
    },
  });
  return (
    <form
      aria-label={`Request ${app.displayName}`}
      className={formStyles}
      onSubmit={(e) => {
        e.preventDefault();
        request.mutate();
      }}
    >
      <p className="text-stone-600">
        If you aren’t one of its Entra owners, ask the Organization admins to let your Team claim
        it.
      </p>
      <TeamSelect teams={teams} teamId={teamId} setTeamId={setTeamId} />
      <label className="flex flex-col gap-1 text-xs font-medium text-stone-600">
        Justification
        <textarea
          required
          rows={3}
          maxLength={JUSTIFICATION_MAX_LENGTH}
          value={justification}
          onChange={(e) => {
            setJustification(e.target.value);
          }}
          className={inputStyles}
        />
      </label>
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          variant="primary"
          disabled={request.isPending || !teamId || !justification.trim()}
        >
          {request.isPending ? "Submitting…" : "Submit claim request"}
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
      <ErrorAlert error={request.error} />
    </form>
  );
}

function ReleaseForm({
  orgSlug,
  app,
  team,
  bindings,
  onDone,
  onCancel,
}: {
  orgSlug: string;
  app: AppRegistration;
  team: Team;
  bindings: BindingToDelete[];
  onDone: (message: string) => void;
  onCancel: () => void;
}) {
  const reload = useReloadClaims(orgSlug);
  const release = useMutation({
    mutationFn: () => releaseAppRegistration(orgSlug, app.id),
    onSuccess: async () => {
      await reload();
      onDone(`Released ${app.displayName}. It’s unclaimed now.`);
    },
  });
  return (
    <form
      aria-label={`Release ${app.displayName}`}
      className={formStyles}
      onSubmit={(e) => {
        e.preventDefault();
        release.mutate();
      }}
    >
      <p className="text-stone-800">
        Release {app.displayName} from {team.name}? Nothing changes in Entra or Key Vault, and its
        Notes stay.
      </p>
      {bindings.length === 0 ? (
        <p className="text-stone-600">It has no Rotation bindings, so releasing deletes none.</p>
      ) : (
        <div>
          <p className="text-stone-800">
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
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="danger" disabled={release.isPending}>
          {release.isPending ? "Releasing…" : "Release"}
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
      <ErrorAlert error={release.error} />
    </form>
  );
}

/**
 * The pending claim requests for an app registration that the signed-in
 * Account may see, each cancellable by whoever submitted it.
 */
export function PendingClaimRequests({
  orgSlug,
  requests,
}: {
  orgSlug: string;
  requests: ClaimRequest[];
}) {
  const me = useQuery(meQuery);
  const reload = useReloadClaims(orgSlug);
  const cancel = useMutation({
    mutationFn: (id: string) => cancelClaimRequest(orgSlug, id),
    onSuccess: reload,
  });
  if (requests.length === 0) return null;
  return (
    <section aria-labelledby="claim-requests-heading" className="mt-6">
      <h3 id="claim-requests-heading" className="text-base font-semibold text-stone-900">
        Pending claim requests
      </h3>
      <ul className="mt-2 space-y-2 text-sm">
        {requests.map((r) => (
          <li key={r.id} className="rounded-md border border-stone-200 p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium text-stone-900">{r.team.name}</span>
              <span className="text-stone-600">
                requested by {r.requestedBy?.displayName ?? "a former member"} on{" "}
                <Time at={r.createdAt} />
              </span>
              {r.requestedBy?.id === me.data?.account.id && (
                <Button
                  className="ml-auto"
                  disabled={cancel.isPending}
                  aria-label={`Cancel the claim request of ${r.team.name}`}
                  onClick={() => {
                    cancel.mutate(r.id);
                  }}
                >
                  Cancel request
                </Button>
              )}
            </div>
            <p className="mt-1 whitespace-pre-wrap text-stone-800">{r.justification}</p>
          </li>
        ))}
      </ul>
      <ErrorAlert error={cancel.error} />
    </section>
  );
}
