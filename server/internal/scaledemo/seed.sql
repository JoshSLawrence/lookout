-- Fills the scale demo's Contoso Organization with large, fake data, after
-- prepare.sql and the bootstrap, which makes the Organizations, Entra
-- tenants, Key Vault connections and Mail connection through the API. Runs
-- as the owner role. See scaledemo.go, and "See the UI at scale" in
-- CONTRIBUTING.md.
--
-- Everything is fake: placeholder names, example domains, random IDs.
SET client_min_messages = warning;
BEGIN;
DO $$ BEGIN PERFORM setseed(0.4242); END $$;

-- --- Helpers ----------------------------------------------------------------
CREATE TEMP TABLE ctx AS
SELECT
  (SELECT id FROM organizations WHERE slug = 'contoso') AS org,
  (SELECT id FROM accounts WHERE entra_object_id = '54ae1db5-e59a-4ec6-99ae-cf4eff2d9df0') AS avery,
  'ec843c53-e1e9-48c9-92cf-65c23f43a754'::uuid AS t_contoso,
  '2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f'::uuid AS t_fabrikam,
  '7c3e5a9d-2b4f-4d6e-a1c8-3f5b7d9e1a2c'::uuid AS t_tailspin,
  '4e8b2d6f-9a1c-4f3e-b7d5-0c2a6e8f1b3d'::uuid AS t_b2c,
  'a3c1e5f7-2b4d-4f6a-8c0e-1d3f5a7b9c01'::uuid AS t_northwind,
  'b4d2f6a8-3c5e-4a7b-9d1f-2e4a6b8c0d12'::uuid AS t_b2c2;

CREATE FUNCTION pg_temp.pick(arr text[]) RETURNS text LANGUAGE sql VOLATILE AS
$$ SELECT arr[1 + floor(random() * cardinality(arr))::int] $$;

-- --- Entra tenants ------------------------------------------------------------
-- Two more beside the four fake ones: a workforce one and a second B2C one.
-- Their ciphertext is a copy of Contoso's, so anything that decrypts it live
-- would fail; with the worker off, nothing does on page load.
INSERT INTO entra_tenants (tenant_id, organization_id, display_name, users_may_sign_in, client_id,
  client_secret_key_version, client_secret_ciphertext, created_by, sync_mode, sync_mode_changed_at)
SELECT c.t_northwind, c.org, 'Northwind Traders', false, gen_random_uuid(), t.client_secret_key_version,
  t.client_secret_ciphertext, c.avery, 'delta', NULL
FROM ctx c JOIN entra_tenants t ON t.tenant_id = c.t_contoso
UNION ALL
SELECT c.t_b2c2, c.org, 'Fabrikam Loyalty Rewards Customer Identity (B2C, North America and EMEA)', false, gen_random_uuid(),
  t.client_secret_key_version, t.client_secret_ciphertext, c.avery, 'list', now() - interval '40 days'
FROM ctx c JOIN entra_tenants t ON t.tenant_id = c.t_contoso;

-- Healthy, recently synced tenants, in the write modes the fake Graph gives.
UPDATE entra_tenants e SET
  write_mode = v.mode,
  granted_permissions = v.perms,
  service_principal_id = coalesce(e.service_principal_id, gen_random_uuid()),
  write_mode_checked_at = now() - interval '20 minutes',
  password_lifetime_status = v.policy,
  password_max_lifetime = CASE WHEN v.policy = 'set' THEN 'P365D' END,
  password_lifetime_days = CASE WHEN v.policy = 'set' THEN 365 END,
  sign_in_approval = v.approval,
  sign_in_approval_checked_at = now() - interval '20 minutes',
  -- The fake sign-in app registration's client ID (config.FakeSignInClientID).
  sign_in_approval_client_id = '6f1d3a0e-7c2b-4e8a-9d55-0c4b7e2f9a13',
  sync_mode = v.sync_mode,
  sync_mode_changed_at = CASE WHEN v.sync_mode = 'list' THEN now() - interval '60 days' END,
  last_sync_started_at = now() - interval '2 minutes',
  last_sync_finished_at = now() - interval '1 minute',
  last_sync_succeeded_at = now() - interval '1 minute',
  last_full_sync_at = now() - interval '3 hours',
  owners_refreshed_at = now() - interval '3 hours',
  key_vault_checked_at = now() - interval '30 minutes',
  created_at = now() - v.age, updated_at = now() - v.age
FROM ctx c, (VALUES
  ('Contoso', 'tenant_wide', ARRAY['Application.ReadWrite.All'], 'set', 'approved', 'delta', interval '400 days'),
  ('Fabrikam', 'owned_only', ARRAY['Application.Read.All','Application.ReadWrite.OwnedBy'], 'unreadable', 'approved', 'delta', interval '300 days'),
  ('Tailspin Toys', 'read_only', ARRAY['Application.Read.All'], 'not_set', 'not_approved', 'delta', interval '200 days'),
  ('Contoso Customers (B2C)', 'tenant_wide', ARRAY['Application.ReadWrite.All'], 'unsupported', 'not_approved', 'list', interval '150 days'),
  ('Northwind Traders', 'tenant_wide', ARRAY['Application.ReadWrite.All'], 'set', 'not_approved', 'delta', interval '90 days'),
  ('Fabrikam Loyalty Rewards Customer Identity (B2C, North America and EMEA)', 'tenant_wide', ARRAY['Application.ReadWrite.All'], 'unsupported', 'not_approved', 'list', interval '60 days')
) AS v(name, mode, perms, policy, approval, sync_mode, age)
WHERE e.organization_id = c.org AND e.display_name = v.name;

-- --- Accounts -------------------------------------------------------------------
-- The fake sign-in page's other identities, as Organization members, so they
-- can sign in: Blake (Contoso, a Team owner) and Dana (Fabrikam, a member of
-- a few Teams). The page always rejects Casey, a personal account.
INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, username, upn, created_at, last_sign_in_at)
VALUES
  ('ec843c53-e1e9-48c9-92cf-65c23f43a754', '33d3e7a2-3aad-40d7-9375-f3ef56845c59', 'Blake Member', 'blake@contoso.example', 'blake@contoso.example', 'blake@contoso.example', now() - interval '300 days', now() - interval '2 days'),
  ('2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f', '6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40', 'Dana Invitee', 'Dana@Fabrikam.example', 'dana@fabrikam.example', 'dana@fabrikam.example', now() - interval '200 days', now() - interval '5 days');

CREATE TEMP TABLE first_names AS SELECT unnest(ARRAY[
  'Aaliyah','Aarav','Abigail','Adebayo','Aditi','Ahmed','Aiko','Akira','Alejandro','Alexei','Amara','Amelia','Ana','Anders','Andrea',
  'Anika','Arjun','Astrid','Ava','Bao','Beatriz','Benjamin','Bianca','Bjorn','Camila','Carlos','Chen','Chiara','Chloe','Chukwuemeka',
  'Daniel','Daria','David','Deepika','Diego','Dmitri','Elena','Elif','Elijah','Emeka','Emily','Emma','Esther','Ethan','Fatima',
  'Felipe','Freya','Gabriel','Giulia','Grace','Hana','Hannah','Haruto','Hiroshi','Ibrahim','Ines','Isabella','Isla','Ivan','Jack',
  'Jamal','Javier','Ji-woo','Joao','Jonas','Jose','Julia','Kai','Kalani','Kamala','Karim','Katarzyna','Kenji','Khalid','Kofi',
  'Lars','Layla','Leila','Leon','Liam','Lina','Lucas','Lucia','Magnus','Maria','Mateo','Maya','Mei','Mia','Mohammed','Nadia',
  'Naomi','Nikhil','Nina','Noah','Nomvula','Olga','Oliver','Olivia','Omar','Priya','Rafael','Ravi','Rin','Rosa','Sakura','Samir',
  'Santiago','Sara','Sean','Sofia','Soren','Sun','Tariq','Thabo','Thandiwe','Tomas','Valentina','Vikram','Wei','Xavier','Yara',
  'Yasmin','Yuki','Yusuf','Zainab','Zara','Zhang','Zoe']) AS n;
CREATE TEMP TABLE last_names AS SELECT unnest(ARRAY[
  'Abara','Adeyemi','Alvarez','Andersson','Bakker','Banerjee','Becker','Bianchi','Brown','Castillo','Chen','Costa','Cruz','da Silva',
  'Davies','de Vries','Dubois','Dvorak','Eriksson','Fernandez','Fischer','Garcia','Gonzalez','Gupta','Hansen','Hernandez','Hoang',
  'Hosseini','Ivanova','Jansen','Johansson','Jones','Kaur','Kim','Kowalski','Kumar','Larsen','Lee','Lopez','Martin','Martinez',
  'Mbeki','Meyer','Moreau','Muller','Murphy','Nakamura','Nguyen','Nielsen','Novak','Obi','Okafor','Olsen','Ortiz','Park','Patel',
  'Perez','Petrov','Popescu','Rahman','Ramirez','Rossi','Sato','Schmidt','Schneider','Shah','Silva','Singh','Smith','Suzuki',
  'Takahashi','Tanaka','Taylor','Thompson','Tran','Van der Merwe','Wagner','Wang','Williams','Wilson','Wong','Yamamoto','Yilmaz',
  'Zhang','Zhou']) AS n;
CREATE TEMP TABLE name_arrays AS SELECT (SELECT array_agg(n) FROM first_names) AS f, (SELECT array_agg(n) FROM last_names) AS l;

