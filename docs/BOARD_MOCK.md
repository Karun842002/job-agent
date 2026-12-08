# Local board fixture mock

Run `go run ./cmd/board-mock` from the repository root. The server listens on
`127.0.0.1:8089`. Use `-addr` to select another loopback IP and port, and
`-fixtures` to locate the saved descriptions. It exposes the Greenhouse
`/v1/boards/greenhouse/jobs` and Ashby `/posting-api/job-board/ashby` endpoints.
Other board identities return 404.

These files contain redacted, truncated historical descriptions from the
approved bounded read. The mock transforms their projected fields into
provider-shaped responses. It synthesizes identifiers and listing status, marks
responses with `X-Job-Agent-Fixture: synthetic-projection`, and does not
represent current listings or a complete board. See
[testdata/board_snapshots/README.md](../testdata/board_snapshots/README.md).
Set `POLL_SOURCE=mock` and `POLL_MOCK_URL=http://127.0.0.1:8089` when
running `job-agent poll-boards --once`. Use `POLL_SOURCE=cached` with
`POLL_CACHE_DIR` for recorded provider-shaped responses, or `POLL_SOURCE=live`
for permitted provider reads. See [CRON.md](CRON.md) for configuration.
