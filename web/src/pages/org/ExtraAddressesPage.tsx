import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useId, useRef, useState } from "react";

import {
  ApiError,
  type OrganizationDigestExtra,
  type OrganizationDigestExtraAddress,
  type OrganizationDigestExtraVersion,
} from "../../api/client";
import {
  addOrganizationDigestExtraAddress,
  organizationDigestExtraQuery,
  removeOrganizationDigestExtraAddress,
  setOrganizationDigestExtraAddress,
  setOrganizationDigestExtraSchedule,
} from "../../api/queries";
import { CadencePill, ScheduleFields } from "../../components/Digests";
import { AddressText } from "../../components/TeamEmail";
import {
  Button,
  Callout,
  Card,
  Cell,
  ConfirmDialog,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  Input,
  Pill,
  Radio,
  Select,
  SkeletonRows,
  Table,
  Time,
  useToast,
} from "../../components/ui";
import { sameSchedule, scheduleToSave, type Schedule } from "../../digests";
import {
  allowedHelp,
  blockedNote,
  domainProblem,
  noDomainsNote,
  noneAllowed,
} from "../../extraAddresses";
import { describeDigestSchedule } from "../../labels";
import { ExtraAddressSettingsCards } from "./ExtraAddressSettings";
import { useOrgSlug } from "./useOrgSlug";

/** What each version of the Organization digest is, as the tab names it. */
const versions: [OrganizationDigestExtraVersion, string, string][] = [
  ["member", "Member", "What an Organization member’s digest says."],
  ["admin", "Admin", "Adds connection problems and links only Organization admins can open."],
];

/** What choosing the Admin version for an address warns, before it's saved. */
const adminWarning =
  "The Admin version names your Entra connections and their problems. Everyone who can read this mailbox will see it.";

const versionLabel: Record<OrganizationDigestExtraVersion, string> = {
  member: "Member",
  admin: "Admin",
};

const head = ["Address", "Version", "Last sent", { label: "Actions", kind: "actions" as const }];

/**
 * The Email page's Extra addresses tab, for Organization admins only: the
 * mailboxes with no Lookout Account that get the Organization digest, each
 * the Member or the Admin version, and the one schedule they share; and
 * the Allowed domains every extra address must be in, and the Notification
 * contact (ExtraAddressSettingsCards). The Email page shows it to
 * Organization admins only, and the server refuses anyone else.
 */
export function ExtraAddressesPage() {
  const orgSlug = useOrgSlug();
  const extra = useQuery(organizationDigestExtraQuery(orgSlug));
  const x = extra.data;
  return (
    <div className="flex flex-col gap-5">
      <Card
        region
        title="Organization digest"
        pills={x && <CadencePill cadence={x.schedule.cadence} />}
        actions={x && <EditSchedule orgSlug={orgSlug} saved={x} />}
        description={
          <>
            Send the Organization digest to mailboxes with no Lookout Account, such as a
            distribution list or a shared mailbox. They share one schedule, in the Organization’s
            time zone
            {x ? `: ${describeDigestSchedule(x.schedule)}` : "."}
            {x?.schedule.nextDigestAt && (
              <>
                {" "}
                Next: <Time at={x.schedule.nextDigestAt} timeZone={x.schedule.timeZone} />.
              </>
            )}
          </>
        }
        footer={
          x && (
            <>
              <AddAddress orgSlug={orgSlug} extra={x} />
              <span className="text-xs text-fg-2">
                <span className="tabular-nums">
                  {x.addresses.length} of {x.limit}
                </span>
                . The Admin version adds connection problems and links only Organization admins can
                open.
              </span>
            </>
          )
        }
      >
        <ErrorAlert error={extra.error} />
        {extra.isPending && (
          <Table head={head} label="Extra addresses">
            <SkeletonRows columns={head.length} />
          </Table>
        )}
        {x?.addresses.length === 0 && (
          <p className="text-sm text-fg-2">
            No extra addresses yet. Members who sign in turn the Organization digest on for
            themselves, on their Notifications page.
          </p>
        )}
        {x && x.addresses.length > 0 && (
          <Table head={head} label="Extra addresses">
            {x.addresses.map((a) => (
              <AddressRow key={a.id} orgSlug={orgSlug} address={a} />
            ))}
          </Table>
        )}
      </Card>
      <ExtraAddressSettingsCards orgSlug={orgSlug} />
    </div>
  );
}

