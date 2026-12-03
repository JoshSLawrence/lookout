import { useState } from "react";

import { Chip, Combobox, ErrorAlert, Highlight, type ComboboxOption } from "../components/ui";
import { matches, tier } from "../search";
import { useDebounced } from "../useDebounced";

// The gallery's Comboboxes, over sample Teams, with no API: TeamSearch's
// two modes, and pickers that reach each state of its list (direction.md
// §3, Team search): a slow search, for loading; one with nothing to
// choose from; and one whose search fails.

const areas = [
  "Payments",
  "Platform",
  "Identity",
  "Billing",
  "Checkout",
  "Data",
  "Mobile",
  "Partner API",
  "Security",
  "Search",
  "Catalog",
  "Shipping",
  "Support",
  "Analytics",
  "Growth",
  "Internal Tools",
  "Risk",
  "Ledger",
  "Notifications",
  "Web",
];

/** 104 sample Teams, by name. */
const sampleTeams: ComboboxOption[] = [
  ...areas.flatMap((a) => [a, `${a} EU`, `${a} US`, `${a} APAC`, `${a} Operations`]),
  "Site Reliability",
  "Developer Experience",
  "Finance Systems",
  "People Systems",
]
  .sort((a, b) => a.toLowerCase().localeCompare(b.toLowerCase()))
  .map((label) => ({ id: label.toLowerCase().replace(/\W+/g, "-"), label }));

const LIMIT = 8;

/**
 * The sample Teams that match q, by the one search's rules, as the API
 * ranks them (search.ts): best first, then by name. Each is listed with
 * what was typed marked. How many match, too. The gallery has no close
 * matches, which are the server's.
 */
function search(q: string, teams: ComboboxOption[]) {
  const found = teams
    .filter((t) => matches([t.label], q))
    .map((t, i) => ({ t, i, tier: tier(t.label, q) }))
    .sort((a, b) => a.tier - b.tier || a.i - b.i)
    .map(({ t }) => ({ ...t, content: <Highlight text={t.label} query={q} /> }));
  return { options: found.slice(0, LIMIT), total: found.length };
}

const showing = (shown: number, total: number) =>
  `Showing ${String(shown)} of ${String(total)} Teams. Type more of a name to find the others.`;

/**
 * A Team picker over the sample Teams, which works as TeamSearch does:
 * choose one, or, with clearOnPick, add Teams as chips under it.
 */
export function SampleTeamPicker({
  label,
  initial,
  clearOnPick = false,
  delayMs = 0,
  noTeams = false,
  fails = false,
  className,
}: {
  label: string;
  /** The Team chosen to start with. */
  initial?: string;
  clearOnPick?: boolean;
  /** How long its results take, after typing stops. */
  delayMs?: number;
  /** It has no Teams to choose from. */
  noTeams?: boolean;
  /** Its search fails. */
  fails?: boolean;
  className?: string;
}) {
  const [chosen, setChosen] = useState(sampleTeams.find((t) => t.label === initial));
  const [added, setAdded] = useState<ComboboxOption[]>([]);
  const [draft, setDraft] = useState("");
  const [open, setOpen] = useState(false);
  const picked = !clearOnPick && chosen !== undefined;
  const text = picked ? chosen.label : draft;
  const searchFor = picked ? "" : text.trim();
  const settled = useDebounced(searchFor, delayMs);
  const loading = settled !== searchFor;
  const teams = noTeams ? [] : sampleTeams.filter((t) => !added.some((a) => a.id === t.id));
  // Results for the first letters wait for them, rather than list the first Teams.
  const { options: found, total } =
    loading && settled === "" ? { options: [], total: 0 } : search(settled, teams);
  const options = chosen
    ? [chosen, ...found.filter((t) => t.id !== chosen.id)].slice(0, LIMIT)
    : found;
  const none = searchFor === "" ? "No Teams to choose from." : `No Teams match “${settled}”.`;
  const error =
    fails && open && searchFor !== ""
      ? new Error("Searching Teams failed: check your connection and retry.")
      : null;
  let message: string | undefined;
  if (options.length === 0) message = loading ? "Searching…" : none;
  return (
    <div className={className}>
      <Combobox
        label={label}
        value={text}
        onValueChange={(t) => {
          setDraft(t);
          if (!clearOnPick) setChosen(undefined);
        }}
        options={options}
        chosenId={chosen?.id}
        picked={picked}
        onPick={(o) => {
          setDraft("");
          if (clearOnPick) setAdded([...added, o]);
          else setChosen(o);
        }}
        clearOnPick={clearOnPick}
        open={open && !error}
        onOpenChange={setOpen}
        busy={loading && options.length > 0}
        pending={loading && !fails}
        message={message}
        footer={options.length < total ? showing(options.length, total) : undefined}
        announcement={
          !open || loading || error
            ? ""
            : total === 0
              ? none
              : options.length < total
                ? showing(options.length, total)
                : `${String(total)} ${total === 1 ? "Team matches" : "Teams match"}.`
        }
        placeholder="Search Teams"
        maxLength={100}
        showLabel="Show Teams"
      >
        <ErrorAlert error={error} />
      </Combobox>
      {clearOnPick && (
        <ul aria-label={`Teams added to ${label}`} className="mt-2 flex flex-wrap gap-1.5">
          {added.map((t) => (
            <li key={t.id} className="max-w-full">
              <Chip
                removeLabel={`Remove ${t.label}`}
                onRemove={() => {
                  setAdded(added.filter((o) => o.id !== t.id));
                }}
              >
                {t.label}
              </Chip>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
