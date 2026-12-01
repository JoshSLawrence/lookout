import { LoaderCircle, Search, X } from "lucide-react";
import { useRef, type RefObject } from "react";

import { isComposing } from "../../composing";
import { MAX_SEARCH_LENGTH } from "../../search";
import type { SearchBoxState } from "../../useSearchBox";
import { Input } from "./Field";
import { controlFocus, controlMotion, cx } from "./styles";

/**
 * A list's one search box (lists-at-scale.md §5.5, direction.md Lists and
 * search): a searchbox in a search landmark, both named label, such as
 * "Search members", with a lens, and at its end a spinner named "Searching"
 * while a search is out, or else a ✕ named "Clear search" while it has text.
 * It's the full width under 640px, and at most 320px wide.
 *
 * box, from useSearchBox, searches 150ms after typing stops. Enter, and
 * leaving the box, search at once. Escape empties the box, as the ✕ does,
 * which gives focus back to it; with the box empty, Escape is the page's. The
 * Enter and Escape that confirm or cancel IME composition, as for Japanese,
 * are the input method's.
 */
export function SearchBox({
  box,
  label,
  placeholder,
  searching = false,
  inputRef,
  className,
}: {
  box: SearchBoxState;
  label: string;
  placeholder?: string;
  /** Whether a search is out, which shows the spinner in place of the ✕. */
  searching?: boolean;
  /** The input, for what else empties it, such as an empty state's Clear search, to give focus back to it. */
  inputRef?: RefObject<HTMLInputElement | null>;
  className?: string;
}) {
  const own = useRef<HTMLInputElement>(null);
  const input = inputRef ?? own;
  return (
    <div
      role="search"
      aria-label={label}
      className={cx("relative w-full sm:max-w-[320px]", className)}
    >
      <Search
        aria-hidden
        size={15}
        className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-fg-3"
      />
      <Input
        ref={input}
        type="search"
        aria-label={label}
        placeholder={placeholder}
        value={box.text}
        maxLength={MAX_SEARCH_LENGTH}
        autoComplete="off"
        spellCheck={false}
        onChange={(e) => {
          box.setText(e.target.value);
        }}
        {...box.composition}
        onKeyDown={(e) => {
          if (isComposing(e)) return;
          if (e.key === "Enter") {
            // Never submits a form around it.
            e.preventDefault();
            box.searchNow();
          } else if (e.key === "Escape" && box.text !== "") {
            e.preventDefault();
            box.clear();
          }
        }}
        onBlur={box.searchNow}
        // The browser's own clear button gives way to the ✕.
        className="pr-9 pl-8 [&::-webkit-search-cancel-button]:appearance-none"
      />
      <span className="absolute top-1/2 right-[5px] flex -translate-y-1/2">
        {searching ? (
          <span className="grid size-6 place-items-center text-fg-3">
            <LoaderCircle role="img" aria-label="Searching" size={14} className="animate-spin" />
          </span>
        ) : (
          box.text !== "" && (
            <button
              type="button"
              aria-label="Clear search"
              // Focus stays in the box, so leaving it doesn't search first.
              onMouseDown={(e) => {
                e.preventDefault();
              }}
              onClick={() => {
                box.clear();
                input.current?.focus();
              }}
              className={cx(
                "grid size-6 cursor-pointer place-items-center rounded-md text-fg-3 hover:bg-surface-2 hover:text-fg",
                controlMotion,
                controlFocus,
              )}
            >
              <X aria-hidden size={14} />
            </button>
          )
        )}
      </span>
    </div>
  );
}
