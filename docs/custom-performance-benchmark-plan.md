# GitHub MCP Performance Benchmark Plan

Status: benchmark design; no baseline numbers recorded yet
Last reviewed: 2026-12-06

## Goal

Find out where time is spent before optimizing. Measure the MCP server separately from GitHub API latency and the AI host's planning/tool-selection time.

## Environment record

For every run, record:

- Git commit SHA and build version
- Go toolchain version and OS/architecture
- Deployment type (stdio, self-hosted Streamable HTTP, or hosted remote)
- Host/region and GitHub Enterprise host if applicable
- Toolsets and exact tools enabled
- Authentication mode (never record the credential)
- Cache state (cold/warm), cache configuration, and memory limit
- Concurrency, request count, and workload dataset
- GitHub rate-limit headers/reset state

## Representative workloads

1. **Repository metadata** — read a repository's basic metadata and default branch.
2. **Repository navigation** — list a scoped tree and retrieve selected file metadata.
3. **Code search** — exact symbol search scoped to one repository.
4. **File retrieval** — retrieve small, medium, and larger text files.
5. **Pull request inspection** — fetch PR metadata, changed files, and diff separately; do not combine large diffs with small metadata in the same measurement.
6. **Actions diagnosis** — list recent workflow runs, inspect failed jobs, and retrieve a bounded tail of relevant logs.
7. **Multi-file change** — push a coherent group of files in a single commit to a disposable test repository/branch only.
8. **Repeated read** — repeat identical eligible GETs to evaluate conditional ETag revalidation and cache memory behavior.

Do not run destructive tests or load tests against the user's production repositories.

## Run matrix

For read-only scenarios, compare:

- cold process / cold cache
- warm process / warm cache
- concurrency 1, 3, and 5 (increase only if rate limits and host capacity allow)
- baseline transport versus candidate transport
- ETag disabled versus enabled, where the path supports it

Start with a small sample to validate instrumentation. Then run at least 30 measured repetitions per scenario for a preliminary comparison; use longer runs only when required and safe. Do not send parallel duplicate writes.

## Metrics

| Metric | Meaning |
| --- | --- |
| P50 / P95 / P99 duration | End-to-end and per-layer latency distributions |
| MCP dispatch duration | Time from accepted tool call to handler completion |
| Upstream REST / GraphQL duration | Time spent waiting for GitHub |
| Connect / TLS duration | New connection setup cost when a connection is created |
| Queue wait / in-flight | Local saturation and concurrency pressure |
| Success / error rate | Correct completion and failure distribution |
| Retry count | Retry behavior and amplification |
| API request count | Number of GitHub API calls per user task |
| Response bytes | Payload size returned to the host |
| Cache hit / 304 / miss | Cache effectiveness and revalidation behavior |
| Memory / CPU | Resource cost under the same workload |
| Context tokens | Tool metadata and responses consumed by the AI host, where measurable |

## Reporting

For each scenario, report the baseline and candidate values side by side. Include sample count and environment. Report absolute values and percentage change; do not use only averages. Mark changes as inconclusive when sample sizes, host conditions, or rate-limit states differ materially.

## Guardrails

- Use a dedicated test repository for write and mutation tests.
- Use mock HTTP/GraphQL clients for deterministic unit and transport tests.
- Use a staging token with minimum required permissions.
- Never include tokens, cookies, private repository contents, or secret values in traces.
- Do not interpret GitHub rate-limit responses as a performance result.
- Stop a run on repeated 429/secondary-rate-limit responses, unexpected writes, or error spikes.
- Avoid tight polling and duplicate dispatches.
