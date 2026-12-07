// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"

	"github.com/Musiker15/tuplekit/internal/authz"
)

// Access says which session a route needs.
type Access int

// Access levels.
const (
	// Public routes work without a session (setup, sign-in, metadata).
	Public Access = iota
	// AnySession routes work in every session state, including a pending second factor.
	AnySession
	// Enroll routes work in an active session and while the first second
	// factor is being set up, but not while a second factor is pending.
	Enroll
	// Active routes need a fully signed-in session.
	Active
)

// Route describes one endpoint. The role matrix test walks this table.
type Route struct {
	Method string
	Path   string
	// Op names the action in the audit log.
	Op     string
	Access Access
	// Perm is the instance permission the route needs, if any.
	Perm authz.Permission
	// Reauth requires a passkey or TOTP confirmation within the reauth window.
	Reauth  bool
	Handler HandlerFunc
}

// HandlerFunc handles a request. A returned *Error becomes the response.
type HandlerFunc func(w http.ResponseWriter, r *http.Request, rc *Req) error

// Routes returns every API endpoint.
func (a *API) Routes() []Route {
	const (
		get, post, put, patch, del = http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete
	)
	return []Route{
		{get, "/meta", "meta.get", Public, "", false, a.getMeta},
		{get, "/session", "session.get", Public, "", false, a.getSession},
		{post, "/setup", "setup.complete", Public, "", false, a.postSetup},

		{post, "/auth/login", "auth.login", Public, "", false, a.postLogin},
		{post, "/auth/login/totp", "auth.login_totp", Public, "", false, a.postLoginTOTP},
		{post, "/auth/passkey/begin", "auth.passkey_begin", Public, "", false, a.postPasskeyLoginBegin},
		{post, "/auth/passkey/finish", "auth.passkey_finish", Public, "", false, a.postPasskeyLoginFinish},
		{get, "/auth/oidc/start", "auth.oidc_start", Public, "", false, a.getOIDCStart},
		{get, "/auth/oidc/callback", "auth.oidc_callback", Public, "", false, a.getOIDCCallback},
		{post, "/auth/invite/accept", "auth.invite_accept", Public, "", false, a.postInviteAccept},
		{post, "/auth/logout", "auth.logout", AnySession, "", false, a.postLogout},
		{post, "/auth/reauth/totp", "auth.reauth_totp", AnySession, "", false, a.postReauthTOTP},
		{post, "/auth/reauth/passkey/begin", "auth.reauth_passkey_begin", AnySession, "", false, a.postReauthPasskeyBegin},
		{post, "/auth/reauth/passkey/finish", "auth.reauth_passkey_finish", AnySession, "", false, a.postReauthPasskeyFinish},

		{patch, "/account", "account.update", Active, "", false, a.patchAccount},
		{post, "/account/password", "account.password", Active, "", false, a.postAccountPassword},
		{get, "/account/passkeys", "account.passkeys_list", Enroll, "", false, a.getPasskeys},
		{post, "/account/passkeys/begin", "account.passkey_register_begin", Enroll, "", false, a.postPasskeyRegisterBegin},
		{post, "/account/passkeys/finish", "account.passkey_register_finish", Enroll, "", false, a.postPasskeyRegisterFinish},
		{del, "/account/passkeys/{id}", "account.passkey_delete", Active, "", true, a.deletePasskey},
		{post, "/account/totp/begin", "account.totp_begin", Enroll, "", false, a.postTOTPBegin},
		{post, "/account/totp/enable", "account.totp_enable", Enroll, "", false, a.postTOTPEnable},
		{del, "/account/totp", "account.totp_disable", Active, "", true, a.deleteTOTP},
		{post, "/account/recovery-codes", "account.recovery_codes", Active, "", true, a.postRecoveryCodes},
		{get, "/account/sessions", "account.sessions_list", Active, "", false, a.getSessions},
		{del, "/account/sessions/{id}", "account.session_revoke", Active, "", false, a.deleteSession},

		{get, "/users", "users.list", Active, authz.ManageUsers, false, a.getUsers},
		{post, "/users", "users.create", Active, authz.ManageUsers, true, a.postUser},
		{patch, "/users/{id}", "users.update", Active, authz.ManageUsers, false, a.patchUser},
		{del, "/users/{id}", "users.delete", Active, authz.ManageUsers, true, a.deleteUser},
		{put, "/users/{id}/roles", "users.roles", Active, authz.ManageUsers, true, a.putUserRoles},
		{post, "/users/{id}/invite", "users.invite", Active, authz.ManageUsers, true, a.postUserInvite},
		{post, "/users/{id}/reset-second-factor", "users.reset_second_factor", Active, authz.ManageUsers, true, a.postResetSecondFactor},

		{get, "/connections", "connections.list", Active, "", false, a.getConnections},
		{post, "/connections", "connections.create", Active, authz.ManageConnections, false, a.postConnection},
		{post, "/connections/test", "connections.test_unsaved", Active, authz.ManageConnections, false, a.postConnectionTestUnsaved},
		{get, "/connections/{id}", "connections.get", Active, "", false, a.getConnection},
		{patch, "/connections/{id}", "connections.update", Active, authz.ManageConnections, false, a.patchConnection},
		{del, "/connections/{id}", "connections.delete", Active, authz.ManageConnections, true, a.deleteConnection},
		{post, "/connections/{id}/test", "connections.test", Active, "", false, a.postConnectionTest},
		{put, "/connections/{id}/credentials", "connections.credentials_set", Active, "", false, a.putOwnCredentials},
		{del, "/connections/{id}/credentials", "connections.credentials_delete", Active, "", false, a.deleteOwnCredentials},
		{get, "/connections/{id}/databases", "explore.databases", Active, "", false, a.getDatabases},
		{get, "/connections/{id}/schemas", "explore.schemas", Active, "", false, a.getSchemas},
		{get, "/connections/{id}/objects", "explore.objects", Active, "", false, a.getObjects},
		{get, "/connections/{id}/schema-objects", "explore.schema_objects", Active, "", false, a.getSchemaObjects},
		{get, "/connections/{id}/schema-objects/definition", "explore.schema_object", Active, "", false, a.getSchemaObject},
		{post, "/connections/{id}/schema-objects/drop/preview", "ddl.object_drop_preview", Active, "", false, a.postDropObjectPreview},
		{post, "/connections/{id}/schema-objects/drop/apply", "ddl.object_drop_apply", Active, "", false, a.postDropObjectApply},
		{get, "/connections/{id}/schema-objects/write/options", "explore.definition_options", Active, "", false, a.getDefinitionOptions},
		{post, "/connections/{id}/schema-objects/write/preview", "ddl.definition_preview", Active, "", false, a.postDefinitionPreview},
		{post, "/connections/{id}/schema-objects/write/apply", "ddl.definition_apply", Active, "", false, a.postDefinitionApply},
		{post, "/connections/{id}/schema-objects/action/preview", "ddl.object_action_preview", Active, "", false, a.postObjectActionPreview},
		{post, "/connections/{id}/schema-objects/action/apply", "ddl.object_action_apply", Active, "", false, a.postObjectActionApply},
		{get, "/connections/{id}/extensions", "explore.extensions", Active, "", false, a.getExtensions},
		{post, "/connections/{id}/extensions/preview", "ddl.extension_preview", Active, "", false, a.postExtensionPreview},
		{post, "/connections/{id}/extensions/apply", "ddl.extension_apply", Active, "", false, a.postExtensionApply},
		{get, "/connections/{id}/partitions", "explore.partitions", Active, "", false, a.getPartitions},
		{get, "/connections/{id}/columns", "data.columns", Active, "", false, a.getColumns},
		{post, "/connections/{id}/rows/query", "data.query", Active, "", false, a.postRowsQuery},
		{post, "/connections/{id}/rows/preview", "data.preview", Active, "", false, a.postRowsPreview},
		{post, "/connections/{id}/rows/apply", "data.apply", Active, "", false, a.postRowsApply},
		{get, "/connections/{id}/structure", "structure.get", Active, "", false, a.getStructure},
		{post, "/connections/{id}/ddl/preview", "ddl.preview", Active, "", false, a.postDDLPreview},
		{post, "/connections/{id}/ddl/apply", "ddl.apply", Active, "", false, a.postDDLApply},
		{post, "/connections/{id}/maintenance/preview", "maintenance.preview", Active, "", false, a.postMaintenancePreview},
		{post, "/connections/{id}/maintenance/apply", "maintenance.apply", Active, "", false, a.postMaintenanceApply},
		{get, "/connections/{id}/row-security", "explore.row_security", Active, "", false, a.getRowSecurity},
		{post, "/connections/{id}/row-security/preview", "ddl.row_security_preview", Active, "", false, a.postRowSecurityPreview},
		{post, "/connections/{id}/row-security/apply", "ddl.row_security_apply", Active, "", true, a.postRowSecurityApply},
		{get, "/connections/{id}/export", "data.export", Active, "", false, a.getExport},
		{post, "/connections/{id}/import", "data.import", Active, "", false, a.postImport},
		{get, "/connections/{id}/accounts", "accounts.list", Active, "", false, a.getAccounts},
		{get, "/connections/{id}/accounts/grants", "accounts.grants", Active, "", false, a.getAccountGrants},
		{post, "/connections/{id}/accounts/preview", "accounts.preview", Active, "", false, a.postAccountPreview},
		{post, "/connections/{id}/accounts/apply", "accounts.apply", Active, "", true, a.postAccountApply},
		{get, "/connections/{id}/backups", "backups.list", Active, "", false, a.getBackups},
		{post, "/connections/{id}/backups", "backups.create", Active, "", false, a.postBackup},
		{post, "/connections/{id}/backups/{backup}/cancel", "backups.cancel", Active, "", false, a.postBackupCancel},
		{get, "/connections/{id}/backups/{backup}/download", "backups.download", Active, "", true, a.getBackupDownload},
		{del, "/connections/{id}/backups/{backup}", "backups.delete", Active, "", false, a.deleteBackup},
		{post, "/connections/{id}/backups/{backup}/restore", "backups.restore", Active, "", true, a.postBackupRestore},
		{post, "/connections/{id}/backups/{backup}/test", "backups.test", Active, "", false, a.postBackupTest},
		{put, "/connections/{id}/backup-schedule", "backups.schedule_set", Active, "", false, a.putBackupSchedule},
		{del, "/connections/{id}/backup-schedule", "backups.schedule_delete", Active, "", false, a.deleteBackupSchedule},
		{get, "/connections/{id}/config", "config.get", Active, "", false, a.getConfig},
		{get, "/connections/{id}/config/hba", "config.hba", Active, "", false, a.getHBARules},
		{post, "/connections/{id}/config/preview", "config.preview", Active, "", false, a.postConfigPreview},
		{post, "/connections/{id}/config/apply", "config.apply", Active, "", true, a.postConfigApply},
		{get, "/connections/{id}/server/sessions", "server.sessions", Active, "", false, a.getServerSessions},
		{post, "/connections/{id}/server/sessions/stop", "server.stop", Active, "", false, a.postServerStop},
		{get, "/connections/{id}/server/sizes", "server.sizes", Active, "", false, a.getServerSizes},
		{get, "/connections/{id}/server/statements", "server.statements", Active, "", false, a.getServerStatements},
		{post, "/connections/{id}/sql", "sql.run", Active, "", false, a.postSQL},
		{post, "/connections/{id}/sql/script", "sql.script", Active, "", false, a.postScript},
		{get, "/connections/{id}/completion", "sql.completion", Active, "", false, a.getCompletion},
		{post, "/sql/cancel", "sql.cancel", Active, "", false, a.postSQLCancel},
		{get, "/sql/history", "sql.history_list", Active, "", false, a.getSQLHistory},
		{del, "/sql/history", "sql.history_clear", Active, "", false, a.deleteSQLHistory},
		{get, "/sql/saved", "sql.saved_list", Active, "", false, a.getSavedQueries},
		{post, "/sql/saved", "sql.saved_create", Active, "", false, a.postSavedQuery},
		{put, "/sql/saved/{id}", "sql.saved_update", Active, "", false, a.putSavedQuery},
		{del, "/sql/saved/{id}", "sql.saved_delete", Active, "", false, a.deleteSavedQuery},

		{get, "/audit", "audit.list", Active, authz.ReadAudit, false, a.getAudit},
		{get, "/audit/verify", "audit.verify", Active, authz.ReadAudit, false, a.getAuditVerify},
		{get, "/audit/export", "audit.export", Active, authz.ReadAudit, false, a.getAuditExport},
	}
}
