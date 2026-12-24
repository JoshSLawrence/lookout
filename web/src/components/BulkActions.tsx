import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { LoaderCircle } from "lucide-react";
import { Popover } from "radix-ui";
import {
  use,
  useEffect,
  useId,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
  type Ref,
} from "react";

import type {
  BulkAction,
  BulkActionName,
  BulkActionSkip,
  BulkSelection,
  RotationValueField,
} from "../api/client";
import {
  bulkActionItems,
  bulkActionQuery,
  myBulkActionsQuery,
  prepareBulkAction,
  startBulkAction,
  stopBulkAction,
} from "../api/queries";
import {
  aboutHowLong,
  announcementMoment,
  bulkActionTitles,
  bulkLine,
  bulkResultPage,
  cancelConsequence,
  claimConsequence,
  decideConsequence,
  decisionPast,
  deleteTeamsConsequence,
  decisionVerb,
  onRequests,
  progressAnnouncement,
  requestConsequence,
  pollEvery,
  progressOf,
  rowNoun,
  samePhrase,
  type BulkLine as Line,
} from "../bulkActions";
import {
  onBindings,
  rotationsFor,
  startingValues as allValues,
  updateConsequence,
  updateVerbCount,
} from "../bulkBindings";
import {
  memberConsequence,
  memberPast,
  memberVerb,
  memberVerbCount,
  onMembers,
} from "../bulkMembers";
import { counted, rotationValueNames } from "../labels";
import { useWidth } from "../useWidth";
import { JUSTIFICATION_MAX_LENGTH } from "./Claims";
import { TeamSearch, type TeamRef } from "./TeamSearch";
import {
  Button,
  Callout,
  Cell,
  Checkbox,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  Input,
  PopoverContainer,
  Skeleton,
  Table,
  Textarea,
  cx,
  moreStyles,
} from "./ui";
import { controlMotion } from "./ui/styles";

/**
 * A bulk action's confirm dialog (bulk-actions.md §7): opened, it prepares
 * the action, and the server's counts come back in about a second, with
 * skeleton lines meanwhile. Then it says what will happen, with the
 * numbers, about how long a run of more than a minute takes, the rows that
 * are skipped by reason, each count opening their names, and, from two
 * rows, the phrase to type, last. The verb can't be pressed until the
 * phrase is typed, and Enter in it presses the verb once it is. If nothing
 * can be done, there's no verb: the reasons, and Close. A Claim asks for
 * the Team too, first of the fields, with none chosen, and its phrase
 * names the Team: "claim 25 app registrations for Payments". A Request asks
 * for the Team, none chosen unless it's given one, and one justification
 * for all of them; its phrase doesn't name the Team (§7.3). An Approve or a
 * Deny asks for one reason for all of them, optional, as one decision's is;
 * a Cancel, a Remove, a Revoke or a Resend asks for nothing but its phrase.
 * A Delete of Teams lists each Team with what it takes with it, and asks,
 * for one Team, for its name, typed exactly, as one Delete Team does. An
 * update of Rotation bindings to the defaults asks which of the five values
 * to update, and says what that does, with how many rotate straight away
 * (defaults-grandfathering.md §2, "Update many").
 */
