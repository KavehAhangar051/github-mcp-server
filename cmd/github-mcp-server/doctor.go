package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/github/github-mcp-server/v2/pkg/utils"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type doctorRepoPermissions struct {
	Admin bool `json:"admin"`
	Push  bool `json:"push"`
	Pull  bool `json:"pull"`
}

type doctorReport struct {
	AuthMode                    string                 `json:"auth_mode"`
	Host                        string                 `json:"host"`
	CredentialConfigured        bool                   `json:"credential_configured"`
	CredentialChecked           bool                   `json:"credential_checked"`
	Authenticated               bool                   `json:"authenticated"`
	Login                       string                 `json:"login,omitempty"`
	GrantedScopes               []string               `json:"granted_scopes,omitempty"`
	ScopeHeaderPresent          bool                   `json:"scope_header_present"`
	RateLimitRemaining          string                 `json:"rate_limit_remaining,omitempty"`
	InstallationRepositoryCount int                    `json:"installation_repository_count,omitempty"`
	ReadOnly                    bool                   `json:"read_only"`
	LockdownMode                bool                   `json:"lockdown_mode"`
	EnabledToolsets             []string               `json:"enabled_toolsets,omitempty"`
	EnabledTools                []string               `json:"enabled_tools,omitempty"`
	ExcludedTools               []string               `json:"excluded_tools,omitempty"`
	EnabledFeatures             []string               `json:"enabled_features,omitempty"`
	RequestedOAuthScopes        []string               `json:"requested_oauth_scopes,omitempty"`
	Repo                        string                 `json:"repo,omitempty"`
	RepoVisible                 bool                   `json:"repo_visible"`
	RepoPermissions             *doctorRepoPermissions `json:"repo_permissions,omitempty"`
	Findings                    []string               `json:"findings"`
}

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Diagnose GitHub authentication and repository access",
	Long:  "Inspect configured authentication and, when a non-interactive credential is available, verify it against GitHub. Optionally check repository visibility and permissions with --repo OWNER/NAME. Credentials are never printed. Interactive OAuth tokens are held by the stdio session and cannot be inspected by a separate doctor process.",
	RunE: func(cmd *cobra.Command, _ []string) error {
		repo, _ := cmd.Flags().GetString("repo")
		output, _ := cmd.Flags().GetString("output")
		return runDoctor(repo, output)
	},
}

func init() {
	doctorCmd.Flags().String("repo", "", "Optional repository to check, in OWNER/NAME format")
	doctorCmd.Flags().StringP("output", "o", "text", "Output format: text or json")
	rootCmd.AddCommand(doctorCmd)
}

