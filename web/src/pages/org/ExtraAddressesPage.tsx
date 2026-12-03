import { type QueryClient, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useId, useRef, useState } from "react";

import {
  type ExtraAddressSettings,
  type OrganizationDigestExtra,
  type OrganizationDigestExtraAddress,
  type OrganizationDigestExtraVersion,
} from "../../api/client";
import {
  addOrganizationDigestExtraAddress,
  extraAddressSettingsQuery,
  orgQuery,
  organizationDigestExtraQuery,
  removeOrganizationDigestExtraAddress,
  setExtraAddressSettings,
  setOrganizationDigestExtraAddress,
  setOrganizationDigestExtraSchedule,
} from "../../api/queries";
import { CadencePill, ScheduleFields } from "../../components/Digests";
import { AddExtraAddress, AddedNotice } from "../../components/AddExtraAddress";
import { AddressText } from "../../components/TeamEmail";
import {
  useRemoveExtraAddress,
  type ExtraAddressList,
} from "../../components/useRemoveExtraAddress";
import {
  Button,
  Callout,
  Card,
  Cell,
  ChangedMark,
  Dialog,
  DialogClose,
  ErrorAlert,
  Pill,
  Radio,
  SAVE_TIMEOUT_MS,
  Select,
  SettingsForm,
  SkeletonRows,
  Table,
  Time,
  useSettingsForm,
  useToast,
  withinTime,
  type SettingValues,
  type SettingsFormState,
  type SettingsPart,
} from "../../components/ui";
import { sameSchedule, scheduleToSave, type Schedule } from "../../digests";
import { blockedNote } from "../../extraAddresses";
import {
  savedBlockedNote,
  contactRefused,
  extraAddresses,
  narrows,
  narrowingTitle,
  orList,
  sameContact,
  sameDomains,
  settingsChanged,
  settingsKeys,
  settingsOf,
  settingsPartName,
  settingsValues,
  versionKey,
  versionOf,
  versionPartName,
  versionValues,
} from "../../extraAddressSettings";
import { describeDigestSchedule } from "../../labels";
import { AllowedDomainsCard, NotificationContactCard } from "./ExtraAddressSettings";
import { useOrgSlug } from "./useOrgSlug";

/** What each version of the Organization digest is, as the tab names it. */
const versions: [OrganizationDigestExtraVersion, string, string][] = [
  ["member", "Member", "What an Organization member’s digest says."],
  ["admin", "Admin", "Adds connection problems and links only Organization admins can open."],
];

/** What the Admin version shows, before saying who will read it. */
const adminNames = "The Admin version names your Entra connections and their problems.";

/** What choosing the Admin version for a new address warns, before it's added. */
const adminWarning = `${adminNames} Everyone who can read this mailbox will see it.`;

const head = ["Address", "Version", "Last sent", { label: "Actions", kind: "actions" as const }];

/** The settings keys of the Allowed domains and the Notification contact. */
const settingsKeyList = Object.values(settingsKeys);

/** A question before a save that would block extra addresses, waiting for its answer. */
interface BlockQuestion {
  title: string;
  wouldBlock: number;
}

/**
 * The Email page's Extra addresses tab, for Organization admins only: the
 * mailboxes with no Lookout Account that get the Organization digest, each
 * the Member or the Admin version, and the one schedule they share; and
 * the Allowed domains every extra address must be in, and the Notification
 * contact. The Email page shows it to Organization admins only, and the
 * server refuses anyone else.
 *
 * The Allowed domains, Any domain, the Notification contact and each
 * address's version are one settings form (direction.md §3, Saving
 * settings), whose Save sends the settings if they changed and a request
 * for each address whose version did, then reloads once. A Save that
 * narrows the domains asks the server first how many extra addresses it
 * would block, and if any, asks before sending anything. The schedule
 * keeps its dialog; adding and removing an address happen in theirs, at
 * once, and keep the other changes.
 */
