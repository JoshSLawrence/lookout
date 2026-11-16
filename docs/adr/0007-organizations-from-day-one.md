# Organizations are the tenancy boundary from day one

Every team, Entra tenant, setting and audit entry belongs to an Organization, and Accounts are global and can belong to several, even though most self-hosted deployments will have only one Organization. Adding a tenancy boundary to an existing schema later is expensive and easy to get wrong. Having it from the start also lets a single deployment keep a test Organization against isolated Entra tenants.
