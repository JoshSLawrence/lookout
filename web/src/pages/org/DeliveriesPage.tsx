import { useQuery } from "@tanstack/react-query";
import { Mail, RefreshCw } from "lucide-react";

import type { NotificationDelivery } from "../../api/client";
import { deliveriesQuery } from "../../api/queries";
import {
  Button,
  Cell,
  EmptyState,
  ErrorAlert,
  Pill,
  SkeletonRows,
  Table,
  Time,
  type PillTone,
} from "../../components/ui";
import { deliveryReasonLabel, deliveryStatusLabel, eventKindLabel } from "../../labels";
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
 * The Organization's recent notification emails, for its Organization
 * admins to troubleshoot: the Email page's Deliveries tab.
 */
export function DeliveriesPage() {
  const orgSlug = useOrgSlug();
  const deliveries = useQuery(deliveriesQuery(orgSlug));

  return (
    <>
      <div className="mb-4 flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
        <p className="max-w-[70ch] text-sm text-fg-2">
          The 100 most recent notification emails, newest first. Pending emails are retried with
          backoff for about four hours before they fail.
        </p>
        <Button
          icon={RefreshCw}
          loading={deliveries.isFetching && !deliveries.isPending}
          loadingLabel="Refreshing…"
          disabled={deliveries.isFetching}
          onClick={() => {
            void deliveries.refetch();
          }}
        >
          Refresh
        </Button>
      </div>
      <ErrorAlert error={deliveries.error} />
      {deliveries.isPending && (
        <Table head={head} label="Email deliveries">
          <SkeletonRows columns={head.length} />
        </Table>
      )}
      {deliveries.data?.length === 0 && (
        <EmptyState icon={Mail} title="No emails yet">
          Lookout lists each notification email here once it sends one, such as an Invitation or a
          test email.
        </EmptyState>
      )}
      {deliveries.data && deliveries.data.length > 0 && (
        <Table head={head} label="Email deliveries">
          {deliveries.data.map((d) => (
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
      )}
    </>
  );
}
