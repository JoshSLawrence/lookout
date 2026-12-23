# The Team page's top

**Status: approved by the owner on 23 Dec 2026, with every recommendation (§6), and built in one slice (§7, As built).** [`direction.md` §3](../direction.md#3-component-patterns) (Detail page layout, Page header) is the guide to it as it is.

A proposal for `web/src/pages/org/TeamPage.tsx`, read against `origin/main` at `b872de47`. The mock is `team-page-top/mock.html`. The decisions are in §6.

Settled by the owner: the tabs come directly under the page header, with no card between them. This proposal is about where the seven counts of At a glance go. It replaces §3 of `team-page-without-rail.md`.

## 1. Why

The strip sits between the header and the tabs on every tab, about 84px at 1280px and about 230px on a phone. People look for the tabs under the title and find a box of numbers first. Most of what it shows needs nobody: on a healthy Team it is seven zeros.

## 2. Each count's right to be here

| Count | Who acts on it | Where else it is |
|---|---|---|
| Expired, unmanaged | A Team owner, now: clean up | Your Teams, the Team digest, Needs attention email, a master list filter |
| Expiring in 30 days, unmanaged | A Team owner, now: replace or bind | The same four |
| Partially managed | A Team owner, when they choose: bind or exempt | Each row's Management `Pill` on the App registrations tab, a master list filter |
| Unmanaged client secrets | The same; it isn't a link today | Your Teams |
| Exempt client secrets | Nobody: it's the Team's own decision | A master list filter |
| Rotating in 30 days | Nobody: Lookout rotates them | A master list filter, the Team digest |
| Superseded, still working | Nobody: Lookout deletes them | A master list filter |

Two counts need someone now. Two are coverage, which the tab's rows already show. Three need nobody.

One fact that shapes the options: the App registrations tab has no filters of its own. Every count that is a link opens the master list, filtered to the Team, and "Open in the master list" is already beside the tab's count.

## 3. The options

**Option A: remove it.** Nothing replaces the strip. The Team page says nothing of its counts on any tab. They stay in Your Teams, the Team digest and the master list's filters. It's the least to build and the least to look at. What's lost: an Organization admin who isn't on the Team doesn't have it in Your Teams, so nothing on the Team's own page tells them it has an Expired client secret.

**Option B: into the App registrations tab.** One line above that tab's list, holding only the counts that are above zero and that someone can act on: Expired, unmanaged; Expiring in 30 days, unmanaged; Partially managed; Unmanaged client secrets. Each is what the strip shows today and opens the same list. With all four at zero there is no line. It's beside the list it describes, but the page opens on Members, so someone who never opens the tab never sees it.

**Option C: a line in the header, only when something needs someone (recommended).** When the Team has Expired client secrets, or unmanaged ones expiring in 30 days, the header says so on one line under its description: each count's severity `Pill`, then its label, as the strip has them now (`ExpiredCount`, `ExpiringCount`, `expiredLabel`, `expiringLabel`). A count at zero isn't shown; with both at zero there is no line and the header is as it is today. The other five counts leave the page. It's in the header, so the tabs are still the first thing under it, on every tab.

Why C: it keeps the one thing the strip was good for, telling whoever opens the Team that something needs them, and it costs one line, only on a Team that has such a thing. B hides that on the tab people open second. A drops it.

## 4. Option C in each state

- **Each tab:** the same header on all five. Nothing is ever between the header and the tabs but a failed reload's `ErrorAlert`, as now.
- **Both above zero:** two items on one line at 1280px, 18px apart.
- **One above zero:** that item alone.
- **All zero:** no line. No green "all clear": zero is the normal state.
- **Loading:** no line and no `Skeleton`. Most Teams have nothing to show, so a placeholder would flash on every visit. When the count arrives with something, the line appears and the tabs move down by one line, about 30px. Coming from the Overview or the Teams list the count is usually already loaded.
- **The count fails:** no line. The App registrations tab's own list reports its error.
- **Someone not on the Team:** they see the line, as they see the strip today. The counts are of app registrations, which every Organization member can list.
- **390px:** the items stack, one a line, under the description and above the action group. Two lines at most, against the strip's seven.
- **Colour:** unchanged. Yellow above 0; red at 10% or more of the total once there are 3 or more (`severity.ts`). Each `Pill` is still a Pill link to the master list, filtered to the Team, with the same spoken text.

## 5. What changes

**direction.md**

- Detail page layout, the Team paragraph: "At a glance is a strip between its header and its tabs…" to the end of the paragraph is replaced by: "Nothing is between its header and its tabs. When the Team has Expired client secrets, or unmanaged ones expiring in 30 days, its header says so on a line under the description: each count's severity `Pill`, a Pill link, then its label. A count at zero isn't shown, and there's no line while the count loads or if it fails."
- Stat cards: the sentence that puts Rotating in 30 days and Superseded, still working "after a rule in the Team page's strip" goes.
- Page header gains one bullet: "A line under the description may say what needs someone now, as severity `Pill`s with their labels, only while there is something (the Team page)."
- Tabs' "the Team page has four" is already wrong and becomes "five".

**GLOSSARY.md**, Share: "on the Team page's At a glance" becomes "in the Team page's header".

**Code.** `AtAGlance` goes from `TeamPage.tsx`, for a small `NeedsSomeone` in the `PageHeader`. `PartiallyManagedCount`, `ExemptCount`, `RotatingCount`, `SupersededCount` and `PlainCountLink` go from `TeamCounts.tsx`; `UnmanagedCount` stays for Your Teams. The tests that read the strip follow: `Teams.test.tsx` and the others that name "at a glance", and four e2e specs (`teams`, `exemptions`, `master-list`, `settings-save`). One slice.

**`team-page-without-rail.md`** gets an "As built" note pointing here.

## 6. Decisions for the owner

1. **Where the counts go.** C: a line in the header, only when something is expired or expiring. Or B: a line on the App registrations tab. Or A: nowhere. Recommended: C.
2. **Which counts stay on the Team page.** Only Expired, unmanaged and Expiring in 30 days, unmanaged. Or also Partially managed and Unmanaged client secrets, as B's line on the App registrations tab, which can be added to C. Recommended: only the two.
3. **Exempt client secrets, Rotating in 30 days and Superseded, still working.** They leave the Team page; the master list's filters still find them. Or they stay, in B's line. Recommended: they leave.
4. **The line's form (C).** The `Pill` and its label on a line under the description. Or the two `Pill`s beside the title, with short text ("1 expired"), which adds no line but says less and wraps on a phone. Recommended: the line.
5. **While loading or failed (C).** Show nothing. Or reserve the line with a `Skeleton` on every Team, so the tabs never move. Recommended: nothing.

### Decided, 23 Dec 2026

The owner took every recommendation:

1. **Where the counts go:** C, a line in the header, only when something is expired or expiring.
2. **Which counts stay on the Team page:** only Expired, unmanaged and Expiring in 30 days, unmanaged.
3. **Exempt client secrets, Rotating in 30 days and Superseded, still working:** they leave the Team page; the master list's filters still find them.
4. **The line's form:** each count's `Pill` and its label, on a line under the description.
5. **While loading or failed:** nothing, no `Skeleton`. The small shift when the count arrives is accepted.

## 7. As built

As §4 and §5 say, with these points:

- **The line is `PageHeader`'s `attention`**, a slot under the description, with an example on `/dev/components`. `NeedsSomeone` fills it.
- **It has the header's whole width, not only the title's.** At 1280px a Team owner's action group is 530px wide and leaves the title 414px, where the two counts, 491px, would take two lines. The group is one row there and ends above the line, so the line runs under it.
- **"Works until" keeps its sentence** in `direction.md`'s Stat cards, and now names the superseded client secret it's about, as the sentence before it, which did, is gone.
