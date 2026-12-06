# Custom GitHub MCP Performance Plan

Status: audit and implementation plan
Last reviewed: 2026-12-06

## Scope and safety boundaries

This fork is the independent optimization track. The original ChatGPT GitHub MCP app and its connection remain unchanged. The first custom deployment must run beside the existing integration and must not replace it until functional, security, stability, and performance checks pass.

This document records verified repository facts and proposed work. It does not claim that the server is already faster or that a production deployment exists.

## Source baseline

- Fork: `KavehAhangar051/github-mcp-server`
- Working branch: `custom/performance`
- Branch source: fork `main` at `0f01201313c2858dd127010aa04262747054463c` (2026-12-04)
- Latest stable upstream release observed during this audit: `v2.3.0`, published 2026-11-24; release commit `c6b62954c062b3ad779f4e208716e09cb4a723e0`
- The fork's main branch is newer than that release and includes post-release maintenance, including the MCP Go SDK update from 1.8.0 to 1.9.0 and `golang.org/x/net` from 0.61.0 to 0.63.0. The working branch therefore starts from the newer upstream main rather than intentionally reverting those changes.
- Current module declares Go 1.27.4. The audit workstation reports Go 1.23.2, so the complete Go test/build suite has not been run in this environment.

## Verified implementation observations

1. The upstream server is implemented in Go and already has unit tests, end-to-end tests, tool-schema snapshots, observability packages, and an internal profiler package.
2. Toolsets and individual tool allow-lists are already supported through `--toolsets`, `GITHUB_TOOLSETS`, `--tools`, and `GITHUB_TOOLS`. The official default toolsets are `context`, `repos`, `issues`, `pull_requests`, and `users`. Remote mode also supports request headers such as `X-MCP-Toolsets` and `X-MCP-Tools`.
3. The local stdio path installs an ETag transport for REST GET requests. The existing implementation has bounded LRU storage, response-size and total-memory limits, authorization-scoped cache keys, no-store/Vary safeguards, and 304 revalidation. It deliberately excludes raw content bodies.
4. The hosted HTTP path uses request-scoped dependencies and creates REST/GraphQL client wrappers per request. Those wrappers use the process-wide `http.DefaultTransport`; therefore underlying connection reuse already exists. Reusing a client object alone must not be presented as a guaranteed network-latency improvement.
5. The existing ETag cache is explicitly wired into the long-lived stdio REST client, not the remote HTTP request path. A remote cache is a candidate only after confirming its lifetime, tenant isolation, memory bounds, invalidation semantics, and measurable benefit.
6. The current ChatGPT integration exposes a broad tool surface. The exact set available to a model is host-dependent; the custom deployment should publish a deliberately scoped set rather than blindly enabling every tool.

## Optimization principles

- Measure first. Separate host/planner delay, MCP dispatch/serialization time, GitHub API time, queue wait, and response rendering where possible.
- Prefer fewer, well-described tools and useful existing combined operations over a large set of near-duplicate calls.
- Batch file writes when the operation is naturally one commit. Never combine unrelated writes just to reduce call count.
- Run only independent, read-only requests concurrently. Serialize conflicting writes to the same branch/resource.
- Respect GitHub primary and secondary rate limits. Honor Retry-After and reset headers. Never blindly retry a mutation with an uncertain outcome.
- Keep cache keys isolated by authenticated identity and GitHub host. Never cache mutation results as if they were reads. Do not cache raw file bodies or sensitive data without a separately reviewed design.
- Keep credentials out of source, logs, benchmark output, and commits.
- Preserve upstream security controls, OAuth behavior, scope checks, read-only enforcement, lockdown behavior, and tool-schema compatibility.

## Proposed workstreams

### A. Tool surface and context quality