-- 9,996 more: 9,000 in Contoso, 900 guests from Fabrikam, 96 from Northwind.
CREATE TEMP TABLE gen_accounts AS
SELECT i,
  CASE WHEN i <= 9000 THEN 'ec843c53-e1e9-48c9-92cf-65c23f43a754'::uuid
       WHEN i <= 9900 THEN '2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f'::uuid
       ELSE 'a3c1e5f7-2b4d-4f6a-8c0e-1d3f5a7b9c01'::uuid END AS tenant,
  CASE WHEN i <= 9000 THEN 'contoso.example' WHEN i <= 9900 THEN 'fabrikam.example' ELSE 'northwind.example' END AS domain,
  pg_temp.pick(na.f) AS first, pg_temp.pick(na.l) AS last, pg_temp.pick(na.f) AS first2,
  pg_temp.pick(na.l) AS last2, pg_temp.pick(na.l) AS last3,
  random() AS r
FROM generate_series(1, 9996) AS i, name_arrays na;

INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, username, upn, created_at, last_sign_in_at)
SELECT tenant, gen_random_uuid(),
  CASE
    WHEN r < 0.004 THEN first || ' ' || last || '-' || last2
      || ' (Contractor, Enterprise Identity and Access Management Platform Engineering, EMEA)'
    WHEN r < 0.02 THEN first || ' ' || first2 || ' ' || last || '-' || last2 || ' ' || last3
    WHEN r < 0.05 THEN last || ', ' || first || ' (' || upper(substr(domain, 1, 3)) || ')'
    WHEN r < 0.06 THEN first
    ELSE first || ' ' || last
  END,
  addr, addr, addr,
  now() - (random() * 1400) * interval '1 day',
  now() - (random() * random() * 200) * interval '1 day'
