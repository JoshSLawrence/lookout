import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { BellOff, Pencil, Plus, Trash2, X } from "lucide-react";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";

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
  teamQuery,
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
import { TeamSearch } from "./TeamSearch";
import {
  ActionGroup,
  Button,
  Callout,
  ConfirmDialog,
  EmptyState,
  ErrorAlert,
  Field,
  Highlight,
  Input,
  Loading,
  Notice,
  Pill,
  Section,
  Select,
  Skeleton,
} from "./ui";
import { controlMotion, cx } from "./ui/styles";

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
 * The signed-in Account's own Subscriptions, each with what its rule matches
 * now, and the form that creates and edits them. Creating one is the
 * section's action, or the empty list's while there are none.
 */
export function SubscriptionsSection({
  orgSlug,
  start,
  onStarted,
}: {
  orgSlug: string;
  /** A new Subscription to open the form with, such as from a Subscribe shortcut. */
  start?: NewSubscription;
  /** Called once the form has taken start, or been closed. */
  onStarted?: () => void;
}) {
  const list = useQuery(mySubscriptionsQuery(orgSlug));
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
  // Where focus goes once a form opens, or closes: into the form, then
  // back to what opened it, New Subscription or that Subscription's Edit.
  const section = useRef<HTMLDivElement>(null);
  const createButton = useRef<HTMLButtonElement>(null);
  const editButtons = useRef(new Map<string, HTMLButtonElement>());
  const focusNext = useRef<"form" | "button" | { edit: string } | null>(null);
  /** The open form's first field, if a form is open. */
  const formField = () => section.current?.querySelector<HTMLElement>("form input") ?? null;
  useEffect(() => {
    const next = focusNext.current;
    focusNext.current = null;
    if (next === "form" && editing !== null) {
      formField()?.focus();
    } else if (next === "button") {
      createButton.current?.focus();
    } else if (next !== null && typeof next === "object") {
      (editButtons.current.get(next.edit) ?? createButton.current)?.focus();
    }
  }, [editing]);
  const close = () => {
    if (editing === "new") focusNext.current = "button";
    else if (editing !== null) focusNext.current = { edit: editing };
    setEditing(null);
    setDraft(undefined);
    onStarted?.();
  };
  const save = useMutation({
    mutationFn: ({ body, id }: { body: SubscriptionRequest; id?: string }) =>
      saveSubscription(orgSlug, body, id),
    onSuccess: async (_, { id }) => {
      // The list first, so that the button focus returns to stays.
      await refresh();
      setSaved(id ? "Saved the Subscription." : "Subscribed.");
      close();
    },
  });
  // Once one is deleted, and the list has it no more, focus goes from the
  // section's heading, where the confirm dialog left it, to the Edit of the
  // Subscription after it, or else New Subscription. While a form is open,
  // the one after it may be that form, and New Subscription is gone, so it
  // goes to the open form's first field, or else the Edit of the one before
  // it. The IDs of those after and before it, or null.
  const afterDelete = useRef<{ next: string | null; previous: string | null } | undefined>(
    undefined,
  );
  const remove = useMutation({
    mutationFn: (id: string) => deleteSubscription(orgSlug, id),
    onSuccess: async () => {
      setSaved("Deleted the Subscription.");
      await refresh();
    },
    onError: () => {
      // It's still listed, and focus stays on the heading, by the error.
      afterDelete.current = undefined;
    },
  });
  useEffect(() => {
    if (!remove.isSuccess) return;
    const around = afterDelete.current;
    afterDelete.current = undefined;
    if (around === undefined) return;
    const edit = (id: string | null) => (id === null ? null : editButtons.current.get(id));
    (edit(around.next) ?? createButton.current ?? formField() ?? edit(around.previous))?.focus();
    // Each delete, even one that's done before a render shows it pending.
  }, [remove.isSuccess, remove.submittedAt]);

  const create = (
    <Button
      ref={createButton}
      variant="primary"
      size="sm"
      icon={Plus}
      onClick={() => {
        save.reset();
        setSaved(null);
        setDraft(undefined);
        focusNext.current = "form";
        setEditing("new");
      }}
    >
      New Subscription
    </Button>
  );
  const empty = list.data?.length === 0;

  return (
    <Section
      title="Your Subscriptions"
      description="Each emails you about the events and app registrations you choose, as they happen."
      // While a form is open, its submit is the one primary: New
      // Subscription waits until it closes, rather than drop its changes.
      actions={!list.isPending && !empty && editing === null ? create : undefined}
    >
      <div ref={section} className="flex flex-col gap-4">
        {saved && (
          <Callout tone="success" role="status">
            {saved}
          </Callout>
        )}
        <ErrorAlert error={list.error ?? remove.error} />
        {list.isPending && <Loading />}
        {empty && editing !== "new" && (
          <EmptyState icon={BellOff} title="No Subscriptions yet" action={create}>
            Create one to be emailed about the app registrations you choose, whoever claims them.
          </EmptyState>
        )}
        {editing === "new" && (
          <div>
            {draft?.unmapped && draft.unmapped.length > 0 && (
              <Notice>
                Some of the master list’s filters can’t be part of a Subscription, so this one
                leaves them out:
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
        )}
        <ul className="flex flex-col gap-3 empty:hidden" aria-label="Subscriptions">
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
                editRef={(el) => {
                  if (el) editButtons.current.set(sub.id, el);
                  else editButtons.current.delete(sub.id);
                }}
                onEdit={() => {
                  save.reset();
                  setSaved(null);
                  focusNext.current = "form";
                  setEditing(sub.id);
                }}
                onDelete={() => {
                  setSaved(null);
                  afterDelete.current = {
                    next: list.data[i + 1]?.id ?? null,
                    previous: list.data[i - 1]?.id ?? null,
                  };
                  remove.mutate(sub.id);
                }}
              />
            ),
          )}
        </ul>
      </div>
    </Section>
  );
}

