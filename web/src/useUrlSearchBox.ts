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
 * goes there.
 */
export function useUrlSearchBox(
  inUrl: string | undefined,
  toUrl: (text: string) => string | undefined = trimmedSearch,
) {
  const [text, setText] = useState(inUrl ?? "");
  const [lastUrl, setLastUrl] = useState(inUrl);
  // What the box last sent, until the URL next changes.
  const [sending, setSending] = useState<{ search: string | undefined } | null>(null);
  const typed = toUrl(text);
  if (inUrl !== lastUrl) {
    setLastUrl(inUrl);
    setSending(null);
    const echo = sending !== null && sending.search === inUrl;
    if (!echo && inUrl !== typed) setText(inUrl ?? "");
  }
  return {
    text,
    setText,
    typed,
    sent: (search: string | undefined) => {
      setSending({ search });
    },
  };
}
