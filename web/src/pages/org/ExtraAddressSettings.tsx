import { Plus } from "lucide-react";
import { useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { flushSync } from "react-dom";

import type { ExtraAddressSettings } from "../../api/client";
import {
  Button,
  Callout,
  Card,
  ChangedMark,
  Chip,
  ErrorAlert,
  Field,
  Input,
  NotSavedText,
  Pill,
  Skeleton,
  SuggestionChip,
  Switch,
  notASetting,
  type SettingsFormState,
} from "../../components/ui";
import { cleanDomain } from "../../extraAddresses";
import { contactRefused, settingsKeys, settingsOf } from "../../extraAddressSettings";

function members(n: number): string {
  return n === 1 ? "1 member" : `${String(n)} members`;
}

/**
 * The domains of next in the order they're saved, then any new ones in the
 * order they were added, so a domain removed and allowed again is no change.
 */
function inSavedOrder(next: string[], saved: string[]): string[] {
  return [...saved.filter((d) => next.includes(d)), ...next.filter((d) => !saved.includes(d))];
}

/**
 * The Allowed domains every extra address must be in, on Teams, the
 * Organization digest and Rotation bindings, and Any domain: settings of
 * Email › Extra addresses' one form, saved with its Save. A Save that
 * narrows them asks the server first how many extra addresses it would
 * block, and asks before blocking any (ExtraAddressesPage).
 */
export function AllowedDomainsCard({
  saved: s,
  loading,
  error,
  failed,
  form,
  orgName,
}: {
  /** What's saved, once it has loaded. */
  saved: ExtraAddressSettings | undefined;
  loading: boolean;
  /** Why the settings didn't load. */
  error: Error | null;
  /** Why its last Save didn't save them, if they changed and didn't. */
  failed: Error | null;
  form: SettingsFormState;
  orgName: string;
}) {
  const k = settingsKeys;
  const { anyDomain, domains } = settingsOf(form.values);
  return (
    <Card
      region
      title="Allowed domains"
      description="Extra addresses on Teams, the Organization digest, Organization admin email and Rotation bindings must be at one of these. Lookout checks again each time it sends, so removing a domain stops its email at once."
    >
      <ErrorAlert error={error} />
      {loading && <Skeleton className="h-24" />}
      {s && (
        <div className="flex flex-col gap-4">
          <Domains
            saved={s}
            domains={domains}
            anyDomain={anyDomain}
            changed={form.isChanged(k.domains)}
            onChange={(next) => {
              form.set(k.domains, inSavedOrder(next, s.domains));
            }}
          />
          <div className="flex flex-col gap-2 border-t border-border pt-4">
            <Switch
              label="Any domain"
              checked={anyDomain}
              changed={form.isChanged(k.anyDomain)}
              onCheckedChange={(on) => {
                form.set(k.anyDomain, on);
              }}
            />
            {anyDomain ? (
              <Callout tone="warning">
                Team owners can send {orgName}’s email, with app registration and vault names and
                expiry dates, to any address. Allow only the domains you need instead, if you can.
              </Callout>
            ) : (
              domains.length === 0 && (
                <Callout tone="warning">
                  No domain is allowed, so no extra address can be added, and none gets email. Add a
                  domain, or turn on Any domain.
                </Callout>
              )
            )}
          </div>
          <ErrorAlert error={failed} />
        </div>
      )}
    </Card>
  );
}

/**
 * The Allowed domains as chips, the sender's marked, each removable; a
 * field to add one; and the domains members use, one press to add. Each
 * changes the form's list, which saves with its Save.
 */
function Domains({
  saved: s,
  domains,
  anyDomain,
  changed,
  onChange,
}: {
  saved: ExtraAddressSettings;
  /** The domains as the form has them, changes included. */
  domains: string[];
  anyDomain: boolean;
  changed: boolean;
  onChange: (domains: string[]) => void;
}) {
  const [typed, setTyped] = useState("");
  const [problem, setProblem] = useState<string | undefined>();
  const listRef = useRef<HTMLUListElement>(null);
  const suggestedRef = useRef<HTMLUListElement>(null);
  const fieldRef = useRef<HTMLInputElement>(null);
  const suggestions = s.suggestions.filter((g) => !domains.includes(g.domain));
  const full = domains.length >= 50;

  /**
   * Changes the list at once, then gives focus to the button at index i of
   * list, or the one before it, as the button that had it has gone with its
   * chip; else to the field.
   */
  const changeAndRefocus = (
    next: string[],
    list: RefObject<HTMLUListElement | null>,
    i: number,
  ) => {
    flushSync(() => {
      onChange(next);
    });
    const buttons =
      list.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? [];
    (buttons[i] ?? buttons[i - 1] ?? fieldRef.current)?.focus();
  };

  const add = () => {
    const c = cleanDomain(typed);
    if ("problem" in c) {
      setProblem(c.problem);
      return;
    }
    if (domains.includes(c.domain)) {
      setProblem(`${c.domain} is already allowed.`);
      return;
    }
    setProblem(undefined);
    setTyped("");
    onChange([...domains, c.domain]);
  };

  return (
    <>
      {(domains.length > 0 || changed) && (
        <div className="flex flex-wrap items-center">
          <ChangedMark changed={changed} />
          {domains.length > 0 ? (
            <ul
              ref={listRef}
              aria-label={changed ? "Allowed domains not saved" : "Allowed domains"}
              className="flex min-w-0 flex-wrap gap-1.5"
            >
              {domains.map((d, i) => (
                <li key={d} className="max-w-full">
                  <Chip
                    note={d === s.senderDomain ? "sender" : undefined}
                    removeLabel={`Remove ${d}`}
                    onRemove={() => {
                      changeAndRefocus(
                        domains.filter((x) => x !== d),
                        listRef,
                        i,
                      );
                    }}
                  >
                    {d}
                  </Chip>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-xs text-fg-2">
              No domains listed.
              <NotSavedText changed={changed} />
            </p>
          )}
        </div>
      )}
      {anyDomain && domains.length > 0 && (
        <p className="text-xs text-fg-2">
          While Any domain is on, these are kept for when it’s off.
        </p>
      )}
      {/* Not a form of its own: it's inside the page's. Enter adds. Not a
          setting either: what it says is wrong isn't one to fix for Save. */}
      <div {...notASetting} className="flex flex-wrap items-start gap-2">
        <Field
          label="Add a domain"
          help="The part of an address after the @. Lookout matches it exactly, so a subdomain is a domain of its own."
          error={problem}
          className="w-full max-w-80"
        >
          <Input
            ref={fieldRef}
            autoComplete="off"
            spellCheck={false}
            placeholder="fabrikam.example"
            value={typed}
            disabled={full}
            onChange={(e) => {
              setTyped(e.target.value);
              setProblem(undefined);
            }}
            onKeyDown={(e: KeyboardEvent<HTMLInputElement>) => {
              // Enter adds what's typed, and doesn't save the page; not the
              // Enter that confirms IME composition.
              if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
              e.preventDefault();
              add();
            }}
          />
        </Field>
        <Button type="button" icon={Plus} disabled={full} className="mt-5" onClick={add}>
          Add
        </Button>
      </div>
      {suggestions.length > 0 && (
        <div className="flex flex-col gap-1.5">
          <p className="text-xs text-fg-2">Your members also use:</p>
          <ul
            ref={suggestedRef}
            aria-label="Domains your members use"
            className="flex flex-wrap gap-1.5"
          >
            {suggestions.map((g, i) => (
              <li key={g.domain} className="max-w-full">
                <SuggestionChip
                  note={members(g.members)}
                  action="Allow"
                  disabled={full}
                  onAdd={() => {
                    changeAndRefocus([...domains, g.domain], suggestedRef, i);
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

/**
 * The Notification contact: one address, or none, a setting of Email ›
 * Extra addresses' one form. The API checks it's one email address, and
 * what it refuses shows under the field.
 */
export function NotificationContactCard({
  form,
  failed,
}: {
  form: SettingsFormState;
  /** Why its last Save didn't save it, if it changed and didn't. */
  failed: Error | null;
}) {
  const k = settingsKeys;
  const contact = (form.values[k.contact] as string | undefined) ?? "";
  return (
    <Card region title="Notification contact" pills={<Pill>Optional</Pill>}>
      <Field
        label="Address for readers of extra addresses"
        help="Where someone who gets an extra address’s email can write to stop it. Use a shared mailbox, not a person. Leave it empty for none."
        error={contactRefused(failed) ? failed.message : undefined}
        changed={form.isChanged(k.contact)}
        className="w-full max-w-96"
      >
        <Input
          inputMode="email"
          autoComplete="off"
          spellCheck={false}
          placeholder="lookout-admins@contoso.example"
          value={contact}
          onChange={(e) => {
            form.set(k.contact, e.target.value);
          }}
        />
      </Field>
      {!contactRefused(failed) && <ErrorAlert error={failed} />}
    </Card>
  );
}