function SubscriptionCard({
  sub,
  label,
  busy,
  editRef,
  onEdit,
  onDelete,
}: {
  sub: Subscription;
  label: string;
  busy: boolean;
  /** The Edit button, which focus goes back to once its form closes. */
  editRef: (el: HTMLButtonElement | null) => void;
  onEdit: () => void;
  onDelete: () => void;
}) {
  return (
    <li
      aria-label={label}
      className="rounded-lg border border-border bg-surface px-[18px] py-4 shadow-sm"
    >
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
        <div className="min-w-0 flex-[1_1_320px]">
          <ul aria-label="Events" className="flex flex-wrap gap-1.5">
            {sub.eventKinds.map((k) => (
              <li key={k}>
                <Pill tone="accent">{eventKindName[k]}</Pill>
              </li>
            ))}
          </ul>
          <ul className="mt-3 flex flex-col gap-0.5 text-[13.5px]">
            {describeRule(sub.rule, sub.names).map((line) => (
              <li key={line}>{line}</li>
            ))}
          </ul>
          <p className="mt-2 text-sm text-fg-2">{describeMatches(sub.matchCount, sub.matches)}.</p>
        </div>
        <ActionGroup>
          <Button
            ref={editRef}
            size="sm"
            icon={Pencil}
            disabled={busy}
            onClick={onEdit}
            aria-label={`Edit ${label}`}
          >
            Edit
          </Button>
          <ConfirmDialog
            label="Delete"
            size="sm"
            icon={Trash2}
            confirmLabel={`Delete ${label}`}
            description="No one gets emails from it any more. You can’t undo this."
            disabled={busy}
            onConfirm={onDelete}
          />
        </ActionGroup>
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
    <fieldset className="min-w-0 rounded-md border border-border px-3.5 pt-1.5 pb-3.5">
      <legend className="px-1 text-xs font-medium text-fg-2">{legend}</legend>
      {children}
    </fieldset>
  );
}

/**
 * A checkbox as a chip, for one of several choices. Only the checked ones
 * are highlighted, and each keeps its checkbox, so it isn't told by colour alone.
 */