FROM (
  SELECT g.*,
    CASE
      WHEN r < 0.01 THEN lower(replace(first, ' ', '') || '.' || replace(replace(last, ' ', ''), '''', '')) || '.contractor.identity-platform-engineering.' || i || '@emea.subsidiaries.' || domain
      ELSE lower(replace(first, ' ', '') || '.' || replace(replace(last, ' ', ''), '''', '')) || i || '@' || domain
    END AS addr
  FROM gen_accounts g
) x;

-- Every Account is a Contoso member (Avery already is, as its admin).
INSERT INTO organization_members (organization_id, account_id, role, joined_at)
SELECT c.org, a.id, 'member', greatest(a.created_at, now() - interval '700 days') + interval '1 hour'
FROM accounts a, ctx c
WHERE a.id <> c.avery
ON CONFLICT DO NOTHING;

-- A dozen Organization admins.
UPDATE organization_members m SET role = 'admin'
FROM ctx c
WHERE m.organization_id = c.org AND m.account_id IN (
  SELECT a.id FROM accounts a WHERE a.email LIKE '%@contoso.example' AND a.email NOT LIKE 'blake%'
  ORDER BY a.entra_object_id LIMIT 11);

-- A few members for the small Organizations.
INSERT INTO organization_members (organization_id, account_id, role)
SELECT o.id, a.id, CASE WHEN row_number() OVER (PARTITION BY o.id ORDER BY a.id) = 1 THEN 'admin' ELSE 'member' END
FROM organizations o
CROSS JOIN LATERAL (SELECT id FROM accounts WHERE email LIKE '%fabrikam.example' ORDER BY id LIMIT CASE WHEN o.slug = 'fabrikam-partners' THEN 40 ELSE 8 END) a
WHERE o.slug IN ('fabrikam-partners', 'northwind-labs')
ON CONFLICT DO NOTHING;
-- Dana is a member of Fabrikam Partners too, so she has an Organization switcher.
INSERT INTO organization_members (organization_id, account_id, role)
SELECT o.id, a.id, 'member' FROM organizations o, accounts a
WHERE o.slug = 'fabrikam-partners' AND a.entra_object_id = '6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40'
ON CONFLICT DO NOTHING;

-- --- App registrations -------------------------------------------------------
CREATE TEMP TABLE words AS SELECT
  ARRAY['Payroll','HR','Billing','Inventory','Orders','Search','Analytics','Data Lake','Identity','Mobile','Web Storefront','Partner Portal',
        'Payments','Ledger','Shipping','Notifications','Fraud Detection','Customer 360','Pricing','Loyalty','Claims Processing','Underwriting',
        'Supply Chain','Warehouse','Procurement','Expense','Travel','Recruiting','Learning','Facilities','Badge Access','Telemetry','Logging',
        'Backup','Reporting','Forecasting','Recommendations','Chatbot','Document Signing','Contract Management','Tax','Treasury','Audit',
        'Compliance','Risk','Marketing Automation','Email Campaigns','Survey','Feedback','Ticketing','Service Desk','Asset Management',
        'Patch Management','Build','Release','Feature Flags','Secrets Broker','API Gateway','Event Hub Bridge','Queue Connector',
        'ERP Integration','CRM Sync','Sales Pipeline Sync','ITSM Connector','HRIS Connector','BI Embedded','Intranet Migration',
        'Chat Integration','Graph Reader','Directory Sync','License Reporter','Cost Explorer','Invoice OCR','Translation','Geo Lookup','Maps',
        'Video Encoding','Image Resizer','Print Service','Kiosk','Point of Sale','Field Service','Fleet Tracking','IoT Ingest','Digital Twin'] AS domain,
  ARRAY['API','Service','Worker','Portal','Connector','Function App','Daemon','SPA','Batch Job','Integration','Web App','Backend','Sync',
        'Exporter','Importer','Scheduler','Gateway','Client','Agent','Processor'] AS kind,
  ARRAY['','','',' (prod)',' (dev)',' (test)',' (staging)',' (UAT)',' - Production',' - Non-prod',' PROD',' DEV',' v2',' (legacy)',' EU',' US',' APAC'] AS env,
  ARRAY['Contoso','Fabrikam','Northwind','Tailspin','Woodgrove','Adventure Works','Litware','Proseware','','','',''] AS brand;

CREATE TEMP TABLE gen_apps AS
SELECT i,
  CASE WHEN i <= 2200 THEN c.t_contoso WHEN i <= 3100 THEN c.t_fabrikam WHEN i <= 3700 THEN c.t_tailspin
       WHEN i <= 4400 THEN c.t_northwind WHEN i <= 4750 THEN c.t_b2c ELSE c.t_b2c2 END AS tenant,
  random() AS r, random() AS r2
FROM generate_series(1, 4994) AS i, ctx c;

CREATE TEMP TABLE apps AS
SELECT g.i, g.tenant, gen_random_uuid() AS id, gen_random_uuid() AS object_id, gen_random_uuid() AS app_id,
  CASE
    WHEN g.r < 0.01 THEN pg_temp.pick(w.brand) || ' Enterprise Resource Planning Integration Service for the ' || pg_temp.pick(w.domain)
      || ' Consolidation Programme (EU Data Boundary, Multi-region Active-Active Failover) - Production ' || g.i
    WHEN g.r < 0.04 THEN trim(pg_temp.pick(w.brand) || ' ' || pg_temp.pick(w.domain) || ' ' || pg_temp.pick(w.domain) || ' '
      || pg_temp.pick(w.kind) || ' for ' || pg_temp.pick(w.domain) || ' and ' || pg_temp.pick(w.domain) || pg_temp.pick(w.env))
    WHEN g.r < 0.06 THEN lower(replace(pg_temp.pick(w.domain), ' ', '-')) || '-' || lower(replace(pg_temp.pick(w.kind), ' ', '-')) || '-' || (g.i % 97)
    WHEN g.r < 0.07 THEN 'app-' || substr(md5(g.i::text), 1, 8)
    ELSE trim(pg_temp.pick(w.brand) || ' ' || pg_temp.pick(w.domain) || ' ' || pg_temp.pick(w.kind) || pg_temp.pick(w.env))
  END AS name,
  now() - (random() * 1800 + 30) * interval '1 day' AS created,
  g.r2
FROM gen_apps g, words w;

-- The Entra owners: a few of the tenant's members per app registration, so
-- claims by Entra owner happen. Blake owns some of Contoso's.
CREATE TEMP TABLE tenant_people AS
SELECT entra_tenant_id AS tenant, array_agg(entra_object_id ORDER BY random()) AS ids FROM accounts GROUP BY 1;

INSERT INTO app_registrations (id, organization_id, entra_tenant_id, object_id, app_id, display_name, created_in_entra_at,
  owner_object_ids, deleted_in_entra_at, first_synced_at, last_synced_at)
SELECT a.id, c.org, a.tenant, a.object_id, a.app_id, a.name, a.created,
  CASE
    WHEN a.tenant = c.t_contoso AND a.i % 23 = 0 THEN ARRAY['33d3e7a2-3aad-40d7-9375-f3ef56845c59'::uuid]
    WHEN p.ids IS NULL OR a.r2 < 0.3 THEN '{}'::uuid[]
    ELSE p.ids[1 + (a.i % 300):1 + (a.i % 300) + (a.i % 3)]
  END,
  CASE WHEN a.r2 > 0.992 THEN now() - (random() * 25) * interval '1 day' END,
  greatest(a.created, now() - interval '400 days'), now() - interval '1 minute'
FROM apps a CROSS JOIN ctx c LEFT JOIN tenant_people p ON p.tenant = a.tenant;

-- Each tenant's Entra connection's own app registration.
INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name, owner_object_ids, created_in_entra_at)
SELECT t.organization_id, t.tenant_id, gen_random_uuid(), t.client_id, 'Lookout Entra connection',
  ARRAY[t.service_principal_id], t.created_at - interval '1 day'
FROM entra_tenants t, ctx c WHERE t.organization_id = c.org;

-- --- Teams --------------------------------------------------------------------
CREATE TEMP TABLE team_words AS SELECT
  ARRAY['Payments','Identity','Platform','Data','Mobile','Web','Finance Systems','HR Tech','Security Operations','Cloud Infrastructure',
        'Developer Experience','Site Reliability','Analytics','Machine Learning','Search','Commerce','Logistics','Supply Chain','Marketing Tech',
        'Customer Support Tools','Billing','Fraud','Risk','Compliance','Integration','Middleware','Messaging','Observability','Networking',
        'Endpoint','Collaboration','Workplace','Retail Systems','Store Operations','Partner Engineering','B2C Identity','Loyalty','Pricing',
        'Warehouse Systems','Manufacturing','IoT','Field Service','Treasury','Tax Engineering','Legal Tech','Procurement','Travel','Facilities',
        'Research','Design Systems','Accessibility','Localization','Release Engineering','Build Infrastructure','Database Reliability',
        'Storage','Backup and Recovery','Edge','CDN','API Platform','Event Streaming','Notifications','Email Delivery','Documents'] AS area,
  ARRAY['','','',' Core',' Platform',' Engineering',' Squad',' Guild',' Ops',' North America',' EMEA',' APAC',' Team A',' Team B',' 2',' (Contractors)'] AS suffix;

CREATE TEMP TABLE teams_gen AS
SELECT i, gen_random_uuid() AS id,
  CASE
    WHEN i = 1 THEN 'Payments Platform'
    WHEN i = 2 THEN 'Identity and Access Management'
    WHEN i = 3 THEN 'Data Platform'
    WHEN i = 4 THEN 'Cloud Infrastructure'
    -- Long ones, up to the 100-character limit, cut at a word.
    WHEN i % 37 = 0 THEN regexp_replace(left('Enterprise ' || pg_temp.pick(w.area) || ' and ' || pg_temp.pick(w.area)
      || ' Modernisation Programme Working Group for EMEA, APAC and the Americas ', 95), '\s+\S*$', '')
    ELSE pg_temp.pick(w.area) || pg_temp.pick(w.suffix)
  END AS name,
  -- Size: power law from 1 to 500, with the first four big.
  CASE WHEN i = 1 THEN 500 WHEN i = 2 THEN 320 WHEN i = 3 THEN 210 WHEN i = 4 THEN 150
       ELSE greatest(1, least(500, floor(exp(random() * random() * 5.5))::int)) END AS size,
  -- How many app registrations it claims.
  CASE WHEN i = 1 THEN 420 WHEN i = 2 THEN 260 WHEN i = 3 THEN 180 WHEN i = 4 THEN 120
       WHEN i % 29 = 0 THEN 0
       ELSE 2 + floor(random() * random() * 30)::int END AS claim_quota
FROM generate_series(1, 300) AS i, team_words w;
-- Team names are unique, ignoring case.
UPDATE teams_gen t SET name = t.name || ' (' || d.rn || ')'
FROM (SELECT i, row_number() OVER (PARTITION BY lower(name) ORDER BY i) AS rn FROM teams_gen) d
WHERE d.i = t.i AND d.rn > 1;

-- Members, picked at random from Contoso's; Blake owns Payments Platform.
CREATE TEMP TABLE members_pool AS
SELECT row_number() OVER (ORDER BY random()) AS n, a.id
FROM organization_members m JOIN accounts a ON a.id = m.account_id, ctx c
WHERE m.organization_id = c.org AND a.entra_object_id NOT IN ('33d3e7a2-3aad-40d7-9375-f3ef56845c59', '6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40')
  AND a.id <> c.avery;

CREATE TEMP TABLE tm AS
SELECT t.id AS team_id, p.id AS account_id, row_number() OVER (PARTITION BY t.id ORDER BY random()) AS k
FROM teams_gen t
CROSS JOIN LATERAL (SELECT id FROM members_pool WHERE n BETWEEN (t.i * 31) % 9000 + 1 AND (t.i * 31) % 9000 + t.size) p;

INSERT INTO teams (id, organization_id, name, created_by, created_at)
SELECT t.id, c.org, t.name, (SELECT account_id FROM tm WHERE tm.team_id = t.id AND k = 1),
  now() - (random() * 600 + 20) * interval '1 day'
FROM teams_gen t, ctx c;

INSERT INTO team_members (team_id, organization_id, account_id, role, added_at)
SELECT tm.team_id, c.org, tm.account_id,
  CASE WHEN tm.k = 1 OR (tm.k <= 3 AND random() < 0.5) OR random() < 0.02 THEN 'owner' ELSE 'member' END,
  now() - random() * interval '500 days'
FROM tm, ctx c;

INSERT INTO team_members (team_id, organization_id, account_id, role)
SELECT t.id, c.org, a.id, v.role
FROM ctx c, (VALUES
  ('33d3e7a2-3aad-40d7-9375-f3ef56845c59', 1, 'owner'), ('33d3e7a2-3aad-40d7-9375-f3ef56845c59', 3, 'member'),
  ('33d3e7a2-3aad-40d7-9375-f3ef56845c59', 12, 'owner'), ('33d3e7a2-3aad-40d7-9375-f3ef56845c59', 37, 'member'),
  ('6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40', 1, 'member'), ('6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40', 2, 'member'),
  ('6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40', 50, 'member'),
  ('54ae1db5-e59a-4ec6-99ae-cf4eff2d9df0', 2, 'owner'), ('54ae1db5-e59a-4ec6-99ae-cf4eff2d9df0', 4, 'member'),
  ('54ae1db5-e59a-4ec6-99ae-cf4eff2d9df0', 15, 'member'), ('54ae1db5-e59a-4ec6-99ae-cf4eff2d9df0', 74, 'owner')
) AS v(oid, i, role)
JOIN teams_gen tg ON tg.i = v.i JOIN teams t ON t.id = tg.id
JOIN accounts a ON a.entra_object_id = v.oid::uuid
ON CONFLICT (team_id, account_id) DO UPDATE SET role = excluded.role;

-- --- Claims -----------------------------------------------------------------------
-- App registrations in a random order, dealt to the Teams by their quota;
-- about 30% are left unclaimed. Payments Platform takes Contoso's first.
CREATE TEMP TABLE app_order AS
SELECT a.id, row_number() OVER (ORDER BY (a.entra_tenant_id = c.t_contoso AND a.display_name ILIKE '%pay%') DESC, random()) AS n
FROM app_registrations a, ctx c
WHERE a.organization_id = c.org AND a.display_name <> 'Lookout Entra connection';
CREATE TEMP TABLE team_ranges AS
SELECT id AS team_id, i, sum(claim_quota) OVER (ORDER BY i) - claim_quota AS lo, sum(claim_quota) OVER (ORDER BY i) AS hi FROM teams_gen;

INSERT INTO claims (app_registration_id, organization_id, team_id, method, claimed_by, claimed_at)
SELECT o.id, c.org, r.team_id,
  (ARRAY['organization_admin','entra_owner','claim_request','organization_admin'])[1 + floor(random() * 4)::int],
  (SELECT account_id FROM team_members WHERE team_id = r.team_id ORDER BY role DESC, account_id LIMIT 1),
  now() - (random() * 400) * interval '1 day'
FROM app_order o JOIN team_ranges r ON o.n > r.lo AND o.n <= r.hi, ctx c;

-- --- Registered vaults ------------------------------------------------------------
CREATE TEMP TABLE vaults_gen AS
SELECT i, gen_random_uuid() AS id,
  CASE WHEN i = 7 THEN 'Payments production secrets, card-present and card-not-present acquiring (West Europe)'
       ELSE (ARRAY['Payments prod','Payments non-prod','Identity','Data platform','Shared platform','HR systems','Retail','Logistics',
             'Analytics','Integration','Mobile backends','Web storefront','Security tooling','Finance','Legacy CRM','B2C identity',
             'Build agents','Observability','Messaging','Treasury','Partner APIs','IoT ingest','Manufacturing','Research'])[1 + (i - 1) % 24]
            || CASE WHEN i > 24 THEN ' ' || i ELSE '' END END AS name,
  'https://' || (ARRAY['kv-payments-prod-weu','kv-payments-nonprod-weu','kv-identity-prod','kv-dataplat-prod-neu','kv-shared-platform',
     'kv-hr-systems','kv-retail-prod','kv-logistics','kv-analytics','kv-integration-prod','kv-mobile-backends','kv-web-storefront',
     'kv-sectools','kv-finance-prod','kv-legacy-crm','kv-b2c-identity','kv-build-agents','kv-observability','kv-messaging','kv-treasury',
     'kv-partner-apis','kv-iot-ingest','kv-manufacturing','kv-research'])[1 + (i - 1) % 24] || CASE WHEN i > 24 THEN '-' || i ELSE '' END
     || '.vault.azure.net/' AS uri
FROM generate_series(1, 30) AS i;

INSERT INTO registered_vaults (id, organization_id, name, vault_uri, entra_tenant_id, key_vault_connection_id, shared_with_all_teams,
  created_by, created_at, last_tested_at, last_tested_client_id, last_test_problem, first_failure_at, failing_since)
SELECT v.id, c.org, v.name, v.uri,
  CASE WHEN v.i % 3 <> 0 THEN (ARRAY[c.t_contoso, c.t_fabrikam, c.t_northwind])[1 + v.i % 3] END,
  CASE WHEN v.i % 3 = 0 THEN (SELECT id FROM key_vault_connections k WHERE k.organization_id = c.org ORDER BY k.created_at OFFSET (v.i / 3) % 6 LIMIT 1) END,
  v.i % 4 = 0, c.avery, now() - (random() * 300 + 10) * interval '1 day',
  now() - interval '2 hours', gen_random_uuid(),
  CASE WHEN v.i IN (5, 17) THEN 'Key Vault refused the connection: it has no permission to set secrets in this vault (403 Forbidden). Give it the Key Vault Secrets Officer role on the vault, then Test it.' END,
  CASE WHEN v.i IN (5, 17) THEN now() - interval '3 days' END,
  CASE WHEN v.i IN (5, 17) THEN now() - interval '3 days' END
FROM vaults_gen v, ctx c;

-- Tested with the connection they use now, so they show as checked.
UPDATE registered_vaults rv SET last_tested_client_id = coalesce(et.client_id, kv.client_id)
FROM registered_vaults x LEFT JOIN entra_tenants et ON et.tenant_id = x.entra_tenant_id
LEFT JOIN key_vault_connections kv ON kv.id = x.key_vault_connection_id
WHERE x.id = rv.id;

-- Shared with a few Teams each, those not shared with every Team.
INSERT INTO registered_vault_teams (registered_vault_id, team_id, organization_id)
SELECT DISTINCT v.id, t.id, c.org
FROM vaults_gen v JOIN registered_vaults rv ON rv.id = v.id AND NOT rv.shared_with_all_teams
CROSS JOIN LATERAL (SELECT tg.id FROM teams_gen tg WHERE tg.i % 30 = v.i % 30 OR tg.i = 1 + (v.i % 4) LIMIT 12) t, ctx c;

-- --- Client secrets ---------------------------------------------------------------
-- 1 to 8 per app registration, most with 1 to 3, with expiries spread over
-- expired, today, this week, this month and later.
CREATE FUNCTION pg_temp.expiry() RETURNS timestamptz LANGUAGE sql VOLATILE AS $$
  SELECT now() + CASE
    WHEN r < 0.08 THEN -(random() * 400 + 0.5) * interval '1 day'
    WHEN r < 0.10 THEN (random() * 12) * interval '1 hour'
    WHEN r < 0.16 THEN (random() * 6 + 1) * interval '1 day'
    WHEN r < 0.26 THEN (random() * 23 + 7) * interval '1 day'
    WHEN r < 0.96 THEN (random() * 700 + 30) * interval '1 day'
    ELSE (random() * 25000 + 3000) * interval '1 day'
  END FROM (SELECT random() AS r) x $$;

INSERT INTO client_secrets (app_registration_id, key_id, display_name, hint, start_at, end_at, first_synced_at)
SELECT a.id, gen_random_uuid(),
  CASE
    WHEN random() < 0.08 THEN NULL
    WHEN random() < 0.03 THEN 'Client secret for the nightly reconciliation job between the ERP system and the finance ledger (owner: finance-platform@contoso.example, ticket CHG0012345)'
    ELSE (ARRAY['prod','production','ci-pipeline','ci-workflow','release-pipeline','terraform','local-dev','backup','old','do-not-delete',
      'rotated-2026-q3','rotated-2026-q4','vendor-integration','partner-sync','test','staging','uat','break-glass','temp','migration'])[1 + floor(random() * 20)::int]
  END,
  upper(substr(md5(random()::text), 1, 3)), e - (random() * 600 + 30) * interval '1 day', e, now() - interval '30 days'
FROM (
  SELECT a.*, CASE WHEN r < 0.35 THEN 1 WHEN r < 0.65 THEN 2 WHEN r < 0.80 THEN 3 ELSE 4 + floor(random() * 5)::int END AS ns
  FROM (SELECT a.*, random() AS r FROM app_registrations a) a, ctx c
  WHERE a.organization_id = c.org AND a.display_name <> 'Lookout Entra connection'
) a
CROSS JOIN LATERAL generate_series(1, a.ns) AS s
CROSS JOIN LATERAL (SELECT pg_temp.expiry() + s * interval '0 seconds' AS e) x;

INSERT INTO client_secrets (app_registration_id, key_id, display_name, hint, start_at, end_at)
SELECT a.id, gen_random_uuid(), 'Lookout connection', 'fak', now() - interval '20 days', now() + interval '160 days'
FROM app_registrations a, ctx c WHERE a.organization_id = c.org AND a.display_name = 'Lookout Entra connection';

-- Certificates on about one in eight.
INSERT INTO certificates (app_registration_id, key_id, display_name, end_at)
SELECT a.id, gen_random_uuid(), 'CN=' || lower(replace(left(a.display_name, 40), ' ', '-')), now() + (random() * 700 - 60) * interval '1 day'
FROM app_registrations a, ctx c WHERE a.organization_id = c.org AND random() < 0.125;

-- --- Rotation bindings --------------------------------------------------------------
-- A few hundred, on claimed app registrations, dozens in the busy Teams:
-- 0 to 3 per app registration.
CREATE TEMP TABLE bind_apps AS
SELECT cl.app_registration_id AS app, cl.team_id, tg.i AS team_i, a.display_name, a.entra_tenant_id,
  CASE WHEN random() < 0.75 THEN 1 WHEN random() < 0.75 THEN 2 ELSE 3 END AS nb
FROM (SELECT *, random() AS r FROM claims) cl JOIN teams_gen tg ON tg.id = cl.team_id JOIN app_registrations a ON a.id = cl.app_registration_id
-- cl.r, not random() here: Postgres would test that once per Team.
WHERE a.deleted_in_entra_at IS NULL AND cl.r < CASE WHEN tg.i = 1 THEN 0.2 WHEN tg.i <= 4 THEN 0.15 WHEN tg.i % 5 = 0 THEN 0.25 ELSE 0.03 END;
-- A few on deleted ones, to be paused.
INSERT INTO bind_apps
SELECT cl.app_registration_id, cl.team_id, tg.i, a.display_name, a.entra_tenant_id, 1
FROM claims cl JOIN teams_gen tg ON tg.id = cl.team_id JOIN app_registrations a ON a.id = cl.app_registration_id
WHERE a.deleted_in_entra_at IS NOT NULL LIMIT 12;

CREATE TEMP TABLE binds AS
SELECT gen_random_uuid() AS id, b.app, b.team_id, b.team_i, b.entra_tenant_id, k,
  left(trim(both '-' from regexp_replace(lower(b.display_name), '[^a-z0-9]+', '-', 'g')), 80)
    || CASE k WHEN 1 THEN '' WHEN 2 THEN '-secondary' ELSE '-dr-west-europe' END
    || CASE WHEN random() < 0.08 THEN '-client-secret-for-the-legacy-on-premises-connector-in-the-amsterdam-datacentre' ELSE '' END AS secret_name,
  random() AS r
FROM bind_apps b CROSS JOIN LATERAL generate_series(1, b.nb) AS k;
UPDATE binds SET secret_name = left(secret_name, 118) || '-' || (abs(hashtext(id::text)) % 10000)
WHERE length(secret_name) > 120 OR secret_name = '';
UPDATE binds b SET secret_name = left(b.secret_name, 118) || '-' || d.rn
FROM (SELECT id, row_number() OVER (PARTITION BY lower(secret_name) ORDER BY id) AS rn FROM binds) d
WHERE d.id = b.id AND d.rn > 1;

-- The vault of each: one shared with its Team, or any.
CREATE TEMP TABLE bind_vault AS
SELECT b.id, coalesce(
  (SELECT rv.id FROM registered_vaults rv LEFT JOIN registered_vault_teams vt ON vt.registered_vault_id = rv.id AND vt.team_id = b.team_id
   WHERE rv.organization_id = (SELECT org FROM ctx) AND (rv.shared_with_all_teams OR vt.team_id IS NOT NULL)
   ORDER BY hashtext(rv.id::text || b.id::text) LIMIT 1),
  (SELECT id FROM registered_vaults ORDER BY hashtext(id::text || b.id::text) LIMIT 1)) AS vault
FROM binds b;

INSERT INTO rotation_bindings (id, organization_id, app_registration_id, vault_uri, key_vault_secret_name, registered_vault_id,
  lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days, extra_recipients, failing_since, consecutive_failures, last_error, last_attempt_at,
  last_rotated_at, vault_verified_at, created_by, created_at, broken_at, paused_at)
SELECT b.id, c.org, b.app, rv.vault_uri, b.secret_name, rv.id,
  CASE WHEN b.r < 0.3 THEN 90 ELSE 180 END,
  CASE WHEN b.r < 0.3 THEN 21 ELSE 40 END,
  CASE WHEN b.r < 0.3 THEN 14 ELSE 30 END,
  CASE WHEN b.r < 0.3 THEN 7 ELSE 15 END,
  0,
  CASE WHEN b.r > 0.9 THEN ARRAY['payments-oncall@contoso.example', 'platform-alerts-with-a-very-long-distribution-list-name@contoso.example'] ELSE '{}' END,
  CASE WHEN b.r BETWEEN 0.70 AND 0.80 THEN now() - (random() * 5 + 1) * interval '1 day' END,
  CASE WHEN b.r BETWEEN 0.70 AND 0.80 THEN 2 + floor(random() * 6)::int ELSE 0 END,
  CASE WHEN b.r BETWEEN 0.70 AND 0.80 THEN 'Key Vault refused the write (403 Forbidden): the connection has no permission to set secrets in ' || rv.vault_uri || '. Give it the Key Vault Secrets Officer role, then retry.'
       WHEN b.r BETWEEN 0.80 AND 0.87 THEN 'The current client secret is gone from Entra: someone deleted it outside Lookout.' END,
  now() - (random() * 3) * interval '1 hour',
  -- Those with a 90-day lifetime were rotated up to 70 days ago, so some
  -- are due again within the month, and none is overdue.
  now() - (random() * CASE WHEN b.r < 0.3 THEN 70 ELSE 80 END + 1) * interval '1 day',
  now() - interval '1 day',
  (SELECT account_id FROM team_members WHERE team_id = b.team_id AND role = 'owner' LIMIT 1),
  now() - (random() * 300 + 30) * interval '1 day',
  CASE WHEN b.r BETWEEN 0.80 AND 0.87 THEN now() - (random() * 10) * interval '1 day' END,
  CASE WHEN b.r > 0.94 OR a.deleted_in_entra_at IS NOT NULL THEN coalesce(a.deleted_in_entra_at, now() - interval '4 days') END
FROM binds b JOIN bind_vault bv ON bv.id = b.id JOIN registered_vaults rv ON rv.id = bv.vault
JOIN app_registrations a ON a.id = b.app, ctx c;

-- Each binding's current client secret, which Lookout created, as long as
-- its lifetime, and for about half a superseded one, waiting for cleanup.
CREATE TEMP TABLE bind_secrets AS
SELECT b.id AS binding_id, b.app, gen_random_uuid() AS cur_key, gen_random_uuid() AS old_key, b.secret_name,
  rb.last_rotated_at, rb.lifetime_days * interval '1 day' AS lifetime, random() AS r, rb.state
FROM binds b JOIN rotation_bindings rb ON rb.id = b.id;

INSERT INTO client_secrets (app_registration_id, key_id, display_name, hint, start_at, end_at)
SELECT app, cur_key, 'lookout-' || left(secret_name, 60), upper(substr(md5(cur_key::text), 1, 3)), last_rotated_at,
  last_rotated_at + lifetime
FROM bind_secrets WHERE state <> 'broken'
UNION ALL
SELECT app, old_key, 'lookout-' || left(secret_name, 60), upper(substr(md5(old_key::text), 1, 3)), last_rotated_at - lifetime,
  last_rotated_at + (r * 20 - 2) * interval '1 day'
FROM bind_secrets WHERE r < 0.5;

INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, added_at)
SELECT binding_id, app, cur_key, 'current', last_rotated_at + lifetime, last_rotated_at FROM bind_secrets;
INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, added_at, superseded_at,
  cleanup_requested_at, cleanup_attempted_at, cleanup_error)
