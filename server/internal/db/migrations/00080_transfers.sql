-- +goose Up

-- Transfers (#408, docs/design/proposals/transfer-app-registration.md): a
-- claimed app registration moves from the Team that claims it to another
-- Team, with its Rotation bindings, exemptions and Notes. The claim's row
-- stays and changes Team: method 'transfer' says how the Team that claims
-- it now got it.
ALTER TABLE claims DROP CONSTRAINT claims_method_check;
ALTER TABLE claims ADD CONSTRAINT claims_method_check
    CHECK (method IN ('entra_owner', 'organization_admin', 'claim_request', 'transfer'));

-- An exemption is its claim's Team's (00063), so a transfer moves it with
-- the claim: updating claims.team_id now carries the exemptions along,
-- where before the foreign key refused it.
ALTER TABLE exemptions DROP CONSTRAINT exemptions_app_registration_id_team_id_fkey;
ALTER TABLE exemptions ADD CONSTRAINT exemptions_app_registration_id_team_id_fkey
    FOREIGN KEY (app_registration_id, team_id) REFERENCES claims (app_registration_id, team_id)
    ON UPDATE CASCADE ON DELETE CASCADE;

-- An entry relates to one Team (team_id, 00024), but a transfer belongs to
-- two: the Team that receives the app registration is team_id, and the
-- Team that gave it is other_team_id. A Team's Activity keeps the entries
-- related to it either way (package audit), so one entry shows in both,
-- and once in the whole audit log. Like team_id, it keeps no foreign key:
-- entries outlive their Teams. The index is team_id's for the other
-- column, so a Team's Activity still reads its page from indexes alone.
ALTER TABLE audit_entries
    ADD COLUMN other_team_id uuid,
    ADD CONSTRAINT audit_entries_other_team_check
        CHECK (other_team_id IS NULL OR (team_id IS NOT NULL AND other_team_id <> team_id));
CREATE INDEX audit_entries_other_team_idx ON audit_entries (organization_id, other_team_id, id DESC)
    WHERE other_team_id IS NOT NULL;

-- +goose Down
-- Earlier versions know no transfer: a claim made by one reads as an
-- Organization admin's, as only someone who could manage both Teams made
-- it, and the audit log keeps who did and from which Team (details.team).
-- Each transfer's entry stays in the receiving Team's Activity only.
DROP INDEX audit_entries_other_team_idx;
ALTER TABLE audit_entries
    DROP CONSTRAINT audit_entries_other_team_check,
    DROP COLUMN other_team_id;
ALTER TABLE exemptions DROP CONSTRAINT exemptions_app_registration_id_team_id_fkey;
ALTER TABLE exemptions ADD CONSTRAINT exemptions_app_registration_id_team_id_fkey
    FOREIGN KEY (app_registration_id, team_id) REFERENCES claims (app_registration_id, team_id) ON DELETE CASCADE;
UPDATE claims SET method = 'organization_admin' WHERE method = 'transfer';
ALTER TABLE claims DROP CONSTRAINT claims_method_check;
ALTER TABLE claims ADD CONSTRAINT claims_method_check
    CHECK (method IN ('entra_owner', 'organization_admin', 'claim_request'));
