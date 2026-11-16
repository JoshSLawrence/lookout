# Claiming an app registration requires Entra ownership or admin approval

A Team owner can claim an app registration directly only if their own Entra identity (tenant ID and object ID) is in that app registration's owner list in Entra. Otherwise the Team submits a claim request for an Organization admin to approve. With open claiming, any user could claim someone else's app registration, bind it to a vault they control, and receive a working credential for it. Ownership is checked only at claim time, so losing Entra ownership later doesn't undo a claim.
