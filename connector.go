// Package dbconnector:
//
//	c, err := dbconnector.Open(ctx, dbconnector.ConfigFromEnv())
//	c, err := dbconnector.Open(ctx, dbconnector.Config{Dialect: dbconnector.PostgreSQL, DSN: "postgres://..."})
//	defer c.Close()
//	r.GET("/api/db/status", perms.Require("perm", "manage"), gin.WrapH(c.StatusHandler()))
package dbconnector

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// Dialect [Public]: SQL database type.
type Dialect = string

const (
	SQLite     Dialect = "sqlite"
	MySQL      Dialect = "mysql"
	PostgreSQL Dialect = "postgres"
)

// DefaultSQLiteDSN [Public]: used when SQLite is selected without a DSN.
const DefaultSQLiteDSN = "auth.db"

var validTableName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// Config [Public]: settings and dependencies.
type Config struct {
	DB              *sql.DB       // existing; nil -> open DSN
	Dialect         Dialect       // "sqlite" (default) | "postgres" | "mysql"
	DSN             string        // "auth.db"
	DriverName      string        // override driver
	MaxOpenConns    int           // 10 (default; SQLite: no limit), < 0 no limit
	MaxIdleConns    int           // 5 (default; SQLite: 2)
	ConnMaxLifetime time.Duration // 30 * time.Minute (default; SQLite: no limit), < 0 no limit
	envErr          error         // bad variables, returned by Init
}

// Status [Public]: result of a database check.
type Status struct {
	Connected  bool      `json:"connected"`
	OK         bool      `json:"ok"`
	Dialect    Dialect   `json:"dialect"`
	Driver     string    `json:"driver"`
	Tables     []string  `json:"tables"`
	TableCount int       `json:"table_count"`
	LatencyMS  float64   `json:"latency_ms"`
	CheckedAt  time.Time `json:"checked_at"`
	Error      string    `json:"error,omitempty"`
}

// Connector [Public]: database connection.
type Connector struct {
	Config
	ownsDB bool
}

// ParseDialect [Public]: checks a dialect name, empty means SQLite.
func ParseDialect(raw string) (Dialect, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "sqlite", "sqlite3":
		return SQLite, nil
	case "mysql", "mariadb":
		return MySQL, nil
	case "postgres", "postgresql", "pg":
		return PostgreSQL, nil
	default:
		return "", fmt.Errorf("db-connector: unsupported dialect %q", raw)
	}
}

