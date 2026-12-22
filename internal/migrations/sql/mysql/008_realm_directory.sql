-- Filled under the migration lock from the authenticated account envelope.
-- Never expose a credential-bearing fallback if the projection is missing.
ALTER TABLE users ADD COLUMN directory_payload blob NULL;

-- Keep one issuer per realm. Each client with grants belongs to exactly one
-- organization, including revoked grants. Preserve all historical bindings.
ALTER TABLE organizations DROP INDEX organizations_app_id_key;
ALTER TABLE organization_members
 ADD UNIQUE INDEX uk_member_realm_user_org (app_id,user_id,organization_id),
 DROP INDEX org_members_user_key;
ALTER TABLE clients
 ADD COLUMN organization_id varchar(36) NULL,
 ADD UNIQUE INDEX uk_client_org (app_id,organization_id,client_id),
 ADD CONSTRAINT fk_client_org FOREIGN KEY (app_id,organization_id)
 REFERENCES organizations(app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;
UPDATE clients c JOIN organization_client_admissions g ON g.app_id=c.app_id AND g.client_id=c.client_id
 SET c.organization_id=g.organization_id;
ALTER TABLE organization_client_admissions
 DROP FOREIGN KEY org_admissions_client_fkey,
 ADD INDEX idx_admission_client_org (app_id,organization_id,client_id),
 ADD CONSTRAINT fk_admission_client_org FOREIGN KEY (app_id,organization_id,client_id)
 REFERENCES clients(app_id,organization_id,client_id) ON DELETE NO ACTION ON UPDATE NO ACTION;
ALTER TABLE organization_client_admissions DROP INDEX org_admissions_client_fkey;
