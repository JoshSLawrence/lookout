import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useState, type ReactNode } from "react";

import type {
  Subscription,
  SubscriptionEventKind,
  SubscriptionRequest,
  SubscriptionRule,
} from "../api/client";
import {
  appRegistrationQuery,
  appRegistrationSearchQuery,
  deleteSubscription,
  entraTenantsQuery,
  mySubscriptionsQuery,
  saveSubscription,
  subscriptionPreviewQuery,
  teamSubscriptionsQuery,
  teamsQuery,
} from "../api/queries";
import {
  MAX_APP_REGISTRATION_NAME_PATTERN,
  MAX_TEAM_NAME_PATTERN,
  allEventKinds,
  describeMatches,
  describeRule,
  eventKindName,
  subscriptionEventKinds,
  unmappedFilterReason,
  type UnmappedFilter,
} from "../subscriptions";
import { Badge, Button, ConfirmDialog, ErrorAlert, Loading, Notice, inputStyles } from "./ui";

/** How long the match count waits for typing to pause. */
const PREVIEW_DEBOUNCE_MS = 300;

/** A new Subscription to open the form with. */
export interface NewSubscription {
  eventKinds: SubscriptionEventKind[];
  rule: SubscriptionRule;
  /** Master list filters the rule couldn't express, to explain. */
  unmapped?: UnmappedFilter[];
}

/**
 * A Subscriber's Subscriptions, each with what its rule matches now, and the
 * form that creates and edits them: the signed-in Account's own, or, with
 * teamId, a Team's.
 */
export function SubscriptionsPanel({
  orgSlug,
  teamId,
  start,
  onStarted,
}: {
  orgSlug: string;
  teamId?: string;
  /** A new Subscription to open the form with, such as from a Subscribe shortcut. */
  start?: NewSubscription;
  /** Called once the form has taken start, or been closed. */
  onStarted?: () => void;
}) {
  const list = useQuery(
    teamId === undefined ? mySubscriptionsQuery(orgSlug) : teamSubscriptionsQuery(orgSlug, teamId),
  );
  const queryClient = useQueryClient();
  // "new", a Subscription's ID, or nothing.
  const [editing, setEditing] = useState<string | null>(start ? "new" : null);
  const [draft, setDraft] = useState<NewSubscription | undefined>(start);
  const [lastStart, setLastStart] = useState(start);
  if (start !== lastStart) {
    // A new shortcut while the page is open.
    setLastStart(start);
    if (start) {
      setDraft(start);
      setEditing("new");
    }
  }
  const [saved, setSaved] = useState<string | null>(null);

  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "subscriptions"] });
  const close = () => {
    setEditing(null);
    setDraft(undefined);
    onStarted?.();
  };
  const save = useMutation({
    mutationFn: ({ body, id }: { body: SubscriptionRequest; id?: string }) =>
      saveSubscription(orgSlug, body, { teamId, subscriptionId: id }),
    onSuccess: async (_, { id }) => {
      setSaved(id ? "Saved the Subscription." : "Subscribed.");
      close();
      await refresh();
    },
  });
  const remove = useMutation({
    mutationFn: (id: string) => deleteSubscription(orgSlug, id, teamId),
    onSuccess: async () => {
      setSaved("Deleted the Subscription.");
      await refresh();
    },
  });

  return (
    <div>
      {saved && (
        <p role="status" className="mt-2 text-sm text-green-800">
          {saved}
        </p>
      )}
      <ErrorAlert error={list.error ?? remove.error} />
      {list.isPending && <Loading />}
      {list.data?.length === 0 && editing !== "new" && (
        <p className="mt-2 text-sm text-stone-500">
          {teamId === undefined
            ? "You have no Subscriptions here yet."
            : "This Team has no Subscriptions yet."}
        </p>
      )}
      <ul className="mt-2 space-y-3" aria-label="Subscriptions">
        {list.data?.map((sub, i) =>
          editing === sub.id ? (
            <li key={sub.id}>
              <SubscriptionForm
                orgSlug={orgSlug}
                label={`Edit Subscription ${String(i + 1)}`}
                initial={{ eventKinds: sub.eventKinds, rule: sub.rule }}
                names={sub.names}
                submitLabel="Save"
                pending={save.isPending}
                error={save.error}
                onSubmit={(body) => {
                  save.mutate({ body, id: sub.id });
                }}
                onCancel={close}
              />
            </li>
          ) : (
            <SubscriptionCard
              key={sub.id}
              sub={sub}
              label={`Subscription ${String(i + 1)}`}
              busy={remove.isPending}
              onEdit={() => {
                save.reset();
                setSaved(null);
                setEditing(sub.id);
              }}
              onDelete={() => {
                setSaved(null);
                remove.mutate(sub.id);
              }}
            />
          ),
        )}
      </ul>
      {editing === "new" ? (
        <div className="mt-4">
          {draft?.unmapped && draft.unmapped.length > 0 && (
            <Notice>
              Some of the master list’s filters can’t be part of a Subscription, so this one leaves
              them out:
              <ul className="mt-2 list-disc space-y-1 pl-5">
                {draft.unmapped.map((k) => (
                  <li key={k}>{unmappedFilterReason[k]}</li>
                ))}
              </ul>
            </Notice>
          )}
          <SubscriptionForm
            orgSlug={orgSlug}
            label="New Subscription"
            initial={draft ?? { eventKinds: allEventKinds, rule: {} }}
            names={{}}
            submitLabel="Subscribe"
            pending={save.isPending}
            error={save.error}
            onSubmit={(body) => {
              save.mutate({ body });
            }}
            onCancel={close}
          />
        </div>
      ) : (
        <Button
          variant="primary"
          className="mt-4"
          onClick={() => {
            save.reset();
            setSaved(null);
            setDraft(undefined);
            setEditing("new");
          }}
        >
          New Subscription
        </Button>
      )}
    </div>
  );
}

