import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Check, CheckCheck, Inbox, SearchX, Send, X } from "lucide-react";
import { Fragment, useId, useRef, useState, type ReactNode } from "react";

import {
  cancelClaimRequest,
  cancelMembershipRequest,
  claimRequestsQuery,
  decideClaimRequest,
  decideMembershipRequest,
  membershipRequestsQuery,
} from "../../api/queries";
import { JUSTIFICATION_MAX_LENGTH } from "../../components/Claims";
import {
  ActionGroup,
  Button,
  Cell,
  ConfirmDialog,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Expander,
  Field,
  PageHeader,
  Pill,
  SkeletonRows,
  Table,
  Tabs,
  Textarea,
  Time,
  buttonStyles,
  cx,
  linkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  useToast,
  type Column,
  type PillTone,
} from "../../components/ui";
import { controlMotion } from "../../components/ui/styles";
import { claimRequestStatusLabel } from "../../labels";
import {
  filterRequests,
  mergeRequests,
  partitionRequests,
  requestKindLabel,
  requestKindPlural,
  requestName,
  requestText,
  requesterName,
  toDecideCount,
  validateRequestsSearch,
  type RequestItem,
  type RequestKind,
  type RequestsSearch,
  type RequestsTab,
} from "../../requests";
import { useOrgSlug } from "./useOrgSlug";

const kindTones: Record<RequestKind, PillTone> = { claim: "info", membership: "neutral" };

const outcomeTones: Record<RequestItem["request"]["status"], PillTone> = {
  pending: "warning",
  approved: "success",
  denied: "danger",
  cancelled: "neutral",
};

const expanderColumn: Column = { label: "Details", hidden: true, className: "w-9" };
const actionsColumn: Column = {
  label: "Actions",
  kind: "actions",
  hidden: true,
  className: stickyActionsHead,
};

const columns: Record<RequestsTab, Column[]> = {
  decide: [expanderColumn, "Kind", "Request", "Requested by", "Submitted", actionsColumn],
  yours: [expanderColumn, "Kind", "Request", "Status", "Submitted", actionsColumn],
  decided: ["Kind", "Request", "Outcome", "Decided", "Reason"],
};

/** After a Request changes, reload what shows Requests, Teams and claims. */
function useReloadRequests(orgSlug: string) {
  const queryClient = useQueryClient();
  return async () => {
    await Promise.all(
      ["claim-requests", "membership-requests", "teams", "app-registrations"].map((key) =>
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, key] }),
      ),
    );
  };
}

/**
 * The Requests view, for every Organization member: the pending Claim
 * requests and Membership requests they may decide, the ones they or
 * their Teams submitted, and the decided ones. It merges the two kinds'
 * lists; the API says which ones the Account may approve, deny or cancel.
 * The tab and filters live in the URL, so the Team page can link straight
 * to the requests to join one Team.
 */