export function BulkConfirmDialog({
  orgSlug,
  action,
  selection,
  onClose,
  onStarted,
  afterStart,
  initialTeam,
  startingValues,
}: {
  orgSlug: string;
  action: BulkActionName;
  /** A Request's Team to start with, such as the Claim's whose rows it requests; none otherwise. */
  initialTeam?: TeamRef;
  /** The values an update to the defaults starts with ticked: all five without them. */
  startingValues?: RotationValueField[];
  /** The rows, as the list's selection gives them. */
  selection: BulkSelection;
  /** It's closing: the page stops rendering it. It's rendered only while it's open, so each opening starts afresh. */
  onClose: () => void;
  /** It has started: the list clears its selection and shows its line. */
  onStarted: (b: BulkAction) => void;
  /** Where focus goes once it has started, as what opened it has gone: the table's heading. */
  afterStart?: () => HTMLElement | null | undefined;
}) {
  const queryClient = useQueryClient();
  const prepare = useMutation({
    mutationFn: () => prepareBulkAction(orgSlug, action, selection),
  });
  const [typed, setTyped] = useState("");
  const isClaim = action === "app_registrations.claim";
  const isRequest = action === "app_registrations.request";
  const forTeam = isClaim || isRequest;
  // Approve, Deny and Cancel, of the Requests view's rows.
  const ofRequests = onRequests(action);
  const decides = action === "requests.approve" || action === "requests.deny";
  const isDelete = action === "teams.delete";
  const [reason, setReason] = useState("");
  // Remove, Revoke and Resend, of a list of people or of Invitations.
  const members = onMembers(action);
  // Update to current defaults, of Rotation bindings: which values.
  const updates = onBindings(action);
  const [values, setValues] = useState<ReadonlySet<RotationValueField>>(
    () => new Set(startingValues ?? allValues("any")),
  );
  // The Team to claim or request for: none until the person chooses one, as
  // a Claim's phrase names it.
  const [team, setTeam] = useState<TeamRef | undefined>(isRequest ? initialTeam : undefined);
  const [justification, setJustification] = useState("");
  const started = useRef(false);
  const asked = useRef(false);
  const b = prepare.data;
  const start = useMutation({
    mutationFn: (id: string) =>
      startBulkAction(
        orgSlug,
        id,
        b?.confirmPhrase === undefined ? undefined : typed,
        forTeam ? team?.id : undefined,
        isRequest ? justification : undefined,
        decides && reason.trim() !== "" ? reason : undefined,
        updates ? [...values] : undefined,
      ),
    onSuccess: (res) => {
      started.current = true;
      queryClient.setQueryData(myBulkActionsQuery(orgSlug).queryKey, (old) => [
        res,
        ...(old ?? []).filter((x) => x.id !== res.id),
      ]);
      queryClient.setQueryData(bulkActionQuery(orgSlug, res.id).queryKey, res);
      onClose();
      onStarted(res);
    },
  });
  // Opened, it prepares, once: the list may have changed since the last time.
  const { mutate: prepareNow } = prepare;
  useEffect(() => {
    if (asked.current) return;
    asked.current = true;
    prepareNow();
  }, [prepareNow]);

  const phraseRef = useRef<HTMLInputElement>(null);
  const phraseLabelId = useId();
  // A Claim's phrase names the Team, so there's none to type until one is
  // chosen (asksPhrase), and it follows the Team.
  const asksPhrase = b?.confirmPhrase !== undefined;
  const phrase =
    isClaim && b?.confirmPhrase !== undefined
      ? team && `${b.confirmPhrase} for ${team.name}`
      : b?.confirmPhrase;
  // Focus goes to the dialog's first field once the counts are there: the
  // phrase, or a Claim's or a Request's Team, or a Request's justification
  // when it was given its Team.
  const teamRef = useRef<HTMLDivElement>(null);
  const justificationRef = useRef<HTMLTextAreaElement>(null);
  const reasonRef = useRef<HTMLTextAreaElement>(null);
  const valuesRef = useRef<HTMLFieldSetElement>(null);
  const prepared = b !== undefined;
  const startedWithTeam = useRef(team !== undefined);
  useEffect(() => {
    if (!prepared) return;
    if (isRequest && startedWithTeam.current) justificationRef.current?.focus();
    else if (forTeam) teamRef.current?.querySelector("input")?.focus();
    else if (decides) reasonRef.current?.focus();
    else if (updates) valuesRef.current?.querySelector("input")?.focus();
    else if (phrase !== undefined) phraseRef.current?.focus();
  }, [prepared, phrase, forTeam, isRequest, decides, updates]);

  const toDo = b ? b.counts.waiting : 0;
  // A Delete of one Team asks for its name, as one Delete Team does: its
  // phrase is the name, typed exactly.
  const oneTeam = isDelete && toDo === 1 && phrase !== undefined;
  const title =
    forTeam && b && toDo > 0
      ? `${isClaim ? "Claim" : "Request"} ${counted(toDo, "app registration")}`
      : ofRequests && b && toDo > 0
        ? `${decisionVerb(action)} ${counted(toDo, "request")}`
        : isDelete && b && toDo > 0
          ? oneTeam
            ? `Delete the ${phrase} Team`
            : `Delete ${counted(toDo, "Team")}`
          : members && b && toDo > 0
            ? memberVerbCount(action, toDo)
            : updates && b && toDo > 0
              ? `${updateVerbCount(toDo)} to current defaults`
              : bulkActionTitles[action];
  const nothing = b !== undefined && toDo === 0;
  const matches =
    !asksPhrase ||
    (phrase !== undefined && (oneTeam ? typed === phrase : samePhrase(typed, phrase)));
  const justified = !isRequest || justification.trim() !== "";
  const ready =
    matches && (!forTeam || team !== undefined) && justified && (!updates || values.size > 0);
  // What a Request still needs before its verb can be pressed, said under
  // its fields, which describes the verb until it has them.
  const needs =
    isRequest && (team === undefined || !justified)
      ? team === undefined && !justified
        ? `Choose the Team, and say why it should have ${toDo === 1 ? "it" : "them"}.`
        : team === undefined
          ? "Choose the Team to request for."
          : `Say why the Team should have ${toDo === 1 ? "it" : "them"}.`
      : undefined;
  const go = () => {
    if (!b || !ready || start.isPending) return;
    start.mutate(b.id);
  };
  const verb = isClaim
    ? b
      ? `Claim ${counted(toDo, "app registration")}${team ? ` for ${team.name}` : ""}`
      : "Claim app registrations"
    : isRequest
      ? b
        ? `Request ${counted(toDo, "app registration")}`
        : "Request app registrations"
      : ofRequests
        ? b
          ? `${decisionVerb(action)} ${counted(toDo, "request")}`
          : bulkActionTitles[action]
        : isDelete
          ? b
            ? toDo === 1
              ? "Delete Team"
              : `Delete ${counted(toDo, "Team")}`
            : "Delete Teams"
          : members
            ? b
              ? memberVerbCount(action, toDo)
              : bulkActionTitles[action]
            : updates
              ? b
                ? updateVerbCount(toDo)
                : "Update Rotation bindings"
              : b
                ? `Delete ${counted(b.clientSecretsToDelete, "client secret")}`
                : "Delete client secrets";
  const needsId = useId();
  const effectsId = useId();
  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
      onCloseAutoFocus={(e) => {
        // Once it starts, the bar has gone: focus goes to the table's heading.
        if (!started.current) return;
        const heading = afterStart?.();
        if (heading?.isConnected) {
          e.preventDefault();
          heading.focus({ preventScroll: true });
        }
      }}
      title={
        nothing
          ? `None of the ${b.counts.total.toLocaleString()} selected can be ${isClaim ? "claimed" : isRequest ? "requested" : ofRequests ? decisionPast(action) : isDelete ? "deleted" : members ? memberPast(action) : updates ? "updated" : "cleaned up"}`
          : title
      }
      form={nothing ? undefined : { label: title, onSubmit: go }}
      footer={
        nothing || prepare.isError ? (
          <DialogClose>
            <Button>Close</Button>
          </DialogClose>
        ) : (
          <>
            <DialogClose>
              {/* A Cancel's verb is Cancel: its dismissal keeps them, as one Cancel's does. */}
              <Button>
                {action === "requests.cancel"
                  ? toDo === 1
                    ? "Keep request"
                    : "Keep requests"
                  : "Cancel"}
              </Button>
            </DialogClose>
            <Button
              type="submit"
              // An Approve, an update to the defaults, and a Resend, which
              // sends again what was sent, are primary; the rest deny,
              // cancel, remove or revoke, and are red.
              variant={
                forTeam ||
                updates ||
                action === "requests.approve" ||
                action === "invitations.resend"
                  ? "primary"
                  : "danger-solid"
              }
              disabled={b === undefined}
              aria-disabled={b !== undefined && !ready ? true : undefined}
              aria-describedby={
                needs !== undefined
                  ? needsId
                  : updates && values.size === 0
                    ? effectsId
                    : asksPhrase || (isClaim && !team)
                      ? phraseLabelId
                      : undefined
              }
              loading={start.isPending}
              loadingLabel="Starting…"
            >
              {verb}
            </Button>
          </>
        )
      }
    >
      {prepare.isPending && (
        <div aria-busy="true" className="flex flex-col gap-3 pt-1 pb-2">
          <p className="sr-only">
            {isClaim
              ? "Counting what Lookout can claim…"
              : isRequest
                ? "Counting what Lookout can request…"
                : ofRequests
                  ? `Counting what Lookout can ${decisionVerb(action).toLowerCase()}…`
                  : isDelete
                    ? "Counting what Lookout can delete…"
                    : members
                      ? `Counting what Lookout can ${memberVerb(action).toLowerCase()}…`
                      : updates
                        ? "Counting what Lookout can update…"
                        : "Counting what Lookout can clean up…"}
          </p>
          <Skeleton className="h-2.5 w-[92%]" />
          <Skeleton className="h-2.5 w-[78%]" />
          <Skeleton className="h-2.5 w-[40%]" />
        </div>
      )}
      <ErrorAlert error={prepare.error} />
      {b && (
        <div className="flex flex-col gap-3.5 text-fg-2">
          {!nothing && (
            <p>
              {isClaim
                ? claimConsequence(b)
                : isRequest
                  ? requestConsequence(b)
                  : decides
                    ? decideConsequence(b)
                    : ofRequests
                      ? cancelConsequence(b)
                      : isDelete
                        ? deleteTeamsConsequence(b)
                        : members
                          ? memberConsequence(b)
                          : updates
                            ? updateConsequence(b)
                            : consequence(b)}
              {aboutHowLong(b.estimatedSeconds) &&
                ` ${aboutHowLong(b.estimatedSeconds)}. You can leave this page while it runs.`}
            </p>
          )}
          {forTeam && !nothing && (
            <div ref={teamRef}>
              <TeamSearch
                orgSlug={orgSlug}
                label="Team"
                manageable
                value={team}
                onChange={setTeam}
              />
            </div>
          )}
          {isRequest && !nothing && (
            <Field
              label="Justification"
              help={toDo === 1 ? undefined : "One reason for all of them."}
            >
              <Textarea
                ref={justificationRef}
                required
                rows={3}
                maxLength={JUSTIFICATION_MAX_LENGTH}
                value={justification}
                onChange={(e) => {
                  setJustification(e.target.value);
                }}
              />
            </Field>
          )}
          {decides && !nothing && (
            <Field
              label="Reason (optional)"
              help={
                toDo === 1
                  ? "Emailed with the decision."
                  : "One reason for all of them, emailed with each decision."
              }
            >
              <Textarea
                ref={reasonRef}
                rows={3}
                maxLength={JUSTIFICATION_MAX_LENGTH}
                value={reason}
                onChange={(e) => {
                  setReason(e.target.value);
                }}
              />
            </Field>
          )}
          {isDelete && !nothing && <TeamsTake orgSlug={orgSlug} b={b} />}
          {updates && !nothing && (
            <>
              <fieldset ref={valuesRef} className="flex flex-col gap-1.5">
                <legend className="mb-1.5 text-xs font-medium text-fg">Values to update</legend>
                {rotationValueNames.map(([field, name]) => (
                  <Checkbox
                    key={field}
                    label={name}
                    checked={values.has(field)}
                    onChange={() => {
                      const next = new Set(values);
                      if (!next.delete(field)) next.add(field);
                      setValues(next);
                    }}
                  />
                ))}
              </fieldset>
              <UpdateEffects id={effectsId} b={b} values={values} />
            </>
          )}
          <Skipped orgSlug={orgSlug} b={b} />
          {isClaim && !nothing && team === undefined && (
            <p id={phraseLabelId} className="text-xs font-medium text-fg">
              {asksPhrase
                ? "Choose the Team first: the phrase to type names it."
                : "Choose the Team to claim for."}
            </p>
          )}
          {needs !== undefined && !nothing && (
            <p id={needsId} className="text-xs font-medium text-fg">
              {needs}
            </p>
          )}
          {phrase !== undefined && !nothing && (
            <label className="flex flex-col gap-1 text-xs font-medium text-fg">
              <span id={phraseLabelId}>
                Type <b className="font-semibold">{phrase}</b> to confirm
              </span>
              <Input
                ref={phraseRef}
                value={typed}
                autoComplete="off"
                autoCapitalize="off"
                spellCheck={false}
                onChange={(e) => {
                  setTyped(e.target.value);
                }}
              />
            </label>
          )}
          <ErrorAlert error={start.error} />
        </div>
      )}
    </Dialog>
  );
}