SELECT binding_id, app, old_key, 'superseded', last_rotated_at + (r * 20 - 2) * interval '1 day', last_rotated_at - lifetime,
  last_rotated_at,
  CASE WHEN r < 0.05 THEN now() - interval '2 hours' END,
  CASE WHEN r < 0.08 THEN now() - interval '1 hour' END,
  CASE WHEN r < 0.08 THEN 'Microsoft Graph refused the request (403 Authorization_RequestDenied): Insufficient privileges to complete the operation.' END
FROM bind_secrets WHERE r < 0.5;

-- A dozen rotations in progress: each has created its client secret and
-- waits to write it to Key Vault. They show as rotating while their lease
-- lasts, 70 minutes from its start; refresh.sql renews it.
CREATE TEMP TABLE pending AS
SELECT DISTINCT ON (bs.app) bs.*, gen_random_uuid() AS new_key FROM bind_secrets bs WHERE bs.state = 'active' ORDER BY bs.app, bs.binding_id;
DELETE FROM pending WHERE binding_id NOT IN (SELECT binding_id FROM pending ORDER BY binding_id LIMIT 12);
INSERT INTO client_secrets (app_registration_id, key_id, display_name, hint, start_at, end_at)
SELECT app, new_key, 'lookout-' || left(secret_name, 60), 'NEW', now() - interval '3 minutes', now() + lifetime FROM pending;
INSERT INTO rotation_pending_client_secrets (binding_id, key_id, end_at, created_at, lease_started_at, app_registration_id)
SELECT binding_id, new_key, now() + lifetime, now() - interval '3 minutes', now() - interval '4 minutes', app FROM pending;
UPDATE rotation_bindings b SET rotation_lease = gen_random_uuid(), rotation_started_at = now() - interval '4 minutes', rotation_lease_secs = 4200,
  rotation_attempt_name = 'lookout-' || left(p.secret_name, 60), rotation_attempt_end = now() + p.lifetime,
  rotation_created_at = now() - interval '3 minutes', rotation_writes_at = now() + interval '27 minutes'
