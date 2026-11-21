import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useState } from "react";

import { ApiError, type ExtraAddressSettings } from "../../api/client";
import { extraAddressSettingsQuery, orgQuery, setExtraAddressSettings } from "../../api/queries";
import { cleanDomain } from "../../extraAddresses";
import {
  Button,
  Callout,
  Card,
  Chip,
  Dialog,
  DialogClose,
  ErrorAlert,
  Field,
  Input,
  Pill,
  Skeleton,
  SuggestionChip,
  Switch,
  useToast,
} from "../../components/ui";

/**
 * The settings a change saves: all of them, as PUT takes them, and the
 * version they were read at, so a change from a stale copy is refused
 * rather than undoing another admin's.
 */
interface Draft {
  anyDomain: boolean;
  domains: string[];
  notificationContact: string | null;
  version: number;
}

/** A change waiting for its confirmation, because it would block addresses. */
interface Pending {
  next: Draft;
  /** What the dialog asks: "Remove fabrikam.example?" */
  title: string;
  /** What the toast says once it's saved. */
  done: string;
  wouldBlock: number;
}

function draftOf(s: ExtraAddressSettings): Draft {
  return {
    anyDomain: s.anyDomain,
    domains: s.domains,
    notificationContact: s.notificationContact,
    version: s.version,
  };
}

function extraAddresses(n: number): string {
  return n === 1 ? "1 extra address" : `${String(n)} extra addresses`;
}

/**
 * Whether err says another Organization admin changed the settings since
 * they were read: the page reloads them, and shows the server's message.
 */
function settingsChanged(err: unknown): boolean {
  return err instanceof ApiError && err.code === "settings_changed";
}

function members(n: number): string {
  return n === 1 ? "1 member" : `${String(n)} members`;
}

/**
 * The Email page's Extra addresses tab's settings, for Organization admins
 * only: the Allowed domains every extra address must be in, on Teams, the
 * Organization digest and Rotation bindings, and the Notification contact.
 * Each change saves at once, as a Switch does; one that would stop
 * emailing an extra address asks first, saying how many.
 */