/** The schedule the extra addresses share, in a dialog. */
function EditSchedule({ orgSlug, saved }: { orgSlug: string; saved: OrganizationDigestExtra }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const scheduleOf = (x: OrganizationDigestExtra): Schedule => ({
    cadence: x.schedule.cadence,
    time: x.schedule.time,
    weekday: x.schedule.weekday,
  });
  const [draft, setDraft] = useState<Schedule>(scheduleOf(saved));
  const save = useMutation({
    mutationFn: (s: Schedule) => setOrganizationDigestExtraSchedule(orgSlug, s),
    onSuccess: (schedule) => {
      toast.show({ title: "Saved the extra addresses’ schedule.", tone: "success" });
      setOpen(false);
      queryClient.setQueryData<OrganizationDigestExtra>(
        organizationDigestExtraQuery(orgSlug).queryKey,
        (old) => old && { ...old, schedule },
      );
      // The Organization digest's count of recipients may change too.
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "organization-digest"] });
    },
  });
  // Only what its cadence shows is compared and saved.
  const toSave = scheduleToSave(draft, scheduleOf(saved));
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (o) setDraft(scheduleOf(saved));
        save.reset();
        setOpen(o);
      }}
      trigger={
        <Button size="xs" variant="ghost">
          Change schedule
        </Button>
      }
      title="When the Organization digest goes to extra addresses"
      description={`One schedule for all of them, in the Organization’s time zone, ${saved.schedule.timeZone}. Members choose their own.`}
      form={{
        label: "The extra addresses’ schedule",
        onSubmit: () => {
          save.mutate(toSave);
        },
      }}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            variant="primary"
            disabled={sameSchedule(toSave, saved.schedule)}
            loading={save.isPending}
            loadingLabel="Saving…"
          >
            Save
          </Button>
        </>
      }
    >
      <div className="flex flex-wrap items-end gap-3">
        <ScheduleFields value={draft} onChange={setDraft} disabled={save.isPending} />
      </div>
      <ErrorAlert error={save.error} />
    </Dialog>
  );
}

/** When Lookout last emailed an address, or why it gets nothing. */
function LastSent({ address }: { address: OrganizationDigestExtraAddress }) {
  if (address.blocked === "domain") {
    return (
      <span className="flex flex-col items-start gap-1">
        <Pill tone="danger">Blocked: domain not allowed</Pill>
        <span className="text-xs whitespace-normal text-fg-2">{blockedNote}</span>
      </span>
    );
  }
  const last = address.lastDelivery;
  if (last === null) return <span className="text-fg-2">Not emailed yet</span>;
  switch (last.status) {
    case "sent":
      return <Time at={last.at} />;
    case "failed":
      return <span className="text-danger">Last email failed</span>;
    case "unknown":
      return <span className="text-fg-2">Last email may not have arrived</span>;
    default:
      return <span className="text-fg-2">Sending…</span>;
  }
}

function AddressRow({
  orgSlug,
  address,
}: {
  orgSlug: string;
  address: OrganizationDigestExtraAddress;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "organization-digest"] });
  };
  const change = useMutation({
    mutationFn: (v: OrganizationDigestExtraVersion) =>
      setOrganizationDigestExtraAddress(orgSlug, address.id, v),
    onSuccess: (saved) => {
      toast.show({
        title: `${saved.address} gets the ${versionLabel[saved.version]} version.`,
        description:
          saved.version === "admin"
            ? "It names your Entra connections and their problems, from the next digest."
            : "From the next digest.",
        tone: "success",
      });
      refresh();
    },
  });
  const remove = useMutation({
    mutationFn: () => removeOrganizationDigestExtraAddress(orgSlug, address.id),
    onSuccess: () => {
      toast.show({
        title: `Removed ${address.address}.`,
        description: "It gets the Organization digest no more.",
        tone: "success",
      });
      refresh();
    },
  });
  // Switching to the Admin version waits for a confirmation, as adding
  // with it warns; switching back to Member saves at once.
  const [confirmAdmin, setConfirmAdmin] = useState(false);
  // The confirmation opens from the Select, not a trigger of its own, so
  // focus goes back to the Select when it closes, or, while the Select is
  // disabled saving the change, to the card's heading.
  const versionSelect = useRef<HTMLSelectElement>(null);
  const refocus = (event: Event) => {
    event.preventDefault();
    const select = versionSelect.current;
    if (select?.isConnected && !select.disabled) {
      select.focus();
      return;
    }
    const heading =
      select?.closest("section")?.querySelector<HTMLElement>("h2") ??
      document.querySelector<HTMLElement>("main h1");
    if (heading) {
      heading.tabIndex = -1;
      heading.focus();
    }
  };
  const label = address.address;
  return (
    <>
      <tr>
        <Cell className="min-w-56 font-semibold [overflow-wrap:break-word]">
          <AddressText address={label} />
        </Cell>
        <Cell className="w-36">
          <Select
            ref={versionSelect}
            aria-label={`Version for ${label}`}
            value={change.isPending ? change.variables : address.version}
            // A blocked address gets nothing, so which version is moot until
            // its domain is allowed again.
            disabled={address.blocked !== undefined || change.isPending || remove.isPending}
            onChange={(e) => {
              const v = e.target.value as OrganizationDigestExtraVersion;
              if (v === "admin") {
                setConfirmAdmin(true);
              } else {
                change.mutate(v);
              }
            }}
          >
            {versions.map(([v, name]) => (
              <option key={v} value={v}>
                {name}
              </option>
            ))}
          </Select>
        </Cell>
        <Cell className="min-w-36 whitespace-nowrap tabular-nums">
          <Dialog
            open={confirmAdmin}
            onOpenChange={setConfirmAdmin}
            onCloseAutoFocus={refocus}
            title={`Send ${label} the Admin version?`}
            description="From its next digest, it gets what an Organization admin’s digest says: connection problems, and links only Organization admins can open."
            footer={
              <>
                <DialogClose>
                  <Button>Cancel</Button>
                </DialogClose>
                <Button
                  variant="primary"
                  onClick={() => {
                    setConfirmAdmin(false);
                    change.mutate("admin");
                  }}
                >
                  Use the Admin version
                </Button>
              </>
            }
          >
            <Callout tone="warning">{adminWarning}</Callout>
          </Dialog>
          <LastSent address={address} />
        </Cell>
        <Cell className="text-right whitespace-nowrap">
          <ConfirmDialog
            label="Remove"
            size="xs"
            triggerVariant="ghost"
            triggerLabel={`Remove ${label}`}
            confirmLabel={`Remove ${label}`}
            description="It stops getting the Organization digest at once. Lookout doesn’t email it to say so."
            disabled={remove.isPending}
            onConfirm={() => {
              remove.mutate();
            }}
          />
        </Cell>
      </tr>
      {(change.error ?? remove.error) && (
        <tr>
          <Cell colSpan={head.length}>
            <ErrorAlert error={change.error ?? remove.error} />
          </Cell>
        </tr>
      )}
    </>
  );
}