FROM pending p WHERE b.id = p.binding_id;

-- --- Exemptions, orphans and Notes ------------------------------------------------
INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason, expiry_warnings, created_by)
SELECT c.org, cl.app_registration_id, NULL, cl.team_id,
  (ARRAY['Rotated by hand by the vendor','Decommissioning in Q1','Pasted into a vendor portal that has no API',
    'Owned by the Fabrikam integration team, who rotate it in their own pipeline. Ask in #fabrikam-integration before touching it.',
    'Test app'])[1 + floor(random() * 5)::int], random() < 0.7, cl.claimed_by
FROM claims cl, ctx c
WHERE NOT EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.app_registration_id = cl.app_registration_id) AND random() < 0.03;

INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason, expiry_warnings, created_by)
SELECT DISTINCT ON (s.app_registration_id) c.org, s.app_registration_id, s.key_id, cl.team_id,
  (ARRAY['Used by the on-premises connector; rotated during the quarterly maintenance window','Break-glass','Vendor-managed'])[1 + floor(random() * 3)::int],
  random() < 0.5, cl.claimed_by
FROM claims cl JOIN client_secrets s ON s.app_registration_id = cl.app_registration_id, ctx c
WHERE NOT s.superseded
  AND NOT EXISTS (SELECT 1 FROM binding_client_secrets m WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)
  AND NOT EXISTS (SELECT 1 FROM exemptions x WHERE x.app_registration_id = s.app_registration_id)
  AND random() + 0 * hashtext(s.key_id::text) < 0.04
ORDER BY s.app_registration_id, s.key_id;

INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id, display_name, end_at, found_at, reported_at)
SELECT DISTINCT ON (s.app_registration_id) s.app_registration_id, c.org, s.key_id, s.display_name, s.end_at,
  now() - (random() * 20) * interval '1 day', CASE WHEN random() < 0.5 THEN now() - interval '1 day' END
FROM client_secrets s JOIN app_registrations a ON a.id = s.app_registration_id, ctx c
WHERE a.organization_id = c.org AND NOT EXISTS (SELECT 1 FROM claims cl WHERE cl.app_registration_id = a.id)
  AND a.display_name <> 'Lookout Entra connection' AND random() + 0 * hashtext(s.key_id::text) < 0.05
ORDER BY s.app_registration_id, s.key_id;

INSERT INTO notes (organization_id, app_registration_id, body, version, updated_by)
SELECT c.org, cl.app_registration_id,
  (ARRAY['Owned by the payments squad. Page #payments-oncall before changing anything.',
    'Used by the nightly export. The secret is also in the vendor portal; update both.',
    E'Runbook: https://wiki.contoso.example/runbooks/app-registrations/' || cl.app_registration_id || E'\n\nRotation is automatic. If it fails, check the Key Vault access policy first, then the network rules, then ask in #identity-platform.'
  ])[1 + floor(random() * 3)::int], 1, cl.claimed_by
FROM claims cl, ctx c WHERE random() < 0.05;

-- Spread over the year rather than all now.
UPDATE exemptions SET created_at = now() - (abs(hashtext(id::text)) % 300 + 1) * interval '1 day' - (abs(hashtext(id::text)) % 1440) * interval '1 minute';
UPDATE exemptions SET updated_at = created_at;
UPDATE notes SET updated_at = now() - (abs(hashtext(id::text)) % 200 + 1) * interval '1 day' - (abs(hashtext(id::text)) % 1440) * interval '1 minute';
UPDATE orphaned_client_secrets SET found_at = now() - (abs(hashtext(key_id::text)) % 40) * interval '1 day' - (abs(hashtext(key_id::text)) % 1440) * interval '1 minute';

-- --- Requests, Invitations, Subscriptions -------------------------------------------
INSERT INTO claim_requests (organization_id, app_registration_id, team_id, team_name, requested_by, justification, status,
  created_at, decided_at, decided_by, reason, automatic)
SELECT c.org, a.id, t.id, t.name, (SELECT account_id FROM team_members WHERE team_id = t.id LIMIT 1),
  (ARRAY['We own this: it is the backend for our checkout.','Ours since the reorg in September.',
    'This app registration is used by the payments reconciliation job that our team took over from the finance platform team after the reorganisation; the previous owners have agreed (see ticket CHG0045678).',
    'Please'])[1 + floor(random() * 4)::int],
  st, now() - ((a.n * 37) % 90 + 1) * interval '1 day' - (a.n % 24) * interval '1 hour',
  CASE WHEN st <> 'pending' THEN now() - ((a.n * 37) % 90 + 1) * interval '1 day' + ((a.n * 11) % 20) * interval '1 hour' END,
  CASE WHEN st IN ('approved', 'denied') THEN c.avery END,
  CASE WHEN st = 'denied' THEN 'Owned by another Team.' END,
  false
