# Custom GitHub MCP Source Audit

Last reviewed: 2026-12-06
Audited revision: `custom/performance` at `5c2416cb118c832f0e3694fd2864ef6745efba4d` (docs-only audit commit)

## Findings confirmed from source

### 1. Default metrics are no-op in both server modes

- `internal/ghmcp/server.go` creates its stdio dependency bundle using `observability.NewExporters(cfg.Logger, metrics.NewNoopMetrics())`.
- `pkg/http/server.go` creates its HTTP dependency bundle using `observability.NewExporters(logger, metrics.NewNoopMetrics())`.
- The metrics interface supports counters, increments, distributions, duration distributions, and tag enrichment. The repository's built-in implementation inspected here is the no-op sink.
- Consequence: metrics hooks can be called by handlers, but the default server wiring discards them. There is no useful built-in operational view of per-tool or upstream latency from these defaults.

**Priority:** high. Add a real, bounded metrics implementation for the custom deployment and wire it explicitly. Keep the no-op sink as the default or an opt-out where privacy/overhead requires it. Expose only low-cardinality dimensions; never label by raw repository name, user login, token, URL, or file path.

### 2. A profiler utility exists, but it is not visibly wired into startup

- `internal/profiler/profiler.go` offers function timing and heap-allocation sampling and checks `GITHUB_MCP_PROFILING_ENABLED`.
- The inspected command entrypoint (`cmd/github-mcp-server/main.go`) does not import or initialize the profiler.
- The inspected stdio and HTTP startup paths also do not initialize it.
- The profiler reports a single duration and before/after heap allocation delta; it does not itself provide P50/P95/P99 histograms or outbound network phase timing.

**Priority:** medium. Do not simply wrap every request with `runtime.ReadMemStats`. First add lightweight request-duration instrumentation and outbound HTTP trace timing. Use allocation profiling selectively in controlled benchmarks.

### 3. ETag transport already has careful safety tests

The existing `pkg/http/transport/etag.go` and `etag_test.go` cover conditional GET revalidation, 304 response reconstruction, live rate-limit headers, authorization-token isolation, GET-only behavior, oversized-body streaming, bounded cache memory, LRU eviction, and `Cache-Control: no-store` / `Vary: *` safeguards.

**Priority:** do not replace this implementation. Reuse its design for a remote HTTP experiment only after proving that a bounded cache has a long enough lifetime and cannot cross user/tenant boundaries.

### 4. Remote HTTP clients are request-scoped, but connection pooling already exists underneath

- `pkg/github/dependencies.go` creates REST/GraphQL client wrappers using request-specific token context.
- These wrappers use the shared process-level `http.DefaultTransport`, which already owns Go's connection pool.
- This means the per-request client object construction is not equivalent to opening a new TCP/TLS connection for every request.

**Priority:** measure connection reuse and request construction overhead before changing the transport architecture. Preserve per-request credential isolation and configured-host redirect restrictions.

### 5. Tool selection can reduce exposure without deleting capabilities

The upstream server already supports toolset and exact-tool filtering. The documented default toolsets are `context`, `repos`, `issues`, `pull_requests`, and `users`; other capabilities can be enabled as deployment profiles require.

**Priority:** publish a general-purpose profile and narrower profiles (read-only, repository development, CI diagnostics, security review). Keep write tools available only in profiles that need them and preserve server-side authorization.

### 6. Automated Go verification is defined in the repository

- `.github/workflows/go.yml` runs `script/test` and builds `./cmd/github-mcp-server` on pushes and pull requests across Linux, Windows, and macOS.
- `script/test` runs `go test -race ./...`.
- The module requires Go 1.27.4. The environment used for this audit has Go 1.23.2; local build and race tests were therefore not run.
- The workflow files are present in the fork. The GitHub Actions listing API returned zero workflows during this audit, so a completed remote CI run has not been verified.

## First implementation candidate

Implement a low-cardinality in-process metrics sink for the custom HTTP deployment, expose it through a separate protected/loopback-only metrics endpoint, and instrument:
- MCP method/tool execution duration
- outbound REST, GraphQL, and raw request duration/status/response bytes
- rate-limit responses and retry count
- ETag hit/miss/revalidation (where enabled)
- in-flight requests and queue wait

The endpoint must not be exposed publicly without an explicit deployment security configuration. Metrics must not contain secrets, request bodies, raw paths, repository names, user identities, or token-derived labels.

Before building the endpoint, decide and document the deployment's authentication/network boundary. Prefer a private scrape target or an authenticated metrics route. Test concurrent access, bounded cardinality, no secret leakage, shutdown, and streaming behavior.

This candidate is a proposal based on the source audit, not an implemented feature.


## Access diagnostics implementation

The `custom/performance` branch now includes a read-only `doctor` command
(`github-mcp-server doctor`) for separating server-side restrictions from
GitHub credential and repository access failures.

It reports configured toolsets/tools/exclusions, read-only and lockdown flags,
enabled features, configured OAuth scopes, and (when a non-interactive
credential is available) validates GitHub access. PAT and OAuth user-token
checks use `GET /user`; GitHub App installation tokens use
`GET /installation/repositories` instead, because installation tokens are
not interchangeable with user tokens. An optional `--repo OWNER/NAME` checks
repository visibility and the permission fields returned by GitHub.

The command never prints credentials and never performs writes. It cannot
inspect a token held inside a separate interactive stdio process, remote
request headers supplied by an MCP host, or the host application's OAuth
grant. Those boundaries are documented in [Access diagnostics](access-doctor.md).

Verification limitation: this environment has Go 1.23.2 while the repository
declares Go 1.27.4. The new Go tests have been committed but have not been
executed here. The repository's Actions API currently returns zero workflows
for this fork, so no remote CI result is available to substitute for local
execution.
