import { Fragment } from "react";

import { highlight } from "../../search";

/**
 * text, with each word of query marked where it was first found, folded, as
 * the search found it (lists-at-scale.md §5.4): a mark of --surface-3, in the
 * text's own colour at weight 600, so colour isn't the only sign. A close
 * match, which isn't what was typed, is marked nowhere.
 */
export function Highlight({
  text,
  query,
  closeMatch = false,
}: {
  text: string;
  query: string;
  closeMatch?: boolean;
}) {
  let at = 0;
  return highlight(text, query, { closeMatch }).map((s) => {
    // Each run's place in the text is its key.
    const key = at;
    at += s.text.length;
    return s.match ? (
      <mark
        key={key}
        className="-mx-px rounded-[3px] bg-surface-3 px-px font-semibold text-inherit"
      >
        {s.text}
      </mark>
    ) : (
      <Fragment key={key}>{s.text}</Fragment>
    );
  });
}
