-- Team members' Opt-outs: which groups of a Team's email each member has
-- turned off (team_email_opt_outs). No row means they receive it. Every
-- query takes the Organization's ID. Changes run under LockOrganization.

-- name: ListTeamEmailOptOuts :many
-- The Team members who don't receive one group of the Team's email: those
-- with an Opt-out of it, except Team owners for Needs attention, which a
-- Team owner always gets. The Deliverer drops them from the Team's paths,
-- matching each by Account, email or UPN.
SELECT accounts.id, accounts.email, accounts.upn
FROM team_email_opt_outs o
JOIN team_members m ON m.team_id = o.team_id AND m.account_id = o.account_id
JOIN accounts ON accounts.id = o.account_id
WHERE o.organization_id = @organization_id AND o.team_id = @team_id AND o.email_group = @email_group
  AND NOT (o.email_group = 'attention' AND m.role = 'owner')
ORDER BY accounts.id;

-- name: ListMyTeamEmail :many
-- The Teams an Account is on, each with its role, the Team digest's
-- schedule (as GetTeamDigestSettings, defaults included), and which groups
-- it has Opt-outs of, as stored: a Team owner's Needs attention row, kept
-- from when they were a Team member, is listed but doesn't apply.
SELECT t.id AS team_id, t.name AS team_name, m.role,
    coalesce(s.cadence, 'weekly')::text AS cadence,
    coalesce(s.send_minute, 480)::integer AS send_minute,
    coalesce(s.weekday, 1)::integer AS weekday,
    EXISTS (SELECT 1 FROM team_email_opt_outs o
        WHERE o.team_id = m.team_id AND o.account_id = m.account_id AND o.email_group = 'digest')::boolean AS digest_off,
    EXISTS (SELECT 1 FROM team_email_opt_outs o
        WHERE o.team_id = m.team_id AND o.account_id = m.account_id AND o.email_group = 'routine')::boolean AS routine_off,
    EXISTS (SELECT 1 FROM team_email_opt_outs o
        WHERE o.team_id = m.team_id AND o.account_id = m.account_id AND o.email_group = 'attention')::boolean AS attention_off
FROM team_members m
JOIN teams t ON t.id = m.team_id
LEFT JOIN team_digest_settings s ON s.team_id = t.id
WHERE m.organization_id = @organization_id AND m.account_id = @account_id
ORDER BY lower(t.name), t.id;

-- name: ListTeamEmailChoices :many
-- A Team's members, by name, each with its role, whether Lookout has an
-- address to email them at (as ListTeamMemberRecipients resolves it), and
-- which groups they have Opt-outs of, as stored.
SELECT accounts.id, accounts.display_name, m.role,
    (coalesce(accounts.email, accounts.upn) IS NOT NULL)::boolean AS has_address,
    EXISTS (SELECT 1 FROM team_email_opt_outs o
        WHERE o.team_id = m.team_id AND o.account_id = m.account_id AND o.email_group = 'digest')::boolean AS digest_off,
    EXISTS (SELECT 1 FROM team_email_opt_outs o
        WHERE o.team_id = m.team_id AND o.account_id = m.account_id AND o.email_group = 'routine')::boolean AS routine_off,
    EXISTS (SELECT 1 FROM team_email_opt_outs o
        WHERE o.team_id = m.team_id AND o.account_id = m.account_id AND o.email_group = 'attention')::boolean AS attention_off
FROM team_members m
JOIN accounts ON accounts.id = m.account_id
WHERE m.organization_id = @organization_id AND m.team_id = @team_id
ORDER BY accounts.display_name, accounts.id;

-- name: AddTeamEmailOptOut :exec
-- A Team member opting out of one group of the Team's email. A second
-- Opt-out of the same group changes nothing.
INSERT INTO team_email_opt_outs (team_id, account_id, organization_id, email_group)
VALUES (@team_id, @account_id, @organization_id, @email_group)
ON CONFLICT DO NOTHING;

-- name: DeleteTeamEmailOptOut :exec
-- A Team member receiving one group of the Team's email again.
DELETE FROM team_email_opt_outs
WHERE organization_id = @organization_id AND team_id = @team_id AND account_id = @account_id AND email_group = @email_group;