export function RequestsPage() {
  const orgSlug = useOrgSlug();
  const search = validateRequestsSearch(useSearch({ strict: false }));
  const navigate = useNavigate();
  const setSearch = (next: RequestsSearch, replace = true) => {
    void navigate({
      to: "/o/$orgSlug/requests",
      params: { orgSlug },
      search: validateRequestsSearch(next as Record<string, unknown>),
      replace,
    });
  };
  const tab = search.tab ?? "decide";

  const claimPending = useQuery(claimRequestsQuery(orgSlug, "pending"));
  const claimDecided = useQuery(claimRequestsQuery(orgSlug, "decided"));
  const membershipPending = useQuery(membershipRequestsQuery(orgSlug, "pending"));
  const membershipDecided = useQuery(membershipRequestsQuery(orgSlug, "decided"));

  const all = partitionRequests(
    mergeRequests(claimPending.data ?? [], membershipPending.data ?? []),
    mergeRequests(claimDecided.data ?? [], membershipDecided.data ?? []),
  );
  const shown = {
    decide: filterRequests(all.decide, search),
    yours: filterRequests(all.yours, search),
    decided: filterRequests(all.decided, search),
  };
  const pendingLoading = claimPending.isPending || membershipPending.isPending;
  const decidedLoading = claimDecided.isPending || membershipDecided.isPending;
  const pendingError = claimPending.error ?? membershipPending.error;
  const decidedError = claimDecided.error ?? membershipDecided.error;
  const toDecide = toDecideCount(claimPending.data, membershipPending.data);
  const teamName =
    search.teamId === undefined
      ? undefined
      : ([...all.decide, ...all.yours, ...all.decided].find(
          (r) => r.request.team.id === search.teamId,
        )?.request.team.name ?? "A Team");
  const filtered = search.kind !== undefined || search.teamId !== undefined;
  const clearFilters = () => {
    setSearch({ tab: search.tab });
  };
  // One dialog for the page rather than one per row, so it outlasts the
  // row it decides, which leaves the table once decided.
  const [deciding, setDeciding] = useState<{ item: RequestItem; decision: Decision } | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const onDecide = (item: RequestItem, decision: Decision) => {
    setDeciding({ item, decision });
    setDialogOpen(true);
  };

  const panel = (t: RequestsTab, loading: boolean, error: Error | null) => (
    <>
      <ErrorAlert error={error} />
      <StatusLine
        count={loading ? undefined : shown[t].length}
        kind={search.kind}
        teamName={teamName}
      />
      {loading ? (
        <>
          <p className="sr-only">Loading requests…</p>
          <Table head={columns[t]}>
            <SkeletonRows columns={columns[t].length} />
          </Table>
        </>
      ) : shown[t].length === 0 ? (
        filtered ? (
          <EmptyState
            icon={SearchX}
            title="No requests match these filters"
            action={
              <Button variant="primary" size="sm" onClick={clearFilters}>
                Clear filters
              </Button>
            }
          >
            Clear them to see every request on this tab.
          </EmptyState>
        ) : (
          <NothingYet orgSlug={orgSlug} tab={t} />
        )
      ) : (
        <RequestsTable orgSlug={orgSlug} tab={t} requests={shown[t]} onDecide={onDecide} />
      )}
    </>
  );

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Requests"
        pills={
          toDecide > 0 && (
            <Pill tone="warning" dot>
              {toDecide} to decide
            </Pill>
          )
        }
        description="Claim requests for app registrations a Team isn’t an Entra owner of, and Membership requests from people who want to join a Team. You see what you can decide, what you submitted, and what’s been decided."
      />
      <Filters
        search={search}
        teamName={teamName}
        onChange={(next) => {
          setSearch(next);
        }}
      />
      <Tabs
        label="Requests"
        value={tab}
        onValueChange={(v) => {
          setSearch({ ...search, tab: v as RequestsTab }, false);
        }}
        tabs={[
          {
            value: "decide",
            label: "To decide",
            ...(pendingLoading ? {} : { count: shown.decide.length }),
            content: panel("decide", pendingLoading, pendingError),
          },
          {
            value: "yours",
            label: "Yours",
            ...(pendingLoading ? {} : { count: shown.yours.length }),
            content: panel("yours", pendingLoading, pendingError),
          },
          {
            value: "decided",
            label: "Decided",
            content: panel("decided", decidedLoading, decidedError),
          },
        ]}
      />
      {deciding && (
        <DecideDialog
          // A fresh reason and error for each request and decision.
          key={`${deciding.item.request.id}:${deciding.decision}`}
          orgSlug={orgSlug}
          item={deciding.item}
          decision={deciding.decision}
          open={dialogOpen}
          onOpenChange={setDialogOpen}
        />
      )}
    </main>
  );
}

/**
 * The kind filter, as a row of chips, All, Claim requests and Membership
 * requests, and the Team filter, when a link set one, as a chip that
 * removes it.
 */
function Filters({
  search,
  teamName,
  onChange,
}: {
  search: RequestsSearch;
  teamName: string | undefined;
  onChange: (search: RequestsSearch) => void;
}) {
  const options: { kind: RequestKind | undefined; label: string }[] = [
    { kind: undefined, label: "All" },
    { kind: "claim", label: requestKindPlural.claim },
    { kind: "membership", label: requestKindPlural.membership },
  ];
  return (
    <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-2">
      <div role="group" aria-label="Kind" className="flex flex-wrap gap-1.5">
        {options.map((o) => {
          const selected = search.kind === o.kind;
          return (
            <button
              key={o.label}
              type="button"
              aria-pressed={selected}
              onClick={() => {
                onChange({ ...search, kind: o.kind });
              }}
              className={cx(
                "inline-flex h-7 cursor-pointer items-center gap-1 rounded-pill border px-2.5 text-[12.5px] font-medium select-none",
                controlMotion,
                selected
                  ? "border-accent-soft bg-accent-soft text-accent-soft-fg"
                  : "border-border-strong bg-surface text-fg-2 hover:bg-surface-2 hover:text-fg",
              )}
            >
              {/* The tick says it's chosen, beside the colour. */}
              {selected && <Check aria-hidden size={13} className="-ml-0.5 shrink-0" />}
              {o.label}
            </button>
          );
        })}
      </div>
      {search.teamId !== undefined && teamName !== undefined && (
        <ul aria-label="Active filters" className="flex flex-wrap gap-1.5">
          <li className="inline-flex h-6 items-center gap-1 rounded-pill bg-accent-soft pr-1 pl-2.5 text-xs font-medium text-accent-soft-fg">
            Team: {teamName}
            <button
              type="button"
              aria-label={`Remove filter: Team: ${teamName}`}
              onClick={() => {
                onChange({ ...search, teamId: undefined });
              }}
              className={cx(
                "grid size-[18px] cursor-pointer place-items-center rounded-full hover:bg-current/15",
                controlMotion,
              )}
            >
              <X aria-hidden size={12} />
            </button>
          </li>
        </ul>
      )}
    </div>
  );
}

