# GitHub MCP Server access diagnostics

The `doctor` subcommand separates several causes of "permission denied" or
missing-tool behavior without changing GitHub state.

## Run it

For a Personal Access Token:

```sh
export GITHUB_PERSONAL_ACCESS_TOKEN="..."
github-mcp-server doctor
github-mcp-server doctor --repo OWNER/REPOSITORY
github-mcp-server doctor --repo OWNER/REPOSITORY --output json
```

For GitHub App installation authentication, configure the same
`GITHUB_APP_ID`, `GITHUB_APP_INSTALLATION_ID`, and
`GITHUB_APP_PRIVATE_KEY_PATH` values used by the stdio server, then run
`github-mcp-server doctor --repo OWNER/REPOSITORY`.

## What it checks

- Authentication configuration: PAT, GitHub App installation, interactive
  OAuth, or no non-interactive credential.
- Credential validation: PAT and user-based tokens are checked with
  `GET /user`; GitHub App installation tokens are checked with
  `GET /installation/repositories`.
- Classic OAuth scopes, when GitHub returns `X-OAuth-Scopes`. An absent or
  empty scope header is **not** treated as proof of missing permissions:
  fine-grained PATs and GitHub App tokens use resource permissions instead.
- Optional repository visibility and the `pull`, `push`, and `admin`
  permission values returned by `GET /repos/{owner}/{repo}`.
- Server-side restrictions: read-only mode, lockdown mode, enabled toolsets,
  explicitly enabled tools, excluded tools, enabled features, and configured
  OAuth scopes.
- REST API rate-limit remaining, when supplied by GitHub.

## Interpret common results

| Result | Meaning / next check |
|---|---|
| HTTP 401 | Credential rejected, expired, revoked, or malformed |
| HTTP 403 | Check organization SSO, organization policy, rate limits, and the specific resource permission |
| HTTP 404 for a repository | Repository may not exist or may be hidden from this credential |
| Repository visible, `push=false` | Credential can read metadata but does not have repository write access |
| Read-only mode enabled | Write tools are intentionally not registered |
| Tool missing from configured toolsets | Expand the server's `--toolsets` / `GITHUB_TOOLSETS` or explicitly include it with `--tools` |
| Tool appears but operation is denied | Check GitHub token permissions, repository permissions, organization policy, and lockdown restrictions |

Use `github-mcp-server list-scopes --output=json` to inspect the scope
requirements of the tools exposed by the configured inventory. This describes
the server's required scopes; it does not prove that a token has been granted
those scopes.

## Important boundaries

- The command is read-only. It does not create a branch, commit, issue, or
  pull request.
- Interactive OAuth tokens are held by the running stdio process. A separate
  `doctor` process cannot inspect that in-memory token and reports this
  limitation instead of prompting for another login.
- The command cannot inspect MCP-host request headers that may narrow toolsets
  for an individual request.
- The command cannot inspect ChatGPT's connector OAuth grant or repair the
  ChatGPT app's ReConnect/browser setup flow. Those belong to the MCP host and
  its connector authorization layer, not this server process.
- Never paste a token into an issue, chat, log, or shared terminal transcript.