/** What updating the values ticked does, said as they're ticked (defaults-grandfathering.md, frame 5). */
function UpdateEffects({
  id,
  b,
  values,
}: {
  id: string;
  b: BulkAction;
  values: ReadonlySet<RotationValueField>;
}) {
  const rotate = rotationsFor(b, values);
  const one = rotate === 1;
  return (
    <div id={id} role="status" className="flex flex-col gap-1.5 text-[13px]">
      {values.size === 0 ? (
        <p>Tick at least one value.</p>
      ) : (
        <>
          {values.has("lifetimeDays") && (
            <p>
              A new Lifetime starts with each binding’s next client secret. No client secret that
              exists changes.
            </p>
          )}
          {rotate > 0 && (
            <p>
              <b className="font-semibold text-fg">
                {rotate.toLocaleString()} {one ? "rotates" : "rotate"} straight away
              </b>
              {values.has("rotationThresholdDays")
                ? `: ${one ? "its" : "their"} current client secret is already inside the new date.`
                : // Due already, and stopped by the values saved, such as a
                  // Lifetime over what the Entra tenant allows.
                  `: ${one ? "it’s" : "they’re"} due already, and ${one ? "its" : "their"} saved values had stopped ${one ? "it" : "them"}.`}{" "}
              {one ? "The superseded one" : "Each superseded one"} keeps working until it expires.
            </p>
          )}
          {values.has("gracePeriodDays") && (
            <p>
              Where the Grace period gets shorter, a superseded client secret is deleted sooner.
            </p>
          )}
          <p>
            A binding whose values wouldn’t fit together is left as it is, and its result says why.
          </p>
        </>
      )}
    </div>
  );
}

