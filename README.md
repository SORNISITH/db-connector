# db-connector: One database connection for Go

**[Example](https://sornisith.github.io/example/db-connector)**

Opens SQLite, PostgreSQL or MySQL from a config or environment variables. It gives you a normal `*sql.DB` to share between modules, and a status handler that shows if the database is healthy.

## Configuration

```go
connector, err := dbconnector.InitFromEnv(ctx)
if err != nil {
	log.Fatal(err)
}
defer connector.Close()
```

Explicit:

```go
connector, err := dbconnector.Open(ctx, dbconnector.Config{
	Dialect:         dbconnector.PostgreSQL, // SQLite, PostgreSQL, MySQL
	DSN:             "postgres://nzshare:nzshare@127.0.0.1:5432/nzshare?sslmode=disable",
	MaxOpenConns:    10,
	MaxIdleConns:    5,
	ConnMaxLifetime: 30 * time.Minute,
})
```

### `dbconnector.Config`

| Field | Type | Default / Notes |
| --- | --- | --- |
| `DB` | `*sql.DB` | Optional existing handle |
| `Dialect` | `Dialect` | `sqlite` (default), `postgres`, `mysql` |
| `DSN` | `string` | Default `"auth.db"` for SQLite |
| `DriverName` | `string` | Optional `database/sql` driver override |
| `MaxOpenConns` | `int` | `10`; SQLite: no limit; `< 0` no limit; your own `DB`: unchanged |
| `MaxIdleConns` | `int` | `5`; SQLite: `2`; your own `DB`: unchanged |
| `ConnMaxLifetime` | `time.Duration` | `30m`; SQLite: no limit; `< 0` no limit; your own `DB`: unchanged |

### Environment Variables

| Variable | Purpose |
| --- | --- |
| `DB_DIALECT` | `sqlite`, `postgres`/`postgresql`, or `mysql` |
| `DB_DSN` / `DATABASE_URL` | Connection DSN |
| `DB_DRIVER` | Driver override |
| `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_SSLMODE` | PostgreSQL DSN parts; `POSTGRES_SSLMODE` default: `disable` in a private network, `require` for other hosts |
| `MYSQL_HOST`, `MYSQL_PORT`, `MYSQL_DATABASE`, `MYSQL_USER`, `MYSQL_PASSWORD` | MySQL DSN parts |
| `DB_MAX_OPEN_CONNS`, `DB_MAX_IDLE_CONNS`, `DB_CONN_MAX_LIFETIME` | Pool settings; a bad value is an error in `Init` |

## Custom

```go
connector, err := dbconnector.Open(ctx, dbconnector.Config{DB: existingDB, Dialect: dbconnector.MySQL})
```

## API

- `dbconnector.InitFromEnv(ctx context.Context) (*Connector, error)`
- `dbconnector.Open(ctx context.Context, config Config) (*Connector, error)`
- `dbconnector.New(config Config) *Connector`
- `dbconnector.ConfigFromEnv() Config`
- `dbconnector.ParseDialect(raw string) (Dialect, error)`
- `(c *Connector) Init(ctx context.Context) error`
- `(c *Connector) Close() error`
- `(c *Connector) Ping(ctx context.Context) error`
- `(c *Connector) Tables(ctx context.Context) ([]string, error)`
- `(c *Connector) TableExists(ctx context.Context, table string) (bool, error)`
- `(c *Connector) Status(ctx context.Context) Status`
- `(c *Connector) StatusHandler() http.Handler`

## Endpoints

| Method | Path | Returns |
| --- | --- | --- |
| `GET` | `/api/db/status` (demo, `StatusHandler()`) | health + tables, `200` / `503`; shows table names, only for admins |

```go
router.GET("/api/db/status", perms.Require("perm", "manage"), gin.WrapH(connector.StatusHandler()))
```

## Docker

```bash
make up | down | psql | mysql | adminer | test
```
