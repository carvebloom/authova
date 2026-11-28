-- Additive organization directory. Existing Apps and persisted credentials are unchanged.
CREATE TABLE "organizations" (
 "id" character varying(36) NOT NULL,
 "app_id" character varying(36) NOT NULL,
 "slug" character varying(63) NOT NULL,
 "name" character varying(200) NOT NULL,
 "status" character varying(24) NOT NULL,
 "config_version" bigint NOT NULL,
 PRIMARY KEY ("id"),
 CONSTRAINT "organizations_app_id_fkey" FOREIGN KEY ("app_id") REFERENCES "apps" ("id") ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT "organizations_status_check" CHECK (status IN ('pending_bootstrap','active','disabled')),
 CONSTRAINT "organizations_version_check" CHECK (config_version > 0),
 CONSTRAINT "organizations_identity_check" CHECK (id <> app_id)
);
CREATE UNIQUE INDEX "organizations_app_id_key" ON "organizations" ("app_id");
CREATE UNIQUE INDEX "organizations_slug_key" ON "organizations" ("slug");
CREATE UNIQUE INDEX "organizations_app_id_id_key" ON "organizations" ("app_id", "id");
CREATE TABLE "organization_members" (
 "app_id" character varying(36) NOT NULL,
 "id" character varying(36) NOT NULL,
 "organization_id" character varying(36) NOT NULL,
 "user_id" character varying(36) NOT NULL,
 "role" character varying(16) NOT NULL,
 "status" character varying(16) NOT NULL,
 "config_version" bigint NOT NULL,
 PRIMARY KEY ("app_id", "id"),
 CONSTRAINT "org_members_org_fkey" FOREIGN KEY ("app_id", "organization_id") REFERENCES "organizations" ("app_id", "id") ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT "org_members_user_fkey" FOREIGN KEY ("app_id", "user_id") REFERENCES "users" ("app_id", "id") ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT "org_members_role_check" CHECK (role IN ('owner','admin','member')),
 CONSTRAINT "org_members_status_check" CHECK (status IN ('active','disabled')),
 CONSTRAINT "org_members_version_check" CHECK (config_version > 0)
);
CREATE UNIQUE INDEX "org_members_user_key" ON "organization_members" ("app_id", "user_id");
CREATE UNIQUE INDEX "org_members_org_id_key" ON "organization_members" ("app_id", "organization_id", "id");
ALTER TABLE organization_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE organization_members FORCE ROW LEVEL SECURITY;
CREATE POLICY app_scope ON organization_members USING (app_id::text = current_setting('authova.app_id',true)) WITH CHECK (app_id::text = current_setting('authova.app_id',true));
CREATE TABLE "organization_client_admissions" (
 "app_id" character varying(36) NOT NULL,
 "id" character varying(36) NOT NULL,
 "organization_id" character varying(36) NOT NULL,
 "member_id" character varying(36) NOT NULL,
 "client_id" character varying(64) NOT NULL,
 "status" character varying(16) NOT NULL,
 "config_version" bigint NOT NULL,
 PRIMARY KEY ("app_id", "id"),
 CONSTRAINT "org_admissions_member_fkey" FOREIGN KEY ("app_id", "organization_id", "member_id") REFERENCES "organization_members" ("app_id", "organization_id", "id") ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT "org_admissions_client_fkey" FOREIGN KEY ("app_id", "client_id") REFERENCES "clients" ("app_id", "client_id") ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT "org_admissions_status_check" CHECK (status IN ('active','revoked')),
 CONSTRAINT "org_admissions_version_check" CHECK (config_version > 0)
);
CREATE UNIQUE INDEX "org_admissions_member_client_key" ON "organization_client_admissions" ("app_id", "member_id", "client_id");
CREATE INDEX "org_admissions_org_member" ON "organization_client_admissions" ("app_id", "organization_id", "member_id");
ALTER TABLE organization_client_admissions ENABLE ROW LEVEL SECURITY;
ALTER TABLE organization_client_admissions FORCE ROW LEVEL SECURITY;
CREATE POLICY app_scope ON organization_client_admissions USING (app_id::text = current_setting('authova.app_id',true)) WITH CHECK (app_id::text = current_setting('authova.app_id',true));
CREATE TABLE "organization_tokens" (
 "app_id" character varying(36) NOT NULL,
 "token_id" character varying(36) NOT NULL,
 "organization_id" character varying(36) NOT NULL,
 "member_id" character varying(36) NOT NULL,
 "admission_id" character varying(36) NOT NULL,
 "organization_version" bigint NOT NULL,
 "member_version" bigint NOT NULL,
 "admission_version" bigint NOT NULL,
 PRIMARY KEY ("app_id", "token_id"),
 CONSTRAINT "org_tokens_token_fkey" FOREIGN KEY ("app_id", "token_id") REFERENCES "access_tokens" ("app_id", "id") ON UPDATE NO ACTION ON DELETE CASCADE,
 CONSTRAINT "org_tokens_member_fkey" FOREIGN KEY ("app_id", "organization_id", "member_id") REFERENCES "organization_members" ("app_id", "organization_id", "id") ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT "org_tokens_admission_fkey" FOREIGN KEY ("app_id", "admission_id") REFERENCES "organization_client_admissions" ("app_id", "id") ON UPDATE NO ACTION ON DELETE NO ACTION
);
CREATE INDEX "org_tokens_org_member" ON "organization_tokens" ("app_id", "organization_id", "member_id");
CREATE INDEX "org_tokens_admission" ON "organization_tokens" ("app_id", "admission_id");
ALTER TABLE organization_tokens ENABLE ROW LEVEL SECURITY;
ALTER TABLE organization_tokens FORCE ROW LEVEL SECURITY;
CREATE POLICY app_scope ON organization_tokens USING (app_id::text = current_setting('authova.app_id',true)) WITH CHECK (app_id::text = current_setting('authova.app_id',true));
