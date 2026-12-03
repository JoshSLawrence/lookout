import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useState, type ReactNode } from "react";

import { ApiError, type ExtraAddressAllowedDomains } from "../api/client";
import { allowedHelp, domainProblem, noDomainsNote, noneAllowed } from "../extraAddresses";
import { Button, Callout, Dialog, DialogClose, ErrorAlert, Field, Input, useToast } from "./ui";
import type { ExtraAddressList, Listed } from "./useRemoveExtraAddress";

/**
 * Adding and removing an extra address, a Team's or the Organization
 * digest's: each happens at once, in its dialog, and leaves the page's
 * other changes unsaved (direction.md, Saving settings). The address shows,
 * or goes, in the cached list at once, before the reload after.
 */

/**
 * The list with added in it, where the server puts it: by address, ignoring
 * case. The reload after puts it exactly where the server does.
 */
function withAdded<T extends Listed>(list: T[], added: T): T[] {
  const key = (x: T) => x.address.toLowerCase();
  const rest = list.filter((x) => x.id !== added.id);
  const at = rest.findIndex((x) => key(x).localeCompare(key(added)) > 0);
  return at === -1 ? [...rest, added] : [...rest.slice(0, at), added, ...rest.slice(at)];
}

/** The server's refusals about the address itself, which go under its field. */
const fieldCodes = [
  "invalid_address",
  "already_listed",
  "is_organization_member",
  "domain_not_allowed",
];

/**
 * Add an address: a dialog for one email address and what it gets, which
 * children choose. The server checks everything again; the dialog only
 * catches what it can before sending, and shows the server's refusals about
 * the address under its field.
 */
export function AddExtraAddress<TData, TAddress extends Listed>({
  list,
  send,
  allowed,
  full,
  title,
  description,
  mailbox,
  toldAbout,
  onOpen,
  children,
}: {
  list: ExtraAddressList<TData, TAddress>;
  /** Adds the address, as typed and trimmed, with what children chose. */
  send: (address: string) => Promise<{ extraAddress: TAddress; noticeSent: boolean }>;
  /** The domains it may be in. */
  allowed: ExtraAddressAllowedDomains;
  /** Whether the list has as many as it may. */
  full: boolean;
  title: string;
  description: string;
  /** The example mailbox's name, before its @: "it-team". */
  mailbox: string;
  /** What Lookout told it about in the last day, if it isn't emailed again: "its email". */
  toldAbout: string;
  /** Starts what children choose afresh, as the dialog opens. */
  onOpen: () => void;
  /** What it gets, and what adding it means, between the field and any error. */
  children: ReactNode;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [address, setAddress] = useState("");
  const [problem, setProblem] = useState<string | undefined>();
  const add = useMutation({
    mutationFn: () => send(address.trim()),
    onSuccess: async (added) => {
      // A load still in flight may have read the list before it was added.
      await queryClient.cancelQueries({ queryKey: list.queryKey });
      toast.show({
        title: `Added ${added.extraAddress.address}.`,
        description: added.noticeSent
          ? "Lookout is emailing it now, to say it was added and what it will get."
          : `Lookout told it about ${toldAbout} in the last day, so it isn’t emailed again.`,
        tone: "success",
      });
      setOpen(false);
      // Shown at once, before the reload, with any unsaved change to the
      // others kept, as the form's changes are laid over what's saved.
      queryClient.setQueryData<TData>(
        list.queryKey,
        (old) => old && list.update(old, (all) => withAdded(all, added.extraAddress)),
      );
    },
    onSettled: list.afterwards,
  });
  const fieldError =
    problem ??
    (add.error instanceof ApiError && fieldCodes.includes(add.error.code)
      ? add.error.message
      : undefined);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) {
          setAddress("");
          onOpen();
        }
        setProblem(undefined);
        add.reset();
        setOpen(o);
      }}
      trigger={
        <Button
          size="sm"
          icon={Plus}
          disabled={full || noneAllowed(allowed)}
          title={noneAllowed(allowed) ? noDomainsNote : undefined}
        >
          Add an address
        </Button>
      }
      title={title}
      description={description}
      form={{
        label: "Add an extra address",
        onSubmit: () => {
          const a = address.trim();
          if (!/^[^\s@<>,]+@[^\s@<>,]+$/.test(a)) {
            setProblem(`Enter one email address, such as ${mailbox}@contoso.example.`);
            return;
          }
          const outside = domainProblem(allowed, a);
          if (outside) {
            setProblem(outside);
            return;
          }
          setProblem(undefined);
          add.mutate();
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button type="submit" variant="primary" loading={add.isPending} loadingLabel="Adding…">
            Add address
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <Field label="Email address" help={allowedHelp(allowed)} error={fieldError}>
          <Input
            // Not type=email: the browser would refuse some addresses before
            // the dialog could say why, in its own words.
            inputMode="email"
            autoComplete="off"
            spellCheck={false}
            placeholder={`${mailbox}@${allowed.domains.at(0) ?? "contoso.example"}`}
            value={address}
            onChange={(e) => {
              setAddress(e.target.value);
              setProblem(undefined);
            }}
          />
        </Field>
        {children}
        {fieldError === undefined && <ErrorAlert error={add.error} />}
      </div>
    </Dialog>
  );
}

/** What adding an address means, when it's emailed to say so. */
export function AddedNotice() {
  return (
    <Callout tone="info">
      Lookout emails this address once now, to say it was added, what it will get and who can remove
      it.
    </Callout>
  );
}