FROM (
  SELECT a.id, row_number() OVER (ORDER BY random()) AS n FROM app_registrations a, ctx c
  WHERE a.organization_id = c.org AND NOT EXISTS (SELECT 1 FROM claims cl WHERE cl.app_registration_id = a.id)
    AND a.display_name <> 'Lookout Entra connection'
  LIMIT 260
) a
JOIN teams_gen tg ON tg.i = 1 + (a.n * 7) % 300 JOIN teams t ON t.id = tg.id
CROSS JOIN LATERAL (SELECT CASE WHEN a.n <= 80 THEN 'pending' WHEN a.n <= 170 THEN 'denied' WHEN a.n <= 230 THEN 'cancelled' ELSE 'approved' END AS st) s,
ctx c;

INSERT INTO membership_requests (organization_id, team_id, team_name, requested_by, message, status, created_at, decided_at, decided_by, reason)
SELECT c.org, t.id, t.name, p.id,
  CASE WHEN random() < 0.4 THEN NULL ELSE (ARRAY['I joined the squad last week.','Need access to rotate our app registrations.',
    'Moving over from the data platform team; my manager has approved this. I will be picking up the on-call rota for the integration services from January.'])[1 + floor(random() * 3)::int] END,
  st, now() - ((qn * 37) % 60 + 1) * interval '1 day' - (qn % 24) * interval '1 hour',
  CASE WHEN st <> 'pending' THEN now() - ((qn * 37) % 60 + 1) * interval '1 day' + ((qn * 7) % 20) * interval '1 hour' END,
  CASE WHEN st IN ('approved', 'denied') THEN (SELECT account_id FROM team_members WHERE team_id = t.id AND role = 'owner' LIMIT 1) END,
  CASE WHEN st = 'denied' THEN 'Not on this team.' END
FROM generate_series(1, 220) AS q(qn)
JOIN teams_gen tg ON tg.i = 1 + (qn * 13) % 300 JOIN teams t ON t.id = tg.id
JOIN members_pool p ON p.n = 9000 - qn
CROSS JOIN LATERAL (SELECT CASE WHEN qn <= 70 THEN 'pending' WHEN qn <= 140 THEN 'approved' WHEN qn <= 190 THEN 'denied' ELSE 'cancelled' END AS st) s,
ctx c
WHERE NOT EXISTS (SELECT 1 FROM team_members m WHERE m.team_id = t.id AND m.account_id = p.id);
-- Blake's Team has a queue of them, and Dana has asked to join one.
INSERT INTO membership_requests (organization_id, team_id, team_name, requested_by, message, status, created_at)
SELECT c.org, t.id, t.name, p.id, 'Joining the payments rota.', 'pending', now() - (random() * 10) * interval '1 day'
FROM teams_gen tg JOIN teams t ON t.id = tg.id, members_pool p, ctx c
WHERE tg.i = 1 AND p.n BETWEEN 8500 AND 8524
  AND NOT EXISTS (SELECT 1 FROM team_members m WHERE m.team_id = t.id AND m.account_id = p.id)
ON CONFLICT DO NOTHING;
INSERT INTO membership_requests (organization_id, team_id, team_name, requested_by, message, status)
SELECT c.org, t.id, t.name, a.id, 'Please add me, I work on the data platform.', 'pending'
FROM teams_gen tg JOIN teams t ON t.id = tg.id, accounts a, ctx c
WHERE tg.i = 3 AND a.entra_object_id = '6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40';

INSERT INTO invitations (organization_id, email, status, invited_by, created_at, sent_at, expires_at, responded_at)
SELECT c.org,
  CASE WHEN n % 17 = 0 THEN 'external.consultant.' || n || '.identity-and-access-management-review@partner-consultancy.example'
       ELSE (ARRAY['ana','ben','chen','dev','eli','fay','gus','hal','ivy','jo'])[1 + n % 10] || '.' || n || '@'
         || (ARRAY['fabrikam.example','northwind.example','tailspin.example','woodgrove.example','litware.example'])[1 + n % 5] END,
  st, c.avery, now() - (n % 40) * interval '1 day', now() - (n % 40) * interval '1 day',
  now() - (n % 40) * interval '1 day' + interval '14 days',
  CASE WHEN st <> 'pending' THEN now() - (n % 40) * interval '1 day' + interval '2 days' END
FROM generate_series(1, 160) AS n
CROSS JOIN LATERAL (SELECT CASE WHEN n <= 45 THEN 'pending' WHEN n <= 110 THEN 'accepted' WHEN n <= 135 THEN 'declined' ELSE 'revoked' END AS st) s,
ctx c;

-- Subscriptions: Avery has two dozen, Blake ten, and a few hundred members a
-- few each.
INSERT INTO subscriptions (organization_id, account_id, event_kinds, entra_tenant_ids, team_ids, team_name_pattern,
  app_registration_name_pattern, managed, created_by, created_at)
SELECT c.org, who.id,
  CASE n % 5 WHEN 0 THEN ARRAY['rotated'] WHEN 1 THEN ARRAY['rotation_failed','broken_binding'] WHEN 2 THEN ARRAY['expiry_warning','expired']
    WHEN 3 THEN ARRAY['heads_up','rotated','rotation_failed','deletion_warning','deleted','broken_binding','deleted_in_entra','expiry_warning','expired']
    ELSE ARRAY['deleted_in_entra'] END,
  CASE WHEN n % 7 = 0 THEN ARRAY[c.t_contoso, c.t_northwind] ELSE '{}' END,
  CASE WHEN n % 4 = 0 THEN ARRAY(SELECT id FROM teams_gen WHERE i BETWEEN 1 + n % 50 AND 3 + n % 50) ELSE '{}' END,
  CASE WHEN n % 4 = 1 THEN (ARRAY['Payments*','*Platform*','Identity*'])[1 + n % 3] END,
  CASE WHEN n % 6 = 2 THEN (ARRAY['*Payroll*','*prod*','Contoso *'])[1 + n % 3] END,
  CASE WHEN n % 5 = 3 THEN n % 2 = 0 END,
  who.id, now() - (n % 200) * interval '1 day'
FROM (
  SELECT a.id, n FROM accounts a, ctx c, generate_series(1, 24) n WHERE a.id = c.avery
  UNION ALL
  SELECT a.id, n FROM accounts a, generate_series(1, 10) n WHERE a.entra_object_id = '33d3e7a2-3aad-40d7-9375-f3ef56845c59'
  UNION ALL
  SELECT p.id, p.n % 5 + 1 FROM members_pool p WHERE p.n % 30 = 0
) who, ctx c;

-- --- Team settings ---------------------------------------------------------------------
INSERT INTO team_digest_settings (team_id, organization_id, cadence, send_minute, weekday, updated_by)
SELECT tg.id, c.org, (ARRAY['daily','weekly','weekly','off'])[1 + tg.i % 4], 480 + (tg.i % 8) * 30, 1 + tg.i % 5, c.avery
FROM teams_gen tg, ctx c WHERE tg.i % 3 <> 0;

INSERT INTO team_extra_addresses (organization_id, team_id, address, address_key, receives_digest, receives_routine, receives_attention, added_by)
SELECT c.org, tg.id, addr, lower(addr), true, k % 2 = 0, k <> 2, c.avery
FROM teams_gen tg CROSS JOIN LATERAL generate_series(1, 1 + tg.i % 4) AS k
CROSS JOIN LATERAL (SELECT CASE k
  WHEN 1 THEN 'team-' || tg.i || '@contoso.example'
  WHEN 2 THEN 'oncall-' || tg.i || '@contoso.example'
  WHEN 3 THEN 'shared-mailbox-for-the-' || tg.i || '-operations-rota-and-escalations@distribution-lists.contoso.example'
  ELSE 'alerts+team' || tg.i || '@northwind.example' END AS addr) x, ctx c
WHERE tg.i % 2 = 0;

INSERT INTO team_rotation_defaults (team_id, organization_id, lifetime_days, lifetime_locked, rotation_threshold_days,
  rotation_threshold_locked, heads_up_offset_days, registered_vault_id, vault_locked, updated_by)
SELECT tg.id, c.org, (ARRAY[90, 180, 365])[1 + tg.i % 3], tg.i % 9 = 0, 14, false, 21,
  (SELECT bv.vault FROM bind_vault bv JOIN binds b ON b.id = bv.id WHERE b.team_id = tg.id LIMIT 1),
  false, c.avery
FROM teams_gen tg, ctx c WHERE tg.i <= 4 OR tg.i % 5 = 0;

-- --- Audit log ---------------------------------------------------------------------------
-- Tens of thousands of entries over the last year, in the shapes the server
-- writes (see web/src/labels.ts and its tests), about real seeded objects.
CREATE TEMP TABLE b_info AS
SELECT rb.id, rb.app_registration_id AS app, a.display_name AS app_name, a.entra_tenant_id AS tenant, cl.team_id, t.name AS team_name,
  rb.key_vault_secret_name AS secret_name, rv.id AS vault_id, rv.name AS vault_name, row_number() OVER (ORDER BY rb.id) AS n,
  (SELECT key_id FROM binding_client_secrets m WHERE m.binding_id = rb.id AND m.role = 'superseded') AS old_key
FROM rotation_bindings rb JOIN app_registrations a ON a.id = rb.app_registration_id
JOIN claims cl ON cl.app_registration_id = a.id JOIN teams t ON t.id = cl.team_id
LEFT JOIN registered_vaults rv ON rv.id = rb.registered_vault_id;

-- Staged here, then written in time order, as the server writes them: the
-- audit log orders by ID.
CREATE TEMP TABLE audit_tmp (LIKE audit_entries);
ALTER TABLE audit_tmp ALTER COLUMN id DROP NOT NULL;

