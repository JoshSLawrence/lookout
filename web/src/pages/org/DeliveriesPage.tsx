import { Mail, RefreshCw } from "lucide-react";

import type { NotificationDelivery } from "../../api/client";
import { deliveriesQuery } from "../../api/queries";
import { PageAction } from "../../components/TabbedPage";
import {
  Button,
  Cell,
  EmptyState,
  ErrorAlert,
  ListFoot,
  ListStatus,
  Pill,
  SkeletonRows,
  Table,
  Time,
  type PillTone,
} from "../../components/ui";
import { counted, deliveryReasonLabel, deliveryStatusLabel, eventKindLabel } from "../../labels";
import { usePagedList } from "../../usePagedList";
import { useOrgSlug } from "./useOrgSlug";

const statusTones: Record<NotificationDelivery["status"], PillTone> = {
  sent: "success",
  pending: "warning",
  sending: "warning",
  failed: "danger",
  unknown: "danger",
};

const head = ["When", "Email", "To", "Status", { label: "Attempts", kind: "num" as const }];

/**
 * The Organization's notification emails, for its Organization admins to
 * troubleshoot: the Email page's Deliveries tab. It's a paged list, newest
 * first (lists-at-scale.md slice 9), of every email Lookout keeps, 90 days'.
 */
export function DeliveriesPage() {
  const orgSlug = useOrgSlug();
  const paged = usePagedList("deliveries", (rows) => deliveriesQuery(orgSlug, rows), {
    items: (p) => p.deliveries,
    total: (p) => p.total,
    describe: (added, shown, total) =>
      `${counted(added, "more email")} shown. Showing ${shown.toLocaleString()} of ${(total ?? shown).toLocaleString()}.`,
    noun: { one: "email", many: "emails" },
    id: (d) => d.id,
  });
  const list = paged.query;
  const deliveries = paged.items;
  // Starting the list again, rather than fetching a page ahead or checking it.
  const refreshing = list.isFetching && !list.isPending && !list.isFetchingNextPage;

  return (
    <>
      <PageAction>
        <Button
          variant="ghost"
          icon={RefreshCw}
          loading={refreshing}
          loadingLabel="Refreshing…"
          disabled={refreshing}
          onClick={() => {
            paged.status.refresh();
          }}
        >
          Refresh
        </Button>
      </PageAction>
      <p className="mb-4 max-w-[70ch] text-sm text-fg-2">
        The notification emails of the last 90 days, newest first.
      </p>
      <ErrorAlert error={list.error} />
      <ListStatus count={paged.foot.total} noun="email" loaded={paged.status} />
      {deliveries === undefined ? (
        !list.isError && (
          <Table head={head} label="Email deliveries">
            <SkeletonRows columns={head.length} />
          </Table>
        )
      ) : deliveries.length === 0 ? (
        <EmptyState icon={Mail} title="No emails yet">
          Lookout lists each notification email here once it sends one, such as an Invitation or a
          test email.
        </EmptyState>
      ) : (
        <>
          <Table head={head} label="Email deliveries">
            {deliveries.map((d) => (
              <tr key={d.id}>
                <Cell className="whitespace-nowrap text-fg-2 tabular-nums">
                  <Time at={d.createdAt} />
                </Cell>
                <Cell className="min-w-56">
                  <div className="font-medium">{eventKindLabel[d.eventKind]}</div>
                  <div className="text-fg-2">{d.subject}</div>
                </Cell>
                <Cell className="min-w-48 [overflow-wrap:anywhere]">
                  <div>{d.recipient}</div>
                  {d.reason && (
                    <div className="mt-1">
                      <Pill tone="neutral">{deliveryReasonLabel[d.reason]}</Pill>
                    </div>
                  )}
                </Cell>
                <Cell className="min-w-40">
                  <Pill tone={statusTones[d.status]} dot>
                    {deliveryStatusLabel[d.status]}
                  </Pill>
                  {d.lastError && <div className="mt-1 text-xs text-fg-2">{d.lastError}</div>}
                </Cell>
                <Cell num>{d.attempts}</Cell>
              </tr>
            ))}
          </Table>
          <ListFoot foot={paged.foot} />
        </>
      )}
    </>
  );
}
