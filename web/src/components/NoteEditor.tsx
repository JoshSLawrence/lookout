import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Pencil } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import Markdown from "react-markdown";
import rehypeSanitize from "rehype-sanitize";

import { ApiError, type Note } from "../api/client";
import { setNote } from "../api/queries";
import { Avatar, Button, Card, ErrorAlert, Field, Textarea, Time, cx, linkStyles } from "./ui";

/** The longest a Note may be, as the API allows. */
export const NOTE_MAX_LENGTH = 10000;

/**
 * Renders a Note's Markdown safely: raw HTML in it is dropped, not
 * rendered, and what Markdown produces is sanitized too, so a Note can't
 * run scripts or inject markup, and images are dropped. Links open in a new
 * tab.
 */
export function NoteMarkdown({ body, className }: { body: string; className?: string }) {
  return (
    <div className={cx("markdown text-[13.5px] text-fg [overflow-wrap:anywhere]", className)}>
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
              className={linkStyles}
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

/** Who last edited a Note, and when. */
function NoteMeta({ note }: { note: Note }) {
  if (!note.updatedAt) return null;
  return (
    <>
      Edited <Time at={note.updatedAt} />
      {note.updatedBy && <> by {note.updatedBy.displayName}</>}
    </>
  );
}

/**
 * Editing a Note: the draft, if one is open, and saving it. Saving sends
 * the version the edit started from, so someone else's newer save is never
 * overwritten.
 */
function useNoteDraft({
  orgSlug,
  appRegistrationId,
  clientSecretId,
  bindingId,
  note,
  trigger,
}: {
  orgSlug: string;
  appRegistrationId: string;
  clientSecretId?: string;
  bindingId?: string;
  note: Note;
  /** The Edit button, which focus goes back to once the editor closes. */
  trigger: RefObject<HTMLButtonElement | null>;
}) {
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState<string | null>(null);
  const [startedFrom, setStartedFrom] = useState(note.version);
  const wasOpen = useRef(false);
  const open = draft !== null;
  useEffect(() => {
    if (wasOpen.current && !open) trigger.current?.focus({ preventScroll: true });
    wasOpen.current = open;
  }, [open, trigger]);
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
  return {
    draft,
    setDraft,
    save,
    reload,
    start: () => {
      save.reset();
      setStartedFrom(note.version);
      setDraft(note.body);
    },
  };
}

type Draft = ReturnType<typeof useNoteDraft>;

/** The form a Note is edited in, where the Note was shown. */
function NoteForm({
  label,
  editing,
  compact,
}: {
  label: string;
  editing: Draft;
  compact: boolean;
}) {
  const { draft, setDraft, save, reload } = editing;
  const conflict = save.error instanceof ApiError && save.error.status === 409;
  const size = compact ? "sm" : "md";
  if (draft === null) return null;
  return (
    <form
      aria-label={`Edit the ${label}`}
      className={cx("flex flex-col gap-2", compact && "min-w-[240px]")}
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(draft);
      }}
    >
      <Field
        label="Markdown"
        help="Everyone in the Organization can read it. Lookout never writes it to Entra, and shows it without any HTML."
      >
        <Textarea
          value={draft}
          maxLength={NOTE_MAX_LENGTH}
          rows={compact ? 3 : 5}
          // It opens where the Note was, for the person who asked to edit it.
          autoFocus
          onChange={(e) => {
            setDraft(e.target.value);
          }}
          className="font-mono"
        />
      </Field>
      {save.error && <ErrorAlert error={save.error} />}
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          variant="primary"
          size={size}
          disabled={conflict}
          loading={save.isPending}
          loadingLabel="Saving…"
        >
          Save Note
        </Button>
        {conflict && (
          <Button
            size={size}
            onClick={() => {
              setDraft(null);
              void reload();
            }}
          >
            Discard mine and show theirs
          </Button>
        )}
        <Button
          size={size}
          variant="ghost"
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

/**
 * What the button that opens a Note's editor is called: Edit the Note on
 * Payroll API, or, with no Note yet, Add a Note on Payroll API. It starts
 * with the button's visible text.
 */
function editLabel(note: Note, label: string): string {
  return note.body ? `Edit the ${label}` : `Add a ${label}`;
}

interface NoteEditorProps {
  orgSlug: string;
  appRegistrationId: string;
  clientSecretId?: string;
  bindingId?: string;
  note: Note;
  canEdit: boolean;
  /** Names the Note for screen readers, such as "Note on Payroll API". */
  label: string;
}

/**
 * The app registration's Note, as a card of its own: shown as Markdown,
 * with who last edited it, and editable, by those who may, in the card.
 */
export function NoteCard(props: NoteEditorProps) {
  const { note, canEdit, label } = props;
  const trigger = useRef<HTMLButtonElement>(null);
  const editing = useNoteDraft({ ...props, trigger });
  const open = editing.draft !== null;
  return (
    <Card
      title="Note"
      actions={
        canEdit && !open ? (
          <Button
            ref={trigger}
            size="xs"
            variant="ghost"
            icon={note.body ? Pencil : undefined}
            aria-label={editLabel(note, label)}
            onClick={editing.start}
          >
            {note.body ? "Edit" : "Add a Note"}
          </Button>
        ) : undefined
      }
    >
      {open ? (
        <NoteForm label={label} editing={editing} compact={false} />
      ) : (
        <section aria-label={label}>
          {note.body ? (
            <div className="flex gap-2.5">
              {note.updatedBy && <Avatar name={note.updatedBy.displayName} size="sm" />}
              <div className="min-w-0 flex-1">
                <NoteMarkdown body={note.body} />
                <p className="mt-1.5 text-xs text-fg-3">
                  <NoteMeta note={note} />
                </p>
              </div>
            </div>
          ) : (
            <p className="text-sm text-fg-3">No Note yet.</p>
          )}
        </section>
      )}
    </Card>
  );
}

/**
 * A Note on a client secret or a Rotation binding, where it's listed: its
 * Markdown and who last edited it, with Edit, or Add a Note when there's
 * none. Editing opens in its place or, with children, wherever they put the
 * form, such as a table row of its own under the Note's.
 */
export function NoteEditor({
  children,
  ...props
}: NoteEditorProps & {
  /** Places the Note, and its form while it's being edited. */
  children?: (parts: { view: ReactNode; form: ReactNode }) => ReactNode;
}) {
  const { label } = props;
  const trigger = useRef<HTMLButtonElement>(null);
  const editing = useNoteDraft({ ...props, trigger });
  const form = editing.draft === null ? null : <NoteForm label={label} editing={editing} compact />;
  const view = <NoteView {...props} trigger={trigger} onEdit={form ? undefined : editing.start} />;
  if (children) return children({ view, form });
  return form ?? view;
}

/** A Note's Markdown, who last edited it, and, with onEdit, Edit or Add a Note. */
function NoteView({
  note,
  canEdit,
  label,
  trigger,
  onEdit,
}: NoteEditorProps & {
  trigger: RefObject<HTMLButtonElement | null>;
  onEdit?: () => void;
}) {
  const edit = canEdit && onEdit && (
    <button
      ref={trigger}
      type="button"
      aria-label={editLabel(note, label)}
      onClick={onEdit}
      className={cx("cursor-pointer text-xs whitespace-nowrap", linkStyles)}
    >
      {note.body ? "Edit" : "Add a Note"}
    </button>
  );
  if (!note.body) {
    return (
      <section aria-label={label} className="text-[13px]">
        {edit || <span className="text-fg-3">{onEdit || !canEdit ? "None" : "Editing…"}</span>}
      </section>
    );
  }
  return (
    <section aria-label={label} className="min-w-0">
      <NoteMarkdown body={note.body} className="text-[13px] text-fg-2" />
      <p className="mt-0.5 text-xs text-fg-3">
        <NoteMeta note={note} />
        {note.updatedAt && edit && " · "}
        {edit}
      </p>
    </section>
  );
}