/**
 * Add an address: a dialog for one email address and its version, the
 * Member version to start. Choosing the Admin version warns that everyone
 * who reads the mailbox sees the Organization's connections. The server
 * checks everything again.
 */
function AddAddress({ orgSlug, extra }: { orgSlug: string; extra: OrganizationDigestExtra }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const group = useId();
  const allowed = extra.allowedDomains;
  const [open, setOpen] = useState(false);
  const [address, setAddress] = useState("");
  const [version, setVersion] = useState<OrganizationDigestExtraVersion>("member");
  const [problem, setProblem] = useState<string | undefined>();
  const add = useMutation({
    mutationFn: () => addOrganizationDigestExtraAddress(orgSlug, address.trim(), version),
    onSuccess: (added) => {
      toast.show({
        title: `Added ${added.extraAddress.address}.`,
        description: added.noticeSent
          ? "Lookout is emailing it now, to say it was added and what it will get."
          : "Lookout told it about its email in the last day, so it isn’t emailed again.",
        tone: "success",
      });
      setOpen(false);
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "organization-digest"] });
    },
  });
  // Errors about the address itself go under the field; others in an alert.
  const fieldCodes = [
    "invalid_address",
    "already_listed",
    "is_organization_member",
    "domain_not_allowed",
  ];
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
          setVersion("member");
        }
        setProblem(undefined);
        add.reset();
        setOpen(o);
      }}
      trigger={
        <Button
          size="sm"
          icon={Plus}
          disabled={extra.addresses.length >= extra.limit || noneAllowed(allowed)}
          title={noneAllowed(allowed) ? noDomainsNote : undefined}
        >
          Add an address
        </Button>
      }
      title="Add an address to the Organization digest"
      description="For a distribution list or shared mailbox with no Lookout Account. People who sign in turn the Organization digest on for themselves."
      form={{
        label: "Add an extra address",
        onSubmit: () => {
          const a = address.trim();
          if (!/^[^\s@<>,]+@[^\s@<>,]+$/.test(a)) {
            setProblem("Enter one email address, such as it-leadership@contoso.example.");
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
            // Not type=email, as for a Team's extra address.
            inputMode="email"
            autoComplete="off"
            spellCheck={false}
            placeholder={`it-leadership@${allowed.domains.at(0) ?? "contoso.example"}`}
            value={address}
            onChange={(e) => {
              setAddress(e.target.value);
              setProblem(undefined);
            }}
          />
        </Field>
        <fieldset className="flex flex-col gap-3">
          <legend className="mb-2 text-xs font-medium text-fg-2">Version</legend>
          {versions.map(([v, name, help]) => (
            <Radio
              key={v}
              name={group}
              label={name}
              help={help}
              checked={version === v}
              onChange={() => {
                setVersion(v);
              }}
            />
          ))}
        </fieldset>
        {version === "admin" ? (
          <Callout tone="warning">{adminWarning}</Callout>
        ) : (
          <Callout tone="info">
            Lookout emails this address once now, to say it was added, what it will get and who can
            remove it.
          </Callout>
        )}
        {fieldError === undefined && <ErrorAlert error={add.error} />}
      </div>
    </Dialog>
  );
}