/** The paragraph of consequence, with the numbers (§7.2). */
function consequence(b: BulkAction): string {
  const secrets = b.clientSecretsToDelete;
  const what = counted(secrets, "expired client secret");
  const from = counted(b.counts.waiting, "app registration");
  return `Lookout deletes ${what} from ${from} in Entra. ${
    secrets === 1
      ? "It can’t sign in any more, so nothing that works today stops working."
      : "None of them can sign in any more, so nothing that works today stops working."
  } This can’t be undone.`;
}

/** How many Teams the table of what goes reads at a time. */
const TEAMS_PER_PAGE = 100;

/**
 * The table of what goes (§7.3, D10): each Team a Delete will delete, with
 * its members, its claims and the Rotation bindings on the app
 * registrations it claims, as they were counted. It scrolls inside the
 * dialog past eight rows, reads 100 Teams at a time, and under 400px of
 * its own width each Team is a block, its counts on a line under its name.
 */
function TeamsTake({ orgSlug, b }: { orgSlug: string; b: BulkAction }) {
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  const narrow = width > 0 && width < 400;
  const teams = useInfiniteQuery({
    queryKey: ["orgs", orgSlug, "bulk-actions", "teams-take", b.id],
    initialPageParam: "",
    staleTime: Number.POSITIVE_INFINITY,
    queryFn: ({ pageParam }) =>
      bulkActionItems(orgSlug, b.id, {
        outcome: "waiting",
        cursor: pageParam === "" ? undefined : pageParam,
        limit: TEAMS_PER_PAGE,
      }),
    getNextPageParam: (last) => last.nextCursor,
  });
  const rows = teams.data?.pages.flatMap((p) => p.items) ?? [];
  const more = b.counts.waiting - rows.length;
  const head = narrow
    ? ["Team"]
    : [
        "Team",
        { label: "Members", kind: "num" as const },
        { label: "Claims", kind: "num" as const },
        { label: "Rotation bindings", kind: "num" as const },
      ];
  return (
    <div ref={root} className="flex flex-col gap-1.5">
      <ErrorAlert error={teams.error} />
      {/* Eight rows, then it scrolls under its sticky heading: a row is about 37px. */}
      <Table
        head={head}
        label={`The ${counted(b.counts.waiting, "Team")} to delete`}
        maxHeight="19.5rem"
      >
        {teams.isPending ? (
          <tr>
            <Cell colSpan={head.length}>
              <Skeleton className="h-2.5 w-[60%]" />
            </Cell>
          </tr>
        ) : (
          rows.map((it) => {
            const t = it.takes ?? { members: 0, claims: 0, bindings: 0, requests: 0 };
            return narrow ? (
              <tr key={it.position}>
                <Cell>
                  <span className="block font-medium [overflow-wrap:anywhere]">{it.name}</span>
                  <span className="block text-xs text-fg-2">
                    {[
                      counted(t.members, "member"),
                      counted(t.claims, "claim"),
                      counted(t.bindings, "Rotation binding"),
                    ].join(" · ")}
                  </span>
                </Cell>
              </tr>
            ) : (
              <tr key={it.position}>
                <Cell className="font-medium [overflow-wrap:anywhere]">{it.name}</Cell>
                <Cell num>{t.members.toLocaleString()}</Cell>
                <Cell num>{t.claims.toLocaleString()}</Cell>
                <Cell num>{t.bindings.toLocaleString()}</Cell>
              </tr>
            );
          })
        )}
      </Table>
      {teams.hasNextPage && more > 0 && (
        <p className="text-[13px] text-fg-2">
          Showing {rows.length.toLocaleString()} of {b.counts.waiting.toLocaleString()}.{" "}
          <button
            type="button"
            disabled={teams.isFetchingNextPage}
            onClick={() => {
              void teams.fetchNextPage();
            }}
            className={cx("cursor-pointer font-medium", moreStyles, controlMotion)}
          >
            {teams.isFetchingNextPage
              ? "Loading…"
              : `Show ${Math.min(more, TEAMS_PER_PAGE).toLocaleString()} more`}
          </button>
        </p>
      )}
    </div>
  );
}

