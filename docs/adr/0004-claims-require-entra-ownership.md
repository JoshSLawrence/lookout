# Claiming an app registration requires Entra ownership or admin approval

A Team owner can claim an app registration directly only if their own Entra identity (tenant ID and object ID) is in that app registration's owner list in Entra. Otherwise the Team submits a claim request for an Organization admin to approve. With open claiming, any user could claim someone else's app registration, bind it to a vault they control, and receive a working credential for it. Ownership is checked only at claim time, so losing Entra ownership later doesn't undo a claim.

## Amendment: bulk claims check the mirrored owners (#399)

A single claim still reads the app registration's Entra owners live, as above. A bulk claim, many app registrations for one Team in one action, checks each against the owners Lookout has mirrored, and makes no call to Microsoft Graph. It does so only while the mirror is fresh: the Entra tenant's last sync succeeded and read its owners within the last 17 minutes, the rule a single claim already uses when it can't read Entra live. Otherwise the app registration isn't claimed, and the person is told to try again after the next sync.

So for a bulk claim, ownership is as of the last sync, up to 17 minutes ago, and not as of the claim. Someone removed as an owner in Entra within that time can still claim in bulk, and someone just added can't yet. We accept that: a claim was never undone by losing ownership later, the window is short, the audit entry records that the mirror was used and when it was read, and reading Entra for each of thousands of rows would make a bulk claim wait on Graph's limits for something a sync already knows. An Organization admin's claims, single or bulk, check nobody's ownership, as before.

## Amendment: a transfer isn't a claim (#408)

A claimed app registration can move from the Team that claims it to another Team, with its Rotation bindings, exemptions and Notes (`docs/design/proposals/transfer-app-registration.md`). The receiving Team needs none of its Entra owners, and no Organization admin approves it. This decision stops someone taking an app registration nobody gave them; in a transfer, the Team that holds it gives it away, and that Team's claim already passed this check. Ownership is only ever checked at claim time, and a Team owner could already get the same result by adding the other Team's people to their own Team. Who transfers is still limited: a Team owner of the claiming Team, or an Organization admin, and the receiving Team takes it at once only when the person can manage it too.

