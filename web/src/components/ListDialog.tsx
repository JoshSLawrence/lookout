import { useState, type ComponentProps, type ReactNode } from "react";

import { matches } from "../search";
import { useSearchBox } from "../useSearchBox";
import {
  Button,
  Cell,
  Dialog,
  DialogClose,
  ListStatus,
  Row,
  SearchBox,
  Table,
  cx,
  moreStyles,
  type Column,
} from "./ui";
import { controlMotion } from "./ui/styles";

/** One row of a ListDialog: its cells, and the text a search looks in. */
export interface ListDialogRow {
  key: string;
  /** What a search matches, such as the row's name. */
  search: (string | null | undefined)[];
  /** The row's Cells. */
  cells: ReactNode;
}

/**
 * A count in a sentence, a cell or a Callout that stands for a list, and
 * opens it (direction.md, Counts that stand for a list): "64 Teams",
 * "and 59 more". Dotted, as More here, since it shows more here rather than
 * opening a page.
 */
export function CountButton({ className, ...props }: ComponentProps<"button">) {
  return (
    <button
      type="button"
      // Radix's trigger props too, such as aria-haspopup and onClick, as asChild.
      {...props}
      // The colour and size of the words around it.
      className={cx(
        "cursor-pointer rounded-sm focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring",
        controlMotion,
        moreStyles,
        className,
      )}
    />
  );
}

/**
 * The list a count stands for, when there are more than 10 or each has a
 * second value to compare (direction.md, Counts that stand for a list): a
 * Dialog titled for the list, with a search field, a ListStatus and a Table
 * that scrolls inside the dialog under its sticky heading, and one button,
 * Close. The search narrows the rows in the browser, by the one search's
 * rules, as it's typed. It only reads: it saves nothing, so a settings form
 * it's opened from keeps its Save. Focus goes to the search as it opens, and
 * back to the count as it closes. Escape first empties the search, then
 * closes it.
 */
export function ListDialog({
  trigger,
  title,
  description,
  searchLabel,
  placeholder,
  noun,
  plural,
  qualifiers = [],
  head,
  rows,
}: {
  /** The count that opens it, a CountButton. */
  trigger: ReactNode;
  title: string;
  description?: ReactNode;
  /** The search's accessible name, such as "Search Teams". */
  searchLabel: string;
  /** Such as "Team name contains…". */
  placeholder: string;
  /** What one row is, for the ListStatus, such as "Team". */
  noun: string;
  plural?: string;
  /** What else the ListStatus says of the whole list, without a search. */
  qualifiers?: ReactNode[];
  head: Column[];
  rows: ListDialogRow[];
}) {
  return (
    <Dialog trigger={trigger} title={title} description={description} footer={<CloseButton />} fill>
      <ListDialogBody
        title={title}
        searchLabel={searchLabel}
        placeholder={placeholder}
        noun={noun}
        plural={plural}
        qualifiers={qualifiers}
        head={head}
        rows={rows}
      />
    </Dialog>
  );
}

function CloseButton() {
  return (
    <DialogClose>
      <Button>Close</Button>
    </DialogClose>
  );
}

/** What's inside the dialog, so its search starts empty each time it opens. */
function ListDialogBody({
  title,
  searchLabel,
  placeholder,
  noun,
  plural,
  qualifiers,
  head,
  rows,
}: {
  title: string;
  searchLabel: string;
  placeholder: string;
  noun: string;
  plural: string | undefined;
  qualifiers: ReactNode[];
  head: Column[];
  rows: ListDialogRow[];
}) {
  // The search the box settles on, 150ms after typing stops, which the
  // status line counts, so it isn't read out at every key. The rows narrow
  // as it's typed.
  const [search, setSearch] = useState<string>();
  const box = useSearchBox({ search, onSearch: setSearch });
  const typed = box.text.trim();
  const shown = typed === "" ? rows : rows.filter((r) => matches(r.search, typed));
  const counted = search === undefined ? rows : rows.filter((r) => matches(r.search, search));
  return (
    <>
      <SearchBox box={box} label={searchLabel} placeholder={placeholder} />
      <ListStatus
        className="mt-3 mb-2.5"
        count={counted.length}
        of={search === undefined ? undefined : rows.length}
        noun={noun}
        plural={plural}
        qualifiers={search === undefined ? qualifiers : [`“${search}”`]}
      />
      <Table
        head={head}
        label={title}
        // Under its sticky heading, the table scrolls inside the dialog. It
        // takes the height left, up to 24rem, and shrinks to a row or so in
        // a short window, so the search, the count and Close stay in view.
        maxHeight="24rem"
        className="min-h-24"
      >
        {shown.length === 0 ? (
          <Row>
            <Cell colSpan={head.length} className="text-fg-2">
              No {noun} matches “{typed}”.
            </Cell>
          </Row>
        ) : (
          shown.map((r) => <Row key={r.key}>{r.cells}</Row>)
        )}
      </Table>
    </>
  );
}
