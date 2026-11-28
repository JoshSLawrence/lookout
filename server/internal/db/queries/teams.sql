-- Teams and their members. Every query takes the Organization's ID, so a
-- handler can only reach Teams in the Organization that the authorization
-- layer resolved for the request. Changes run under LockOrganization.

-- name: CreateTeam :one
INSERT INTO teams (organization_id, name, created_by)
VALUES ($1, $2, $3)
RETURNING *;

-- name: ListTeams :many
-- The Organization's Teams, each with its member count and the given
-- Account's role in it, if any. name_contains keeps those whose name
-- contains it, ignoring case (strpos, not LIKE, so % and _ match
-- themselves); only_mine keeps those the Account is on. total counts every
-- Team that matches, before the limit.
--
-- With fuzzy, a name also matches when it's LIKE name_letters: the
-- search's letters in order, each escaped and with % between them, built
-- in Go. The best matches come first, by tier: the name is the search,
-- starts with it, has a word that starts with it (after a space, -, _, .
-- or /), contains it elsewhere, or only has its letters in order. Without
-- fuzzy every Team is tier 0, listed by name as before.
SELECT teams.id, teams.name, teams.created_at,
    (SELECT count(*) FROM team_members tm WHERE tm.team_id = teams.id)::bigint AS member_count,
    mine.role AS my_role,
    count(*) OVER ()::bigint AS total
FROM teams
LEFT JOIN team_members mine ON mine.team_id = teams.id AND mine.account_id = sqlc.arg(account_id)::uuid
WHERE teams.organization_id = sqlc.arg(organization_id)::uuid
    AND (strpos(lower(teams.name), lower(sqlc.arg(name_contains)::text)) > 0
        OR (sqlc.arg(fuzzy)::boolean
            AND lower(teams.name) LIKE lower(sqlc.arg(name_letters)::text) ESCAPE '\'))
    AND (NOT sqlc.arg(only_mine)::boolean OR mine.account_id IS NOT NULL)
ORDER BY
    CASE
        WHEN NOT sqlc.arg(fuzzy)::boolean THEN 0
        WHEN lower(teams.name) = lower(sqlc.arg(name_contains)::text) THEN 0
        WHEN strpos(lower(teams.name), lower(sqlc.arg(name_contains)::text)) = 1 THEN 1
        WHEN strpos(' ' || translate(lower(teams.name), '-_./', '    '),
                    ' ' || translate(lower(sqlc.arg(name_contains)::text), '-_./', '    ')) > 0 THEN 2
        WHEN strpos(lower(teams.name), lower(sqlc.arg(name_contains)::text)) > 0 THEN 3
        ELSE 4
    END,
    lower(teams.name), teams.id
LIMIT sqlc.arg(row_limit)::integer;

-- name: GetTeam :one
SELECT teams.id, teams.name, teams.created_at,
    (SELECT count(*) FROM team_members tm WHERE tm.team_id = teams.id)::bigint AS member_count,
    mine.role AS my_role
FROM teams
LEFT JOIN team_members mine ON mine.team_id = teams.id AND mine.account_id = sqlc.arg(account_id)::uuid
WHERE teams.organization_id = $1 AND teams.id = sqlc.arg(team_id)::uuid;

-- name: ListTeamOwners :many
-- The Team owners of the given Teams, by name.
SELECT team_members.team_id, accounts.id, accounts.display_name
FROM team_members
JOIN accounts ON accounts.id = team_members.account_id
WHERE team_members.organization_id = $1
  AND team_members.team_id = ANY (sqlc.arg(team_ids)::uuid[])
  AND team_members.role = 'owner'
ORDER BY accounts.display_name, accounts.id;

-- name: ListTeamMembers :many
SELECT accounts.id, accounts.display_name, accounts.email, accounts.username, accounts.last_sign_in_at,
    team_members.role, team_members.added_at
FROM team_members
JOIN accounts ON accounts.id = team_members.account_id
WHERE team_members.organization_id = $1 AND team_members.team_id = $2
ORDER BY accounts.display_name, accounts.id;

-- name: GetTeamMember :one
SELECT accounts.id, accounts.display_name, accounts.email, accounts.username, accounts.last_sign_in_at,
    team_members.role, team_members.added_at
FROM team_members
JOIN accounts ON accounts.id = team_members.account_id
WHERE team_members.organization_id = $1 AND team_members.team_id = $2 AND team_members.account_id = $3;

-- name: AddTeamMember :execrows
-- Adds an Organization member to a Team, unless they're already on it.
INSERT INTO team_members (team_id, organization_id, account_id, role)
VALUES ($1, $2, $3, $4)
ON CONFLICT (team_id, account_id) DO NOTHING;

-- name: SetTeamMemberRole :execrows
UPDATE team_members SET role = $4
WHERE organization_id = $1 AND team_id = $2 AND account_id = $3;

-- name: RemoveTeamMember :execrows
DELETE FROM team_members
WHERE organization_id = $1 AND team_id = $2 AND account_id = $3;

-- name: CountOtherTeamOwners :one
-- The Team owners of a Team other than the given Account.
SELECT count(*) FROM team_members
WHERE organization_id = $1 AND team_id = $2 AND role = 'owner' AND account_id <> $3;

-- name: DeleteTeam :execrows
-- Deletes a Team; its memberships go with it.
DELETE FROM teams WHERE organization_id = $1 AND id = $2;

-- name: ListAccountTeams :many
-- The Teams an Account is on, with its role and each Team's owner count.
SELECT teams.id, teams.name, team_members.role,
    (SELECT count(*) FROM team_members o WHERE o.team_id = teams.id AND o.role = 'owner')::bigint AS owner_count
FROM team_members
JOIN teams ON teams.id = team_members.team_id
WHERE team_members.organization_id = $1 AND team_members.account_id = $2
ORDER BY lower(teams.name), teams.id;

-- name: ListAccountTeamsEverywhere :many
-- The Teams an Account is on in every Organization it's a member of, with
-- its role, by Organization slug and then Team name.
SELECT organizations.slug AS organization_slug, teams.id, teams.name, team_members.role
FROM team_members
JOIN teams ON teams.id = team_members.team_id
JOIN organizations ON organizations.id = team_members.organization_id
JOIN organization_members ON organization_members.organization_id = team_members.organization_id
    AND organization_members.account_id = team_members.account_id
WHERE team_members.account_id = $1
ORDER BY organizations.slug, lower(teams.name), teams.id;

-- name: RemoveAccountFromTeams :execrows
-- Ends every Team membership an Account has in an Organization.
DELETE FROM team_members
WHERE organization_id = $1 AND account_id = $2;