export function ExtraAddressesPage() {
  const orgSlug = useOrgSlug();
  const queryClient = useQueryClient();
  const extra = useQuery(organizationDigestExtraQuery(orgSlug));
  const settings = useQuery(extraAddressSettingsQuery(orgSlug));
  const orgName = useQuery(orgQuery(orgSlug)).data?.name ?? "this Organization";
  const x = extra.data;
  const s = settings.data;
  const extraKey = organizationDigestExtraQuery(orgSlug).queryKey;
  const settingsKey = extraAddressSettingsQuery(orgSlug).queryKey;

  // The addresses whose removal is under way, confirmed in its dialog: out
  // of the form, with any unsaved change to them, so a Save meanwhile
  // neither counts nor sends them. Back in, as saved, if it fails.
  const [removing, setRemoving] = useState<ReadonlySet<string>>(() => new Set());
  const onRemoving = useCallback((addressId: string, on: boolean) => {
    setRemoving((was) => {
      if (was.has(addressId) === on) return was;
      const next = new Set(was);
      if (on) next.add(addressId);
      else next.delete(addressId);
      return next;
    });
  }, []);
  const kept = x?.addresses.filter((a) => !removing.has(a.id));

  // What the save under way saved, for the one reload after it: one object
  // for the form's life, written and read only by the save.
  const [savedNow] = useState(() => new Set<"settings" | "versions">());

  // The version of the settings the person's changes to them started from,
  // from their first change until none is unsaved: a save sends it, so one
  // that someone else's save has overtaken is refused, even after a reload
  // has brought theirs, until they're discarded. Lookout doesn't merge two
  // people's settings.
  const [base, setBase] = useState<number | null>(null);

  // How many extra addresses the settings' last save blocked, which the
  // bar adds to "Saved 2 changes.".
  const blockedBySave = useRef(0);

  // The question before a save that would block extra addresses, and its
  // answer, which the save waits for.
  const [question, setQuestion] = useState<BlockQuestion | null>(null);
  const answer = useRef<((block: boolean) => void) | null>(null);
  const answerWith = (block: boolean) => {
    const resolve = answer.current;
    answer.current = null;
    setQuestion(null);
    resolve?.(block);
  };
  // A question still open as the page goes sends nothing.
  useEffect(() => {
    const pending = answer;
    return () => {
      pending.current?.(false);
      pending.current = null;
    };
  }, []);
  const ask = (q: BlockQuestion) =>
    new Promise<boolean>((resolve) => {
      answer.current = resolve;
      setQuestion(q);
    });

  /** What a PUT of the settings sends, from the form's values. */
  const bodyOf = (values: SettingValues, saved: ExtraAddressSettings, dryRun: boolean) => ({
    ...settingsOf(values),
    version: base ?? saved.version,
    dryRun,
  });

  const settingsPart: SettingsPart<SettingValues>[] = s
    ? [
        {
          name: settingsPartName,
          keys: settingsKeyList,
          queryKey: settingsKey,
          // A change that narrows the domains may block extra addresses:
          // the server says how many first, and if any, the person is
          // asked before anything is sent (settings-save.md §4.4).
          confirm: async (values) => {
            if (!narrows(s, values)) return true;
            // The dry run has the save's time limit: it isn't a person.
            const dry = await withinTime(
              setExtraAddressSettings(orgSlug, bodyOf(values, s, true)),
              SAVE_TIMEOUT_MS,
            );
            if (dry.wouldBlock === 0) return true;
            return ask({ title: narrowingTitle(s, values), wouldBlock: dry.wouldBlock });
          },
          save: async (values) => {
            const saved = await setExtraAddressSettings(orgSlug, bodyOf(values, s, false));
            savedNow.add("settings");
            // How many extra addresses this save stopped emailing, as the
            // API counted them saving it, for the bar's line.
            blockedBySave.current = saved.wouldBlock;
            const old = queryClient.getQueryData<ExtraAddressSettings>(settingsKey);
            return (
              old && {
                ...old,
                anyDomain: saved.anyDomain,
                domains: saved.domains,
                notificationContact: saved.notificationContact,
                version: saved.version,
              }
            );
          },
          savedNote: () => savedBlockedNote(blockedBySave.current),
          conflict: (error) =>
            settingsChanged(error)
              ? "Someone changed the Allowed domains or the Notification contact after you opened them."
              : null,
        },
      ]
    : [];
  // Each address's version, a PATCH for each that changed. Its answer is
  // that address, so the part writes it into the list itself, cancelling
  // any load of it first, as the form does for a part's own query.
  const versionParts: SettingsPart<SettingValues>[] = (kept ?? []).map(({ id, address }) => ({
    name: versionPartName(address),
    keys: [versionKey(id)],
    queryKey: extraKey,
    save: async (values) => {
      const saved = await setOrganizationDigestExtraAddress(orgSlug, id, versionOf(values, id));
      savedNow.add("versions");
      await queryClient.cancelQueries({ queryKey: extraKey, exact: true });
      queryClient.setQueryData<OrganizationDigestExtra>(
        extraKey,
        (old) => old && { ...old, addresses: old.addresses.map((a) => (a.id === id ? saved : a)) },
      );
      // Written already: the form writes a whole query's answer, not an address's.
      return undefined;
    },
  }));

  const form = useSettingsForm<SettingValues>({
    saved: { ...settingsValues(s), ...versionValues(kept) },
    parts: [...settingsPart, ...versionParts],
    // The Notification contact is one email address, which the API checks.
    refusal: (error) => (contactRefused(error) ? [error.message] : null),
    sameValue: {
      [settingsKeys.domains]: (a, b) => sameDomains(a as string[], b as string[]),
      [settingsKeys.contact]: (a, b) => sameContact(a as string, b as string),
    },
    // Once, after the last request: which extra addresses are blocked
    // changes with the settings, on Teams, the Organization digest,
    // Organization admin email and Rotation bindings; and the Organization
    // digest's count of recipients with the versions.
    onSettled: () => {
      const reloads: Promise<unknown>[] = [];
      if (savedNow.size > 0) {
        reloads.push(
          queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "organization-digest"] }),
        );
      }
      if (savedNow.has("settings")) {
        reloads.push(
          queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] }),
          queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] }),
          queryClient.invalidateQueries({
            queryKey: ["orgs", orgSlug, "organization-admin-email"],
          }),
        );
      }
      savedNow.clear();
      return Promise.all(reloads);
    },
  });
  // Nothing unsaved of the settings, after Discard, a save, or Discard mine
  // and show theirs: the next change starts from what's saved then.
  const settingsUnsaved = settingsKeyList.some((k) => form.isChanged(k));
  if (!settingsUnsaved && base !== null) {
    setBase(null);
  } else if (settingsUnsaved && base === null && s) {
    setBase(s.version);
  }

  // Why the settings didn't save, if they didn't: under the Notification
  // contact if it's the contact the API refused or the only one of them
  // that changed, else under the Allowed domains. A conflict is the bar's.
  const settingsFailed = form.errorOf(settingsPartName);
  const failed = settingsFailed && !settingsChanged(settingsFailed) ? settingsFailed : null;
  const onContact =
    contactRefused(failed) ||
    (!form.isChanged(settingsKeys.anyDomain) && !form.isChanged(settingsKeys.domains));

  // What had focus as the question opened, which gets it back.
  const questionOpener = useRef<Element | null>(null);

  return (
    <>
      <SettingsForm form={form} label="Extra addresses">
        <div className="flex flex-col gap-5">
          <Card
            region
            title="Organization digest"
            pills={x && <CadencePill cadence={x.schedule.cadence} />}
            actions={x && <EditSchedule orgSlug={orgSlug} saved={x} />}
            description={
              <>
                Send the Organization digest to mailboxes with no Lookout Account, such as a
                distribution list or a shared mailbox. They share one schedule, in the
                Organization’s time zone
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
                    . The Admin version adds connection problems and links only Organization admins
                    can open.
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
              <Addresses
                orgSlug={orgSlug}
                addresses={x.addresses}
                form={form}
                onRemoving={onRemoving}
              />
            )}
          </Card>
          <AllowedDomainsCard
            saved={s}
            loading={settings.isPending}
            error={settings.error}
            failed={onContact ? null : failed}
            form={form}
            orgName={orgName}
          />
          {s && <NotificationContactCard form={form} failed={onContact ? failed : null} />}
        </div>
      </SettingsForm>
      <Dialog
        open={question !== null}
        onOpenChange={(o) => {
          if (!o) answerWith(false);
        }}
        onOpenAutoFocus={() => {
          questionOpener.current = document.activeElement;
        }}
        onCloseAutoFocus={(event) => {
          // Back to what had focus as it opened, such as Save, if it can
          // take it; else, while the save goes on, to the bar's Save, which
          // keeps focus as it saves, or to the setting that last had it.
          event.preventDefault();
          const from = questionOpener.current;
          questionOpener.current = null;
          if (
            from instanceof HTMLElement &&
            from !== document.body &&
            from.isConnected &&
            !from.matches(":disabled")
          ) {
            from.focus({ preventScroll: true });
            if (document.activeElement === from) return;
          }
          const save = document.querySelector<HTMLElement>('[data-save-bar] button[type="submit"]');
          if (save) save.focus({ preventScroll: true });
          else form.focusLastSetting();
        }}
        title={question?.title ?? ""}
        description="Blocked addresses stay listed, marked Blocked, and get nothing until their domains are allowed again or they're removed."
        footer={
          <>
            <DialogClose>
              <Button>Cancel</Button>
            </DialogClose>
            <Button
              variant="danger-solid"
              onClick={() => {
                answerWith(true);
              }}
            >
              Block {question ? extraAddresses(question.wouldBlock) : ""}
            </Button>
          </>
        }
      >
        <Callout tone="warning">
          This blocks {question ? extraAddresses(question.wouldBlock) : ""}, on Teams, the
          Organization digest, Organization admin email or Rotation bindings.
        </Callout>
      </Dialog>
    </>
  );
}