function ToggleChip({
  checked,
  onChange,
  children,
}: {
  checked: boolean;
  onChange: () => void;
  children: ReactNode;
}) {
  return (
    <label
      className={cx(
        "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-pill border pr-2.5 pl-2 text-[12.5px] font-medium select-none",
        controlMotion,
        checked
          ? "border-accent-soft bg-accent-soft text-accent-soft-fg"
          : "border-border-strong bg-surface text-fg-2 hover:bg-surface-2 hover:text-fg",
      )}
    >
      <input
        type="checkbox"
        className="size-3.5 shrink-0 cursor-pointer accent-accent"
        checked={checked}
        onChange={onChange}
      />
      {children}
    </label>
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
    <label className="inline-flex cursor-pointer items-center gap-1.5 text-[13.5px] text-fg">
      <input
        type="radio"
        className="size-4 cursor-pointer accent-accent"
        name={name}
        checked={checked}
        onChange={onChange}
      />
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

  // The names of Teams picked here, which the API hasn't given.
  const [pickedTeams, setPickedTeams] = useState<Record<string, string>>({});

  const tenants = useQuery(entraTenantsQuery(orgSlug));
  // What's searched for, once typing stops.
  const appSearched = useDebounced(appSearch.trim(), 300);
  const found = useQuery(appRegistrationSearchQuery(orgSlug, appSearched));
  // Whether those found are only close to the search, as none matches.
  const appsClose = found.data?.closeMatches === true;
  // The names of chosen Teams that neither the API nor a pick has given,
  // such as a draft's from the master list. A deleted one won't load.
  const teamsToLookUp = teamIds.filter((t) => !(t in names) && !(t in pickedTeams));
  const teamsLookedUp = useQueries({
    queries: teamsToLookUp.map((t) => ({ ...teamQuery(orgSlug, t), retry: false })),
  });
  const deletedTeams = new Set(teamsToLookUp.filter((_, i) => teamsLookedUp[i]?.isError));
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
  const allNames: Record<string, string> = { ...names, ...pickedTeams };
  for (const t of tenants.data ?? []) allNames[t.tenantId] = t.displayName;
  for (const q of teamsLookedUp) if (q.data) allNames[q.data.id] = q.data.name;
  for (const q of lookedUp) {
    const a = q.data?.appRegistration;
    if (!a) continue;
    allNames[a.id] = a.displayName;
    for (const s of a.clientSecrets) {
      if (s.keyId === clientSecret?.keyId) allNames[s.keyId] = s.displayName ?? "";
    }
  }
  for (const a of found.data?.appRegistrations ?? []) allNames[a.id] = a.displayName;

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
      className="overflow-hidden rounded-lg border border-border bg-surface shadow-sm"
      onSubmit={(e) => {
        e.preventDefault();
        // Its submit stays focusable while it saves: once is enough.
        if (pending) return;
        // In the order the API keeps them.
        onSubmit({ eventKinds: allEventKinds.filter((k) => kinds.includes(k)), rule });
      }}
    >
      <div className="flex flex-col gap-4 px-[18px] py-4">
        <div>
          <h2 className="text-subheading">{label}</h2>
          <p className="mt-1 max-w-[70ch] text-sm text-fg-2">
            Every criterion you set must match. In a pattern, * matches anything, and case doesn’t
            matter.
          </p>
        </div>
        <Fieldset legend="Events">
          {[true, false].map((m) => (
            <div key={String(m)} className="mt-2 first:mt-1">
              <p className="text-xs text-fg-3">
                {m ? "About managed client secrets" : "About unmanaged client secrets"}
              </p>
              <div className="mt-1.5 flex flex-wrap gap-1.5">
                {subscriptionEventKinds
                  .filter((k) => k.managed === m)
                  .map((k) => (
                    <ToggleChip
                      key={k.kind}
                      checked={kinds.includes(k.kind)}
                      onChange={() => {
                        setKinds(toggle(kinds, k.kind));
                      }}
                    >
                      {k.label}
                    </ToggleChip>
                  ))}
              </div>
            </div>
          ))}
          {noKinds && <p className="mt-2 text-xs text-danger">Choose at least one event.</p>}
        </Fieldset>

        <Fieldset legend="Entra tenants">
          {tenants.data?.length === 0 && <p className="mt-1 text-sm text-fg-3">None registered.</p>}
          <div className="mt-1 flex flex-wrap gap-1.5 empty:hidden">
            {tenants.data?.map((t) => (
              <ToggleChip
                key={t.tenantId}
                checked={tenantIds.includes(t.tenantId)}
                onChange={() => {
                  setTenantIds(toggle(tenantIds, t.tenantId));
                }}
              >
                {t.displayName}
              </ToggleChip>
            ))}
          </div>
          <p className="mt-2 text-xs text-fg-3">None checked means any Entra tenant.</p>
        </Fieldset>

        <Fieldset legend="Team">
          <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1.5">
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
          </div>
          {teamMode === "chosen" && (
            <div className="mt-3 flex flex-col gap-3">
              <ul className="flex flex-col gap-1.5 empty:hidden" aria-label="Chosen Teams">
                {teamIds.map((t) => {
                  const name = allNames[t] ?? (deletedTeams.has(t) ? "a deleted Team" : undefined);
                  return (
                    <li key={t} className="flex items-center gap-2 text-[13.5px]">
                      {name ?? (
                        <>
                          <Skeleton className="h-3.5 w-24" />
                          <span className="sr-only">Loading…</span>
                        </>
                      )}
                      <Button
                        size="xs"
                        variant="ghost"
                        icon={X}
                        aria-label={`Remove ${name ?? "this Team"}`}
                        onClick={() => {
                          setTeamIds(teamIds.filter((x) => x !== t));
                        }}
                      >
                        Remove
                      </Button>
                    </li>
                  );
                })}
              </ul>
              <TeamSearch
                orgSlug={orgSlug}
                label="Find a Team"
                className="max-w-xs"
                exclude={new Set(teamIds)}
                clearOnPick
                onChange={(t) => {
                  setPickedTeams({ ...pickedTeams, [t.id]: t.name });
                  setTeamIds([...teamIds, t.id]);
                }}
              />
            </div>
          )}
          {teamMode === "pattern" && (
            <Field
              label="Team name pattern"
              help="Matched against the Team’s name when each email is sent, so renaming a Team changes what it matches."
              className="mt-3 max-w-xs"
            >
              <Input
                value={teamPattern}
                maxLength={MAX_TEAM_NAME_PATTERN}
                placeholder="payments-*"
                onChange={(e) => {
                  setTeamPattern(e.target.value);
                }}
              />
            </Field>
          )}
        </Fieldset>

        <Fieldset legend="App registration">
          <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1.5">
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
          </div>
          {appMode === "chosen" && (
            <div className="mt-3 flex flex-col gap-3">
              <ul
                className="flex flex-col gap-1.5 empty:hidden"
                aria-label="Chosen app registrations"
              >
                {appIds.map((a) => (
                  <li key={a} className="flex items-center gap-2 text-[13.5px]">
                    {allNames[a] ?? a}
                    <Button
                      size="xs"
                      variant="ghost"
                      icon={X}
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
              <Field label="Find an app registration" className="max-w-xs">
                <Input
                  type="search"
                  value={appSearch}
                  maxLength={200}
                  onChange={(e) => {
                    setAppSearch(e.target.value);
                  }}
                />
              </Field>
              {appSearch.trim() !== "" && appsClose && (
                <p className="text-xs text-fg-3">
                  Nothing matches “{appSearched}” exactly. These are close.
                </p>
              )}
              {appSearch.trim() !== "" && (
                <ul className="flex flex-wrap gap-1.5 empty:hidden">
                  {found.data?.appRegistrations
                    .filter((a) => !appIds.includes(a.id))
                    .map((a) => (
                      <li key={a.id}>
                        <Button
                          size="sm"
                          icon={Plus}
                          onClick={() => {
                            setAppIds([...appIds, a.id]);
                          }}
                        >
                          Add{" "}
                          <Highlight
                            text={a.displayName}
                            query={appSearched}
                            closeMatch={appsClose}
                          />
                        </Button>
                      </li>
                    ))}
                </ul>
              )}
            </div>
          )}
          {appMode === "pattern" && (
            <Field label="App registration name pattern" className="mt-3 max-w-xs">
              <Input
                value={appPattern}
                maxLength={MAX_APP_REGISTRATION_NAME_PATTERN}
                placeholder="*-prod"
                onChange={(e) => {
                  setAppPattern(e.target.value);
                }}
              />
            </Field>
          )}
        </Fieldset>

        {/* Whether a Team claims it, which isn't the app registration's
            management status: a Partially managed one is claimed too. */}
        <Field label="Claimed by a Team" className="max-w-xs">
          <Select
            value={managed === undefined ? "any" : managed ? "yes" : "no"}
            onChange={(e) => {
              const v = e.target.value;
              setManaged(v === "yes" ? true : v === "no" ? false : undefined);
            }}
          >
            <option value="any">Either</option>
            <option value="yes">Yes</option>
            <option value="no">No</option>
          </Select>
        </Field>

        {clientSecret && (
          <div className="flex flex-wrap items-center gap-2 text-[13.5px]">
            <span>
              Only the client secret {allNames[clientSecret.keyId] || clientSecret.keyId} of{" "}
              {allNames[clientSecret.appRegistrationId] ?? clientSecret.appRegistrationId}
            </span>
            <Button
              size="sm"
              onClick={() => {
                setClientSecret(undefined);
              }}
            >
              Any client secret
            </Button>
          </div>
        )}

        <ErrorAlert error={preview.error} />
        <ErrorAlert error={error} />
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3 border-t border-border bg-surface-2 px-[18px] py-3">
        <div className="min-w-0 flex-[1_1_280px]">
          <p role="status" className="text-[13.5px] font-medium">
            {preview.data
              ? `${describeMatches(preview.data.matchCount, preview.data.matches)}.`
              : preview.isError
                ? ""
                : "Counting…"}
          </p>
          <p className="text-xs text-fg-3">
            Lookout checks the rule each time an event happens, so app registrations that match
            later are covered too.
          </p>
        </div>
        <ActionGroup>
          <Button onClick={onCancel}>Cancel</Button>
          <Button
            type="submit"
            variant="primary"
            disabled={noKinds}
            loading={pending}
            // Focusable while it saves, so a failure leaves the focus here.
            keepFocus
            loadingLabel={submitLabel === "Save" ? "Saving…" : "Subscribing…"}
          >
            {submitLabel}
          </Button>
        </ActionGroup>
      </div>
    </form>
  );
}