/** How many requests a tab shows, and what it's filtered by. */
function StatusLine({
  count,
  kind,
  teamName,
}: {
  count: number | undefined;
  kind: RequestKind | undefined;
  teamName: string | undefined;
}) {
  return (
    <p role="status" className="mb-2.5 min-h-5 text-[13px] text-fg-2">
      {count !== undefined && (
        <>
          <b className="font-semibold text-fg">{count}</b>
          {count === 1 ? " request" : " requests"}
          {kind !== undefined && ` · ${requestKindPlural[kind]}`}
          {teamName !== undefined && ` · ${teamName}`}
        </>
      )}
    </p>
  );
}

/** A tab with nothing on it, and no filter to blame. */
function NothingYet({ orgSlug, tab }: { orgSlug: string; tab: RequestsTab }) {
  if (tab === "decide") {
    return (
      <EmptyState icon={CheckCheck} title="Nothing to decide">
        When a request waits for your decision, it shows here.
      </EmptyState>
    );
  }
  if (tab === "yours") {
    return (
      <EmptyState
        icon={Send}
        title="You haven’t asked for anything"
        action={
          <Link
            to="/o/$orgSlug/teams"
            params={{ orgSlug }}
            className={buttonStyles("primary", "sm")}
          >
            Browse Teams
          </Link>
        }
      >
        Your requests to join a Team, and your Teams’ claim requests, wait here for a decision.
      </EmptyState>
    );
  }
  return (
    <EmptyState icon={Inbox} title="Nothing decided yet">
      Approved, denied and cancelled requests show here.
    </EmptyState>
  );
}

type Decision = "approve" | "deny";

/**
 * One tab's table. Pending requests expand to show what the requester
 * wrote; To decide has Approve and Deny, each opening a dialog for an
 * optional reason, and Yours has Cancel where the Account may cancel.
 */
function RequestsTable({
  orgSlug,
  tab,
  requests,
  onDecide,
}: {
  orgSlug: string;
  tab: RequestsTab;
  requests: RequestItem[];
  /** Opens the dialog that approves or denies it. */
  onDecide: (item: RequestItem, decision: Decision) => void;
}) {
  const toast = useToast();
  const reload = useReloadRequests(orgSlug);
  const cancel = useMutation({
    mutationFn: (item: RequestItem): Promise<unknown> =>
      item.kind === "claim"
        ? cancelClaimRequest(orgSlug, item.request.id)
        : cancelMembershipRequest(orgSlug, item.request.id),
    onSuccess: async (_, item) => {
      toast.show({ title: `Cancelled ${requestName(item)}.` });
      await reload();
    },
    onError: reload,
  });
  return (
    <>
      <ErrorAlert error={cancel.error} />
      <Table head={columns[tab]} label={tabLabels[tab]} className={cx(cancel.error && "mt-3")}>
        {requests.map((item) =>
          tab === "decided" ? (
            <DecidedRow key={item.request.id} orgSlug={orgSlug} item={item} />
          ) : (
            <PendingRow
              key={item.request.id}
              orgSlug={orgSlug}
              item={item}
              tab={tab}
              actions={
                tab === "decide" ? (
                  <ActionGroup>
                    <Button
                      variant="primary"
                      size="sm"
                      icon={Check}
                      aria-label={`Approve ${requestName(item)}`}
                      onClick={() => {
                        onDecide(item, "approve");
                      }}
                    >
                      Approve
                    </Button>
                    <Button
                      variant="danger"
                      size="sm"
                      icon={X}
                      aria-label={`Deny ${requestName(item)}`}
                      onClick={() => {
                        onDecide(item, "deny");
                      }}
                    >
                      Deny
                    </Button>
                  </ActionGroup>
                ) : (
                  item.request.canCancel && (
                    <ConfirmDialog
                      size="sm"
                      label="Cancel"
                      triggerLabel={`Cancel ${requestName(item)}`}
                      confirmLabel="Cancel request"
                      title={`Cancel ${requestName(item)}?`}
                      description={
                        item.kind === "claim"
                          ? "Organization admins won’t decide it any more. The Team can request the app registration again later."
                          : "The Team’s owners won’t decide it any more. You can ask to join again later."
                      }
                      disabled={cancel.isPending}
                      onConfirm={() => {
                        cancel.mutate(item);
                      }}
                    />
                  )
                )
              }
            />
          ),
        )}
      </Table>
    </>
  );
}