/**
 * The extra addresses' table, and, under it, a warning for each address
 * changed to the Admin version: the Save is its confirmation.
 */
function Addresses({
  orgSlug,
  addresses,
  form,
  onRemoving,
}: {
  orgSlug: string;
  addresses: OrganizationDigestExtraAddress[];
  form: SettingsFormState;
  onRemoving: (addressId: string, removing: boolean) => void;
}) {
  const warningId = useId();
  const toAdmin = addresses.filter(
    (a) => form.isChanged(versionKey(a.id)) && versionOf(form.values, a.id) === "admin",
  );
  return (
    <>
      <Table head={head} label="Extra addresses">
        {addresses.map((a) => (
          <AddressRow
            key={a.id}
            orgSlug={orgSlug}
            address={a}
            form={form}
            warningId={toAdmin.includes(a) ? warningId : undefined}
            onRemoving={onRemoving}
          />
        ))}
      </Table>
      {toAdmin.length > 0 && (
        <div id={warningId} className="mt-3">
          <Callout tone="warning">
            {adminNames} Everyone who can read {orList(toAdmin.map((a) => a.address))} will see
            them.
          </Callout>
        </div>
      )}
    </>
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
    monthDay: x.schedule.monthDay,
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
  form,
  warningId,
  onRemoving,
}: {
  orgSlug: string;
  address: OrganizationDigestExtraAddress;
  form: SettingsFormState;
  /** The warning under the table, while this address is changed to the Admin version. */
  warningId: string | undefined;
  /** Hears its removal start, once it's confirmed, and end, whatever it did. */
  onRemoving: (addressId: string, removing: boolean) => void;
}) {
  const queryClient = useQueryClient();
  const remove = useRemoveExtraAddress({
    address,
    list: digestExtraAddresses(queryClient, orgSlug),
    send: () => removeOrganizationDigestExtraAddress(orgSlug, address.id),
    gone: "It gets the Organization digest no more.",
    onRemoving,
  });
  const label = address.address;
  const key = versionKey(address.id);
  const changed = form.isChanged(key);
  // What's saved, with any change over it; an address being removed is out
  // of the form, so it shows what's saved.
  const version =
    (form.values[key] as OrganizationDigestExtraVersion | undefined) ?? address.version;
  // Why its last Save didn't save it, under it, as the bar says too.
  const failed = form.errorOf(versionPartName(label)) ?? remove.error;
  return (
    <>
      <tr>
        <Cell className="min-w-56 font-semibold [overflow-wrap:break-word]">
          <AddressText address={label} />
        </Cell>
        <Cell className="w-36">
          <span className="flex items-center">
            <ChangedMark changed={changed} />
            <Select
              aria-label={`Version for ${label}${changed ? " not saved" : ""}`}
              aria-describedby={warningId}
              value={version}
              // A blocked address gets nothing, so which version is moot until
              // its domain is allowed again.
              disabled={address.blocked !== undefined || remove.pending}
              onChange={(e) => {
                form.set(key, e.target.value);
              }}
            >
              {versions.map(([v, name]) => (
                <option key={v} value={v}>
                  {name}
                </option>
              ))}
            </Select>
          </span>
        </Cell>
        <Cell className="min-w-36 whitespace-nowrap tabular-nums">
          <LastSent address={address} />
        </Cell>
        <Cell className="text-right whitespace-nowrap">
          {remove.button(
            "It stops getting the Organization digest at once. Lookout doesn’t email it to say so.",
          )}
        </Cell>
      </tr>
      {failed && (
        <tr>
          <Cell colSpan={head.length}>
            <ErrorAlert error={failed} />
          </Cell>
        </tr>
      )}
    </>
  );
}

