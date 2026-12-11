# Contributing to Aevor Platform

## Getting started

Use Go 1.26.1 (the version in services/api/go.mod and Platform CI), Docker with Compose for local PostgreSQL, and a GitHub OAuth App only if you need interactive login. Follow [the local setup instructions](README.md#run-locally). Keep .env and credentials outside commits; use the checked-in .env.example as a template.

```sh
docker compose -f deployments/docker/docker-compose.yml up -d
cd services/api
go mod download
cp .env.example .env
```

Fill the configuration as described in the README, then run `go run ./cmd/server`. Unit tests do not require an OAuth App, live GitHub, or a live AI provider. Do not point integration tests at production or personal data.

## Repository layout

- `services/api/cmd/server`: composition root, HTTP route registration and startup.
- `services/api/internal/auth` and `internal/users`: sessions, OAuth and encrypted GitHub credentials.
- `services/api/internal/github`: bounded GitHub API access.
- `services/api/internal/repositories`: repository ownership, synchronization, workflow orchestration, stores and migrations.
- `services/api/internal/workspace`, `discovery`, `filtering`, `extraction`, `chunking`, `representation`, `indexing`, `impact`: controlled repository context and analysis.
- `services/api/internal/ai`: the HTTP contract for the separate AI service.
- `services/api/internal/jobs`: background execution and durable job state.
- `services/api/pkg/config` and `pkg/database`: configuration and database initialization.
- `deployments`: Docker Compose and operational scripts.
- `docs`: development notes and [background jobs](docs/background-jobs.md). Read dated notes as historical context, not current guarantees.

## Verification

From services/api, format only changed Go files and use the same validation stages as [Platform CI](.github/workflows/ci.yml):

```sh
gofmt -w path/to/changed_file.go
gofmt -l .
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
go build ./...
```

An opt-in PostgreSQL integration suite uses AEVOR_TEST_DATABASE_DSN. Create a dedicated disposable database whose name ends in _test. Set AEVOR_TEST_DATABASE_DSN in your shell to its connection string and run:

```sh
go test -race ./internal/users ./internal/repositories ./internal/jobs -count=1
```

See [background jobs](docs/background-jobs.md) for the exact job test requirements. Never use a production DSN. Report skipped tests, known pre-existing failures and the actual command results in the PR; do not claim green CI from a partial run.

## Making a change

1. Discuss the issue and proposed scope before broad changes. Create a focused branch from current main.
2. Register a new route in cmd/server only after adding its handler and contract. Validate the request, use authenticated identity and a selected-repository ID, and delegate to the appropriate service.
3. Add behavior in the owning service and use an interface for external clients/stores. Preserve existing bounded operations, timeouts, cancellation and error mapping.
4. Add persistence in the owning package, with an explicit migration and backward compatibility or a documented rollout. Test uniqueness, concurrent updates, and rollback on disposable PostgreSQL when appropriate.
5. Add unit tests using fake clients/stores and HTTP contract tests; cover unauthorized/foreign records, malformed requests, limits and upstream failures. Include integration coverage for database-dependent behavior.
6. Update the relevant documentation and configuration examples. Commit small, meaningful changes, open a PR linked to the issue, and report actual verification evidence.

## Security checklist

- Never commit tokens, keys, private repositories' content, or .env files.
- Do not log request credentials, raw model prompts, raw database errors or user-supplied sensitive values.
- Enforce ownership and authorization in services and handlers. Keep API error bodies generic.
- Limit external API work, file paths, payloads, pagination and execution time.
- Keep proposal, approval, application, validation and publishing distinct; do not bypass explicit user approval.
- Describe migration, config, rollback, cross-service contract and security impact in the PR.

For architecture and product context, see [Aevor/docs](https://github.com/Aevor/docs). For frontend/AI contract changes, coordinate with [Frontend](https://github.com/Aevor/Frontend) and [AI](https://github.com/Aevor/ai).