export function ExtraAddressSettingsCards({ orgSlug }: { orgSlug: string }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const settings = useQuery(extraAddressSettingsQuery(orgSlug));
  const org = useQuery(orgQuery(orgSlug));
  const s = settings.data;
  const orgName = org.data?.name ?? "this Organization";
  const [pending, setPending] = useState<Pending | null>(null);

  const save = useMutation({
    mutationFn: ({ next }: { next: Draft; done: string }) =>
      setExtraAddressSettings(orgSlug, { ...next, dryRun: false }),
    onSuccess: (saved, { done }) => {
      toast.show({
        title: done,
        description:
          saved.wouldBlock > 0
            ? `${extraAddresses(saved.wouldBlock)} now get nothing until their domains are allowed again.`
            : undefined,
        tone: "success",
      });
      setPending(null);
      queryClient.setQueryData<ExtraAddressSettings>(
        extraAddressSettingsQuery(orgSlug).queryKey,
        (old) =>
          old && {
            ...old,
            anyDomain: saved.anyDomain,
            domains: saved.domains,
            notificationContact: saved.notificationContact,
            version: saved.version,
          },
      );
      // Which extra addresses are blocked changes with them.
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "organization-digest"] });
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
      void queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "app-registrations"] });
    },
    onError: (err) => {
      if (settingsChanged(err)) {
        // The confirmation was for settings that no longer stand: close
        // it, reload them, and let the card say why.
        setPending(null);
        void settings.refetch();
      }
    },
  });
  // Only a change that narrows what's allowed can block an address: ask
  // the server how many it would, and confirm before saving any.
  const check = useMutation({
    mutationFn: ({ next }: { next: Draft; title: string; done: string }) =>
      setExtraAddressSettings(orgSlug, { ...next, dryRun: true }),
    onSuccess: (result, { next, title, done }) => {
      if (result.wouldBlock > 0) {
        setPending({ next, title, done, wouldBlock: result.wouldBlock });
      } else {
        save.mutate({ next, done });
      }
    },
    onError: (err) => {
      if (settingsChanged(err)) void settings.refetch();
    },
  });
  const busy = save.isPending || check.isPending;
  const narrow = (next: Draft, title: string, done: string) => {
    save.reset();
    check.mutate({ next, title, done });
  };
  const widen = (next: Draft, done: string) => {
    check.reset();
    save.mutate({ next, done });
  };

  return (
    <>
      <Card
        region
        title="Allowed domains"
        description="Extra addresses on Teams, the Organization digest and Rotation bindings must be at one of these. Lookout checks again each time it sends, so removing a domain stops its email at once."
      >
        <ErrorAlert error={settings.error} />
        {settings.isPending && <Skeleton className="h-24" />}
        {s && (
          <div className="flex flex-col gap-4">
            <Domains
              settings={s}
              busy={busy}
              onAdd={(domain) => {
                widen({ ...draftOf(s), domains: [...s.domains, domain] }, `Allowed ${domain}.`);
              }}
              onRemove={(domain) => {
                narrow(
                  { ...draftOf(s), domains: s.domains.filter((d) => d !== domain) },
                  `Remove ${domain}?`,
                  `Removed ${domain}.`,
                );
              }}
            />
            <div className="flex flex-col gap-2 border-t border-border pt-4">
              <Switch
                label="Any domain"
                checked={s.anyDomain}
                disabled={busy}
                onCheckedChange={(on) => {
                  if (on) {
                    widen(
                      { ...draftOf(s), anyDomain: true },
                      "Extra addresses may be at any domain.",
                    );
                  } else {
                    narrow(
                      { ...draftOf(s), anyDomain: false },
                      "Turn off Any domain?",
                      "Extra addresses must be at the allowed domains.",
                    );
                  }
                }}
              />
              {s.anyDomain ? (
                <Callout tone="warning">
                  Team owners can send {orgName}’s email, with app registration and vault names and
                  expiry dates, to any address. Allow only the domains you need instead, if you can.
                </Callout>
              ) : (
                s.domains.length === 0 && (
                  <Callout tone="warning">
                    No domain is allowed, so no extra address can be added, and none gets email. Add
                    a domain, or turn on Any domain.
                  </Callout>
                )
              )}
            </div>
            <ErrorAlert error={check.error ?? save.error} />
          </div>
        )}
      </Card>
      {s && <NotificationContact orgSlug={orgSlug} settings={s} />}
      <Dialog
        open={pending !== null}
        onOpenChange={(o) => {
          if (!o) setPending(null);
        }}
        title={pending?.title ?? ""}
        description="Blocked addresses stay listed, marked Blocked, and get nothing until their domains are allowed again or they're removed."
        footer={
          <>
            <DialogClose>
              <Button>Cancel</Button>
            </DialogClose>
            <Button
              variant="danger-solid"
              loading={save.isPending}
              loadingLabel="Saving…"
              onClick={() => {
                if (pending) save.mutate({ next: pending.next, done: pending.done });
              }}
            >
              Block {pending ? extraAddresses(pending.wouldBlock) : ""}
            </Button>
          </>
        }
      >
        <Callout tone="warning">
          This blocks {pending ? extraAddresses(pending.wouldBlock) : ""}, on Teams, the
          Organization digest or Rotation bindings.
        </Callout>
        <ErrorAlert error={save.error} />
      </Dialog>
    </>
  );
}

/**
 * The Allowed domains as chips, the sender's marked, each removable; a
 * field to add one; and the domains members use, one press to add.
 */