func runDoctor(repo, output string) error {
	if output != "text" && output != "json" {
		return fmt.Errorf("unsupported output format %q (expected text or json)", output)
	}

	report := doctorReport{Host: viper.GetString("host"), Findings: []string{}}
	report.ReadOnly = viper.GetBool("read-only")
	report.LockdownMode = viper.GetBool("lockdown-mode")
	for key, target := range map[string]*[]string{
		"toolsets":      &report.EnabledToolsets,
		"tools":         &report.EnabledTools,
		"exclude_tools": &report.ExcludedTools,
		"features":      &report.EnabledFeatures,
		"oauth-scopes":  &report.RequestedOAuthScopes,
	} {
		values, err := readDoctorStringSlice(key)
		if err != nil {
			return fmt.Errorf("read %s configuration: %w", key, err)
		}
		*target = values
	}
	if report.Host == "" {
		report.Host = "https://github.com"
	}

	token := viper.GetString("personal_access_token")
	appID := viper.GetString("app-id")
	installationID := viper.GetString("app-installation-id")
	keyPath := viper.GetString("app-private-key-path")
	keyInline := viper.GetString("app-private-key")
	appAuthRequested := appID != "" || installationID != "" || keyPath != "" || keyInline != ""

	switch {
	case token != "":
		report.AuthMode = "personal_access_token"
		report.CredentialConfigured = true
	case appAuthRequested:
		report.AuthMode = "github_app"
		report.CredentialConfigured = true
		provider, err := newGitHubAppTokenProvider(appID, installationID, keyPath, keyInline, viper.GetString("host"))
		if err != nil {
			report.Findings = append(report.Findings, "GitHub App configuration is incomplete or invalid: "+err.Error())
			return writeDoctorReport(report, output)
		}
		token = provider()
	case viper.GetString("oauth-client-id") != "":
		report.AuthMode = "interactive_oauth"
		report.Findings = append(report.Findings, "OAuth is configured, but its token is held by the interactive stdio session and cannot be inspected by this separate command.")
		return writeDoctorReport(report, output)
	default:
		report.AuthMode = "not_configured_or_embedded_oauth"
		report.Findings = append(report.Findings, "No non-interactive credential is configured. This command cannot verify an OAuth client embedded in an official release binary.")
		return writeDoctorReport(report, output)
	}

	if repo != "" {
		parts := strings.Split(repo, "/")
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return fmt.Errorf("invalid --repo value %q (expected OWNER/NAME)", repo)
		}
		report.Repo = parts[0] + "/" + parts[1]
	}

	apiHost, err := utils.NewAPIHost(viper.GetString("host"))
	if err != nil {
		return fmt.Errorf("resolve GitHub API host: %w", err)
	}
	baseURL, err := apiHost.BaseRESTURL(context.Background())
	if err != nil {
		return fmt.Errorf("resolve GitHub REST API URL: %w", err)
	}

	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	report.Host = baseURL.Host
	var checked doctorReport
	if report.AuthMode == "github_app" {
		checked, err = checkGitHubAppAccess(context.Background(), client, baseURL, token, report.Repo)
	} else {
		checked, err = checkGitHubAccess(context.Background(), client, baseURL, token, report.Repo)
	}
	if err != nil {
		return err
	}
	checked = mergeDoctorConfiguration(checked, report)
	return writeDoctorReport(checked, output)
}

func mergeDoctorConfiguration(result, config doctorReport) doctorReport {
	result.AuthMode = config.AuthMode
	result.Host = config.Host
	result.ReadOnly = config.ReadOnly
	result.LockdownMode = config.LockdownMode
	result.EnabledToolsets = config.EnabledToolsets
	result.EnabledTools = config.EnabledTools
	result.ExcludedTools = config.ExcludedTools
	result.EnabledFeatures = config.EnabledFeatures
	result.RequestedOAuthScopes = config.RequestedOAuthScopes
	result.Repo = config.Repo
	return result
}

func readDoctorStringSlice(key string) ([]string, error) {
	if !viper.IsSet(key) {
		return nil, nil
	}
	var values []string
	if err := viper.UnmarshalKey(key, &values); err != nil {
		return nil, err
	}
	return values, nil
}

