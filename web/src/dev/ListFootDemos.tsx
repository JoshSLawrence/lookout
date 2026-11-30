import { useState, type ReactNode } from "react";

import { ListFoot, Section } from "../components/ui";
import type { PagedListFoot } from "../usePagedList";
import type { RowsAtATime } from "../useRowsAtATime";

// The gallery's ListFoot, in each state of lists-at-scale.md §4.2, with
// no API: one that pages through 9,999 sample rows, and one of each
// other state, the phone's among them. A foot's Rows at a time here
// changes only the demo, not this browser's stored choice.

/** A foot in a fixed state. */
function still(overrides: Partial<PagedListFoot>): PagedListFoot {
  return {
    shown: 25,
    total: 9999,
    hasMore: true,
    next: 25,
    loading: false,
    showMore: () => undefined,
    rows: 25,
    setRows: () => undefined,
    announcement: "",
    footRef: () => undefined,
    ...overrides,
  };
}

/** A foot over 9,999 sample rows, whose Show more and Rows at a time work. */
function usePagingFoot(): PagedListFoot {
  const total = 9999;
  const [rows, setRows] = useState<RowsAtATime>(25);
  const [shown, setShown] = useState(25);
  const next = Math.min(rows, total - shown);
  return still({
    shown,
    total,
    hasMore: shown < total,
    next,
    rows,
    showMore: () => {
      setShown(shown + next);
    },
    setRows: (n) => {
      setRows(n);
      setShown(n);
    },
  });
}

function Demo({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="mt-4">
      <p className="mb-1 text-xs text-fg-3">{label}</p>
      {children}
    </div>
  );
}

export function ListFoots() {
  const paging = usePagingFoot();
  return (
    <Section
      title="List foot"
      description="Under a list’s table: how many rows are shown, Show more, which names how many it adds, and Rows at a time. A list of 25 or fewer has none."
    >
      <Demo label="More to show">
        <ListFoot foot={paging} />
      </Demo>
      <Demo label="Loading, when the next page wasn’t fetched ahead">
        <ListFoot foot={still({ loading: true })} />
      </Demo>
      <Demo label="All shown, at 50 rows at a time">
        <ListFoot foot={still({ shown: 40, total: 40, hasMore: false, rows: 50 })} />
      </Demo>
      <Demo label="The audit log’s, which has no total">
        <ListFoot foot={still({ total: undefined })} older />
      </Demo>
      <Demo label="Under 640px of its own width">
        <div className="max-w-[343px]">
          <ListFoot foot={still({ shown: 50, next: 25 })} />
        </div>
      </Demo>
    </Section>
  );
}
