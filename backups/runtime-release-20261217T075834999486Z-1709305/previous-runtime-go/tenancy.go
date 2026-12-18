package main

import (
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
)

// Additive migration: retain existing workspace IDs and encrypted credentials.
const tenantSchema = `
CREATE TABLE IF NOT EXISTS companies(id TEXT PRIMARY KEY,name TEXT NOT NULL,created BIGINT NOT NULL);
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS company_id TEXT;
INSERT INTO companies(id,name,created) SELECT 'company_'||u.id,u.name||' company',extract(epoch from now())::bigint FROM users u WHERE EXISTS(SELECT 1 FROM workspaces w WHERE w.owner=u.id AND w.company_id IS NULL) ON CONFLICT DO NOTHING;
UPDATE workspaces SET company_id='company_'||owner WHERE company_id IS NULL;
ALTER TABLE workspaces ALTER COLUMN company_id SET NOT NULL;
CREATE TABLE IF NOT EXISTS company_members(company_id TEXT NOT NULL REFERENCES companies(id),user_id TEXT NOT NULL REFERENCES users(id),role TEXT NOT NULL CHECK(role IN ('owner','admin','developer','viewer')),PRIMARY KEY(company_id,user_id));
INSERT INTO company_members SELECT DISTINCT company_id,owner,'owner' FROM workspaces WHERE company_id='company_'||owner ON CONFLICT DO NOTHING;
CREATE UNIQUE INDEX IF NOT EXISTS one_super_admin_per_company ON company_members(company_id) WHERE role='owner';
CREATE TABLE IF NOT EXISTS workspace_members(workspace_id TEXT NOT NULL REFERENCES workspaces(id),user_id TEXT NOT NULL REFERENCES users(id),PRIMARY KEY(workspace_id,user_id));
CREATE TABLE IF NOT EXISTS invitations(digest TEXT PRIMARY KEY,company_id TEXT NOT NULL REFERENCES companies(id),email TEXT NOT NULL,role TEXT NOT NULL CHECK(role IN ('admin','developer','viewer')),workspaces TEXT NOT NULL,expires BIGINT NOT NULL,created BIGINT NOT NULL);
CREATE TABLE IF NOT EXISTS config_revisions(checksum TEXT PRIMARY KEY,ciphertext TEXT NOT NULL,created BIGINT NOT NULL);
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS revision TEXT NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS telemetry_pending INT NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS workspaces_company ON workspaces(company_id);
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='workspaces_company_fk') THEN ALTER TABLE workspaces ADD CONSTRAINT workspaces_company_fk FOREIGN KEY(company_id) REFERENCES companies(id); END IF;
END $$;
`

