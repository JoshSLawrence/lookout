# Write mode follows the consent granted in Entra, never a Lookout setting

Each Entra connection runs either **Tenant-wide** (`Application.ReadWrite.All`) or **Owned-only** (`Application.Read.All` + `Application.ReadWrite.OwnedBy`, where Lookout can only write to app registrations it has been made an owner of). Lookout reads the permissions it was actually granted and shows the result. There is no switch in Lookout, because a switch could disagree with the real grant. Both modes are documented: Owned-only limits the damage from a compromise or a bug, and Tenant-wide removes the per-app-registration ownership step.

Two more results describe a grant that falls short of either mode:

- **Read-only** (`Application.Read.All` alone): Lookout mirrors the Entra tenant but can't rotate any client secret.
- **Insufficient** (neither `Application.Read.All` nor `Application.ReadWrite.All`): Lookout can't read every app registration, so it can't sync the Entra tenant, and says which permissions to grant.
