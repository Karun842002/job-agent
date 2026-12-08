# Cron entry points

Build the command with `go build -o /path/to/job-agent ./cmd/job-agent`.
The discovery, polling and monitor commands use PostgreSQL without a fixture.
Configure source permissions and tier policies before installing the examples.

For offline verification, pass `--fixture /path/to/fixture.json` after
`--once`. The JSON object accepts a `companies` array, an `as_of` RFC 3339
timestamp, `max_age_seconds`, and a `runs` array with `job`, `outcome`,
and `finished_at` fields. The synthetic monitor checks for a recent successful
discovery and polling run. These fixture checks perform no network access and
are not a production run-history monitor.

Schedules and paths must be configured for the deployment. Discovery and polling
run independently from the monitor. Use the wrapper below to record producer
history for the independent monitor.

## Invocation wrapper

Build `go build -o /path/to/cron-wrapper ./cmd/cron-wrapper`, apply the current
migrations, and provide `DATABASE_URL` to cron through its deployment's secret
configuration. For example:

```cron
*/10 * * * * /path/to/cron-wrapper -job poll-boards -log /private/path/poll.jsonl -- /path/to/job-agent poll-boards --once
*/10 * * * * /path/to/cron-wrapper -job discover-companies -log /private/path/discovery.jsonl -- /path/to/job-agent discover-companies --once
*/10 * * * * /path/to/job-agent discovery-monitor --once
```

The wrapper records a running invocation in PostgreSQL before starting the child
and writes start and finish events to an owner-only JSONL file. The database
record remains `RUNNING` if the wrapper or host stops before recording the
finish, allowing the independent monitor to detect a stuck invocation. A child
failure is recorded and its exit status is returned. If the history store or log
is unavailable, the wrapper reports an error. The logged scheduled time is the
observed start time because cron does not supply its intended tick time.

## Company discovery

`job-agent discover-companies --once` processes up to 100 registered seeds per
tick with the existing company-tier and source permissions. A durable cursor
rotates through the registry, and a PostgreSQL advisory lock prevents overlap.
Individual failures are logged by seed ID without URLs and do not prevent
other seeds from progressing. Failed seeds are retried on a later rotation.
Dynamic or blocked sites follow the existing browser-exception handoff. This
command never invokes a browser or model.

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

## Discovery monitor

Run `job-agent discovery-monitor --once` independently of the poller and
scheduled discovery command. It reads PostgreSQL history and emits newly raised
or cooldown-expired alerts as JSON lines. Alert state is also retained in
`monitor_alerts`, including owner, action and runbook. An outbox retains alerts
when output fails and retries them on the next run. A crash after output but
before the delivery record commits can repeat an alert. A separate scheduler is
required so missed producer runs are detectable.

`MONITOR_CRON_INTERVAL`, `MONITOR_CRON_MAX_AGE`, `MONITOR_BOARD_MAX_AGE`, and
`MONITOR_ALERT_COOLDOWN` accept positive Go durations. Their defaults are ten
minutes, 30 minutes, two hours, and one hour respectively.
`MONITOR_FAILURE_THRESHOLD` is a positive integer and
defaults to three. Cached and mock snapshots do not satisfy live freshness.
For a board with no live observation, freshness is measured from when its poll
schedule was created; replaying offline snapshots does not restart that clock.
Empty and coverage-drop alerts require two low live snapshots against at least
three earlier live observations. The current coverage-drop threshold is half
the average of the preceding three snapshots.

After reviewing a dead-lettered board, use `go run ./cmd/admin boards retry --id
ID` to requeue it. The action records an audit event. The next read still
requires the current source and tier policy to allow it.
