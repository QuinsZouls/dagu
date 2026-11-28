// Copyright (C) 2026 Yota Hamada
// SPDX-License-Identifier: GPL-3.0-or-later

package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/dagucloud/dagu/v2/api/v1"
	"github.com/dagucloud/dagu/v2/internal/cmn/config"
	"github.com/dagucloud/dagu/v2/internal/cmn/masking"
	"github.com/dagucloud/dagu/v2/internal/test"
	"github.com/stretchr/testify/require"
)

// setupAuditTestServer creates a test server with audit enabled.
func setupAuditTestServer(t *testing.T) test.Server {
	t.Helper()
	server := test.SetupServer(t, test.WithConfigMutator(func(cfg *config.Config) {
		cfg.Server.Auth.Mode = config.AuthModeBuiltin
		cfg.Server.Auth.Builtin.Token.Secret = "jwt-secret-key"
		cfg.Server.Auth.Builtin.Token.TTL = 24 * time.Hour
		cfg.Server.Audit.Enabled = true
	}))
	server.Client().Post("/api/v1/auth/setup", api.SetupRequest{
		Username: "admin",
		Password: "adminpass",
	}).ExpectStatus(http.StatusOK).Send(t)
	return server
}

func TestAudit_RequiresManagerOrAbove(t *testing.T) {
	t.Parallel()
	server := setupAuditTestServer(t)
	adminToken := getWebhookAdminToken(t, server)

	// Create users for each role below manager.
	for _, u := range []struct {
		username string
		password string
		role     api.UserRole
	}{
		{"manager-user", "manager1", api.UserRoleManager},
		{"developer-user", "developer1", api.UserRoleDeveloper},
		{"operator-user", "operator1", api.UserRoleOperator},
		{"viewer-user", "viewerpass1", api.UserRoleViewer},
	} {
		server.Client().Post("/api/v1/users", api.CreateUserRequest{
			Username: u.username,
			Password: u.password,
			Role:     u.role,
		}).WithBearerToken(adminToken).ExpectStatus(http.StatusCreated).Send(t)
	}

	login := func(username, password string) string {
		resp := server.Client().Post("/api/v1/auth/login", api.LoginRequest{
			Username: username,
			Password: password,
		}).ExpectStatus(http.StatusOK).Send(t)
		var result api.LoginResponse
		resp.Unmarshal(t, &result)
		return result.Token
	}

	managerToken := login("manager-user", "manager1")
	developerToken := login("developer-user", "developer1")
	operatorToken := login("operator-user", "operator1")
	viewerToken := login("viewer-user", "viewerpass1")

	// Manager can access audit endpoint.
	server.Client().Get("/api/v1/audit").
		WithBearerToken(managerToken).
		ExpectStatus(http.StatusOK).Send(t)

	// Developer, operator, and viewer are forbidden.
	server.Client().Get("/api/v1/audit").
		WithBearerToken(developerToken).
		ExpectStatus(http.StatusForbidden).Send(t)

	server.Client().Get("/api/v1/audit").
		WithBearerToken(operatorToken).
		ExpectStatus(http.StatusForbidden).Send(t)

	server.Client().Get("/api/v1/audit").
		WithBearerToken(viewerToken).
		ExpectStatus(http.StatusForbidden).Send(t)
}

func TestAudit_RecordsEntriesForAdmin(t *testing.T) {
	t.Parallel()
	// Server with audit enabled: entries are recorded on login and the
	// admin can read them back.
	server := setupAuditTestServer(t)
	adminToken := getWebhookAdminToken(t, server)

	resp := server.Client().Get("/api/v1/audit").
		WithBearerToken(adminToken).
		ExpectStatus(http.StatusOK).Send(t)

	var list api.AuditLogsResponse
	resp.Unmarshal(t, &list)
	require.NotEmpty(t, list.Entries, "audit entries must be written")
	foundLogin := false
	for _, entry := range list.Entries {
		if entry.Action == "login" {
			foundLogin = true
		}
	}
	require.True(t, foundLogin, "the admin login must be recorded in the audit log")
}

// TestCommunityMode_ListUsersAndResetPassword verifies that builtin-auth admins
// can list users and reset passwords.
func TestCommunityMode_ListUsersAndResetPassword(t *testing.T) {
	t.Parallel()
	server := setupAuditTestServer(t)
	adminToken := getWebhookAdminToken(t, server)

	// ListUsers should succeed.
	resp := server.Client().Get("/api/v1/users").
		WithBearerToken(adminToken).
		ExpectStatus(http.StatusOK).Send(t)

	var listResult api.UsersListResponse
	resp.Unmarshal(t, &listResult)
	require.NotEmpty(t, listResult.Users, "should have at least the admin user")

	// ResetUserPassword should succeed.
	adminUserID := listResult.Users[0].Id
	const newAdminPass = "newadminpass1"
	server.Client().Post("/api/v1/users/"+adminUserID+"/reset-password", api.ResetPasswordRequest{
		NewPassword: newAdminPass,
	}).WithBearerToken(adminToken).ExpectStatus(http.StatusOK).Send(t)

	// Re-authenticate with the new password — the old token is invalidated.
	resp = server.Client().Post("/api/v1/auth/login", api.LoginRequest{
		Username: "admin",
		Password: newAdminPass,
	}).ExpectStatus(http.StatusOK).Send(t)
	var newLoginResult api.LoginResponse
	resp.Unmarshal(t, &newLoginResult)
	require.NotEmpty(t, newLoginResult.Token)
	freshToken := newLoginResult.Token

	// CreateUser should succeed — there is no gate between the admin and
	// user creation anymore.
	server.Client().Post("/api/v1/users", api.CreateUserRequest{
		Username: "created-without-gate",
		Password: "password123",
		Role:     api.UserRoleViewer,
	}).WithBearerToken(freshToken).ExpectStatus(http.StatusCreated).Send(t)
}

// A failed sign-in is recorded as failed, and the server masks the values
// of the secrets it stores, one created after it started included.
func TestFailedSignInIsMaskedAndFailed(t *testing.T) {
	t.Parallel()
	server := setupAuditTestServer(t)
	adminToken := getWebhookAdminToken(t, server)
	value := "typed-into-the-username-box"
	server.Client().Post("/api/v1/secrets", api.CreateSecretRequest{
		Ref:          "prod/db-password",
		ProviderType: api.CreateSecretRequestProviderTypeDaguManaged,
		Value:        &value,
	}).WithBearerToken(adminToken).ExpectStatus(http.StatusCreated).Send(t)

	server.Client().Post("/api/v1/auth/login", api.LoginRequest{Username: value, Password: "wrong"}).
		ExpectStatus(http.StatusUnauthorized).Send(t)

	var logs api.AuditLogsResponse
	server.Client().Get("/api/v1/audit?category=user&action=login_failed").
		WithBearerToken(adminToken).ExpectStatus(http.StatusOK).Send(t).Unmarshal(t, &logs)
	require.Len(t, logs.Entries, 1)
	require.Equal(t, masking.DefaultMaskString, logs.Entries[0].Username)
	require.NotNil(t, logs.Entries[0].Result)
	require.Equal(t, "failed", *logs.Entries[0].Result)
}
