# Say which superseded client secret an interrupted rotation left

**Status: approved, with D1 to D7 as recommended, and D8 changed after review (no backfill, below). Slice 1 is built (§9); slice 2 isn't yet.** Design for #272.

**As built (slice 1):**

- **Migration `00067_binding_client_secret_interrupted.sql`**, not `00066`: #377 took that number for `binding_client_secrets.written`. It adds `interrupted` and its constraint, and no backfill (D8, next).
- **D8 changed after review, by the orchestrator: no backfill.** Existing superseded client secrets stay unmarked. Equal `added_at` and `superseded_at` show that a client secret was tracked from pending, not that no check saw it: before `00067`, a failed rotation could end its lease early, and the retry's check then saw the earlier client secret in the Key Vault secret but found it too recent to record, and the same goes for one written before a move. The backfill would mark those, and the sentence would be false of them. A read-only dry run found nothing it would have marked.
- **Pending client secrets that exist at the upgrade, or that a worker from before it creates during a rolling upgrade, count as sent to Key Vault**: `seen_in_vault` defaults to true, and only Lookout's own insert sets it false. What an older worker sent or saw isn't known, and unknown means no mark.
- **A tracked one is marked only if Lookout has no sign it reached a Key Vault secret.** `findWritten` declines some client secrets that the Key Vault secret's latest version does name: one expired or gone from Entra, one whose version is disabled, one so recent it may still be being removed, and one written before a move to a vault where a copy is. §2's first row assumed those are recorded as current; they're tracked as superseded instead. So:
  - `rotation_pending_client_secrets.seen_in_vault` (also in `00067`) says a pending client secret was sent to or seen in Key Vault. The rotation that creates one records it as sent just before its second check, and doesn't write it if that fails: `SetSecret` is the only way a value reaches Key Vault, so every value is recorded before it can, and a crash after only leaves a mark off. Its overwrite-tag checks record what they find, before it does anything else after the first, so a sighting by a rotation that then fails still counts; so do the reads after a write whose answer was lost (`findOwnWrite`). After a successful write it records it again, whatever its lease says, as a second line of defence. Two writes whose answers were lost, each retried too soon to record, are both seen.
  - A rotation also goes by what its own checks and reads found, kept in memory, so one it saw is never marked by it, even if the database didn't record that sighting. `succeed` locks the pending rows it reads, so a sighting can't commit between that read and the tracking: one that commits first is read, and one after it waits, then clears the mark.
  - A record or sighting of a superseded client secret that's marked, as a stalled worker's late write can be after another rotation tracked it, clears the mark.
  - A pending one whose rotation began before the binding's last move isn't marked: that rotation wrote, if at all, where no later check looks (`movedSince`, the clause `findWritten` already used, now shared).
  - Such ones are superseded unmarked, and keep "Works until …; restart apps…", which says less. Before a binding's first write, a rotation asked for since the interrupted one began looks like a move to `movedSince`, so the mark is left off then too.
- **The API field is `interruptedRotation` on `ManagedClientSecret`**, as §5 says. It's the same for everyone who may see the binding. It's set when the row is tracked, and only ever cleared after, by a record or sighting of the client secret in the Key Vault secret: a check, a read or Lookout's own write; no move or change of connection changes it. A Team member could see that clearing as a change, but it says only that a rotation's check found that client secret, which the binding's Activity says of every rotation anyway, so it tells an outsider nothing of the vault (ADR-0013).
- **The sentence is one constant**, `interruptedRotationSentence` in `web/src/bindings.ts`. `InterruptedRotationPill` and `InterruptedRotationLine` in `components/Bindings.tsx` render it on the two pages, for slice 2's master list to reuse.

**Mockup:** [`interrupted-superseded/mock.html`](interrupted-superseded/mock.html). Open it in a browser. It follows the system theme, and has a Light and Dark control; frame 2 also shows both themes side by side. It shows the binding's page today and as proposed, the same at 390px with two left, the app registration's Client secrets tab, the Clean up dialog, the master list's open row, the two emails, and Activity.

