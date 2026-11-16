import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import Markdown from "react-markdown";
import rehypeSanitize from "rehype-sanitize";

import { ApiError, type Note } from "../api/client";
import { setNote } from "../api/queries";
import { Button, ErrorAlert, Time } from "./ui";

/** The longest a Note may be, as the API allows. */
export const NOTE_MAX_LENGTH = 10000;

/**
 * Renders a Note's Markdown safely: raw HTML in it is dropped, not
 * rendered, and what Markdown produces is sanitized too, so a Note can't
 * run scripts or inject markup, and images are dropped. Links open in a new
 * tab.
 */
export function NoteMarkdown({ body }: { body: string }) {
  return (
    <div className="markdown text-sm text-stone-800">
      <Markdown
        skipHtml
        // Images would load from anywhere when the Note is read, telling
        // their host who read it and when.
        disallowedElements={["img"]}
        rehypePlugins={[rehypeSanitize]}
        components={{
          a: ({ href, children }) => (
            <a
              href={href}
              target="_blank"
              rel="noopener noreferrer nofollow"
              className="text-orange-700 hover:underline"
            >
              {children}
            </a>
          ),
        }}
      >
        {body}
      </Markdown>
    </div>
  );
}

/**
 * A Note on an app registration, or on one of its client secrets or
 * Rotation bindings: shown as Markdown, and editable by those who may.
 * Saving sends the version the edit started from, so someone else's newer
 * save is never overwritten.
 */
export function NoteEditor({
  orgSlug,
  appRegistrationId,
  clientSecretId,
  bindingId,
  note,
  canEdit,
  label,
}: {
  orgSlug: string;
  appRegistrationId: string;
  clientSecretId?: string;
  bindingId?: string;
  note: Note;
  canEdit: boolean;
  /** Names the Note for screen readers, such as "Note on Payroll API". */
  label: string;
}) {
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState<string | null>(null);
  const [startedFrom, setStartedFrom] = useState(note.version);
  const reload = () =>
    queryClient.invalidateQueries({
      queryKey: ["orgs", orgSlug, "app-registrations", appRegistrationId],
    });
  const save = useMutation({
    mutationFn: (body: string) =>
      setNote(orgSlug, appRegistrationId, clientSecretId, body, startedFrom, bindingId),
    onSuccess: async () => {
      setDraft(null);
      await reload();
    },
  });
  const conflict = save.error instanceof ApiError && save.error.status === 409;

  if (draft === null) {
    return (
      <section aria-label={label} className="text-sm">
        {note.body ? (
          <NoteMarkdown body={note.body} />
        ) : (
          <p className="text-stone-500">No Note yet.</p>
        )}
        {note.updatedAt && (
          <p className="mt-1 text-xs text-stone-500">
            Edited <Time at={note.updatedAt} />
            {note.updatedBy && <> by {note.updatedBy.displayName}</>}
          </p>
        )}
        {canEdit && (
          <Button
            className="mt-2"
            aria-label={`Edit the ${label}`}
            onClick={() => {
              save.reset();
              setStartedFrom(note.version);
              setDraft(note.body);
            }}
          >
            {note.body ? "Edit Note" : "Add a Note"}
          </Button>
        )}
      </section>
    );
  }

  return (
    <form
      aria-label={`Edit the ${label}`}
      className="text-sm"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(draft);
      }}
    >
      <label className="flex flex-col gap-1 text-stone-700">
        Markdown
        <textarea
          value={draft}
          maxLength={NOTE_MAX_LENGTH}
          rows={6}
          onChange={(e) => {
            setDraft(e.target.value);
          }}
          className="rounded-md border border-stone-300 px-3 py-2 font-mono text-sm text-stone-900 focus:border-orange-500 focus:ring-1 focus:ring-orange-500 focus:outline-none"
        />
      </label>
      <p className="mt-1 text-xs text-stone-500">
        Everyone in the Organization can read it. Lookout never writes it to Entra, and shows it
        without any HTML.
      </p>
      <ErrorAlert error={save.error} />
      <div className="mt-2 flex flex-wrap gap-2">
        <Button type="submit" variant="primary" disabled={save.isPending || conflict}>
          {save.isPending ? "Saving…" : "Save Note"}
        </Button>
        {conflict && (
          <Button
            onClick={() => {
              setDraft(null);
              void reload();
            }}
          >
            Discard mine and show theirs
          </Button>
        )}
        <Button
          onClick={() => {
            setDraft(null);
          }}
        >
          Cancel
        </Button>
      </div>
    </form>
  );
}