/**
 * The rows that are skipped, by reason, the most first: a neutral block,
 * "290 of the 886 selected are skipped", then a line for each reason with
 * its count, which opens their names.
 */
function Skipped({ orgSlug, b }: { orgSlug: string; b: BulkAction }) {
  const n = b.counts.skipped;
  if (n === 0) return null;
  return (
    <div className="rounded-md bg-neutral-soft px-3 py-2.5 text-[13px] text-neutral-soft-fg">
      <p className="font-semibold">
        {n.toLocaleString()} of the {b.counts.total.toLocaleString()} selected{" "}
        {n === 1 ? "is" : "are"} skipped
      </p>
      <ul className="mt-1.5 flex flex-col gap-1">
        {b.skipped.map((s) => (
          <li key={`${s.reason} ${s.message}`} className="flex gap-2">
            <SkippedNames orgSlug={orgSlug} b={b} skip={s} />
            <span className="min-w-0">{s.message}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** How many names a count opens. */
const NAMES_SHOWN = 20;

/**
 * A count of skipped rows, as a "more here" link that opens their names:
 * the first 20, then how many more (ui-review-at-scale.md §6.3).
 */
function SkippedNames({
  orgSlug,
  b,
  skip,
}: {
  orgSlug: string;
  b: BulkAction;
  skip: BulkActionSkip;
}) {
  const [open, setOpen] = useState(false);
  const container = use(PopoverContainer);
  const names = useQuery({
    queryKey: ["orgs", orgSlug, "bulk-actions", "skipped", b.id, skip.reason, skip.message],
    enabled: open,
    staleTime: Number.POSITIVE_INFINITY,
    queryFn: async () => {
      // The same reason can say different things, such as which Team
      // claims it: keep those that say this.
      const found: string[] = [];
      let cursor: string | undefined;
      for (let page = 0; page < 20 && found.length < NAMES_SHOWN; page++) {
        const p = await bulkActionItems(orgSlug, b.id, {
          outcome: "skipped",
          reason: skip.reason,
          cursor,
        });
        for (const it of p.items) {
          if ((it.message ?? "") === skip.message && found.length < NAMES_SHOWN)
            found.push(it.name);
        }
        if (!p.nextCursor) break;
        cursor = p.nextCursor;
      }
      return found;
    },
  });
  const more = skip.count - (names.data?.length ?? 0);
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger asChild>
        <button
          type="button"
          aria-label={`${counted(skip.count, rowNoun(b.action))}: ${skip.message} Show their names`}
          className={cx(
            "min-w-7 shrink-0 cursor-pointer text-right font-semibold tabular-nums",
            moreStyles,
            controlMotion,
          )}
        >
          {skip.count.toLocaleString()}
        </button>
      </Popover.Trigger>
      <Popover.Portal container={container ?? undefined}>
        <Popover.Content
          side="bottom"
          align="start"
          sideOffset={6}
          collisionPadding={8}
          aria-label={`The ${counted(skip.count, rowNoun(b.action))} skipped: ${skip.message}`}
          className="z-50 max-h-72 max-w-80 overflow-y-auto rounded-md border border-border bg-surface p-2.5 text-[13px] text-fg shadow-md data-[state=open]:animate-fade-in"
        >
          {names.isPending ? (
            <p className="flex items-center gap-1.5 text-fg-2">
              <LoaderCircle aria-hidden size={14} className="animate-spin" />
              Loading their names…
            </p>
          ) : names.isError ? (
            <p className="text-danger">{names.error.message}</p>
          ) : (
            <>
              <ul className="flex flex-col gap-1 [overflow-wrap:anywhere]">
                {names.data.map((name, i) => (
                  <li key={i}>{name}</li>
                ))}
              </ul>
              {more > 0 && <p className="mt-1.5 text-fg-2">and {more.toLocaleString()} more</p>}
            </>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

// --- The line above the table (§9.1, §9.2) --------------------------------

/** Where the bulk actions a person dismissed are kept, in this browser. */
const dismissedKey = "lookout-bulk-dismissed";
const dismissedInMemory = new Set<string>();
const dismissedListeners = new Set<() => void>();
let dismissedSnapshot: ReadonlySet<string> | undefined;

function readDismissed(): ReadonlySet<string> {
  if (dismissedSnapshot) return dismissedSnapshot;
  const out = new Set(dismissedInMemory);
  try {
    const raw = localStorage.getItem(dismissedKey);
    const ids: unknown = raw ? JSON.parse(raw) : [];
    if (Array.isArray(ids)) for (const id of ids) if (typeof id === "string") out.add(id);
  } catch {
    // Storage may be unavailable: what's dismissed is then remembered only until a reload.
  }
  dismissedSnapshot = out;
  return out;
}

function dismiss(id: string) {
  dismissedInMemory.add(id);
  const ids = [...readDismissed(), id].slice(-50);
  try {
    localStorage.setItem(dismissedKey, JSON.stringify(ids));
  } catch {
    // As above.
  }
  dismissedSnapshot = new Set(ids);
  for (const l of dismissedListeners) l();
}

function subscribeDismissed(l: () => void) {
  dismissedListeners.add(l);
  return () => {
    dismissedListeners.delete(l);
  };
}

/** How long an ended bulk action's line stays, undismissed, on coming back to a list. */
const endedLineMs = 24 * 60 * 60_000;

/** Whether an ended bulk action's line is still shown: within a day of ending, and not dismissed. */
function stillShown(b: BulkAction, dismissed: ReadonlySet<string>, now: number): boolean {
  if (b.status === "prepared" || dismissed.has(b.id)) return false;
  if (b.status === "running") return true;
  const ended = b.endedAt ?? b.stoppedAt;
  return ended !== undefined && now - new Date(ended).getTime() < endedLineMs;
}

/**
 * The lists bulk actions are of: which actions' lines each shows, and the
 * lists their rows change, which a line reloads as they do. Removing
 * someone takes them off Teams and cancels their requests to join.
 */
const lists = {
  app_registrations: { actions: ["app_registrations."], reloads: ["app-registrations"] },
  // An approval claims an app registration, or puts someone on a Team.
  requests: { actions: ["requests."], reloads: ["requests", "teams", "app-registrations"] },
  // Deleting a Team releases its app registrations and cancels its requests.
  teams: { actions: ["teams."], reloads: ["teams", "app-registrations", "requests"] },
  members: {
    actions: ["members.", "invitations."],
    reloads: ["members", "invitations", "teams", "requests"],
  },
  team_members: { actions: ["team_members."], reloads: ["teams", "members", "requests"] },
  // Their own pages, and the app registrations' lists, read under app-registrations.
  rotation_bindings: {
    actions: ["rotation_bindings."],
    reloads: ["rotation-bindings", "app-registrations"],
  },
} as const;

/**
 * The lines above a list of the person's own bulk actions on its rows, of
 * (app registrations; requests; Teams; the Organization's members and
 * Invitations; a Team's members, teamId's; or Rotation bindings): one counting each as it
 * runs, which becomes its result once it ends, until it's dismissed (§9.1,
 * §9.2). They're there on coming back, and after a reload.
 */
export function BulkLines({
  orgSlug,
  of = "app_registrations",
  teamId,
  className,
}: {
  orgSlug: string;
  of?: keyof typeof lists;
  /** For a Team's members, the Team: only its own lines. */
  teamId?: string;
  /** Room above the lines, where the page needs it once there are any. */
  className?: string;
}) {
  const mine = useQuery(myBulkActionsQuery(orgSlug));
  const dismissed = useSyncExternalStore(subscribeDismissed, readDismissed);
  const [now] = useState(() => Date.now());
  const shown = (mine.data ?? []).filter(
    (b) =>
      lists[of].actions.some((prefix) => b.action.startsWith(prefix)) &&
      (teamId === undefined || b.teamId === teamId) &&
      stillShown(b, dismissed, now),
  );
  if (shown.length === 0) return null;
  return (
    <div className={cx("mb-3 flex flex-col gap-2", className)}>
      {shown.map((b) => (
        <BulkLiveLine key={b.id} orgSlug={orgSlug} initial={b} reloads={lists[of].reloads} />
      ))}
    </div>
  );
}

/** One bulk action's line, reading it as it runs, and reloading the lists as its rows change. */
function BulkLiveLine({
  orgSlug,
  initial,
  reloads,
}: {
  orgSlug: string;
  initial: BulkAction;
  /** The lists its rows change, which it reloads. */
  reloads: readonly string[];
}) {
  const queryClient = useQueryClient();
  const one = useQuery({
    ...bulkActionQuery(orgSlug, initial.id),
    initialData: initial,
    refetchInterval: (q) => pollEvery(q.state.data),
  });
  const b = one.data;
  const stop = useMutation({
    mutationFn: () => stopBulkAction(orgSlug, b.id),
    onSuccess: (res) => {
      queryClient.setQueryData(bulkActionQuery(orgSlug, res.id).queryKey, res);
      void queryClient.invalidateQueries({ queryKey: myBulkActionsQuery(orgSlug).queryKey });
    },
  });
  // The table reloads as rows change, at most every 10 seconds, and once
  // it ends: the person's own change.
  const settled = b.counts.done + b.counts.failed + b.counts.skipped;
  const ended = b.status !== "running";
  const last = useRef({ settled, ended, at: 0 });
  useEffect(() => {
    const was = last.current;
    if (was.settled === settled && was.ended === ended) return;
    const now = Date.now();
    if (!ended && now - was.at < 10_000) return;
    last.current = { settled, ended, at: now };
    for (const key of reloads) {
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, key] });
    }
    if (ended)
      void queryClient.invalidateQueries({ queryKey: myBulkActionsQuery(orgSlug).queryKey });
  }, [settled, ended, orgSlug, queryClient, reloads]);
  const { done, of } = progressOf(b);
  const announcement = useLineAnnouncement(b);
  // "Request those 3…": the rows skipped as the person isn't one of their
  // Entra owners, read in full, then a bulk Request of them, for the
  // Claim's Team to start with (§9.2).
  const [requesting, setRequesting] = useState<string[]>();
  const claimTeam =
    b.teamId !== undefined && b.teamName !== undefined
      ? { id: b.teamId, name: b.teamName }
      : undefined;
  const requestButton = useRef<HTMLButtonElement>(null);
  const notOwners = useMutation({
    mutationFn: async () => {
      const ids: string[] = [];
      let cursor: string | undefined;
      do {
        const p = await bulkActionItems(orgSlug, b.id, {
          outcome: "skipped",
          reason: "not_entra_owner",
          cursor,
        });
        ids.push(...p.items.map((i) => i.objectId));
        cursor = p.nextCursor;
      } while (cursor);
      return ids;
    },
    onSuccess: setRequesting,
  });
  return (
    <>
      <BulkLineView
        orgSlug={orgSlug}
        b={b}
        progress={of === 0 ? 0 : done / of}
        line={bulkLine(b)}
        announcement={announcement}
        onStop={() => {
          stop.mutate();
        }}
        stopping={stop.isPending}
        error={stop.error ?? notOwners.error}
        onDismiss={() => {
          dismiss(b.id);
        }}
        onRequest={() => {
          notOwners.mutate();
        }}
        requestLoading={notOwners.isPending}
        requestRef={requestButton}
      />
      {requesting && (
        <BulkConfirmDialog
          orgSlug={orgSlug}
          action="app_registrations.request"
          selection={{ ids: requesting }}
          initialTeam={claimTeam}
          onClose={() => {
            setRequesting(undefined);
          }}
          onStarted={() => undefined}
          afterStart={() => requestButton.current}
        />
      )}
    </>
  );
}

/**
 * What a line's hidden live region says: its words, with the true count,
 * taken afresh only as its status changes or its count passes a tenth
 * (announcementMoment), so a screen reader isn't read the count every 2
 * seconds.
 */
function useLineAnnouncement(b: BulkAction): string {
  const moment = announcementMoment(b);
  const [said, setSaid] = useState(() => ({ moment, text: progressAnnouncement(b) }));
  if (said.moment !== moment) {
    const next = { moment, text: progressAnnouncement(b) };
    setSaid(next);
    return next.text;
  }
  return said.text;
}

/** A link or text button in a line, in the line's own colour. */
const lineLink =
  "cursor-pointer font-medium underline decoration-1 underline-offset-2 hover:decoration-2";

/**
 * A bulk action's line, as it's drawn: an info Callout with a spinner while
 * it runs, with See each result and Stop; then its result, with Dismiss.
 * Its words are in a hidden status line, which says the count as it moves
 * by a tenth; the result is an alert only if something failed (§11.1).
 */
export function BulkLineView({
  orgSlug,
  b,
  line,
  announcement,
  onStop,
  stopping = false,
  error = null,
  onDismiss,
  progress,
  onRequest,
  requestLoading = false,
  requestRef,
}: {
  orgSlug: string;
  b: Pick<BulkAction, "id" | "action" | "teamId">;
  line: Line;
  announcement: string;
  onStop: () => void;
  stopping?: boolean;
  error?: Error | null;
  onDismiss: () => void;
  /** How far it is, 0 to 1, for the bar under a running line. */
  progress?: number;
  /** "Request those 3…", for a Claim's rows skipped as the person isn't their Entra owner. */
  onRequest?: () => void;
  /** Whether those rows are being read, before the Request dialog opens. */
  requestLoading?: boolean;
  requestRef?: Ref<HTMLButtonElement>;
}) {
  const see = (
    <BulkResultLink
      orgSlug={orgSlug}
      b={b}
      outcome={line.failed ? "failed" : undefined}
      className={lineLink}
    >
      {line.see}
    </BulkResultLink>
  );
  return (
    <div>
      <Callout
        tone={line.tone}
        role="none"
        // Its words, links and the bar under them take the line's width.
        className="*:last:flex-1"
        icon={
          line.running ? (
            <LoaderCircle
              aria-hidden
              size={16}
              className="mt-px shrink-0 animate-spin motion-reduce:animate-none"
            />
          ) : undefined
        }
      >
        <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1.5">
          <p className="min-w-0 flex-[1_1_260px]">
            <b className="font-semibold">{line.lead}</b>
            {line.rest && ` ${line.rest}`}
          </p>
          {line.requestThose !== undefined && onRequest && (
            <button
              ref={requestRef}
              type="button"
              aria-haspopup="dialog"
              aria-busy={requestLoading || undefined}
              disabled={requestLoading}
              onClick={onRequest}
              className={cx(lineLink, "disabled:cursor-progress")}
            >
              {requestLoading
                ? "Loading them…"
                : line.requestThose === 1
                  ? "Request it…"
                  : `Request those ${line.requestThose.toLocaleString()}…`}
            </button>
          )}
          {line.openTeam !== undefined && (
            <Link
              to="/o/$orgSlug/teams/$teamId"
              params={{ orgSlug, teamId: line.openTeam }}
              search={{ tab: "app-registrations" }}
              className={lineLink}
            >
              Open the Team’s app registrations
            </Link>
          )}
          {see}
          {line.running ? (
            <Button size="sm" onClick={onStop} loading={stopping} loadingLabel="Stopping…">
              Stop
            </Button>
          ) : (
            <button type="button" onClick={onDismiss} className={lineLink}>
              Dismiss
            </button>
          )}
          {line.running && progress !== undefined && (
            <span aria-hidden className="h-1 basis-full overflow-hidden rounded-full bg-current/20">
              <span
                className="block h-full rounded-full bg-current"
                style={{ width: `${String(Math.round(progress * 100))}%` }}
              />
            </span>
          )}
        </div>
      </Callout>
      {/* Both are always there, so each is a live region before its words
          arrive: an ending that failed moves its words to the alert. */}
      <p role="status" className="sr-only">
        {line.failed ? "" : announcement}
      </p>
      <p role="alert" className="sr-only">
        {line.failed ? announcement : ""}
      </p>
      <ErrorAlert error={error} />
    </div>
  );
}

/** A link to a bulk action's result page, where its list is (bulkResultPage). */
export function BulkResultLink({
  orgSlug,
  b,
  outcome,
  className,
  children,
}: {
  orgSlug: string;
  b: Pick<BulkAction, "id" | "action" | "teamId">;
  /** The rows it opens on, or all of them. */
  outcome?: "failed";
  className?: string;
  children: ReactNode;
}) {
  return (
    <Link {...bulkResultPage(orgSlug, b, outcome)} className={className}>
      {children}
    </Link>
  );
}