Code references are `path:line` on `main` at `620e4c1c`. A sentence marked *(inference)* is my reasoning, not something I read in the code.

## 1. Summary

**Recommended:**

1. **One sentence, the same everywhere:** "Left by an interrupted rotation: Lookout found no sign it reached Key Vault." It goes under the client secret's key ID on the binding's page and on the app registration's Client secrets tab, in the Clean up dialog, and in the two emails about that client secret.
2. **One pill beside `Superseded`:** `Interrupted rotation`, an outline pill. It's what tells two superseded rows apart at a glance, and it's all the master list's open row has room for.
3. **No restart hint, and no "Works until".** The line replaces both on the binding's page. The client secret that the rotation really replaced keeps its hint, so the two rows now read differently.
4. **Nothing says it's safe to delete.** The sentence says what Lookout found, not what's true of Key Vault. Clean up is unchanged, and its dialog still says "Anything still signing in with it stops working at once."
5. **The server can't tell them apart today.** It needs one boolean column on `binding_client_secrets`, set where a pending client secret becomes superseded, and one API field. The rows that exist can be backfilled exactly (§5). *As built: they aren't; equal timestamps can't rule out a check that saw one (As built, D8).*
6. **Two slices: S, then S** (§9).

One thing I didn't expect: this client secret outlives the one beside it by about a whole Lifetime. It was created minutes before the current one, so it's valid, and listed, for as long. That makes the mark worth more than it first looks, and it's why people will want Clean up for it.

## 2. The problem

A rotation creates a client secret in Entra, records it as *pending*, then writes its value to Key Vault (`server/internal/bindings/rotate.go:472`). If it ends before it records the outcome, the pending one stays in Entra. The next rotation that succeeds tracks every pending one that isn't its own as superseded (`rotate.go:1049`, `TrackSupersededClientSecret`, `server/internal/db/queries/bindings.sql:169`).

From then on it's a row in `binding_client_secrets` with `role = 'superseded'`, like the one that rotation replaced. So:

| Where | What it says of it today | What's wrong |
|---|---|---|
| The binding's page | `Superseded`, and "Works until 26 Nov 2027, 09:41; restart apps reading the vault at startup." (`web/src/pages/org/BindingPage.tsx:570`) | No app should have it. The restart hint sends people looking for one |
| The app registration's Client secrets tab | `Superseded` of the Key Vault secret (`web/src/pages/org/AppRegistrationPage.tsx:783`) | Two rows the same, one unused |
| The Clean up dialog | Its name, key ID, hint and expiry (`web/src/components/Bindings.tsx:674`) | Nothing says which of the two this is |
| The master list's open row | `Superseded` (`web/src/components/AppRegistrationParts.tsx:447`) | The same |
| The Deletion warning and Deleted emails | "Anything still using it must read the current value from the Key Vault secret…" (`server/internal/notify/templates/deletion_warning.txt.tmpl`) | Sends people looking, as the hint does |

**Which client secrets these are.** Everything that's left pending and then superseded, which is four cases in the code:

| Case | Where | Could its value be in Key Vault? |
|---|---|---|
| The worker crashed, or was cut off, during or after the Key Vault write | `rotate.go:595` | Yes, by a late write. If it's there when the next rotation looks, that rotation records it as current instead (`findWritten`, `server/internal/bindings/interrupted.go:55`), and it's never marked |
| The worker crashed after Graph created it and before Lookout recorded it. The next rotation finds it by its name | `findOrphans`, `rotate.go:912` | No: its value was never sent anywhere *(inference, from `rotate.go:472`)* |
| Key Vault didn't say whether it wrote, and Lookout couldn't read the tags to find out | `rotate.go:588` | Yes |
| The rotation failed, and Graph then refused to remove what it had created | `rotate.go:561`, `:576`, `:653` | No, or not known |

The last two are failed rotations, not crashed ones. I call all four "an interrupted rotation", as #272 and #377's dialog do, and propose one glossary entry so the word is defined (§5, D2).

## 3. Where it shows, and the words