function SubscriptionCard({
  sub,
  label,
  busy,
  onEdit,
  onDelete,
}: {
  sub: Subscription;
  label: string;
  busy: boolean;
  onEdit: () => void;
  onDelete: () => void;
}) {
  return (
    <li aria-label={label} className="rounded-md border border-stone-200 p-4 text-sm">
      <div className="flex flex-wrap gap-1">
        {sub.eventKinds.map((k) => (
          <Badge key={k}>{eventKindName[k]}</Badge>
        ))}
      </div>
      <ul className="mt-2 space-y-0.5 text-stone-800">
        {describeRule(sub.rule, sub.names).map((line) => (
          <li key={line}>{line}</li>
        ))}
      </ul>
      <p className="mt-2 text-stone-600">{describeMatches(sub.matchCount, sub.matches)}.</p>
      <div className="mt-3 flex gap-2">
        <Button disabled={busy} onClick={onEdit} aria-label={`Edit ${label}`}>
          Edit
        </Button>
        <ConfirmDialog
          label="Delete"
          confirmLabel={`Delete ${label}`}
          description="No one gets emails from it any more. You can’t undo this."
          disabled={busy}
          onConfirm={onDelete}
        />
      </div>
    </li>
  );
}

type Mode = "any" | "chosen" | "pattern";

function initialMode(ids: string[] | undefined, pattern: string | undefined): Mode {
  if (ids && ids.length > 0) return "chosen";
  if (pattern) return "pattern";
  return "any";
}

function Fieldset({ legend, children }: { legend: string; children: ReactNode }) {
  return (
    <fieldset className="rounded-md border border-stone-200 p-3">
      <legend className="px-1 text-xs font-medium text-stone-600">{legend}</legend>
      {children}
    </fieldset>
  );
}

function Choice({
  name,
  checked,
  onChange,
  children,
}: {
  name: string;
  checked: boolean;
  onChange: () => void;
  children: ReactNode;
}) {
  return (
    <label className="mr-4 inline-flex items-center gap-1.5 text-sm text-stone-800">
      <input type="radio" name={name} checked={checked} onChange={onChange} />
      {children}
    </label>
  );
}