- Start with the user’s common workflows: repository discovery and inspection, code search, file reads/writes, issues, pull requests, and Actions diagnostics.
- Enable only the toolsets required by a deployment profile. Keep security, organization administration, Copilot automation, discussions, gists, and other specialist areas opt-in.
- Audit tool descriptions and schemas for duplicated responsibilities, overly broad outputs, unclear destructive behavior, and redundant pagination.
- Prefer compact projections and field selection already supported by upstream tools.
- Preserve specialist capabilities as optional profiles; do not permanently remove upstream functionality.

### B. Request path and HTTP transport

- Add timing spans around MCP handler execution and outbound REST, GraphQL, and raw-content requests.
- Record connection reuse, DNS/TLS/connect timing when available from Go HTTP trace hooks, status code, response bytes, retries, and rate-limit state. Do not record Authorization headers or token material.
- Benchmark the existing shared `http.DefaultTransport` before replacing it. If tuning is justified, use one explicitly configured process-wide transport with bounded idle connections, per-host idle connections, idle timeout, TLS handshake timeout, and response-header timeout appropriate to streaming behavior.
- Avoid global mutable transport changes that leak configuration between tenants or GitHub Enterprise hosts.
- Evaluate a long-lived remote ETag cache as a separate experiment. Require per-identity and per-host isolation, bounded LRU memory, conditional GET only, HTTP cache directives, no stale serving, safe 304 header handling, and tests for concurrent access. Compare it to no cache using realistic workloads before enabling it.
- Do not add a generic response cache to GraphQL, raw-content, private, or mutation paths without endpoint-specific correctness guarantees.

### C. Resilience and rate limits

- Normalize errors into authentication, authorization/scope, validation, rate-limit, timeout, upstream-5xx, transport, and unknown-outcome classes.
- Apply bounded exponential backoff with jitter only to retryable operations; obey GitHub reset/Retry-After hints.
- Retry GETs conservatively. For writes, first reconcile remote state after timeouts or unknown outcomes; require idempotency or an explicit safe retry strategy.
- Add per-request deadlines and cancellation propagation. Ensure streaming responses are not broken by overly aggressive server write timeouts.
- Add concurrency limits only after measuring saturation and queueing; expose queue wait and rejection metrics.

### D. Observability and operations

- Export histograms for MCP tool duration and upstream request duration, plus counters for errors, retries, rate-limit responses, cache hit/miss/revalidation, and bytes returned.
- Add trace/correlation IDs across the MCP request and outbound GitHub calls while redacting secrets and sensitive payloads.
- Provide health/readiness checks, graceful shutdown, resource limits, and structured logs.
- Build immutable container images and pin deployments to a release or commit SHA. Keep staging and production credentials separate.
- Retain the existing upstream integration as rollback until the custom instance passes the acceptance checks.

## Implementation order

1. Record baseline measurements and representative request traces.
2. Create a curated toolset profile and compare tool-selection accuracy and context consumption.
3. Add missing observability only where required to locate bottlenecks.
4. Optimize one measured hot path at a time, with tests before implementation.
5. Prototype remote ETag and transport changes behind configuration flags.
6. Run correctness, race, security, and load tests.
7. Deploy beside the existing integration, compare on real tasks, and keep rollback available.

## Acceptance gates

A change is eligible for deployment only when:

- The full upstream test suite and race tests pass on the repository's required Go version.
- Tool schemas remain compatible unless a deliberate schema change is documented and snapshots are updated.
- Authentication, multi-tenant isolation, scope filtering, read-only mode, lockdown, cancellation, and rate-limit behavior pass tests.
- No regression is observed for streaming, large raw-content responses, or write correctness.
- Performance is compared against a recorded baseline using identical workloads and concurrency.
- P50, P95, P99, success rate, error rate, response bytes, API request count, and context consumption are reported; improvements are not claimed without measurements.

## Known limitations

The current ChatGPT App-backed GitHub MCP plugin is not the source code for the hosted service. Changes in this fork cannot fix that plugin's ReConnect UI or change the hosted GitHub MCP service. A separate custom server deployment and a host that can connect to it are required before the fork can become an active replacement.