-- Rotations and cleanups, every few weeks for each binding: the bulk.
INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at,
  app_registration_id, team_id, entra_tenant_id)
SELECT c.org, NULL, 'system', act, 'rotation_binding', b.id::text,
  jsonb_build_object('appRegistration', b.app_name, 'keyVaultSecretName', b.secret_name, 'team', b.team_name)
    || CASE WHEN act LIKE '%clean%' THEN jsonb_build_object('keyId', gen_random_uuid(), 'clientSecret', 'lookout-' || left(b.secret_name, 60)) ELSE '{}' END
    || CASE WHEN act = 'rotation_binding.rotation_failed' THEN jsonb_build_object('failing', random() < 0.5, 'graphStatus', 503,
         'graphCode', 'ServiceUnavailable', 'graphMessage', 'The service is temporarily unavailable. Please retry later.') ELSE '{}' END,
  now() - interval '365 days' + (k * 12 + (b.n % 12)) * interval '1 day' + (b.n % 1440) * interval '1 minute' + (j * 7) * interval '1 minute',
  b.app, b.team_id, b.tenant
FROM b_info b CROSS JOIN generate_series(0, 29) AS k
CROSS JOIN LATERAL (VALUES (0, 'rotation_binding.rotated'), (1, 'rotation_binding.cleaned_up'),
  (2, CASE WHEN (b.n + k) % 9 = 0 THEN 'rotation_binding.rotation_failed' WHEN (b.n + k) % 13 = 0 THEN 'rotation_binding.cleanup_failed' END)) AS x(j, act),
ctx c
WHERE act IS NOT NULL AND now() - interval '365 days' + (k * 12 + (b.n % 12)) * interval '1 day' < now();

-- Claims, releases and claim requests.
INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at,
  app_registration_id, team_id, entra_tenant_id)
SELECT c.org, coalesce(cl.claimed_by, c.avery), 'team_owner', 'app_registration.claimed', 'app_registration', a.id::text,
  jsonb_build_object('appRegistration', a.display_name, 'team', t.name, 'method', cl.method),
  cl.claimed_at, a.id, t.id, a.entra_tenant_id
FROM claims cl JOIN app_registrations a ON a.id = cl.app_registration_id JOIN teams t ON t.id = cl.team_id, ctx c;

INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at,
  app_registration_id, team_id, entra_tenant_id)
SELECT c.org, coalesce(r.requested_by, c.avery), 'team_member', 'claim_request.submitted', 'claim_request', r.id::text,
  jsonb_build_object('appRegistration', a.display_name, 'team', r.team_name, 'teamId', r.team_id), r.created_at, a.id, r.team_id, a.entra_tenant_id
FROM claim_requests r JOIN app_registrations a ON a.id = r.app_registration_id, ctx c
UNION ALL
SELECT c.org, coalesce(r.decided_by, r.requested_by, c.avery), CASE WHEN r.status = 'cancelled' THEN 'team_member' ELSE 'organization_admin' END,
  'claim_request.' || r.status, 'claim_request', r.id::text,
  jsonb_build_object('appRegistration', a.display_name, 'team', r.team_name, 'teamId', r.team_id) || CASE WHEN r.reason IS NOT NULL THEN jsonb_build_object('reason', r.reason) ELSE '{}' END,
  r.decided_at, a.id, r.team_id, a.entra_tenant_id
FROM claim_requests r JOIN app_registrations a ON a.id = r.app_registration_id, ctx c WHERE r.status <> 'pending';

-- Released app registrations, which went back to the pool.
INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at,
  app_registration_id, team_id, entra_tenant_id)
SELECT c.org, c.avery, 'organization_admin', 'app_registration.released', 'app_registration', a.id::text,
  jsonb_build_object('appRegistration', a.display_name, 'team', t.name) || CASE WHEN random() < 0.5 THEN jsonb_build_object('reason', 'moved to Identity') ELSE '{}' END,
  now() - (random() * 300) * interval '1 day', a.id, t.id, a.entra_tenant_id
FROM app_registrations a, ctx c, LATERAL (SELECT id, name FROM teams ORDER BY hashtext(a.id::text || id::text) LIMIT 1) t
WHERE a.organization_id = c.org AND NOT EXISTS (SELECT 1 FROM claims cl WHERE cl.app_registration_id = a.id)
  AND random() + 0 * hashtext(a.id::text) < 0.15;

-- Bindings created, and their breakages, pauses and repairs.
INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at,
  app_registration_id, team_id, entra_tenant_id)
SELECT c.org, CASE WHEN act IN ('rotation_binding.created', 'rotation_binding.updated', 'rotation_binding.rotation_forced') THEN rb.created_by END,
  CASE WHEN act IN ('rotation_binding.created', 'rotation_binding.updated', 'rotation_binding.rotation_forced') AND rb.created_by IS NOT NULL THEN 'team_owner' ELSE 'system' END,
  act, 'rotation_binding', b.id::text,
  jsonb_build_object('appRegistration', b.app_name, 'keyVaultSecretName', b.secret_name, 'team', b.team_name)
    || CASE WHEN act = 'rotation_binding.created' THEN jsonb_build_object('registeredVault', b.vault_name, 'registeredVaultId', b.vault_id, 'adopted', b.n % 2 = 0) ELSE '{}' END,
  CASE WHEN act = 'rotation_binding.created' THEN rb.created_at
       WHEN act = 'rotation_binding.broken' THEN coalesce(rb.broken_at, now() - interval '200 days')
       WHEN act = 'rotation_binding.paused' THEN coalesce(rb.paused_at, now() - interval '150 days')
       ELSE now() - (b.n % 100) * interval '1 day' END,
  b.app, b.team_id, b.tenant
FROM b_info b JOIN rotation_bindings rb ON rb.id = b.id
CROSS JOIN LATERAL unnest(ARRAY['rotation_binding.created',
  CASE WHEN rb.state = 'broken' OR b.n % 10 = 0 THEN 'rotation_binding.broken' END,
  CASE WHEN rb.state = 'paused' THEN 'rotation_binding.paused' END,
  CASE WHEN b.n % 10 = 0 THEN 'rotation_binding.recovered' END,
  CASE WHEN b.n % 4 = 0 THEN 'rotation_binding.updated' END,
  CASE WHEN b.n % 6 = 0 THEN 'rotation_binding.rotation_forced' END]) AS act, ctx c
WHERE act IS NOT NULL
  AND (act <> 'rotation_binding.rotation_forced' OR rb.created_by IS NOT NULL)
  AND (act NOT IN ('rotation_binding.created', 'rotation_binding.updated') OR rb.created_by IS NOT NULL);

-- Team membership: Teams created, members added, roles changed, members removed.
INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at, team_id)
SELECT c.org, t.created_by, 'organization_member', 'team.created', 'team', t.id::text, jsonb_build_object('team', t.name), t.created_at, t.id
FROM teams t, ctx c WHERE t.organization_id = c.org;

INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at, team_id)
SELECT c.org, t.created_by, 'team_owner', 'team.member_added', 'team', t.id::text,
  jsonb_build_object('team', t.name, 'accountId', a.id, 'displayName', a.display_name, 'role', m.role),
  greatest(m.added_at, t.created_at + interval '1 minute'), t.id
FROM team_members m JOIN teams t ON t.id = m.team_id JOIN accounts a ON a.id = m.account_id, ctx c
WHERE t.organization_id = c.org AND m.account_id <> t.created_by;

INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at, team_id)
SELECT c.org, t.created_by, 'team_owner', act, 'team', t.id::text,
  jsonb_build_object('team', t.name, 'accountId', a.id, 'displayName', a.display_name)
    || CASE WHEN act = 'team.member_role_changed' THEN jsonb_build_object('from', 'member', 'to', 'owner') ELSE '{}' END,
  now() - (random() * 300) * interval '1 day', t.id
FROM team_members m JOIN teams t ON t.id = m.team_id JOIN accounts a ON a.id = m.account_id,
  LATERAL (SELECT CASE WHEN m.role = 'owner' THEN 'team.member_role_changed' WHEN random() < 0.05 THEN 'team.member_removed' END AS act) x, ctx c
WHERE t.organization_id = c.org AND act IS NOT NULL AND m.account_id <> t.created_by;

INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at, team_id)
SELECT c.org, r.requested_by, 'organization_member', 'membership_request.submitted', 'membership_request', r.id::text,
  jsonb_build_object('team', r.team_name, 'teamId', r.team_id, 'accountId', a.id, 'displayName', a.display_name), r.created_at, r.team_id
FROM membership_requests r JOIN accounts a ON a.id = r.requested_by, ctx c
UNION ALL
SELECT c.org, coalesce(r.decided_by, r.requested_by), CASE WHEN r.status = 'cancelled' THEN 'organization_member' ELSE 'team_owner' END,
  'membership_request.' || r.status, 'membership_request', r.id::text,
  jsonb_build_object('team', r.team_name, 'teamId', r.team_id, 'accountId', a.id, 'displayName', a.display_name), r.decided_at, r.team_id
FROM membership_requests r JOIN accounts a ON a.id = r.requested_by, ctx c WHERE r.status <> 'pending';