func checkGitHubAccess(ctx context.Context, client *http.Client, baseURL *url.URL, token, repo string) (doctorReport, error) {
	report := doctorReport{
		Host: baseURL.Host, CredentialConfigured: token != "",
		CredentialChecked: true, Findings: []string{},
	}
	userURL, err := url.JoinPath(baseURL.String(), "user")
	if err != nil {
		return report, fmt.Errorf("build GitHub user endpoint: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userURL, nil)
	if err != nil {
		return report, fmt.Errorf("create GitHub identity request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := client.Do(req)
	if err != nil {
		report.Findings = append(report.Findings, "GitHub identity request failed: "+err.Error())
		return report, nil
	}
	defer resp.Body.Close()

	report.ScopeHeaderPresent = hasHeader(resp.Header, "X-OAuth-Scopes")
	report.GrantedScopes = parseScopeHeader(resp.Header.Get("X-OAuth-Scopes"))
	report.RateLimitRemaining = resp.Header.Get("X-RateLimit-Remaining")

	switch resp.StatusCode {
	case http.StatusOK:
		var identity struct {
			Login string `json:"login"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&identity); err != nil {
			return report, fmt.Errorf("decode GitHub identity response: %w", err)
		}
		report.Authenticated = true
		report.Login = identity.Login
	case http.StatusUnauthorized:
		report.Findings = append(report.Findings, "GitHub rejected the credential (HTTP 401).")
		return report, nil
	case http.StatusForbidden:
		report.Findings = append(report.Findings, "GitHub denied the identity request (HTTP 403). Check organization SSO, policy restrictions, and rate limits.")
		return report, nil
	default:
		report.Findings = append(report.Findings, fmt.Sprintf("GitHub identity endpoint returned HTTP %d.", resp.StatusCode))
		return report, nil
	}

	if !report.ScopeHeaderPresent {
		report.Findings = append(report.Findings, "GitHub did not return X-OAuth-Scopes. Fine-grained PATs and installation tokens may not expose classic OAuth scope names; repository permissions must be checked separately.")
	} else if len(report.GrantedScopes) == 0 {
		report.Findings = append(report.Findings, "The credential is valid, but GitHub reports no classic OAuth scopes. This alone does not prove missing access for fine-grained or installation tokens.")
	}

	if repo == "" {
		return report, nil
	}
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return report, fmt.Errorf("invalid repository %q (expected OWNER/NAME)", repo)
	}
	repoURL, err := url.JoinPath(baseURL.String(), "repos", parts[0], parts[1])
	if err != nil {
		return report, fmt.Errorf("build GitHub repository endpoint: %w", err)
	}
	repoReq, err := http.NewRequestWithContext(ctx, http.MethodGet, repoURL, nil)
	if err != nil {
		return report, fmt.Errorf("create GitHub repository request: %w", err)
	}
	repoReq.Header = req.Header.Clone()

	repoResp, err := client.Do(repoReq)
	if err != nil {
		report.Findings = append(report.Findings, "GitHub repository access request failed: "+err.Error())
		return report, nil
	}
	defer repoResp.Body.Close()

	switch repoResp.StatusCode {
	case http.StatusOK:
		var result struct {
			Permissions *doctorRepoPermissions `json:"permissions"`
		}
		if err := json.NewDecoder(io.LimitReader(repoResp.Body, 1<<20)).Decode(&result); err != nil {
			return report, fmt.Errorf("decode GitHub repository response: %w", err)
		}
		report.RepoVisible = true
		report.RepoPermissions = result.Permissions
	case http.StatusNotFound:
		report.Findings = append(report.Findings, "Repository is missing or not visible to this credential (HTTP 404).")
	case http.StatusForbidden:
		report.Findings = append(report.Findings, "GitHub denied repository access (HTTP 403). Check repository permissions, organization SSO, and organization policies.")
	default:
		report.Findings = append(report.Findings, fmt.Sprintf("GitHub repository endpoint returned HTTP %d.", repoResp.StatusCode))
	}
	return report, nil
}

func checkGitHubAppAccess(ctx context.Context, client *http.Client, baseURL *url.URL, token, repo string) (doctorReport, error) {
	report := doctorReport{
		Host: baseURL.Host, CredentialConfigured: token != "",
		CredentialChecked: true, Findings: []string{},
	}
	installationURL, err := url.JoinPath(baseURL.String(), "installation", "repositories")
	if err != nil {
		return report, fmt.Errorf("build GitHub App installation endpoint: %w", err)
	}
	installationURL += "?per_page=1"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, installationURL, nil)
	if err != nil {
		return report, fmt.Errorf("create GitHub App installation request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := client.Do(req)
	if err != nil {
		report.Findings = append(report.Findings, "GitHub App installation request failed: "+err.Error())
		return report, nil
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		var result struct {
			TotalCount int `json:"total_count"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
			return report, fmt.Errorf("decode GitHub App installation response: %w", err)
		}
		report.Authenticated = true
		report.InstallationRepositoryCount = result.TotalCount
	case http.StatusUnauthorized:
		report.Findings = append(report.Findings, "GitHub rejected the installation credential (HTTP 401).")
		return report, nil
	case http.StatusForbidden:
		report.Findings = append(report.Findings, "GitHub denied the installation repository request (HTTP 403). Check the App installation and its repository permissions.")
		return report, nil
	default:
		report.Findings = append(report.Findings, fmt.Sprintf("GitHub App installation endpoint returned HTTP %d.", resp.StatusCode))
		return report, nil
	}

	if repo == "" {
		return report, nil
	}
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return report, fmt.Errorf("invalid repository %q (expected OWNER/NAME)", repo)
	}
	repoURL, err := url.JoinPath(baseURL.String(), "repos", parts[0], parts[1])
	if err != nil {
		return report, fmt.Errorf("build GitHub repository endpoint: %w", err)
	}
	repoReq, err := http.NewRequestWithContext(ctx, http.MethodGet, repoURL, nil)
	if err != nil {
		return report, fmt.Errorf("create GitHub repository request: %w", err)
	}
	repoReq.Header = req.Header.Clone()
	repoResp, err := client.Do(repoReq)
	if err != nil {
		report.Findings = append(report.Findings, "GitHub repository access request failed: "+err.Error())
		return report, nil
	}
	defer repoResp.Body.Close()
	switch repoResp.StatusCode {
	case http.StatusOK:
		var result struct {
			Permissions *doctorRepoPermissions `json:"permissions"`
		}
		if err := json.NewDecoder(io.LimitReader(repoResp.Body, 1<<20)).Decode(&result); err != nil {
			return report, fmt.Errorf("decode GitHub repository response: %w", err)
		}
		report.RepoVisible = true
		report.RepoPermissions = result.Permissions
	case http.StatusNotFound:
		report.Findings = append(report.Findings, "Repository is missing or not visible to this App installation (HTTP 404).")
	case http.StatusForbidden:
		report.Findings = append(report.Findings, "GitHub denied repository access (HTTP 403). Check the App's repository selection and permissions.")
	default:
		report.Findings = append(report.Findings, fmt.Sprintf("GitHub repository endpoint returned HTTP %d.", repoResp.StatusCode))
	}
	return report, nil
}

func hasHeader(header http.Header, name string) bool {
	_, ok := header[http.CanonicalHeaderKey(name)]
	return ok
}

func parseScopeHeader(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var scopes []string
	for _, scope := range strings.Split(value, ",") {
		scope = strings.TrimSpace(scope)
		if scope == "" {
			continue
		}
		if _, ok := seen[scope]; ok {
			continue
		}
		seen[scope] = struct{}{}
		scopes = append(scopes, scope)
	}
	sort.Strings(scopes)
	return scopes
}

func writeDoctorReport(report doctorReport, output string) error {
	if output == "json" {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	out := os.Stdout
	fmt.Fprintln(out, "GitHub MCP Server access diagnosis")
	fmt.Fprintln(out, "===================================")
	fmt.Fprintf(out, "Host: %s\nAuthentication: %s\nCredential configured: %t\nCredential checked: %t\nAuthenticated: %t\n",
		report.Host, report.AuthMode, report.CredentialConfigured, report.CredentialChecked, report.Authenticated)
	if report.Login != "" {
		fmt.Fprintf(out, "GitHub account: %s\n", report.Login)
	}
	if report.ScopeHeaderPresent {
		fmt.Fprintf(out, "Classic OAuth scopes: %s\n", strings.Join(report.GrantedScopes, ", "))
	}
	if report.RateLimitRemaining != "" {
		fmt.Fprintf(out, "REST rate-limit remaining: %s\n", report.RateLimitRemaining)
	}
	if report.AuthMode == "github_app" {
		fmt.Fprintf(out, "Installation repositories available: %d\n", report.InstallationRepositoryCount)
	}
	fmt.Fprintln(out, "Read-only mode:", report.ReadOnly)
	fmt.Fprintln(out, "Lockdown mode:", report.LockdownMode)
	fmt.Fprintln(out, "Enabled toolsets:", strings.Join(report.EnabledToolsets, ", "))
	fmt.Fprintln(out, "Enabled tools:", strings.Join(report.EnabledTools, ", "))
	fmt.Fprintln(out, "Excluded tools:", strings.Join(report.ExcludedTools, ", "))
	fmt.Fprintln(out, "Enabled features:", strings.Join(report.EnabledFeatures, ", "))
	if len(report.RequestedOAuthScopes) > 0 {
		fmt.Fprintln(out, "Configured OAuth scopes:", strings.Join(report.RequestedOAuthScopes, ", "))
	}
	if report.Repo != "" {
		fmt.Fprintf(out, "Repository: %s\nVisible: %t\n", report.Repo, report.RepoVisible)
		if report.RepoPermissions != nil {
			fmt.Fprintf(out, "Repository permissions: pull=%t push=%t admin=%t\n",
				report.RepoPermissions.Pull, report.RepoPermissions.Push, report.RepoPermissions.Admin)
		}
	}
	for _, finding := range report.Findings {
		fmt.Fprintf(out, "- %s\n", finding)
	}
	return nil
}
