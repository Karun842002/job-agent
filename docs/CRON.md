# Cron entry points

Build the command with `go build -o /path/to/job-agent ./cmd/job-agent`.
The `poll-boards` command uses PostgreSQL and the configured source without a
fixture. Production company discovery and monitoring are still pending. Do not
install the examples until the corresponding commands are complete and configured.

For offline verification, pass `--fixture /path/to/fixture.json` after
`--once`. The JSON object accepts a `companies` array, an `as_of` RFC 3339
timestamp, `max_age_seconds`, and a `runs` array with `job`, `outcome`,
and `finished_at` fields. The synthetic monitor checks for a recent successful
discovery and polling run. These fixture checks perform no network access and
are not a production run-history monitor.

For Linux or WSL with a running cron service, example entries are:

```cron
*/10 * * * * /path/to/job-agent discover-companies --once
*/10 * * * * /path/to/job-agent poll-boards --once
*/10 * * * * /path/to/job-agent discovery-monitor --once
```

Schedules and paths must be configured for the deployment. Discovery and polling
run independently from the monitor. See the specification §9.1 for run history,
concurrency, monitoring and alerting requirements.

## Invocation wrapper

Build `go build -o /path/to/cron-wrapper ./cmd/cron-wrapper`, apply the current
migrations, and provide `DATABASE_URL` to cron through its deployment's secret
configuration. For example, once the production poller is implemented:

```cron
*/10 * * * * /path/to/cron-wrapper -job poll-boards -log /private/path/poll.jsonl -- /path/to/job-agent poll-boards --once
```

The wrapper records a running invocation in PostgreSQL before starting the child
and writes start and finish events to an owner-only JSONL file. The database
record remains `RUNNING` if the wrapper or host stops before recording the
finish, allowing the independent monitor to detect a stuck invocation. A child
failure is recorded and its exit status is returned. If the history store or log
is unavailable, the wrapper reports an error. The logged scheduled time is the
observed start time because cron does not supply its intended tick time.

## Poller source selection

Set `POLL_SOURCE` to `mock`, `cached`, or `live`. Mock requires
`POLL_MOCK_URL` pointing to a loopback fixture server. Cached requires
`POLL_CACHE_DIR` with provider response files at `<provider>/<board-key>.json`.
Live uses the provider APIs and checks the stored provider and board source
permissions. The command also requires `DATABASE_URL`. Each mode enforces the
board tier policy. Mock and cached runs retain non-live provenance.

The current defaults are four workers, at most 100 boards per tick, a two-minute
lease, one second between live provider requests, and a 30-minute poll interval
when the company tier has no `poll_interval` setting. Provider and tier
configuration should be reviewed before scheduling live polling.

Review dead-lettered boards with `go run ./cmd/admin boards failures`.
The command returns up to 100 records ordered by board ID. Pass `--after ID`
to retrieve the next page. Review the source and tier policy before retrying.

After polling, the command processes up to 100 pending stored snapshots into the
catalog under the current board and per-job policy. It retries pending snapshots
on later ticks. Set `CATALOG_CLOSURE_GRACE` to a positive Go duration to change
the default 24-hour closure grace. Closure also requires at least two complete
live snapshots in which the job is absent. This is a vacancy-state grace period,
not a data-retention setting.
