# db-connector

![db-connector](screenshot.png)

## Configuration

```go
connector, err := dbconnector.InitFromEnv(ctx)
if err != nil {
	log.Fatal(err)
}
defer connector.Close()
```

Or explicit config:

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
| `MaxOpenConns` | `int` | Pool max open connections |
| `MaxIdleConns` | `int` | Pool max idle connections |
| `ConnMaxLifetime` | `time.Duration` | Pool max connection lifetime |

### Environment Variables

| Variable | Purpose |
| --- | --- |
| `DB_DIALECT` | `sqlite`, `postgres`/`postgresql`, or `mysql` |
| `DB_DSN` / `DATABASE_URL` | Connection DSN |
| `DB_DRIVER` | Driver override |
| `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_SSLMODE` | PostgreSQL DSN parts |
| `MYSQL_HOST`, `MYSQL_PORT`, `MYSQL_DATABASE`, `MYSQL_USER`, `MYSQL_PASSWORD` | MySQL DSN parts |
| `DB_MAX_OPEN_CONNS`, `DB_MAX_IDLE_CONNS`, `DB_CONN_MAX_LIFETIME` | Pool settings |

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

## Endpoints & Docker

- `StatusHandler()` — `GET` JSON health/tables (`200` healthy, `503` unhealthy; mounted at `/api/db/status` in demo)
- `make up` / `make down` / `make psql` / `make mysql` / `make adminer` / `make test`
