# Durable index snapshots

Production stores complete metadata-only snapshots in PostgreSQL, scoped to the selected repository UUID. The database transaction compares the previous generation and enforces capacity before atomically replacing the JSONB record. Readers on different instances load committed data directly; deleting a selected repository cascades its index. Existing unit tests use the bounded memory index.

Refresh captures local Git HEAD before and after representation. A different HEAD must be provably descended from the committed revision using bounded local history. Ambiguous shallow or rewritten history fails closed; operators must provide sufficient history or arrange an explicit recovery/reset. The generation fences concurrent publication, including changed worktrees at the same HEAD. It does not make an uncoordinated shared filesystem safe for cross-process writes.

Only metadata Record values are stored; no source text or token fields. A cancelled or failed refresh retains the previous snapshot.

Run the integration test in a disposable PostgreSQL database ending in _test:

```sh
cd services/api
go test -race ./internal/indexing -count=1
```

Set AEVOR_TEST_DATABASE_DSN before running the test. A separate CI workflow provisions a disposable PostgreSQL instance.