func (a *App) membership(user, ws string) Obj {
	query := `SELECT w.company_id,cm.role FROM workspaces w JOIN company_members cm ON cm.company_id=w.company_id WHERE w.id=$1 AND cm.user_id=$2 AND (cm.role IN ('owner','admin') OR EXISTS(SELECT 1 FROM workspace_members wm WHERE wm.workspace_id=w.id AND wm.user_id=cm.user_id))`
	if a.tx != nil {
		query += " FOR SHARE OF cm,w"
	}
	return a.first(query, ws, user)
}
func requireCompanyAdmin(who Obj) {
	if str(who["role"]) != "owner" && str(who["role"]) != "admin" {
		fail(403, "Company administrator access required")
	}
}
func (a *App) createCompanyAccount(user, email, password, name, ws, wsname, company string) {
	ctx := a.queryContext()
	own := a.tx == nil
	if own {
		tx, e := a.db.Begin(ctx)
		if e != nil {
			panic(e)
		}
		a.tx = tx
		defer func() { tx.Rollback(ctx); a.tx = nil }()
	}

	id := uid("co_")
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO users VALUES($1,$2,$3,$4)", []any{user, email, password, name}},
		{"INSERT INTO companies VALUES($1,$2,$3)", []any{id, required(company, "Company name", 200), seconds()}},
		{"INSERT INTO company_members VALUES($1,$2,'owner')", []any{id, user}},
		{"INSERT INTO workspaces(id,owner,name,company_id) VALUES($1,$2,$3,$4)", []any{ws, user, wsname, id}},
	} {
		a.exec(q.sql, q.args...)
	}
	if own {
		if e := a.tx.Commit(ctx); e != nil {
			panic(e)
		}
	}
}
func (a *App) tenancyAPI(r *http.Request, b, who Obj) (Obj, bool) {
	path := strings.TrimRight(r.URL.Path, "/")
	company := str(who["company_id"])
	user := str(who["user_id"])
	ws := str(who["workspace"])
	switch path {
	case "/api/companies":
		if singleCompany() {
			return Obj{"data": Obj{"items": a.rows("SELECT id,name FROM companies WHERE id=$1", company)}}, true
		}
		if r.Method != "GET" {
			fail(405, "Use GET")
		}
		return Obj{"data": Obj{"items": a.rows("SELECT c.id,c.name,cm.role FROM companies c JOIN company_members cm ON cm.company_id=c.id WHERE cm.user_id=$1 ORDER BY c.name", user)}}, true
	case "/api/company":
		if r.Method == "PUT" {
			requireCompanyAdmin(who)
			a.exec("UPDATE companies SET name=$1 WHERE id=$2", required(b["name"], "Company name", 200), company)
			a.audit(ws, "company.updated", company)
		} else if r.Method != "GET" {
			fail(405, "Use GET or PUT")
		}
		return Obj{"data": Obj{"company": a.first("SELECT id,name,created FROM companies WHERE id=$1", company), "role": who["role"], "service_grants": a.grants(who)}}, true
	case "/api/members":
		requireCompanyAdmin(who)
		if r.Method != "GET" {
			fail(405, "Use GET")
		}
		return Obj{"data": Obj{"items": a.rows("SELECT u.id,u.name,u.email,cm.role,(COALESCE(m.enabled_at,0)>0) AS mfa_enabled FROM company_members cm JOIN users u ON u.id=cm.user_id LEFT JOIN user_mfa m ON m.user_id=u.id WHERE cm.company_id=$1 ORDER BY u.name", company)}}, true
	case "/api/invitations":
		requireCompanyAdmin(who)
		if r.Method == "GET" {
			return Obj{"data": Obj{"items": a.rows("SELECT digest AS id,email,role,expires FROM invitations WHERE company_id=$1 AND expires>$2 ORDER BY created DESC", company, seconds())}}, true
		}
		if r.Method != "POST" {
			fail(405, "Use GET or POST")
		}
		email := strings.ToLower(required(b["email"], "Email", 254))
		if !emailRE.MatchString(email) || strings.ContainsAny(email, " \n") {
			fail(400, "Enter a valid email")
		}
		if a.first("SELECT cm.user_id FROM company_members cm JOIN users u ON u.id=cm.user_id WHERE cm.company_id=$1 AND u.email=$2", company, email)["user_id"] != nil {
			fail(409, "This person is already a company member")
		}
		role := normalizedMemberRole(str(b["role"]))
		if role != "admin" && role != "developer" && role != "viewer" {
			fail(400, "Role must be admin, developer or viewer")
		}
		checkMemberManagement(who, "", role)
		spaces := stringArray(b["workspace_ids"])
		if singleCompany() {
			spaces = []string{ws}
		}
		if role != "admin" && len(spaces) == 0 {
			fail(400, "Select at least one workspace")
		}
		for _, id := range spaces {
			if a.first("SELECT id FROM workspaces WHERE id=$1 AND company_id=$2", id, company)["id"] == nil {
				fail(400, "Workspace does not belong to this company")
			}
		}
		token := uid("froth_invite_")
		a.exec("INSERT INTO invitations VALUES($1,$2,$3,$4,$5,$6,$7)", hash(token), company, email, role, jsonstr(spaces), seconds()+604800, seconds())
		a.audit(ws, "member.invited", email)
		return Obj{"status": 201, "data": Obj{"token": token, "email": email, "expires": seconds() + 604800, "delivery": "Copy the invitation token and share it privately. No email was sent."}}, true
	case "/api/invitations/accept":
		if r.Method != "POST" {
			fail(405, "Use POST")
		}
		// Consumed and membership granted atomically, with the email taken from the authenticated account.
		ctx := r.Context()
		tx, e := a.db.BeginTx(ctx, pgx.TxOptions{})
		if e != nil {
			panic(e)
		}
		defer tx.Rollback(ctx)
		var cid, role, spaces string
		e = tx.QueryRow(ctx, `DELETE FROM invitations WHERE digest=$1 AND expires>$2 AND email=(SELECT email FROM users WHERE id=$3) RETURNING company_id,role,workspaces`, hash(str(b["token"])), seconds(), user).Scan(&cid, &role, &spaces)
		if e == pgx.ErrNoRows {
			fail(400, "Invitation is invalid, expired or belongs to another email")
		}
		if e != nil {
			panic(e)
		}
		if _, e = tx.Exec(ctx, "INSERT INTO company_members VALUES($1,$2,$3) ON CONFLICT DO NOTHING", cid, user, role); e != nil {
			panic(e)
		}
		var ids []string
		decodeJSON(spaces, &ids)
		for _, id := range ids {
			if _, e = tx.Exec(ctx, "INSERT INTO workspace_members VALUES($1,$2) ON CONFLICT DO NOTHING", id, user); e != nil {
				panic(e)
			}
		}
		if e = tx.Commit(ctx); e != nil {
			panic(e)
		}
		a.audit(ws, "invitation.accepted", cid)
		return Obj{"data": Obj{"ok": true, "company_id": cid}}, true
	}
	if strings.HasPrefix(path, "/api/invitations/") && r.Method == "DELETE" {
		requireCompanyAdmin(who)
		id := strings.TrimPrefix(path, "/api/invitations/")
		invitation := a.first("SELECT role,email FROM invitations WHERE company_id=$1 AND digest=$2 FOR UPDATE", company, id)
		if invitation["role"] == nil {
			fail(404, "Invitation not found")
		}
		checkMemberManagement(who, str(invitation["role"]), "")
		a.exec("DELETE FROM invitations WHERE company_id=$1 AND digest=$2", company, id)
		a.audit(ws, "invitation.revoked", str(invitation["email"]))
		return Obj{"data": Obj{"ok": true}}, true
	}
	if strings.HasPrefix(path, "/api/members/") && r.Method == "DELETE" {
		requireCompanyAdmin(who)
		id := strings.TrimPrefix(path, "/api/members/")
		if id == user {
			fail(409, "You cannot remove yourself")
		}
		member := a.first("SELECT role FROM company_members WHERE company_id=$1 AND user_id=$2", company, id)
		if str(member["role"]) == "owner" {
			fail(409, "Company owners cannot be removed")
		}
		if str(who["role"]) != "owner" && str(member["role"]) == "admin" {
			fail(403, "Only the owner can remove an administrator")
		}
		if member["role"] == nil {
			fail(404, "Company member not found")
		}
		ctx := r.Context()
		tx, e := a.db.Begin(ctx)
		if e != nil {
			panic(e)
		}
		defer tx.Rollback(ctx)
		var lockedRole string
		if e = tx.QueryRow(ctx, "SELECT role FROM company_members WHERE company_id=$1 AND user_id=$2 FOR UPDATE", company, id).Scan(&lockedRole); e != nil {
			if e == pgx.ErrNoRows {
				fail(404, "Company member not found")
			}
			panic(e)
		}
		checkMemberManagement(who, lockedRole, "")
		if lockedRole == "owner" {
			fail(409, "Company owners cannot be removed")
		}
		for _, query := range []string{
			"DELETE FROM tokens WHERE user_id=$2 AND workspace IN(SELECT id FROM workspaces WHERE company_id=$1)",
			"DELETE FROM workspace_members WHERE user_id=$2 AND workspace_id IN(SELECT id FROM workspaces WHERE company_id=$1)",
			"DELETE FROM invitations WHERE company_id=$1 AND email=(SELECT email FROM users WHERE id=$2)",
			"DELETE FROM company_members WHERE company_id=$1 AND user_id=$2",
		} {
			if _, e = tx.Exec(ctx, query, company, id); e != nil {
				panic(e)
			}
		}
		if e = tx.Commit(ctx); e != nil {
			panic(e)
		}
		a.audit(ws, "member.removed", id)
		return Obj{"data": Obj{"ok": true}}, true
	}
	return nil, false
}
