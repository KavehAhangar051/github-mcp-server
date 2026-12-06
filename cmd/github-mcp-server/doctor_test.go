package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckGitHubAccessReportsIdentityScopesAndRepositoryPermissions(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v3/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-OAuth-Scopes", "repo, read:org")
		w.Header().Set("X-RateLimit-Remaining", "4999")
		_ = json.NewEncoder(w).Encode(map[string]any{"login": "octocat"})
	})
	mux.HandleFunc("/api/v3/repos/acme/private", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"permissions": map[string]bool{"admin": false, "push": true, "pull": true},
		})
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	baseURL, err := url.Parse(server.URL + "/api/v3/")
	require.NoError(t, err)

	report, err := checkGitHubAccess(context.Background(), server.Client(), baseURL, "test-token", "acme/private")
	require.NoError(t, err)
	assert.True(t, report.Authenticated)
	assert.Equal(t, "octocat", report.Login)
	assert.Equal(t, []string{"repo", "read:org"}, report.GrantedScopes)
	assert.True(t, report.ScopeHeaderPresent)
	assert.Equal(t, "4999", report.RateLimitRemaining)
	assert.True(t, report.RepoVisible)
	require.NotNil(t, report.RepoPermissions)
	assert.True(t, report.RepoPermissions.Push)
	assert.False(t, report.RepoPermissions.Admin)
}

func TestCheckGitHubAccessDistinguishesRejectedCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Bad credentials", http.StatusUnauthorized)
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL + "/")
	require.NoError(t, err)

	report, err := checkGitHubAccess(context.Background(), server.Client(), baseURL, "expired-token", "")
	require.NoError(t, err)
	assert.False(t, report.Authenticated)
	assert.Contains(t, report.Findings, "GitHub rejected the credential (HTTP 401).")
}

func TestCheckGitHubAccessTreatsHiddenRepositoryAsNotVisible(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/user", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"login": "octocat"})
	})
	mux.HandleFunc("/repos/acme/private", func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	baseURL, err := url.Parse(server.URL + "/")
	require.NoError(t, err)

	report, err := checkGitHubAccess(context.Background(), server.Client(), baseURL, "valid-token", "acme/private")
	require.NoError(t, err)
	assert.True(t, report.Authenticated)
	assert.False(t, report.RepoVisible)
	assert.Contains(t, report.Findings, "Repository is missing or not visible to this credential (HTTP 404).")
}

func TestParseScopeHeaderTrimsAndSortsScopes(t *testing.T) {
	assert.Equal(t, []string{"read:org", "repo"}, parseScopeHeader(" repo,read:org, ,repo "))
	assert.Nil(t, parseScopeHeader(""))
}

func TestCheckGitHubAppAccessUsesInstallationScopedEndpoint(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v3/installation/repositories", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"total_count": 17, "repositories": []any{}})
	})
	mux.HandleFunc("/api/v3/repos/acme/private", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"permissions": map[string]bool{"admin": false, "push": true, "pull": true},
		})
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	baseURL, err := url.Parse(server.URL + "/api/v3/")
	require.NoError(t, err)

	report, err := checkGitHubAppAccess(context.Background(), server.Client(), baseURL, "installation-token", "acme/private")
	require.NoError(t, err)
	assert.True(t, report.Authenticated)
	assert.Equal(t, 17, report.InstallationRepositoryCount)
	assert.True(t, report.RepoVisible)
	require.NotNil(t, report.RepoPermissions)
	assert.True(t, report.RepoPermissions.Push)
}

func TestMergeDoctorConfigurationPreservesServerRestrictions(t *testing.T) {
	config := doctorReport{
		AuthMode:             "personal_access_token",
		Host:                 "api.github.com",
		ReadOnly:             true,
		LockdownMode:         true,
		EnabledToolsets:      []string{"repos"},
		EnabledTools:         []string{"get_me"},
		ExcludedTools:        []string{"create_issue"},
		EnabledFeatures:      []string{"example"},
		RequestedOAuthScopes: []string{"repo"},
		Repo:                 "acme/private",
	}
	result := mergeDoctorConfiguration(doctorReport{Authenticated: true, Login: "octocat"}, config)
	assert.True(t, result.Authenticated)
	assert.Equal(t, "octocat", result.Login)
	assert.True(t, result.ReadOnly)
	assert.True(t, result.LockdownMode)
	assert.Equal(t, []string{"repos"}, result.EnabledToolsets)
	assert.Equal(t, []string{"get_me"}, result.EnabledTools)
	assert.Equal(t, []string{"create_issue"}, result.ExcludedTools)
	assert.Equal(t, []string{"example"}, result.EnabledFeatures)
	assert.Equal(t, []string{"repo"}, result.RequestedOAuthScopes)
	assert.Equal(t, "acme/private", result.Repo)
}
