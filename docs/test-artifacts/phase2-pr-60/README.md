# Phase 2 test evidence — PR #60

These artifacts were recorded on 2026-12-08 against code commit `051551659a41000960322153b27628c8663616a2`, the head of PR #60 before adding this evidence. The evidence-only commit adds no runtime changes. The local environment used Go 1.26.11, PostgreSQL 16 in a disposable database, loopback HTTP services and the repository's saved public-board fixtures. No live provider was contacted.

## Full automated test run

- [Go test results](go-test-results.jsonl) contain the actual `pass`, `fail` and `skip` events from `TEST_DATABASE_URL=… go test -json -p 1 -count=1 -race ./...`. The command exited 0. Output messages are omitted to avoid copying arbitrary log data; package/test identities, timestamps and outcomes are retained.
- Five packages have no test files. `TestAuthorisedPublicBoards` was skipped because the run did not request an authorised live-board validation. `TestCollectorRedactsGeneration` was skipped in this local run because its collector endpoint was not configured. The separate [PR CI run](https://github.com/Karun842002/job-agent/actions/runs/47985615434) passed its collector job and PostgreSQL job; inspect its job logs for the commands and results.
- For behavior-level detail, inspect the fixture-driven [poller CLI tests](../../../cmd/job-agent/poll_integration_test.go), [scheduled discovery CLI tests](../../../cmd/job-agent/discover_integration_test.go), [catalog tests](../../../internal/catalog/ingest_test.go) and [monitor tests](../../../internal/monitor/history_test.go). These include policy modes, failure cases, retry, replay and offline provenance.

## Local connected smoke test

The binaries for `board-mock`, `job-agent`, `cron-wrapper` and `api` were built from the tested commit. A disposable PostgreSQL database was migrated using the repository's migrate image ([migration output](migrations.log)); the [seed SQL](setup.sql) registered a fixture board and the role titles present in the stored Greenhouse fixture. The mock and API listened on loopback. The discovery command ran through the wrapper with an **empty seed registry**; the poller ran twice through the wrapper in mock mode, with its due time reset between runs. An independent monitor ran afterward and exited successfully with [no alert output](monitor-output.jsonl).

- [Discovery invocation history](discovery.jsonl) and [poll invocation history](poll.jsonl) show start, finish and successful exit for the recorded runs.
- [Poller output](poller-output.jsonl) identifies both reads as `source_mode: mock`.
- [Search response](jobs.json) contains three offline fixture jobs, and the [rendered coverage dashboard](dashboard.html) reports the board has never had a live observation.
- [Database summary](database-summary.json) records three jobs, three versions, two snapshots, zero live snapshots and three successful wrapper invocations after replay.

Reproduce with a disposable PostgreSQL database: apply `migrations/` using `migrate`, execute [setup.sql](setup.sql), build the four binaries, start `board-mock` with `testdata/board_snapshots` and `api` on loopback, then run `cron-wrapper` for `discover-companies --once` and twice for `poll-boards --once` with `POLL_SOURCE=mock` and a loopback `POLL_MOCK_URL`. Set `DATABASE_URL` for each process and configure an ephemeral bearer token for the API. Reset `board_poll_schedule.next_due_at` before the second poll, query `/api/v1/jobs?source_class=offline`, `/api/v1/dashboard` and the database counts, and run `discovery-monitor --once`. The concrete flags and configuration are in [CRON.md](../../CRON.md) and [BOARD_MOCK.md](../../BOARD_MOCK.md). The disposable database and processes used for this recording were removed afterward.

## Scope and limitations

This is an end-to-end **offline poller → catalog → API** smoke with the monitor running independently. It is not a full live company-discovery-to-provider journey: the smoke discovery registry was empty, and it did not contact Greenhouse or Ashby. The fixture-based tests exercise real discovery parsing, policy modes and failure handoff through an injected network boundary, including a child process invoking the normal command dispatcher. The previous bounded public-board read is represented by the versioned fixtures; it is not a new live test. Application submission and its duplicate/rate-limit safeguards are outside Phase 2 and were not tested here.