The sentence, everywhere: **Left by an interrupted rotation: Lookout found no sign it reached Key Vault.**

The pill, everywhere: **`Interrupted rotation`**, tone `outline`, no dot. `direction.md` keeps the outline for "values that aren't a status": where a client secret came from is a fact about it, not a state it's in. Amber is taken by `Superseded` in the same cell, and a second amber pill would read as a second warning.

| # | Place | What changes | Mockup |
|---|---|---|---|
| 1 | **Binding page**, "Client secrets of this binding" | Under the key ID, the sentence, 12px `text-fg-2`, where "Works until …; restart apps reading the vault at startup." would be. Neither "Works until" nor the restart hint shows for it. Role: `Superseded`, then `Interrupted rotation`. Expires and `Clean up` are as they are | 1, 2, 3 |
| 2 | **App registration, Client secrets tab** | Under the key ID, the sentence, above "Last cleanup failed: …" if there is one. Managed: `Superseded`, then `Interrupted rotation`, then "of `billing-api-client-secret`" and `Clean up` as today | 4 |
| 3 | **Clean up dialog**, from either page | The sentence as its own paragraph, between the description and the details. Title, description, the typed name and the button are unchanged | 5 |
| 4 | **Master list, open row** (D4) | Managed: `Superseded`, then `Interrupted rotation`. There's no room for the sentence, so the pill carries it as its tooltip and its accessible name, as `Orphaned` does (`OrphanedPill`, `AppRegistrationParts.tsx:397`) | 6 |
| 5 | **Deletion warning email** (D5) | The sentence as a paragraph after the first. Subject, title and the rest unchanged | 7 |
| 6 | **Deleted email** (D5) | The same | 7 |
| 7 | **Activity**, the rotation that tracked it (D6) | "Rotated billing-api’s client secret into billing-api-client-secret, and found 1 client secret an interrupted rotation left". Today nothing records where it came from | 8 |

**The line shows for as long as the row does.** "Works until" hides once a superseded client secret stops working (`stillWorks`, `web/src/bindings.ts:155`). This line doesn't: it stays when the client secret has expired, when a cleanup is queued, when the binding is Paused or Broken, and when Lookout's mirror doesn't have the client secret. It's about where it came from, which doesn't change.

**Why no Callout in the dialog.** A warning Callout would say "careful", an info one "go ahead". Lookout knows neither. A plain paragraph in the sentence's own words says what it found and stops.

**What doesn't change:**