/**
 * Where the Organization digest's extra addresses are listed: reloading it
 * once one is added or removed, for its count of recipients.
 */
function digestExtraAddresses(
  queryClient: QueryClient,
  orgSlug: string,
): ExtraAddressList<OrganizationDigestExtra, OrganizationDigestExtraAddress> {
  return {
    queryKey: organizationDigestExtraQuery(orgSlug).queryKey,
    update: (old, change) => ({ ...old, addresses: change(old.addresses) }),
    afterwards: () => {
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "organization-digest"] });
    },
  };
}

/**
 * Add an address, with its version, the Member version to start. Choosing
 * the Admin version warns that everyone who reads the mailbox sees the
 * Organization's connections.
 */
function AddAddress({ orgSlug, extra }: { orgSlug: string; extra: OrganizationDigestExtra }) {
  const queryClient = useQueryClient();
  const group = useId();
  const [version, setVersion] = useState<OrganizationDigestExtraVersion>("member");
  return (
    <AddExtraAddress
      list={digestExtraAddresses(queryClient, orgSlug)}
      send={(address) => addOrganizationDigestExtraAddress(orgSlug, address, version)}
      allowed={extra.allowedDomains}
      full={extra.addresses.length >= extra.limit}
      title="Add an address to the Organization digest"
      description="For a distribution list or shared mailbox with no Lookout Account. People who sign in turn the Organization digest on for themselves."
      mailbox="it-leadership"
      toldAbout="its email"
      onOpen={() => {
        setVersion("member");
      }}
    >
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
      {version === "admin" ? <Callout tone="warning">{adminWarning}</Callout> : <AddedNotice />}
    </AddExtraAddress>
  );
}