// ConfigFromEnv [Public]: builds Config from environment variables.
func ConfigFromEnv() Config {
	dialectText := strings.TrimSpace(os.Getenv("DB_DIALECT"))
	dsn := firstEnv("DB_DSN", "DATABASE_URL")
	if dialectText == "" {
		switch {
		case strings.HasPrefix(dsn, "postgres://"), strings.HasPrefix(dsn, "postgresql://"):
			dialectText = "postgres"
		case strings.HasPrefix(dsn, "mysql://"):
			dialectText = "mysql"
		default:
			dialectText = "sqlite"
		}
	}
	dialect, err := ParseDialect(dialectText)
	if err != nil {
		// Keeps the invalid value for Init to report.
		dialect = Dialect(strings.ToLower(strings.TrimSpace(dialectText)))
	}

	config := Config{
		Dialect:    dialect,
		DSN:        dsn,
		DriverName: strings.TrimSpace(os.Getenv("DB_DRIVER")),
	}
	if config.DSN == "" {
		switch dialect {
		case PostgreSQL:
			host := envOrDefault("POSTGRES_HOST", "127.0.0.1")
			port := envOrDefault("POSTGRES_PORT", "5432")
			user := envOrDefault("POSTGRES_USER", "nzshare")
			password := envOrDefault("POSTGRES_PASSWORD", "nzshare")
			database := envOrDefault("POSTGRES_DB", "nzshare")
			sslmode := envOrDefault("POSTGRES_SSLMODE", map[bool]string{true: "disable", false: "require"}[privateHost(host)])
			u := &url.URL{
				Scheme:   "postgres",
				User:     url.UserPassword(user, password),
				Host:     net.JoinHostPort(host, port),
				Path:     "/" + database,
				RawQuery: url.Values{"sslmode": []string{sslmode}}.Encode(),
			}
			config.DSN = u.String()
		case MySQL:
			host := envOrDefault("MYSQL_HOST", "127.0.0.1")
			port := envOrDefault("MYSQL_PORT", "3306")
			user := envOrDefault("MYSQL_USER", "nzshare")
			password := envOrDefault("MYSQL_PASSWORD", "nzshare")
			database := envOrDefault("MYSQL_DATABASE", "nzshare")
			config.DSN = fmt.Sprintf("%s:%s@tcp(%s)/%s?parseTime=true",
				user, password, net.JoinHostPort(host, port), database)
			if !privateHost(host) {
				config.DSN += "&tls=skip-verify"
			}
		}
	}
	var maxOpenErr, maxIdleErr, lifetimeErr error
	config.MaxOpenConns, maxOpenErr = envPositiveInt("DB_MAX_OPEN_CONNS")
	config.MaxIdleConns, maxIdleErr = envPositiveInt("DB_MAX_IDLE_CONNS")
	if raw := strings.TrimSpace(os.Getenv("DB_CONN_MAX_LIFETIME")); raw != "" {
		if duration, err := time.ParseDuration(raw); err == nil && duration > 0 {
			config.ConnMaxLifetime = duration
		} else if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
			config.ConnMaxLifetime = time.Duration(seconds) * time.Second
		} else {
			lifetimeErr = fmt.Errorf("db-connector: DB_CONN_MAX_LIFETIME must be a positive duration like 30m (got %q)", raw)
		}
	}
	config.envErr = errors.Join(maxOpenErr, maxIdleErr, lifetimeErr)
	return config
}

// New [Public]: creates the connector.
func New(config Config) *Connector {
	return &Connector{Config: config}
}

// Open [Public]: creates the connector and connects.
func Open(ctx context.Context, config Config) (*Connector, error) {
	connector := New(config)
	if err := connector.Init(ctx); err != nil {
		return nil, err
	}
	return connector, nil
}

// InitFromEnv [Public]: connects with settings from environment variables.
func InitFromEnv(ctx context.Context) (*Connector, error) {
	return Open(ctx, ConfigFromEnv())
}

// Init [Public]: opens and checks the connection.
func (c *Connector) Init(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	dialect, err := ParseDialect(string(c.Dialect))
	if err := errors.Join(err, c.envErr); err != nil {
		return err
	}
	driverName := strings.TrimSpace(c.DriverName)
	if driverName == "" {
		switch dialect {
		case SQLite:
			driverName = "sqlite"
		case MySQL:
			driverName = "mysql"
		case PostgreSQL:
			driverName = "pgx"
		}
	}

	if c.DB == nil {
		dsn := strings.TrimSpace(c.DSN)
		if dsn == "" {
			if dialect != SQLite {
				return fmt.Errorf("db-connector: DSN is required for %s", dialect)
			}
			dsn = DefaultSQLiteDSN
		}
		if dialect == SQLite {
			if err := ensureSQLiteDir(dsn); err != nil {
				return fmt.Errorf("db-connector: prepare sqlite path: %w", err)
			}
		}
		if dialect == MySQL {
			normalized, err := normalizeMySQLDSN(dsn)
			if err != nil {
				return err
			}
			dsn = normalized
		}
		openDSN := dsn
		if dialect == SQLite {
			openDSN = sqlitePragmas(dsn)
		}
		db, err := sql.Open(driverName, openDSN)
		if err != nil {
			return fmt.Errorf("db-connector: open %s: %w", driverName, err)
		}
		applyPool(db, poolDefaults(c.Config, dialect))
		// Every connection to a memory database is a new empty one, so only one may exist.
		if dialect == SQLite && (strings.HasPrefix(dsn, ":memory:") || strings.Contains(dsn, "mode=memory")) {
			db.SetMaxOpenConns(1)
			db.SetMaxIdleConns(1)
			db.SetConnMaxLifetime(0)
		}
		if err := db.PingContext(ctx); err != nil {
			_ = db.Close()
			return fmt.Errorf("db-connector: connect %s: %w", dialect, err)
		}
		c.DB = db
		c.DSN = dsn
		c.ownsDB = true
	} else {
		applyPool(c.DB, c.Config)
		if err := c.DB.PingContext(ctx); err != nil {
			return fmt.Errorf("db-connector: connect %s: %w", dialect, err)
		}
	}
	c.Dialect = dialect
	c.DriverName = driverName
	return nil
}