-- Invitations, Organization members and settings.
INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at)
SELECT c.org, c.avery, 'organization_admin', 'invitation.sent', 'invitation', i.id::text, jsonb_build_object('email', i.email), i.created_at
FROM invitations i, ctx c WHERE i.organization_id = c.org
UNION ALL
SELECT c.org, c.avery, 'organization_admin', 'invitation.revoked', 'invitation', i.id::text, jsonb_build_object('email', i.email), i.responded_at
FROM invitations i, ctx c WHERE i.organization_id = c.org AND i.status = 'revoked'
UNION ALL
SELECT c.org, c.avery, 'organization_admin', 'member.role_changed', 'account', a.id::text,
  jsonb_build_object('displayName', a.display_name, 'from', 'member', 'to', 'admin'), now() - (random() * 300) * interval '1 day'
FROM organization_members m JOIN accounts a ON a.id = m.account_id, ctx c WHERE m.organization_id = c.org AND m.role = 'admin' AND a.id <> c.avery
UNION ALL
SELECT c.org, c.avery, 'organization_admin', 'member.removed', 'account', gen_random_uuid()::text,
  jsonb_build_object('displayName', f.n || ' ' || l.n), now() - (random() * 360) * interval '1 day'
FROM (SELECT n FROM first_names LIMIT 40) f, (SELECT n FROM last_names LIMIT 3) l, ctx c;

INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at)
SELECT c.org, c.avery, 'organization_admin', 'key_vault.registered', 'key_vault', rv.id::text,
  jsonb_build_object('name', rv.name, 'vaultUri', rv.vault_uri,
    'connection', coalesce(et.display_name, kv.display_name), 'connectionKind', CASE WHEN rv.key_vault_connection_id IS NULL THEN 'entra' ELSE 'key_vault' END)
    || CASE WHEN rv.key_vault_connection_id IS NOT NULL THEN jsonb_build_object('keyVaultConnectionId', rv.key_vault_connection_id) ELSE '{}' END,
  rv.created_at
FROM registered_vaults rv LEFT JOIN entra_tenants et ON et.tenant_id = rv.entra_tenant_id
LEFT JOIN key_vault_connections kv ON kv.id = rv.key_vault_connection_id, ctx c WHERE rv.organization_id = c.org;

INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at, entra_tenant_id)
SELECT c.org, c.avery, 'organization_admin', 'entra_tenant.registered', 'entra_tenant', t.tenant_id::text,
  jsonb_build_object('displayName', t.display_name), t.created_at, t.tenant_id
FROM entra_tenants t, ctx c WHERE t.organization_id = c.org AND t.tenant_id IN (c.t_northwind, c.t_b2c2);

-- Orphaned client secrets found, and exemptions set.
INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at,
  app_registration_id, entra_tenant_id)
SELECT c.org, NULL, 'system', 'client_secret.orphan_reported', 'client_secret', o.key_id::text,
  jsonb_build_object('appRegistration', a.display_name, 'keyId', o.key_id, 'clientSecret', coalesce(o.display_name, '')), o.found_at, a.id, a.entra_tenant_id
FROM orphaned_client_secrets o JOIN app_registrations a ON a.id = o.app_registration_id, ctx c;

INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at,
  app_registration_id, team_id, entra_tenant_id)
SELECT c.org, coalesce(x.created_by, c.avery), 'team_owner', 'exemption.set', 'app_registration', a.id::text,
  jsonb_build_object('appRegistration', a.display_name, 'team', t.name, 'reason', x.reason, 'expiryWarnings', x.expiry_warnings)
    || CASE WHEN x.key_id IS NOT NULL THEN jsonb_build_object('keyId', x.key_id, 'clientSecret', coalesce(s.display_name, '')) ELSE '{}' END,
  x.created_at, a.id, t.id, a.entra_tenant_id
FROM exemptions x JOIN app_registrations a ON a.id = x.app_registration_id JOIN teams t ON t.id = x.team_id
LEFT JOIN client_secrets s ON s.app_registration_id = x.app_registration_id AND s.key_id = x.key_id, ctx c;

-- Subscriptions and Notes.
INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at)
SELECT c.org, s.account_id, 'organization_member', 'subscription.created', 'subscription', s.id::text, '{}'::jsonb, s.created_at
FROM subscriptions s, ctx c WHERE s.organization_id = c.org;

INSERT INTO audit_tmp (organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at,
  app_registration_id, team_id, entra_tenant_id)
SELECT c.org, coalesce(n.updated_by, c.avery), 'team_owner', 'note.edited', 'app_registration', a.id::text,
  jsonb_build_object('appRegistration', a.display_name), n.updated_at, a.id, cl.team_id, a.entra_tenant_id
FROM notes n JOIN app_registrations a ON a.id = n.app_registration_id LEFT JOIN claims cl ON cl.app_registration_id = a.id, ctx c;

-- Written in date order, with IDs just below the bootstrap's first entry,
-- which prepare.sql keeps free: the audit log lists entries by ID, and is
-- append-only, so the bootstrap's own entries, which come first, can't be
-- re-dated. Whatever is dated at about now, or after the bootstrap began,
-- moves back over the day and a half before it.
CREATE TEMP TABLE audit_first AS SELECT min(id) AS id, least(min(created_at), now()) AS at FROM audit_entries;
DO $$
BEGIN
  IF (SELECT coalesce(id, 0) FROM audit_first) <= (SELECT count(*) FROM audit_tmp) THEN
    RAISE EXCEPTION 'the audit log has no room for the seed''s history below the bootstrap''s entries'
      USING HINT = 'Run prepare.sql on the freshly migrated database before the bootstrap, as `mise run demo:scale --reseed` does.';
  END IF;
END
$$;

INSERT INTO audit_entries (id, organization_id, actor_account_id, acting_role, action, target_type, target_id, details, created_at,
  app_registration_id, team_id, entra_tenant_id)
OVERRIDING SYSTEM VALUE
SELECT f.id - count(*) OVER () + row_number() OVER (ORDER BY x.at, x.action, x.target_id) - 1,
  organization_id, actor_account_id, acting_role, action, target_type, target_id, details, x.at,
  app_registration_id, team_id, entra_tenant_id
FROM (
  SELECT t.*, CASE WHEN t.created_at > least(now() - interval '10 minutes', f.at - interval '1 minute')
    THEN f.at - interval '2 minutes' - random() * interval '36 hours' ELSE t.created_at END AS at
  FROM audit_tmp t, audit_first f
) x, audit_first f;

COMMIT;

-- Fresh statistics for the planner, on the tables the owner role owns: a
-- bare ANALYZE would try the system catalogs too.
DO $$
DECLARE
  t text;
BEGIN
  FOR t IN SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tableowner = current_user LOOP
    EXECUTE format('ANALYZE %I', t);
  END LOOP;
END
$$;

-- What was seeded.
SELECT 'accounts' AS kind, count(*) FROM accounts
UNION ALL SELECT 'Contoso members', count(*) FROM organization_members m JOIN organizations o ON o.id = m.organization_id WHERE o.slug = 'contoso'
UNION ALL SELECT 'Contoso admins', count(*) FROM organization_members m JOIN organizations o ON o.id = m.organization_id WHERE o.slug = 'contoso' AND role = 'admin'
UNION ALL SELECT 'Entra tenants', count(*) FROM entra_tenants
UNION ALL SELECT 'app registrations', count(*) FROM app_registrations
UNION ALL SELECT 'app registrations deleted in Entra', count(*) FROM app_registrations WHERE deleted_in_entra_at IS NOT NULL
UNION ALL SELECT 'client secrets', count(*) FROM client_secrets
UNION ALL SELECT 'client secrets expired', count(*) FROM client_secrets WHERE end_at < now()
UNION ALL SELECT 'client secrets expiring in 7 days', count(*) FROM client_secrets WHERE end_at BETWEEN now() AND now() + interval '7 days'
UNION ALL SELECT 'client secrets superseded', count(*) FROM client_secrets WHERE superseded
UNION ALL SELECT 'certificates', count(*) FROM certificates
UNION ALL SELECT 'Teams', count(*) FROM teams
UNION ALL SELECT 'Team members', count(*) FROM team_members
UNION ALL SELECT 'claims', count(*) FROM claims
UNION ALL SELECT 'unclaimed app registrations', count(*) FROM app_registrations a WHERE NOT EXISTS (SELECT 1 FROM claims c WHERE c.app_registration_id = a.id)
UNION ALL SELECT 'Rotation bindings', count(*) FROM rotation_bindings
UNION ALL SELECT 'Rotation bindings ' || state, count(*) FROM rotation_bindings GROUP BY state
UNION ALL SELECT 'pending client secrets', count(*) FROM rotation_pending_client_secrets
UNION ALL SELECT 'Registered vaults', count(*) FROM registered_vaults
UNION ALL SELECT 'Key Vault connections', count(*) FROM key_vault_connections
UNION ALL SELECT 'exemptions', count(*) FROM exemptions
UNION ALL SELECT 'orphaned client secrets', count(*) FROM orphaned_client_secrets
UNION ALL SELECT 'claim requests ' || status, count(*) FROM claim_requests GROUP BY status
UNION ALL SELECT 'Membership requests ' || status, count(*) FROM membership_requests GROUP BY status
UNION ALL SELECT 'Invitations ' || status, count(*) FROM invitations GROUP BY status
UNION ALL SELECT 'Subscriptions', count(*) FROM subscriptions
UNION ALL SELECT 'Team extra addresses', count(*) FROM team_extra_addresses
UNION ALL SELECT 'Team digest settings', count(*) FROM team_digest_settings
UNION ALL SELECT 'Notes', count(*) FROM notes
UNION ALL SELECT 'audit entries', count(*) FROM audit_entries
ORDER BY 1;
