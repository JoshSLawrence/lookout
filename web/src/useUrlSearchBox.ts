import { useState } from "react";

/** What a box's text puts in the URL: trimmed, and nothing for none. */
export function trimmedSearch(text: string): string | undefined {
  return text.trim() || undefined;
}

/**
 * A search box whose search lives in the URL, which follows what's typed
 * once typing pauses (direction.md §3, Back and Forward). inUrl is the
 * search the URL has.
 *
 * The box follows the URL when it changes under it, as on Back. It doesn't
 * when the URL has only caught up with what the box sent, whose spaces it
 * trims: "Contoso " sent as "Contoso" mustn't lose its space, nor what was
 * typed after it while the URL caught up.
 *
 * typed is what the box's text puts in the URL; call sent with it as it
 * goes there. Nothing is to go while composing, such as a word in an input
 * method that isn't finished: spread composition on the box.
 */
export function useUrlSearchBox(
  inUrl: string | undefined,
  toUrl: (text: string) => string | undefined = trimmedSearch,
) {
  const [text, setText] = useState(inUrl ?? "");
  const [lastUrl, setLastUrl] = useState(inUrl);
  // What the box has sent that the URL hasn't caught up with, oldest first:
  // the URL catches up with each in turn.
  const [sending, setSending] = useState<readonly (string | undefined)[]>([]);
  const [composing, setComposing] = useState(false);
  const typed = toUrl(text);
  if (inUrl !== lastUrl) {
    setLastUrl(inUrl);
    const caughtUp = sending.indexOf(inUrl);
    if (caughtUp >= 0) {
      setSending(sending.slice(caughtUp + 1));
    } else {
      setSending([]);
      if (inUrl !== typed) setText(inUrl ?? "");
    }
  }
  return {
    text,
    setText,
    typed,
    composing,
    sent: (search: string | undefined) => {
      setSending((before) => [...before, search]);
    },
    composition: {
      onCompositionStart: () => {
        setComposing(true);
      },
      onCompositionEnd: () => {
        setComposing(false);
      },
    },
  };
}