- **Clean up**: who can, the typed name, the button, the toast, the audit entries, and what the worker does.
- **The Rotated email.** It speaks only of the client secret it replaced, and its restart advice is right for that one.
- **Deleting a binding (#377).** Its dialog counts superseded ones, marked or not, in its "superseded" row. Its "from an interrupted rotation" row is for those still pending, which this proposal doesn't touch. The words agree.
- **Counts and filters**: the Overview, Team counts, the digest's "cleanups coming up", and the master list's "Superseded client secrets still working" filter. A marked one is still superseded, still works, and is still cleaned up when it expires.
- **A connection's Self-rotation.** It tracks its superseded client secret in its own table, and isn't part of this.

## 4. The restart hint

Today the line under a superseded client secret is "Works until 16 Dec 2026, 09:41", plus "; restart apps reading the vault at startup." while the binding is Active with no rotation queued or running (`BindingPage.tsx:570`).

For a marked one, the whole line goes, and the sentence takes its place. "Works until" goes with the hint because, without the hint, it only repeats the Expires column beside it, and "works" suggests something is using it.

The row beside it, which the rotation really replaced, keeps "Works until …; restart apps…". Mockup 1 shows the two together, which is the point of #272.

## 5. The data the server needs

**It can't tell today.** `binding_client_secrets` holds `role`, `end_at`, `added_at`, `superseded_at` and the cleanup columns (`server/internal/db/migrations/00015_rotation_bindings.sql:79`, `00016`). Once `succeed` moves a pending client secret there, nothing says how it arrived, and its `rotation_pending_client_secrets` row is deleted in the same transaction (`rotate.go:1057`). The audit entry doesn't name it either.

**Migration** (next is `00066`; built as `00067`, as #377 took `00066`):

```sql
ALTER TABLE binding_client_secrets
    ADD COLUMN interrupted boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT binding_client_secrets_interrupted_superseded
        CHECK (NOT interrupted OR role = 'superseded');

UPDATE binding_client_secrets SET interrupted = true
WHERE role = 'superseded' AND added_at = superseded_at;
```

*As built: no `UPDATE` (As built, D8). The paragraph below is right about which rows were tracked from pending, but that isn't the same as no check having seen them.*

**The backfill is exact** *(inference, from reading every writer)*. `TrackSupersededClientSecret` is the only statement that inserts a row already superseded, and it takes `added_at` and `superseded_at` from the same `now()`, which Postgres holds still for a transaction, so they're equal. Every other superseded row was inserted as current in one transaction (`bindings.go:881`, `lifecycle.go:188`, `rotate.go:1061`) and superseded by a later one (`SupersedeCurrentClientSecret`), so they differ.

**Writes.** `TrackSupersededClientSecret` sets `interrupted = true`. Nothing else sets it. *As built: only for a client secret no check saw and written since the binding's last move; and a later check that finds it clears it (As built).*

**Reads.**

| Reader | Change |
|---|---|
| `ListBindingClientSecretsOf` (`bindings.sql:37`) | Selects it, for the API |
| `ListSupersededClientSecrets` (`bindings.sql:572`) | Selects it, for the Deleted email's data |
| The Deletion warning's query (`server/internal/db/queries/lifecycle.sql:70`) | Selects it, for that email's data |
| `client_secret_view`, for the master list (D4 only) | A column beside `superseded` |

**API.** One required field on `ManagedClientSecret` (`openapi.yaml:10959`):

```yaml
interruptedRotation:
  type: boolean
  description: |
    Whether an interrupted rotation left it: Lookout tracks it as
    superseded, never recorded it as current, and found no sign that its
    value reached the Key Vault secret. Always false for the current
    client secret.
```

With D4, the same field on `ClientSecret`. With D5, `Interrupted bool` in the two emails' data. With D6, `interruptedKeyIds` in the `rotation_binding.rotated` entry's details.

It sits beside #377's `interruptedClientSecrets`, the count of those still pending. One becomes the other when the next rotation succeeds.

**Glossary draft** (D2):

> **Interrupted rotation**:
> A rotation that ended without recording what became of the client secret it created: the worker stopped or crashed, or the rotation failed and Lookout couldn't remove that client secret. The client secret stays in Entra. The next rotation records it as current if the Key Vault secret has it, and otherwise tracks it as superseded, marked as left by an interrupted rotation.

And one sentence added to **Superseded client secret**: "One that an interrupted rotation left is superseded too, though it was never current."

## 6. Edge cases

- **A late write.** The old worker may be stalled, not dead, and write to Key Vault after the next rotation has finished. The Key Vault secret then holds the marked client secret's value, and Lookout's current one is another. Nothing in Lookout notices: only a rotation reads the `lookout-key-id` tag. The marked one works until it expires, and the next rotation overwrites the Key Vault secret well before that *(inference: it was created just before the current one, so it expires just before it, and the rotation threshold comes first)*. This is why the sentence says "found no sign", why nothing says "safe to delete" or "unused", and why the dialog keeps "Anything still signing in with it stops working at once." Having Clean up read the tag first would close it; I haven't proposed that, as #272 says Clean up stays as it is (§11). *As built: superseded. Lookout records a value as sent before it writes it, and records what its checks and reads find, so a late write leaves no mark. A stalled worker whose client secret another rotation marked meanwhile clears that mark as it records it as sent, just before its write, and again after the write, as a backup (As built).*
- **A write that landed before the next rotation looked.** That rotation records it as current. It's never superseded by this path, and never marked.
- **Several left.** Each failed attempt can leave one. Each gets the pill and the sentence, on its own row. They sort with the newest superseded ones, above the one really replaced, as they do today (`bindings.sql:45`). Mockup 3 shows two.
- **None really replaced.** A binding that started with a new client secret (#298), whose first rotation was interrupted, has marked rows and no other superseded one.
- **Expired.** `Cleanup due`, and the sentence stays.
- **After Clean up.** As any superseded one: `Cleanup queued` while it waits, then the row goes, the Deleted email is sent (with the sentence, D5), and Activity says "Deleted the superseded client secret … from Entra, as forced". A failed cleanup shows "Last cleanup failed: …" under the sentence.
- **The binding is deleted (#377), or the app registration released.** The row goes with the binding, and the client secret reads Unmanaged, unmarked. #377's proposal already lists that as an open edge for pending ones.
- **Rows from before this ships.** Backfilled (§5), so they're marked from the first load. *As built: not backfilled, so they stay unmarked (As built, D8).*

## 7. Accessibility

- **It's text, not colour.** The sentence is in the page in the three places that have room. The pill is a word, and its outline tone carries no meaning of its own.
- **Contrast.** The sentence is `--fg-2` on `--surface`: 7.6:1 in light, 8.1:1 in dark. The outline pill is the same pair. No new token.
- **Screen readers.** In the two tables the row reads name, hint, key ID, the sentence, then "Superseded", "Interrupted rotation". In the master list's open row, the pill's accessible name is the whole sentence and the visible word is `aria-hidden`, as `OrphanedPill` does, so it isn't read twice. A tooltip alone would leave keyboard and touch users without the sentence, which is why the tables and the dialog have it as text.
- **`Clean up`'s accessible name** is unchanged: "Clean up `<name>`", with "of `<Key Vault secret>`" on the Client secrets tab.
- **390px.** Below 520px both tables put the pills under the name (`COMPACT_WIDTH`, `BindingPage.tsx:431`). The sentence wraps inside the name cell, and the two pills wrap onto a second line if they must. Nothing scrolls sideways that doesn't today. Mockup 3.
- **Email.** The sentence is a paragraph in the HTML and the plain-text parts both.

## 8. Tests a builder should add

**Server**

- `succeed` with a pending client secret that isn't its own: the tracked row has `interrupted = true`, and the one it replaced has `false`.
- A rotation that finds the pending one in Key Vault (`findWritten`) records it as current, with `interrupted = false`, including once it's superseded later.
- A client secret found by its name (`findOrphans`, not removing), then a successful rotation: marked.
- The constraint refuses `interrupted` on a current row.
- The migration's backfill: a row with `added_at = superseded_at` is marked, and one superseded in a later transaction isn't. *As built: no backfill, so the test checks that no existing row is marked (As built, D8).*
- The API returns `interruptedRotation` for both, and `false` for the current one; the OpenAPI runtime check passes.
- Cleanup of a marked one deletes it and emits Deleted with `Interrupted` set.
- With D5: golden files `deletion_warning_interrupted` and `deleted_interrupted`, in HTML, text and subject. With D6: the audit details and its sentence, singular and plural.

**Web**

- Binding page: a marked row has the sentence and both pills, and no "Works until" and no "restart apps", with the binding Active and idle. The unmarked row beside it still has both.
- The sentence stays when the client secret has expired, when cleanup is queued, and when `clientSecretId` is null.
- A marked row with a cleanup error shows both lines.
- Client secrets tab: the sentence and both pills, and `Clean up` still there.
- Clean up dialog: the sentence for a marked one, absent for another. The description is unchanged. Nothing in it matches /safe/i.
- With D4: the open row's pill has the sentence as its accessible name.
- `web/e2e/bindings.spec.ts`: the binding's page with one marked and one unmarked row, and the dialog, screenshot and axe in both themes, at desktop and 390px.

## 9. Slices

| # | Slice | Size | Touches |
|---|---|---|---|
| 1 | **Mark it on the two pages and in the dialog.** The migration and backfill, `TrackSupersededClientSecret`, the API field, the binding page's line and pill with no hint, the Client secrets tab, the Clean up dialog, the glossary | **S** | `server/internal/db/migrations`, `db/queries/bindings.sql`, `bindings`, `httpapi`, `openapi.yaml`, `web/src/pages/org/BindingPage.tsx`, `AppRegistrationPage.tsx`, `components/Bindings.tsx`, `GLOSSARY.md` |
| 2 | **The rest.** The master list's pill (D4), the two emails (D5), the audit detail and sentence (D6). Each is independent, and any the owner declines drops out | **S** | `client_secret_view`, `AppRegistrationParts.tsx`, `notify` templates and goldens, `lifecycle.sql`, `rotate.go`, `labels.ts` |

## 10. Decisions for the owner

1. **The sentence.** Recommended: **"Left by an interrupted rotation: Lookout found no sign it reached Key Vault."**, #272's own, word for word, in every place. Other option: a shorter one on the pages and the full one in the dialog.
2. **One wording for all four cases (§2), and "interrupted rotation" in the glossary.** Recommended: **yes.** Two of the four are rotations that failed and couldn't tidy up, not ones that crashed, but what a person does about each is the same, and #377's dialog already says "interrupted rotation" for all of them. Other option: store why, and say "a rotation that failed" for those two, which needs a second column and a second sentence.
3. **A pill as well as the sentence.** Recommended: **yes, `Interrupted rotation`, outline.** It's what the eye finds in the Role column, and it's the only thing that fits the master list. Other options: the sentence alone; or a different word, such as `Never current`.
4. **Mark it in the master list's open row.** Recommended: **yes, the pill alone, with the sentence as its tooltip and accessible name.** It costs a column on `client_secret_view` and a field on `ClientSecret`. Other option: leave that row as it is, since nobody decides what to delete from there.
5. **The Deletion warning and Deleted emails.** Recommended: **add the sentence to both.** They tell people that anything still using it must switch, which is the restart hint again, by email. Other options: leave them; or don't send a Deletion warning for a marked one at all, which I don't recommend, as a late write can't be ruled out.
6. **Record it in Activity.** Recommended: **yes**: `interruptedKeyIds` on the rotation's audit entry, and "…, and found 1 client secret an interrupted rotation left" on its sentence. Today nothing in the audit log says where such a client secret came from. Other option: leave Activity as it is.
7. **"Works until" goes with the restart hint.** Recommended: **yes** (§4). Other option: keep "Works until 26 Nov 2027, 09:41" and add the sentence after it, which is two lines under every marked row.
8. **Backfill the rows that exist.** Recommended: **yes**, by `added_at = superseded_at` (§5). *Approved, then changed by the orchestrator after review: no backfill (As built).* Other option: mark only those tracked from now on, which leaves today's ones looking as they do.

## 11. Unsure of

- **Whether a marked one should be cleaned up sooner.** It's valid for a whole Lifetime with, as far as Lookout knows, nothing using it. Deleting it automatically isn't safe for the reason #272 gives. But Clean up could read the Key Vault secret's `lookout-key-id` tag first and refuse, or warn, if it names this client secret, which would make "found no sign" a fresh finding and not one from the day it was superseded. That's a change to Clean up, so it's outside #272. I'd raise it as its own issue.
- **The found-by-name case.** I believe its value never left the worker, so Lookout could say more than "found no sign". I read the order of the code, not a run, and one sentence is simpler, so I haven't split it out.
- **The backfill.** I read every writer on `main`. I didn't read older releases' writers, though any that inserted a row already superseded would also have had equal timestamps. A builder should check it against the demo's data before trusting it. *As built: dropped after review (As built, D8).*
- **Deletion warnings for a marked one.** It gets one, about a year later, like any superseded client secret. With D5 it carries the sentence. Whether that email is worth sending at all is D5's third option.
- **A connection's Self-rotation.** I didn't check whether it can leave a client secret the same way. It doesn't use `binding_client_secrets`.
- **The durations in the mockup** ("Cleanup in 12 months") are written by hand, not taken from `describeSpan`.
