import { useMutation, useQueryClient, type QueryKey } from "@tanstack/react-query";

import { ConfirmDialog, useToast } from "./ui";

/** An extra address as either list has it. */
export interface Listed {
  id: string;
  address: string;
}

/** Where an extra address is listed, and how to send a change to it. */
export interface ExtraAddressList<TData, TAddress extends Listed> {
  /** The query whose answer lists the addresses. */
  queryKey: QueryKey;
  /** The answer, with the list changed by change. */
  update: (old: TData, change: (list: TAddress[]) => TAddress[]) => TData;
  /** Reloads what a change also changes, such as a digest's count of recipients. */
  afterwards: () => void;
}

/**
 * Removing an extra address, once its dialog is confirmed: it's out of the
 * form at once, with any unsaved change to it, so a Save meanwhile neither
 * counts nor sends it; gone from the list once removed; back in the form,
 * as saved, if not.
 */
export function useRemoveExtraAddress<TData, TAddress extends Listed>({
  address,
  list,
  send,
  gone,
  onRemoving,
}: {
  address: TAddress;
  list: ExtraAddressList<TData, TAddress>;
  send: () => Promise<void>;
  /** The toast's line under "Removed …": what it no longer gets. */
  gone: string;
  /** Hears its removal start, once it's confirmed, and end, whatever it did. */
  onRemoving: (addressId: string, removing: boolean) => void;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const remove = useMutation({
    mutationFn: send,
    onSuccess: async () => {
      // A load still in flight may have read it before it was removed.
      await queryClient.cancelQueries({ queryKey: list.queryKey });
      toast.show({ title: `Removed ${address.address}.`, description: gone, tone: "success" });
      // Gone at once.
      queryClient.setQueryData<TData>(
        list.queryKey,
        (old) => old && list.update(old, (all) => all.filter((x) => x.id !== address.id)),
      );
    },
    onSettled: () => {
      // Gone from the list if it was removed; back in the form if not.
      onRemoving(address.id, false);
      list.afterwards();
    },
  });
  return {
    pending: remove.isPending,
    error: remove.error,
    /** Its row's Remove, a ghost ConfirmDialog. */
    button: (description: string) => (
      <ConfirmDialog
        label="Remove"
        size="xs"
        triggerVariant="ghost"
        triggerLabel={`Remove ${address.address}`}
        confirmLabel={`Remove ${address.address}`}
        description={description}
        disabled={remove.isPending}
        onConfirm={() => {
          onRemoving(address.id, true);
          remove.mutate();
        }}
      />
    ),
  };
}