function Domains({
  settings: s,
  busy,
  onAdd,
  onRemove,
}: {
  settings: ExtraAddressSettings;
  busy: boolean;
  onAdd: (domain: string) => void;
  onRemove: (domain: string) => void;
}) {
  const [typed, setTyped] = useState("");
  const [problem, setProblem] = useState<string | undefined>();
  const suggestions = s.suggestions.filter((g) => !s.domains.includes(g.domain));
  const full = s.domains.length >= 50;
  return (
    <>
      {s.domains.length > 0 && (
        <ul aria-label="Allowed domains" className="flex flex-wrap gap-1.5">
          {s.domains.map((d) => (
            <li key={d} className="max-w-full">
              <Chip
                note={d === s.senderDomain ? "sender" : undefined}
                removeLabel={`Remove ${d}`}
                disabled={busy}
                onRemove={() => {
                  onRemove(d);
                }}
              >
                {d}
              </Chip>
            </li>
          ))}
        </ul>
      )}
      {s.anyDomain && s.domains.length > 0 && (
        <p className="text-xs text-fg-2">
          While Any domain is on, these are kept for when it’s off.
        </p>
      )}
      <form
        aria-label="Add an allowed domain"
        className="flex flex-wrap items-start gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          const c = cleanDomain(typed);
          if ("problem" in c) {
            setProblem(c.problem);
            return;
          }
          if (s.domains.includes(c.domain)) {
            setProblem(`${c.domain} is already allowed.`);
            return;
          }
          setProblem(undefined);
          setTyped("");
          onAdd(c.domain);
        }}
      >
        <Field
          label="Add a domain"
          help="The part of an address after the @. Lookout matches it exactly, so a subdomain is a domain of its own."
          error={problem}
          className="w-full max-w-80"
        >
          <Input
            autoComplete="off"
            spellCheck={false}
            placeholder="fabrikam.example"
            value={typed}
            disabled={full}
            onChange={(e) => {
              setTyped(e.target.value);
              setProblem(undefined);
            }}
          />
        </Field>
        <Button type="submit" icon={Plus} disabled={busy || full} className="mt-5">
          Add
        </Button>
      </form>
      {suggestions.length > 0 && (
        <div className="flex flex-col gap-1.5">
          <p className="text-xs text-fg-2">Your members also use:</p>
          <ul aria-label="Domains your members use" className="flex flex-wrap gap-1.5">
            {suggestions.map((g) => (
              <li key={g.domain} className="max-w-full">
                <SuggestionChip
                  note={members(g.members)}
                  action="Allow"
                  disabled={busy || full}
                  onAdd={() => {
                    onAdd(g.domain);
                  }}
                >
                  {g.domain}
                </SuggestionChip>
              </li>
            ))}
          </ul>
        </div>
      )}
    </>
  );
}

/** The Notification contact, with its own Save: one address, or none. */
function NotificationContact({
  orgSlug,
  settings: s,
}: {
  orgSlug: string;
  settings: ExtraAddressSettings;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const saved = s.notificationContact ?? "";
  const [contact, setContact] = useState(saved);
  const [problem, setProblem] = useState<string | undefined>();
  const save = useMutation({
    mutationFn: (value: string) =>
      setExtraAddressSettings(orgSlug, {
        anyDomain: s.anyDomain,
        domains: s.domains,
        notificationContact: value,
        version: s.version,
        dryRun: false,
      }),
    onSuccess: (result) => {
      toast.show({
        title:
          result.notificationContact === null
            ? "Removed the Notification contact."
            : `The Notification contact is ${result.notificationContact}.`,
        tone: "success",
      });
      setContact(result.notificationContact ?? "");
      queryClient.setQueryData<ExtraAddressSettings>(
        extraAddressSettingsQuery(orgSlug).queryKey,
        (old) =>
          old && {
            ...old,
            notificationContact: result.notificationContact,
            version: result.version,
          },
      );
    },
    onError: (err) => {
      if (settingsChanged(err)) {
        void queryClient.invalidateQueries({
          queryKey: extraAddressSettingsQuery(orgSlug).queryKey,
        });
      }
    },
  });
  const fieldError =
    problem ??
    (save.error instanceof ApiError && save.error.code === "invalid_address"
      ? save.error.message
      : undefined);
  return (
    <Card region title="Notification contact" pills={<Pill>Optional</Pill>}>
      <form
        aria-label="Notification contact"
        className="flex flex-wrap items-start gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          const c = contact.trim();
          if (c !== "" && !/^[^\s@<>,;]+@[^\s@<>,;]+$/.test(c)) {
            setProblem("Enter one email address, such as lookout-admins@contoso.example.");
            return;
          }
          setProblem(undefined);
          save.mutate(c);
        }}
      >
        <Field
          label="Address for readers of extra addresses"
          help="Where someone who gets an extra address’s email can write to stop it. Use a shared mailbox, not a person. Leave it empty for none."
          error={fieldError}
          className="w-full max-w-96"
        >
          <Input
            inputMode="email"
            autoComplete="off"
            spellCheck={false}
            placeholder="lookout-admins@contoso.example"
            value={contact}
            onChange={(e) => {
              setContact(e.target.value);
              setProblem(undefined);
              save.reset();
            }}
          />
        </Field>
        <Button
          type="submit"
          disabled={contact.trim() === saved}
          loading={save.isPending}
          loadingLabel="Saving…"
          className="mt-5"
        >
          Save
        </Button>
      </form>
      {fieldError === undefined && <ErrorAlert error={save.error} />}
    </Card>
  );
}
