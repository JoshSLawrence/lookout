import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import type { AppRegistration, ClientSecret, ExpiredCleanupQueued } from "../api/client";
import { cleanUpExpiredClientSecrets } from "../api/queries";
import { expiredName } from "../expiredCleanup";
import { plural } from "../labels";
import { Button, Cell, Dialog, DialogClose, ErrorAlert, Pill, Table, Time } from "./ui";

/** What the tab says once a cleanup is queued: how many, and any left. */
function queuedMessage(res: ExpiredCleanupQueued, one?: ClientSecret): string {
  const what =
    one && res.queued.length === 1
      ? expiredName(one)
      : plural(res.queued.length, "expired client secret");
  let message = `Cleanup queued. Lookout deletes ${what} from Entra within a minute; reload to see it.`;
  const [left] = res.skipped;
  if (res.skipped.length === 1 && left) {
    message += ` One was left: ${left.message}`;
  } else if (res.skipped.length > 1) {
    message += ` ${String(res.skipped.length)} were left; reload the app registration to see why.`;
  }
  return message;
}

/**
 * Clean up expired (#400, §10.5): a dialog that lists the Expired client
 * secrets Lookout will delete from Entra, with nothing typed (D21), and
 * queues them. From a row, it lists that one and its trigger is the row's
 * Clean up, an extra-small red ghost; from the tab, it lists them all, its
 * trigger is Clean up expired… in the page's header, and it counts those
 * that are exempt, which stay. Focus goes to Cancel, so Enter doesn't
 * delete.
 */
export function ExpiredCleanupDialog({
  orgSlug,
  app,
  secrets,
  exempt = 0,
  onOpen,
  onDone,
}: {
  orgSlug: string;
  app: AppRegistration;
  /** What it deletes: one, from its row, or every one, from the tab. */
  secrets: ClientSecret[];
  /** From the tab: how many more have expired and are exempt. */
  exempt?: number;
  onOpen: () => void;
  /** Says what was queued, in the tab's success Callout. */
  onDone: (message: string) => void;
}) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const one = secrets.length === 1 && exempt === 0 ? secrets[0] : undefined;
  const fromRow = one !== undefined;
  const clean = useMutation({
    mutationFn: () =>
      cleanUpExpiredClientSecrets(
        orgSlug,
        app.id,
        secrets.map((s) => s.keyId),
      ),
    onSuccess: async (res) => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
      setOpen(false);
      onDone(queuedMessage(res, one));
    },
    // Something changed since the page loaded: show it.
    onError: () =>
      queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] }),
  });
  const n = secrets.length;
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) {
          clean.reset();
          onOpen();
        }
        setOpen(o);
      }}
      trigger={
        fromRow ? (
          <Button
            variant="danger"
            size="xs"
            aria-label={`Clean up the expired client secret ${expiredName(one)}`}
          >
            Clean up
          </Button>
        ) : (
          <Button variant="danger">Clean up expired…</Button>
        )
      }
      title={fromRow ? "Clean up the expired client secret" : "Clean up expired client secrets"}
      subject={app.displayName}
      description={
        fromRow
          ? `Lookout deletes it from ${app.displayName} in Entra. It can’t sign in any more, so nothing that works today stops working. This can’t be undone.`
          : `Lookout deletes these ${String(n)} from ${app.displayName} in Entra. None of them can sign in any more, so nothing that works today stops working. This can’t be undone.`
      }
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            variant="danger-solid"
            loading={clean.isPending}
            loadingLabel="Queuing…"
            onClick={() => {
              clean.mutate();
            }}
          >
            {fromRow ? "Delete from Entra" : `Delete ${plural(n, "client secret")}`}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <Table
          head={["Client secret", "Expired"]}
          label={
            fromRow ? "The expired client secret to delete" : "The expired client secrets to delete"
          }
        >
          {secrets.map((s) => (
            <tr key={s.keyId}>
              <Cell className="align-top">
                <span className="[overflow-wrap:anywhere]">{expiredName(s)}</span>
                {s.hint && (
                  <>
                    {" "}
                    <code className="text-fg-3">{s.hint}…</code>
                  </>
                )}
              </Cell>
              <Cell className="align-top whitespace-nowrap">
                {s.endAt && <Time at={s.endAt} />}
              </Cell>
            </tr>
          ))}
        </Table>
        {exempt > 0 && (
          <p className="text-fg-2">
            {exempt === 1
              ? "1 more has expired and is exempt, so it stays."
              : `${String(exempt)} more have expired and are exempt, so they stay.`}
          </p>
        )}
        <ErrorAlert error={clean.error} />
      </div>
    </Dialog>
  );
}

/** That a client secret's cleanup is queued, among its row's Pills. */
export function CleanupQueuedPill() {
  return (
    <Pill tone="info" dot className="shrink-0">
      Cleanup queued
    </Pill>
  );
}