// Close [Public]: closes the connection opened by Connector.
func (c *Connector) Close() error {
	if c == nil || c.DB == nil || !c.ownsDB {
		return nil
	}
	c.ownsDB = false
	return c.DB.Close()
}

// Ping [Public]: verifies the current connection.
func (c *Connector) Ping(ctx context.Context) error {
	if c == nil || c.DB == nil {
		return errors.New("db-connector: call Init before using Connector")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return c.DB.PingContext(ctx)
}

// Tables [Public]: lists user tables in the active schema, sorted by name.
func (c *Connector) Tables(ctx context.Context) ([]string, error) {
	if c == nil || c.DB == nil {
		return nil, errors.New("db-connector: call Init before using Connector")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var query string
	switch c.Dialect {
	case SQLite:
		query = `SELECT name FROM sqlite_master
			WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
			ORDER BY name`
	case PostgreSQL:
		query = `SELECT table_name FROM information_schema.tables
			WHERE table_schema = CURRENT_SCHEMA()
			ORDER BY table_name`
	case MySQL:
		query = `SELECT table_name FROM information_schema.tables
			WHERE table_schema = DATABASE()
			ORDER BY table_name`
	default:
		return nil, fmt.Errorf("db-connector: unsupported dialect %q", c.Dialect)
	}
	rows, err := c.DB.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tables, nil
}

// TableExists [Public]: reports whether a user table with the given name exists.
func (c *Connector) TableExists(ctx context.Context, table string) (bool, error) {
	if c == nil || c.DB == nil {
		return false, errors.New("db-connector: call Init before using Connector")
	}
	if !validTableName.MatchString(table) {
		return false, errors.New("db-connector: table must contain only letters, numbers, and underscores")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var query string
	switch c.Dialect {
	case SQLite:
		query = `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`
	case PostgreSQL:
		query = `SELECT COUNT(*) FROM information_schema.tables
			WHERE table_schema = CURRENT_SCHEMA() AND table_name = $1`
	case MySQL:
		query = `SELECT COUNT(*) FROM information_schema.tables
			WHERE table_schema = DATABASE() AND table_name = ?`
	default:
		return false, fmt.Errorf("db-connector: unsupported dialect %q", c.Dialect)
	}
	var count int
	if err := c.DB.QueryRowContext(ctx, query, table).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// Status [Public]: result of a database check.
func (c *Connector) Status(ctx context.Context) Status {
	status := Status{
		Tables:    []string{},
		CheckedAt: time.Now().UTC(),
	}
	if c == nil || c.DB == nil {
		status.Error = "db-connector: call Init before using Connector"
		return status
	}
	if ctx == nil {
		ctx = context.Background()
	}
	status.Dialect = c.Dialect
	status.Driver = c.DriverName
	start := time.Now()
	if err := c.DB.PingContext(ctx); err != nil {
		status.LatencyMS = float64(time.Since(start).Microseconds()) / 1000
		status.Error = err.Error()
		return status
	}
	status.LatencyMS = float64(time.Since(start).Microseconds()) / 1000
	status.Connected = true
	tables, err := c.Tables(ctx)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.Tables = tables
	status.TableCount = len(tables)
	status.OK = true
	return status
}

// StatusHandler [Public]: serves the current database status as JSON.
func (c *Connector) StatusHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		status := c.Status(ctx)
		w.Header().Set("Content-Type", "application/json")
		if !status.OK {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(status)
	})
}

// poolDefaults [Private]: fills empty pool limits for database servers.
func poolDefaults(config Config, dialect Dialect) Config {
	if dialect == SQLite {
		return config
	}
	config.MaxOpenConns = cmp.Or(config.MaxOpenConns, 10)
	config.MaxIdleConns = cmp.Or(config.MaxIdleConns, 5)
	config.ConnMaxLifetime = cmp.Or(config.ConnMaxLifetime, 30*time.Minute)
	return config
}

// applyPool [Private]: sets the connection pool limits.
func applyPool(db *sql.DB, config Config) {
	if db == nil {
		return
	}
	if config.MaxOpenConns > 0 {
		db.SetMaxOpenConns(config.MaxOpenConns)
	}
	if config.MaxIdleConns > 0 {
		db.SetMaxIdleConns(config.MaxIdleConns)
	}
	if config.ConnMaxLifetime > 0 {
		db.SetConnMaxLifetime(config.ConnMaxLifetime)
	}
}

// normalizeMySQLDSN [Private]: converts a MySQL URL to a driver DSN.
func normalizeMySQLDSN(dsn string) (string, error) {
	if !strings.HasPrefix(dsn, "mysql://") {
		return dsn, nil
	}
	parsed, err := url.Parse(dsn)
	if err != nil {
		return "", fmt.Errorf("db-connector: invalid mysql DSN: %w", err)
	}
	if parsed.Host == "" {
		return "", errors.New("db-connector: mysql URL requires a host")
	}
	host := parsed.Host
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, "3306")
	}
	userInfo := ""
	if parsed.User != nil {
		userInfo = parsed.User.Username()
		if password, ok := parsed.User.Password(); ok {
			userInfo += ":" + password
		}
	}
	database := strings.TrimPrefix(parsed.Path, "/")
	normalized := fmt.Sprintf("%s@tcp(%s)/%s", userInfo, host, database)
	if parsed.RawQuery != "" {
		params := strings.Split(parsed.RawQuery, "&")
		for i, param := range params {
			params[i] = mysqlTLS(param)
		}
		normalized += "?" + strings.Join(params, "&")
	}
	return normalized, nil
}