/** Waits for value to stop changing for ms before returning it. */
function useDebounced<T>(value: T, ms: number): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => {
      setSettled(value);
    }, ms);
    return () => {
      clearTimeout(timer);
    };
  }, [value, ms]);
  return settled;
}

/**
 * The event kinds and rule of a Subscription, with a live count of what the
 * rule matches now.
 */
export function SubscriptionForm({
  orgSlug,
  label,
  initial,
  names,
  submitLabel,
  pending,
  error,
  onSubmit,
  onCancel,
}: {
  orgSlug: string;
  label: string;
  initial: { eventKinds: SubscriptionEventKind[]; rule: SubscriptionRule };
  /** Names of what the rule names, by ID, as the API gave them. */
  names: Record<string, string>;
  submitLabel: string;
  pending: boolean;
  error: Error | null;
  onSubmit: (body: SubscriptionRequest) => void;
  onCancel: () => void;
}) {
  const id = useId();
  const r = initial.rule;
  const [kinds, setKinds] = useState<SubscriptionEventKind[]>(initial.eventKinds);
  const [tenantIds, setTenantIds] = useState<string[]>(r.entraTenantIds ?? []);
  const [teamMode, setTeamMode] = useState<Mode>(initialMode(r.teamIds, r.teamNamePattern));
  const [teamIds, setTeamIds] = useState<string[]>(r.teamIds ?? []);
  const [teamPattern, setTeamPattern] = useState(r.teamNamePattern ?? "");
  const [appMode, setAppMode] = useState<Mode>(
    initialMode(r.appRegistrationIds, r.appRegistrationNamePattern),
  );
  const [appIds, setAppIds] = useState<string[]>(r.appRegistrationIds ?? []);
  const [appPattern, setAppPattern] = useState(r.appRegistrationNamePattern ?? "");
  const [managed, setManaged] = useState<boolean | undefined>(r.managed);
  const [clientSecret, setClientSecret] = useState(r.clientSecret);
  const [appSearch, setAppSearch] = useState("");

  const tenants = useQuery(entraTenantsQuery(orgSlug));
  const teams = useQuery(teamsQuery(orgSlug));
  const found = useQuery(appRegistrationSearchQuery(orgSlug, useDebounced(appSearch.trim(), 300)));
  // The names of chosen app registrations, and of the client secret, that
  // the API hasn't given.
  const toLookUp = [
    ...new Set([
      ...appIds.filter((a) => !(a in names)),
      ...(clientSecret && !(clientSecret.keyId in names) ? [clientSecret.appRegistrationId] : []),
    ]),
  ];
  const lookedUp = useQueries({
    queries: toLookUp.map((a) => ({ ...appRegistrationQuery(orgSlug, a), retry: false })),
  });
  const allNames: Record<string, string> = { ...names };
  for (const t of tenants.data ?? []) allNames[t.tenantId] = t.displayName;
  for (const t of teams.data ?? []) allNames[t.id] = t.name;
  for (const q of lookedUp) {
    const a = q.data?.appRegistration;
    if (!a) continue;
    allNames[a.id] = a.displayName;
    for (const s of a.clientSecrets) {
      if (s.keyId === clientSecret?.keyId) allNames[s.keyId] = s.displayName ?? "";
    }
  }
  for (const a of found.data ?? []) allNames[a.id] = a.displayName;

  const rule: SubscriptionRule = {};
  if (tenantIds.length > 0) rule.entraTenantIds = tenantIds;
  if (teamMode === "chosen" && teamIds.length > 0) rule.teamIds = teamIds;
  if (teamMode === "pattern" && teamPattern.trim()) rule.teamNamePattern = teamPattern.trim();
  if (appMode === "chosen" && appIds.length > 0) rule.appRegistrationIds = appIds;
  if (appMode === "pattern" && appPattern.trim()) {
    rule.appRegistrationNamePattern = appPattern.trim();
  }
  if (managed !== undefined) rule.managed = managed;
  if (clientSecret) rule.clientSecret = clientSecret;
  // Compared as text, so an unchanged rule settles.
  const settledRule = JSON.parse(
    useDebounced(JSON.stringify(rule), PREVIEW_DEBOUNCE_MS),
  ) as SubscriptionRule;
  const preview = useQuery(subscriptionPreviewQuery(orgSlug, settledRule));

  const toggle = <T,>(list: T[], v: T) =>
    list.includes(v) ? list.filter((x) => x !== v) : [...list, v];
  const noKinds = kinds.length === 0;

  return (
    <form
      aria-label={label}
      className="space-y-4 rounded-md border border-stone-300 p-4"
      onSubmit={(e) => {
        e.preventDefault();
        // In the order the API keeps them.
        onSubmit({ eventKinds: allEventKinds.filter((k) => kinds.includes(k)), rule });
      }}
    >
      <h3 className="text-base font-semibold text-stone-900">{label}</h3>
      <Fieldset legend="Events">
        {[true, false].map((m) => (
          <div key={String(m)} className="mt-1">
            <p className="text-xs text-stone-500">
              {m ? "About managed client secrets" : "About unmanaged client secrets"}
            </p>
            <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
              {subscriptionEventKinds
                .filter((k) => k.managed === m)
                .map((k) => (
                  <label key={k.kind} className="inline-flex items-center gap-1.5 text-sm">
                    <input
                      type="checkbox"
                      checked={kinds.includes(k.kind)}
                      onChange={() => {
                        setKinds(toggle(kinds, k.kind));
                      }}
                    />
                    {k.label}
                  </label>
                ))}
            </div>
          </div>
        ))}
        {noKinds && <p className="mt-2 text-xs text-red-700">Choose at least one event.</p>}
      </Fieldset>

      <p className="text-sm text-stone-600">
        Every criterion you set must match. In a pattern, * matches anything, and case doesn’t
        matter.
      </p>

      <Fieldset legend="Entra tenants">
        {tenants.data?.length === 0 && <p className="text-sm text-stone-500">None registered.</p>}
        <div className="flex flex-wrap gap-x-4 gap-y-1">
          {tenants.data?.map((t) => (
            <label key={t.tenantId} className="inline-flex items-center gap-1.5 text-sm">
              <input
                type="checkbox"
                checked={tenantIds.includes(t.tenantId)}
                onChange={() => {
                  setTenantIds(toggle(tenantIds, t.tenantId));
                }}
              />
              {t.displayName}
            </label>
          ))}
        </div>
        <p className="mt-1 text-xs text-stone-500">None checked means any Entra tenant.</p>
      </Fieldset>

      <Fieldset legend="Team">
        <Choice
          name={`${id}-team`}
          checked={teamMode === "any"}
          onChange={() => {
            setTeamMode("any");
          }}
        >
          Any
        </Choice>
        <Choice
          name={`${id}-team`}
          checked={teamMode === "chosen"}
          onChange={() => {
            setTeamMode("chosen");
          }}
        >
          These Teams
        </Choice>
        <Choice
          name={`${id}-team`}
          checked={teamMode === "pattern"}
          onChange={() => {
            setTeamMode("pattern");
          }}
        >
          Name pattern
        </Choice>
        {teamMode === "chosen" && (
          <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1">
            {teams.data?.map((t) => (
              <label key={t.id} className="inline-flex items-center gap-1.5 text-sm">
                <input
                  type="checkbox"
                  checked={teamIds.includes(t.id)}
                  onChange={() => {
                    setTeamIds(toggle(teamIds, t.id));
                  }}
                />
                {t.name}
              </label>
            ))}
          </div>
        )}
        {teamMode === "pattern" && (
          <label className="mt-2 flex flex-col gap-1 text-xs font-medium text-stone-600">
            Team name pattern
            <input
              value={teamPattern}
              maxLength={MAX_TEAM_NAME_PATTERN}
              placeholder="payments-*"
              onChange={(e) => {
                setTeamPattern(e.target.value);
              }}
              className={`${inputStyles} w-64`}
            />
          </label>
        )}
      </Fieldset>

      <Fieldset legend="App registration">
        <Choice
          name={`${id}-app`}
          checked={appMode === "any"}
          onChange={() => {
            setAppMode("any");
          }}
        >
          Any
        </Choice>
        <Choice
          name={`${id}-app`}
          checked={appMode === "chosen"}
          onChange={() => {
            setAppMode("chosen");
          }}
        >
          These app registrations
        </Choice>
        <Choice
          name={`${id}-app`}
          checked={appMode === "pattern"}
          onChange={() => {
            setAppMode("pattern");
          }}
        >
          Name pattern
        </Choice>
        {appMode === "chosen" && (
          <div className="mt-2 space-y-2">
            <ul className="space-y-1" aria-label="Chosen app registrations">
              {appIds.map((a) => (
                <li key={a} className="flex items-center gap-2 text-sm">
                  {allNames[a] ?? a}
                  <Button
                    aria-label={`Remove ${allNames[a] ?? a}`}
                    onClick={() => {
                      setAppIds(appIds.filter((x) => x !== a));
                    }}
                  >
                    Remove
                  </Button>
                </li>
              ))}
            </ul>
            <label className="flex flex-col gap-1 text-xs font-medium text-stone-600">
              Find an app registration
              <input
                type="search"
                value={appSearch}
                maxLength={200}
                onChange={(e) => {
                  setAppSearch(e.target.value);
                }}
                className={`${inputStyles} w-64`}
              />
            </label>
            {appSearch.trim() !== "" && (
              <ul className="space-y-1">
                {found.data
                  ?.filter((a) => !appIds.includes(a.id))
                  .map((a) => (
                    <li key={a.id}>
                      <Button
                        onClick={() => {
                          setAppIds([...appIds, a.id]);
                        }}
                      >
                        Add {a.displayName}
                      </Button>
                    </li>
                  ))}
              </ul>
            )}
          </div>
        )}
        {appMode === "pattern" && (
          <label className="mt-2 flex flex-col gap-1 text-xs font-medium text-stone-600">
            App registration name pattern
            <input
              value={appPattern}
              maxLength={MAX_APP_REGISTRATION_NAME_PATTERN}
              placeholder="*-prod"
              onChange={(e) => {
                setAppPattern(e.target.value);
              }}
              className={`${inputStyles} w-64`}
            />
          </label>
        )}
      </Fieldset>

      <label className="flex flex-col gap-1 text-xs font-medium text-stone-600">
        Managed or unmanaged
        <select
          value={managed === undefined ? "any" : managed ? "yes" : "no"}
          onChange={(e) => {
            const v = e.target.value;
            setManaged(v === "yes" ? true : v === "no" ? false : undefined);
          }}
          className={`${inputStyles} w-64`}
        >
          <option value="any">Either</option>
          <option value="yes">Managed: a Team claims it</option>
          <option value="no">Unmanaged: no Team claims it</option>
        </select>
      </label>

      {clientSecret && (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span>
            Only the client secret {allNames[clientSecret.keyId] || clientSecret.keyId} of{" "}
            {allNames[clientSecret.appRegistrationId] ?? clientSecret.appRegistrationId}
          </span>
          <Button
            onClick={() => {
              setClientSecret(undefined);
            }}
          >
            Any client secret
          </Button>
        </div>
      )}

      <p role="status" className="text-sm text-stone-700">
        {preview.data
          ? `${describeMatches(preview.data.matchCount, preview.data.matches)}.`
          : preview.isError
            ? ""
            : "Counting…"}
      </p>
      <ErrorAlert error={preview.error} />
      <p className="text-xs text-stone-500">
        Lookout checks the rule each time an event happens, so app registrations that match later
        are covered too.
      </p>
      <ErrorAlert error={error} />
      <div className="flex gap-2">
        <button
          type="submit"
          disabled={pending || noKinds}
          className="rounded-md bg-orange-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-orange-700 disabled:opacity-50"
        >
          {submitLabel}
        </button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}
