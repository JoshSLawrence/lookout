import { useQuery } from "@tanstack/react-query";

import { deliveriesQuery } from "../../api/queries";
import { Button, Cell, ErrorAlert, Loading, Table, Time, pageWidth } from "../../components/ui";
import { deliveryStatusLabel, eventKindLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

const statusStyles = {
  sent: "text-green-700",
  pending: "text-amber-700",
  sending: "text-amber-700",
  failed: "text-red-700",
  unknown: "text-red-700",
};

/**
 * The Organization's recent notification emails, for its Organization
 * admins to troubleshoot.
 */
export function DeliveriesPage() {
  const orgSlug = useOrgSlug();
  const deliveries = useQuery(deliveriesQuery(orgSlug));

  return (
    <main className={`${pageWidth} py-8`}>
      <div className="flex items-center justify-between gap-4">
        <h2 className="text-lg font-semibold text-stone-900">Email deliveries</h2>
        <Button
          disabled={deliveries.isFetching}
          onClick={() => {
            void deliveries.refetch();
          }}
        >
          Refresh
        </Button>
      </div>
      <p className="mt-1 mb-4 text-sm text-stone-600">
        The 100 most recent notification emails, newest first. Pending emails are retried with
        backoff for about four hours before they fail.
      </p>
      {deliveries.isPending && <Loading />}
      <ErrorAlert error={deliveries.error} />
      {deliveries.data?.length === 0 && (
        <p className="mt-2 text-sm text-stone-500">No emails yet.</p>
      )}
      {deliveries.data && deliveries.data.length > 0 && (
        <Table head={["When", "Email", "To", "Status", "Attempts"]}>
          {deliveries.data.map((d) => (
            <tr key={d.id}>
              <Cell className="whitespace-nowrap text-stone-600">
                <Time at={d.createdAt} />
              </Cell>
              <Cell>
                <div className="font-medium">{eventKindLabel[d.eventKind]}</div>
                <div className="text-stone-600">{d.subject}</div>
              </Cell>
              <Cell className="break-all">{d.recipient}</Cell>
              <Cell>
                <span className={`font-medium ${statusStyles[d.status]}`}>
                  {deliveryStatusLabel[d.status]}
                </span>
                {d.lastError && <div className="mt-1 text-xs text-stone-600">{d.lastError}</div>}
              </Cell>
              <Cell>{d.attempts}</Cell>
            </tr>
          ))}
        </Table>
      )}
    </main>
  );
}