// mysqlTLS [Private]: changes ssl-mode of a MySQL URL to the name the Go driver knows.
func mysqlTLS(param string) string {
	name, value, _ := strings.Cut(param, "=")
	if name != "ssl-mode" && name != "sslmode" {
		return param
	}
	switch strings.ToUpper(value) {
	case "DISABLED", "DISABLE":
		return "tls=false"
	case "PREFERRED", "PREFER":
		return "tls=preferred"
	case "REQUIRED", "REQUIRE":
		return "tls=skip-verify"
	default:
		return "tls=true"
	}
}

// privateHost [Private]: reports whether a host is this computer or in a private network.
func privateHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return !strings.Contains(host, ".") || strings.HasPrefix(host, "/") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal")
}

// sqlitePragmas [Private]: adds the default SQLite settings to the DSN.
func sqlitePragmas(dsn string) string {
	if strings.Contains(dsn, "_pragma=busy_timeout") {
		return dsn
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	return dsn + separator + "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate"
}

// ensureSQLiteDir [Private]: creates the folder and the SQLite file, only for this system user.
func ensureSQLiteDir(dsn string) error {
	path := dsn
	if index := strings.IndexByte(path, '?'); index >= 0 {
		path = path[:index]
	}
	lower := strings.ToLower(path)
	if path == "" || lower == ":memory:" || strings.HasPrefix(lower, "file:") {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}

// firstEnv [Private]: returns the first variable that is set.
func firstEnv(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

// envOrDefault [Private]: reads a variable or returns the default.
func envOrDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

// envPositiveInt [Private]: reads a positive number.
func envPositiveInt(name string) (int, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("db-connector: %s must be a positive number (got %q)", name, raw)
	}
	return value, nil
}
