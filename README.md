Shared database adapter module for SQLite, PostgreSQL, and MySQL. It isolates driver setup behind one small `Config -> New(config) -> Init(ctx)` API, can configure itself from environment variables, reports connection and table status, and ships its own Docker Compose services and tests.

## Initialize in an app

```go
import (
    "context"
    "log"
    "time"

    dbconnector "github.com/SORNISITH/db-connector"
)

ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()

// Reads DB_DIALECT, DB_DSN (or DATABASE_URL), DB_DRIVER and POSTGRES_*/MYSQL_*.
connector, err := dbconnector.InitFromEnv(ctx)
if err != nil {
    log.Fatal(err)
}
defer connector.Close()

status := connector.Status(ctx)
if !status.Connected || !status.OK {
    log.Fatalf("database unavailable: %s", status.Error)
}
log.Printf("connected to %s (%s), %d tables", status.Dialect, status.Driver, status.TableCount)
```

Or pass an explicit configuration:

```go
connector, err := dbconnector.Open(ctx, dbconnector.Config{
    Dialect: dbconnector.PostgreSQL,
    DSN:     "postgres://nzshare:nzshare@127.0.0.1:5432/nzshare?sslmode=disable",
})
```

SQLite is the default dialect and uses the bundled pure-Go `modernc.org/sqlite`
driver with default DSN `auth.db`. PostgreSQL uses `pgx/v5/stdlib` (driver name
`pgx`); MySQL uses `go-sql-driver/mysql` (driver name `mysql`). Set
`DriverName` to override the registered driver. You can also inject an existing
`*sql.DB` through `Config.DB`; `Close()` leaves injected handles open.

## Environment variables

| Variable | Purpose |
| --- | --- |
| `DB_DIALECT` | `sqlite` (default), `postgres`/`postgresql`, or `mysql`. Inferred from URL schemes when empty. |
| `DB_DSN` / `DATABASE_URL` | Connection string. `mysql://user:pass@host:port/db` URLs are converted to the MySQL driver format automatically. |
| `DB_DRIVER` | Optional `database/sql` driver override. |
| `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_SSLMODE` | Builds a PostgreSQL DSN when no `DB_DSN` is set. |
| `MYSQL_HOST`, `MYSQL_PORT`, `MYSQL_DATABASE`, `MYSQL_USER`, `MYSQL_PASSWORD` | Builds a MySQL DSN when no `DB_DSN` is set. |
| `DB_MAX_OPEN_CONNS`, `DB_MAX_IDLE_CONNS`, `DB_CONN_MAX_LIFETIME` | Optional connection pool settings (`DB_CONN_MAX_LIFETIME` accepts `30s` or seconds). |

## Connection and table status

`connector.Status(ctx)` pings the database and lists user tables in the active
schema. `connector.Tables(ctx)` returns the sorted table names and
`connector.TableExists(ctx, "users")` checks one table. `connector.StatusHandler()`
exposes the same JSON on HTTP: `200` when healthy and `503` when unhealthy.

```json
{
  "connected": true,
  "ok": true,
  "dialect": "sqlite",
  "driver": "sqlite",
  "tables": ["auth_users", "auth_users_identities"],
  "table_count": 2,
  "latency_ms": 0.123,
  "checked_at": "2026-12-16T00:00:00Z"
}
```

## Docker Compose (inside this module)

```bash
cd db-connector
docker compose up -d db      # PostgreSQL on 127.0.0.1:5432
docker compose up -d mysql   # MySQL on 127.0.0.1:3306
docker compose --profile tools up -d  # optional Adminer at 127.0.0.1:8080
```

The same commands are wrapped by the Makefile: `make up`, `make psql`,
`make mysql`, `make adminer`, `make logs`, `make down`, `make reset`
(also deletes the data volumes), and `make test`.

From the workspace root: `docker compose -f db-connector/docker-compose.yml up -d db`.

## Tests

```bash
cd db-connector
go test ./...
# With services running, the Postgres/MySQL integration tests run automatically:
docker compose up -d db mysql
go test ./...
```

SQLite tests always run. PostgreSQL and MySQL integration tests skip when their
local service is unreachable, unless `DB_TEST_POSTGRES_DSN` or
`DB_TEST_MYSQL_DSN` is explicitly set; then failures are reported as test errors.