const tabLabels: Record<RequestsTab, string> = {
  decide: "Requests to decide",
  yours: "Your requests",
  decided: "Decided requests",
};

/** What a Request asks: the app registration or person, then the Team. */
function RequestCell({ orgSlug, item }: { orgSlug: string; item: RequestItem }) {
  const team = item.request.team;
  const teamText =
    team.id === null ? (
      team.name
    ) : (
      <Link
        to="/o/$orgSlug/teams/$teamId"
        params={{ orgSlug, teamId: team.id }}
        className={linkStyles}
      >
        {team.name}
      </Link>
    );
  return (
    <Cell className="min-w-48">
      {item.kind === "claim" ? (
        <Link
          to="/o/$orgSlug/app-registrations/$appRegistrationId"
          params={{ orgSlug, appRegistrationId: item.request.appRegistration.id }}
          className="font-medium text-fg hover:text-link hover:underline"
        >
          {item.request.appRegistration.displayName}
        </Link>
      ) : (
        <span className="font-medium">{capitalize(requesterName(item))}</span>
      )}
      <span className="mt-0.5 block text-xs text-fg-2">
        <span aria-hidden>→ </span>
        <span className="sr-only">{item.kind === "claim" ? "for " : "to join "}</span>
        {teamText}
      </span>
    </Cell>
  );
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

function KindCell({ item }: { item: RequestItem }) {
  return (
    <Cell>
      <Pill tone={kindTones[item.kind]}>{requestKindLabel[item.kind]}</Pill>
    </Cell>
  );
}

/** A pending Request, which expands to show what the requester wrote. */
function PendingRow({
  orgSlug,
  item,
  tab,
  actions,
}: {
  orgSlug: string;
  item: RequestItem;
  tab: "decide" | "yours";
  actions: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const detailId = useId();
  const text = requestText(item);
  return (
    <Fragment>
      <tr>
        <Cell className="w-9 pr-0">
          <Expander
            expanded={open}
            onToggle={() => {
              setOpen(!open);
            }}
            label={`the ${item.kind === "claim" ? "justification" : "message"} of ${requestName(item)}`}
            controls={open ? detailId : undefined}
          />
        </Cell>
        <KindCell item={item} />
        <RequestCell orgSlug={orgSlug} item={item} />
        {tab === "decide" ? (
          <Cell className="whitespace-nowrap">{capitalize(requesterName(item))}</Cell>
        ) : (
          <Cell>
            <Pill tone="warning" dot>
              Request pending
            </Pill>
          </Cell>
        )}
        <Cell className="whitespace-nowrap text-fg-2 tabular-nums">
          <Time at={item.request.createdAt} />
          {tab === "yours" && <span className="block text-xs">by {requesterName(item)}</span>}
        </Cell>
        <Cell actions className={stickyActions}>
          {actions}
        </Cell>
      </tr>
      {open && (
        <tr id={detailId}>
          <td colSpan={columns[tab].length} className="bg-surface-2 py-3 pr-4 pl-12">
            <p className="text-xs font-medium text-fg-3">
              {item.kind === "claim" ? "Justification" : "Message"}
            </p>
            <p className="mt-1 max-w-[70ch] whitespace-pre-wrap [overflow-wrap:anywhere]">
              {text ?? <span className="text-fg-2">They didn’t write a message.</span>}
            </p>
          </td>
        </tr>
      )}
    </Fragment>
  );
}

/** An approved, denied or cancelled Request. */
function DecidedRow({ orgSlug, item }: { orgSlug: string; item: RequestItem }) {
  const r = item.request;
  return (
    <tr>
      <KindCell item={item} />
      <RequestCell orgSlug={orgSlug} item={item} />
      <Cell>
        <span className="inline-flex flex-wrap items-center gap-1.5">
          <Pill tone={outcomeTones[r.status]} dot>
            {claimRequestStatusLabel[r.status]}
          </Pill>
          {r.automatic && <Pill tone="outline">Automatic</Pill>}
        </span>
      </Cell>
      <Cell className="whitespace-nowrap text-fg-2 tabular-nums">
        {r.decidedAt && <Time at={r.decidedAt} />}
        {r.decidedBy && <span className="block text-xs">by {r.decidedBy.displayName}</span>}
      </Cell>
      <Cell className="min-w-48 text-fg-2">{r.reason ?? "—"}</Cell>
    </tr>
  );
}

/** What approving or denying does, in one paragraph. */
function consequence(item: RequestItem, decision: Decision): string {
  const reason = "with your reason if you give one";
  if (item.kind === "claim") {
    const team = item.request.team.name;
    const app = item.request.appRegistration.displayName;
    return decision === "approve"
      ? `${team} claims ${app}, and every other Team’s pending request for it is denied. Each requesting Team’s owners are emailed the outcome, ${reason}.`
      : `${team}’s owners are emailed that it was denied, ${reason}.`;
  }
  const name = capitalize(requesterName(item));
  return decision === "approve"
    ? `${name} becomes a Team member of ${item.request.team.name}: they can edit the Team’s Notes and receive its notification emails. They’re emailed, ${reason}.`
    : `${name} is emailed that it was denied, ${reason}.`;
}

/** The toast once a Request is decided. */
function decidedTitle(item: RequestItem, decision: Decision): string {
  if (decision === "deny") return `Denied ${requestName(item)}.`;
  return item.kind === "claim"
    ? `Approved: ${item.request.team.name} claims ${item.request.appRegistration.displayName}.`
    : `Approved: ${capitalize(requesterName(item))} joined ${item.request.team.name}.`;
}

/**
 * Approves or denies a Request: it quotes what the requester wrote, and
 * takes an optional reason, which the requester, or the requesting Team's
 * owners, are emailed.
 */
function DecideDialog({
  orgSlug,
  item,
  decision,
  open,
  onOpenChange,
}: {
  orgSlug: string;
  item: RequestItem;
  decision: Decision;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const formId = useId();
  const toast = useToast();
  const reload = useReloadRequests(orgSlug);
  const [reason, setReason] = useState("");
  const decidedFocus = useRef<HTMLElement | null>(null);
  const decide = useMutation({
    mutationFn: (): Promise<unknown> =>
      item.kind === "claim"
        ? decideClaimRequest(orgSlug, item.request.id, decision, reason)
        : decideMembershipRequest(orgSlug, item.request.id, decision, reason),
    onSuccess: async () => {
      toast.show({ title: decidedTitle(item, decision) });
      // The row and its buttons leave the table, so focus goes to the
      // open tab's panel rather than nowhere.
      decidedFocus.current = document.querySelector<HTMLElement>("[role=tabpanel]:not([hidden])");
      setReason("");
      onOpenChange(false);
      await reload();
    },
    // It may have been decided or cancelled meanwhile, or the Account may
    // no longer decide it: the lists show what's true now.
    onError: reload,
  });
  const text = requestText(item);
  const approve = decision === "approve";
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) {
          decide.reset();
          setReason("");
        }
        onOpenChange(o);
      }}
      onCloseAutoFocus={(event) => {
        const target = decidedFocus.current;
        decidedFocus.current = null;
        if (target?.isConnected) {
          event.preventDefault();
          target.focus({ preventScroll: true });
        }
      }}
      title={`${approve ? "Approve" : "Deny"} ${requestName(item)}?`}
      description={consequence(item, decision)}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant={approve ? "primary" : "danger-solid"}
            loading={decide.isPending}
            loadingLabel={approve ? "Approving…" : "Denying…"}
          >
            {approve ? "Approve" : "Deny"}
          </Button>
        </>
      }
    >
      <form
        id={formId}
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          decide.mutate();
        }}
      >
        <figure>
          <figcaption className="text-xs font-medium text-fg-2">
            {item.kind === "claim" ? "Justification" : "Message"} from {requesterName(item)}
          </figcaption>
          {text ? (
            <blockquote className="mt-1 max-h-48 overflow-y-auto border-l-2 border-border-strong pl-3 whitespace-pre-wrap text-fg-2 [overflow-wrap:anywhere]">
              {text}
            </blockquote>
          ) : (
            <p className="mt-1 text-fg-2">They didn’t write a message.</p>
          )}
        </figure>
        <Field label="Reason (optional)">
          <Textarea
            rows={3}
            maxLength={JUSTIFICATION_MAX_LENGTH}
            value={reason}
            onChange={(e) => {
              setReason(e.target.value);
            }}
          />
        </Field>
        <ErrorAlert error={decide.error} />
      </form>
    </Dialog>
  );
}
