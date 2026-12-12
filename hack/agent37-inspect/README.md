# Read Agent37 inventory and compute usage

Use an API credential from the process environment or point the command at
a local file. Both paths issue read-only requests. No guest starts or wakes.

```sh
go run ./hack/agent37-inspect -env-file /path/to/.env -usage-days 30
```

In the process environment, `AGENT37_API_KEY` takes precedence over
`AGENT37_API_TOKEN`. An explicit file replaces the environment as the credential
source. If both names occur in a file, their nonempty values must agree.

The file reader accepts literal, single-line assignments with optional quotes
or an `export` prefix. It does not evaluate shell expressions, expand variables,
load other settings into the environment or search parent directories. Keep
the file and the resulting billing report private.

The [capability matrix](../../docs/guides/agent37-capabilities.md) explains
the distinction between workspace compute charges and individual Sandbox costs.

## Verification

Run `go test -race ./hack/agent37-inspect` without credentials for the offline
tests. A live read on 12 December 2026 verified authenticated inventory access
and a complete 30-day compute usage response using the token alias. The
receipt contained no guest identifiers. Write access, quota enforcement,
idempotent creation and deletion recovery require separate adapter tests.
