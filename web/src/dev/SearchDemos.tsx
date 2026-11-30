import { useState, type ReactNode } from "react";

import { Highlight, SearchBox, Section } from "../components/ui";
import { useSearchBox } from "../useSearchBox";

// The gallery's SearchBox and Highlight (lists-at-scale.md §5.4, §5.5), with
// no API: a box whose search is held here rather than in the URL, and says
// what it searched for, and one of each other state. Each box searches
// something else, so each landmark has a name of its own.

function Demo({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="mt-4">
      <p className="mb-1 text-xs text-fg-3">{label}</p>
      {children}
    </div>
  );
}

/** A SearchBox whose search is held here, starting at initial. */
function DemoBox({
  label,
  placeholder,
  initial,
  searching,
  said = false,
}: {
  label: string;
  placeholder: string;
  initial?: string;
  searching?: boolean;
  /** Whether to say what it searched for, under it. */
  said?: boolean;
}) {
  const [search, setSearch] = useState(initial);
  const box = useSearchBox({ search, onSearch: setSearch });
  return (
    <>
      <SearchBox box={box} label={label} placeholder={placeholder} searching={searching} />
      {said && (
        <p className="mt-1.5 text-[13px] text-fg-2">
          {search === undefined ? (
            "Nothing searched for yet: type, then wait, or press Enter."
          ) : (
            <>
              Searched for <b className="font-semibold text-fg">“{search}”</b>
            </>
          )}
        </p>
      )}
    </>
  );
}

export function SearchBoxes() {
  return (
    <Section
      title="Search box"
      description="A list’s one search: it searches 150ms after typing stops, and at once on Enter or leaving it. Escape and the ✕ empty it."
    >
      <Demo label="Empty, searching as you type">
        <DemoBox label="Search members" placeholder="Search members…" said />
      </Demo>
      <Demo label="With text, and its ✕">
        <DemoBox label="Search Teams" placeholder="Search Teams…" initial="payments" />
      </Demo>
      <Demo label="While a search is out">
        <DemoBox
          label="Search requests"
          placeholder="Search requests…"
          initial="anders"
          searching
        />
      </Demo>
      <Demo label="Under 640px, the full width">
        <div className="max-w-[343px]">
          <DemoBox label="Search app registrations" placeholder="Search app registrations…" />
        </div>
      </Demo>
    </Section>
  );
}

/** A member's name over their email, as a list's row shows them. */
function Member({
  name,
  email,
  query,
  closeMatch,
}: {
  name: string;
  email: string;
  query: string;
  closeMatch?: boolean;
}) {
  return (
    <div className="border-b border-border py-2 text-sm last:border-b-0">
      <div className="text-fg">
        <Highlight text={name} query={query} closeMatch={closeMatch} />
      </div>
      <div className="text-xs text-fg-2">
        <Highlight text={email} query={query} closeMatch={closeMatch} />
      </div>
    </div>
  );
}

export function Highlights() {
  return (
    <Section
      title="Highlight"
      description="Each word searched for, marked where it was found, ignoring case and accents. A close match isn’t marked."
    >
      <Demo label="“ana fabrikam”: each word where it was found">
        <Member name="Ana Schmidt" email="ana.schmidt@fabrikam.example" query="ana fabrikam" />
      </Demo>
      <Demo label="“muller zoe”: accents and case ignored">
        <Member name="Zoë Müller" email="zoe.muller@contoso.example" query="muller zoe" />
      </Demo>
      <Demo label="“andersn”: a close match, unmarked">
        <Member
          name="Jan Andersson"
          email="jan.andersson@contoso.example"
          query="andersn"
          closeMatch
        />
      </Demo>
      <Demo label="“strasse”: found, but unmarked where folding changes a letter’s length">
        <Member name="Lena Straße" email="lena.strasse@contoso.example" query="strasse" />
      </Demo>
    </Section>
  );
}
