package dbconnector

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSQLiteInitStatusAndTables(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "nested", "test.db")
	connector := New(Config{Dialect: SQLite, DSN: dsn})
	if err := connector.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = connector.Close() }()

	if connector.Dialect != SQLite || connector.DriverName != "sqlite" || connector.DSN != dsn {
		t.Fatalf("unexpected connector fields: %+v", connector)
	}
	if err := connector.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	for _, statement := range []string{
		`CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE TABLE audit_log (id INTEGER PRIMARY KEY)`,
	} {
		if _, err := connector.DB.ExecContext(ctx, statement); err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	tables, err := connector.Tables(ctx)
	if err != nil {
		t.Fatalf("Tables: %v", err)
	}
	wantTables := []string{"audit_log", "widgets"}
	if !reflect.DeepEqual(tables, wantTables) {
		t.Fatalf("Tables = %v, want %v", tables, wantTables)
	}

	for _, test := range []struct {
		table string
		want  bool
	}{
		{"widgets", true},
		{"audit_log", true},
		{"missing", false},
	} {
		got, err := connector.TableExists(ctx, test.table)
		if err != nil {
			t.Fatalf("TableExists(%q): %v", test.table, err)
		}
		if got != test.want {
			t.Fatalf("TableExists(%q) = %v, want %v", test.table, got, test.want)
		}
	}
	if _, err := connector.TableExists(ctx, "bad-table"); err == nil {
		t.Fatal("expected invalid table name to fail")
	}

	status := connector.Status(ctx)
	if !status.Connected || !status.OK {
		t.Fatalf("expected connected status, got %+v", status)
	}
	if status.Dialect != SQLite || status.Driver != "sqlite" {
		t.Fatalf("unexpected status dialect/driver: %+v", status)
	}
	if status.TableCount != len(wantTables) || !reflect.DeepEqual(status.Tables, wantTables) {
		t.Fatalf("unexpected status tables: %+v", status)
	}
	if status.Error != "" || status.CheckedAt.IsZero() || status.LatencyMS < 0 {
		t.Fatalf("unexpected status metadata: %+v", status)
	}

	recorder := httptest.NewRecorder()
	connector.StatusHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/db/status", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status handler code = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("content type = %q", contentType)
	}
	var decoded Status
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !decoded.Connected || decoded.TableCount != len(wantTables) {
		t.Fatalf("unexpected decoded status: %+v", decoded)
	}

	recorder = httptest.NewRecorder()
	connector.StatusHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/db/status", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status handler code = %d", recorder.Code)
	}
}

func TestSQLitePragmasApplied(t *testing.T) {
	ctx := context.Background()
	connector := New(Config{Dialect: SQLite, DSN: filepath.Join(t.TempDir(), "pragmas.db")})
	if err := connector.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = connector.Close() }()

	var busyTimeout int
	if err := connector.DB.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", busyTimeout)
	}
	var journalMode string
	if err := connector.DB.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("read journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}
}

func TestCloseAndUnhealthyStatus(t *testing.T) {
	ctx := context.Background()
	connector := New(Config{Dialect: SQLite, DSN: filepath.Join(t.TempDir(), "close.db")})
	if err := connector.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := connector.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := connector.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := connector.Ping(ctx); err == nil {
		t.Fatal("expected Ping to fail after Close")
	}
	status := connector.Status(ctx)
	if status.Connected || status.OK || status.Error == "" {
		t.Fatalf("expected disconnected status after Close, got %+v", status)
	}
	recorder := httptest.NewRecorder()
	connector.StatusHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/db/status", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("closed status handler code = %d", recorder.Code)
	}
}

func TestExternalDBAndUninitializedConnector(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "external.db"))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `CREATE TABLE external_table (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	connector := New(Config{DB: db, Dialect: SQLite})
	if err := connector.Init(ctx); err != nil {
		t.Fatalf("Init with external DB: %v", err)
	}
	exists, err := connector.TableExists(ctx, "external_table")
	if err != nil || !exists {
		t.Fatalf("TableExists = %v, %v", exists, err)
	}
	if err := connector.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("external DB should remain open after Close: %v", err)
	}

	var zero Connector
	if err := zero.Ping(ctx); err == nil || !strings.Contains(err.Error(), "Init") {
		t.Fatalf("unexpected Ping error: %v", err)
	}
	if _, err := zero.Tables(ctx); err == nil || !strings.Contains(err.Error(), "Init") {
		t.Fatalf("unexpected Tables error: %v", err)
	}
	if _, err := zero.TableExists(ctx, "anything"); err == nil || !strings.Contains(err.Error(), "Init") {
		t.Fatalf("unexpected TableExists error: %v", err)
	}
	status := zero.Status(ctx)
	if status.Connected || status.OK || status.Error == "" || status.Tables == nil {
		t.Fatalf("unexpected zero connector status: %+v", status)
	}
	if err := zero.Close(); err != nil {
		t.Fatalf("zero Close: %v", err)
	}
}

func TestConfigFromEnvAndInitFromEnv(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "env.db")
	setEnv(t, map[string]string{
		"DB_DIALECT":           "sqlite",
		"DB_DSN":               dsn,
		"DATABASE_URL":         "",
		"DB_DRIVER":            "",
		"DB_MAX_OPEN_CONNS":    "7",
		"DB_MAX_IDLE_CONNS":    "3",
		"DB_CONN_MAX_LIFETIME": "45s",
	})
	config := ConfigFromEnv()
	if config.Dialect != SQLite || config.DSN != dsn {
		t.Fatalf("unexpected env config: %+v", config)
	}
	if config.MaxOpenConns != 7 || config.MaxIdleConns != 3 || config.ConnMaxLifetime != 45*time.Second {
		t.Fatalf("unexpected env pool config: %+v", config)
	}
	connector, err := InitFromEnv(context.Background())
	if err != nil {
		t.Fatalf("InitFromEnv: %v", err)
	}
	defer func() { _ = connector.Close() }()
	if _, err := connector.DB.ExecContext(context.Background(), `CREATE TABLE env_table (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	status := connector.Status(context.Background())
	if !status.Connected || !status.OK || !reflect.DeepEqual(status.Tables, []string{"env_table"}) {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestConfigFromEnvDialectsAndDSNConstruction(t *testing.T) {
	t.Run("inferred postgres url", func(t *testing.T) {
		dsn := "postgres://user:pass@127.0.0.1:5433/app?sslmode=disable"
		setEnv(t, map[string]string{
			"DB_DIALECT": "", "DB_DSN": dsn, "DATABASE_URL": "", "DB_DRIVER": "",
			"DB_MAX_OPEN_CONNS": "", "DB_MAX_IDLE_CONNS": "", "DB_CONN_MAX_LIFETIME": "",
		})
		config := ConfigFromEnv()
		if config.Dialect != PostgreSQL || config.DSN != dsn {
			t.Fatalf("unexpected config: %+v", config)
		}
	})

	t.Run("postgres fields", func(t *testing.T) {
		setEnv(t, map[string]string{
			"DB_DIALECT": "postgres", "DB_DSN": "", "DATABASE_URL": "",
			"POSTGRES_HOST": "db.local", "POSTGRES_PORT": "6543",
			"POSTGRES_USER": "app", "POSTGRES_PASSWORD": "s3cret",
			"POSTGRES_DB": "appdb", "POSTGRES_SSLMODE": "require",
		})
		config := ConfigFromEnv()
		if config.Dialect != PostgreSQL {
			t.Fatalf("unexpected dialect: %+v", config)
		}
		parsed, err := url.Parse(config.DSN)
		if err != nil {
			t.Fatalf("parse DSN: %v", err)
		}
		if parsed.Scheme != "postgres" || parsed.Host != "db.local:6543" ||
			parsed.Path != "/appdb" || parsed.Query().Get("sslmode") != "require" {
			t.Fatalf("unexpected DSN: %s", config.DSN)
		}
		password, _ := parsed.User.Password()
		if parsed.User.Username() != "app" || password != "s3cret" {
			t.Fatalf("unexpected credentials in DSN: %s", config.DSN)
		}
	})

	t.Run("inferred mysql url", func(t *testing.T) {
		dsn := "mysql://user:pass@127.0.0.1:3307/app?parseTime=true"
		setEnv(t, map[string]string{
			"DB_DIALECT": "", "DB_DSN": dsn, "DATABASE_URL": "", "DB_DRIVER": "",
			"DB_MAX_OPEN_CONNS": "", "DB_MAX_IDLE_CONNS": "", "DB_CONN_MAX_LIFETIME": "",
		})
		config := ConfigFromEnv()
		if config.Dialect != MySQL || config.DSN != dsn {
			t.Fatalf("unexpected config: %+v", config)
		}
	})

	t.Run("mysql fields", func(t *testing.T) {
		setEnv(t, map[string]string{
			"DB_DIALECT": "mysql", "DB_DSN": "", "DATABASE_URL": "",
			"MYSQL_HOST": "mysql.local", "MYSQL_PORT": "3307",
			"MYSQL_USER": "app", "MYSQL_PASSWORD": "secret",
			"MYSQL_DATABASE": "appdb", "DB_DRIVER": "",
			"DB_MAX_OPEN_CONNS": "", "DB_MAX_IDLE_CONNS": "", "DB_CONN_MAX_LIFETIME": "",
		})
		config := ConfigFromEnv()
		want := "app:secret@tcp(mysql.local:3307)/appdb?parseTime=true"
		if config.Dialect != MySQL || config.DSN != want {
			t.Fatalf("unexpected config: %+v", config)
		}
	})

	t.Run("sqlite default file", func(t *testing.T) {
		t.Chdir(t.TempDir())
		setEnv(t, map[string]string{
			"DB_DIALECT": "", "DB_DSN": "", "DATABASE_URL": "", "DB_DRIVER": "",
			"DB_MAX_OPEN_CONNS": "", "DB_MAX_IDLE_CONNS": "", "DB_CONN_MAX_LIFETIME": "",
		})
		config := ConfigFromEnv()
		if config.Dialect != SQLite || config.DSN != "" {
			t.Fatalf("unexpected config: %+v", config)
		}
		connector, err := Open(context.Background(), config)
		if err != nil {
			t.Fatalf("Open default sqlite: %v", err)
		}
		defer func() { _ = connector.Close() }()
		if connector.DSN != DefaultSQLiteDSN {
			t.Fatalf("DSN = %q, want %q", connector.DSN, DefaultSQLiteDSN)
		}
	})
}

func TestInvalidConfigAndNormalizeMySQLDSN(t *testing.T) {
	t.Run("invalid dialect from env", func(t *testing.T) {
		setEnv(t, map[string]string{"DB_DIALECT": "oracle", "DB_DSN": "x", "DATABASE_URL": ""})
		config := ConfigFromEnv()
		if config.Dialect != Dialect("oracle") {
			t.Fatalf("dialect = %q", config.Dialect)
		}
		if _, err := Open(context.Background(), config); err == nil || !strings.Contains(err.Error(), "unsupported dialect") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("missing server dsn", func(t *testing.T) {
		for _, dialect := range []Dialect{PostgreSQL, MySQL} {
			err := New(Config{Dialect: dialect}).Init(context.Background())
			if err == nil || !strings.Contains(err.Error(), "DSN is required") {
				t.Fatalf("%s error = %v", dialect, err)
			}
		}
	})

	t.Run("parse dialect aliases", func(t *testing.T) {
		cases := map[string]Dialect{
			"":           SQLite,
			"sqlite3":    SQLite,
			"postgresql": PostgreSQL,
			"pg":         PostgreSQL,
			"mariadb":    MySQL,
		}
		for input, want := range cases {
			got, err := ParseDialect(input)
			if err != nil || got != want {
				t.Fatalf("ParseDialect(%q) = %q, %v; want %q", input, got, err, want)
			}
		}
	})

	t.Run("normalize mysql url", func(t *testing.T) {
		got, err := normalizeMySQLDSN("mysql://user:pass@localhost/app?parseTime=true")
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		if want := "user:pass@tcp(localhost:3306)/app?parseTime=true"; got != want {
			t.Fatalf("normalize = %q, want %q", got, want)
		}
		got, err = normalizeMySQLDSN("mysql://user@localhost:3307/")
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		if want := "user@tcp(localhost:3307)/"; got != want {
			t.Fatalf("normalize = %q, want %q", got, want)
		}
		if _, err := normalizeMySQLDSN("mysql:///app"); err == nil {
			t.Fatal("expected missing mysql host to fail")
		}
		if got, err := normalizeMySQLDSN("user:pass@tcp(localhost:3306)/app"); err != nil || got != "user:pass@tcp(localhost:3306)/app" {
			t.Fatalf("plain DSN changed: %q, %v", got, err)
		}
	})

	t.Run("connect failure closes owned db", func(t *testing.T) {
		connector := New(Config{Dialect: PostgreSQL, DSN: "postgres://user:pass@127.0.0.1:1/missing?sslmode=disable"})
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		err := connector.Init(ctx)
		if err == nil {
			_ = connector.Close()
			t.Fatal("expected connection failure")
		}
		if !strings.Contains(err.Error(), "db-connector: connect postgres") {
			t.Fatalf("unexpected error: %v", err)
		}
		if connector.DB != nil {
			t.Fatalf("DB should be nil after failed Init: %v", connector.DB)
		}
	})

	t.Run("nil context helpers", func(t *testing.T) {
		connector := New(Config{Dialect: SQLite, DSN: filepath.Join(t.TempDir(), "nilctx.db")})
		if err := connector.Init(nil); err != nil { //nolint:staticcheck // verify nil context safety
			t.Fatalf("Init(nil): %v", err)
		}
		defer func() { _ = connector.Close() }()
		if err := connector.Ping(nil); err != nil { //nolint:staticcheck
			t.Fatalf("Ping(nil): %v", err)
		}
		if _, err := connector.Tables(nil); err != nil { //nolint:staticcheck
			t.Fatalf("Tables(nil): %v", err)
		}
		if _, err := connector.TableExists(nil, "missing"); err != nil { //nolint:staticcheck
			t.Fatalf("TableExists(nil): %v", err)
		}
		if status := connector.Status(nil); !status.OK { //nolint:staticcheck
			t.Fatalf("Status(nil): %+v", status)
		}
	})
}

func TestErrorsAreWrapped(t *testing.T) {
	connector := New(Config{Dialect: SQLite, DSN: filepath.Join(t.TempDir(), "wrapped.db")})
	if err := connector.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	_ = connector.Close()
	if _, err := connector.Tables(context.Background()); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected closed table error: %v", err)
	}
}

func setEnv(t *testing.T, values map[string]string) {
	t.Helper()
	for key, value := range values {
		t.Setenv(key, value)
	}
}

func TestInitReportsEveryBadVariable(t *testing.T) {
	bad := map[string]string{"DB_DIALECT": "oracle", "DB_MAX_OPEN_CONNS": "abc", "DB_MAX_IDLE_CONNS": "-1", "DB_CONN_MAX_LIFETIME": "soon"}
	for name, value := range bad {
		t.Setenv(name, value)
	}
	_, err := Open(context.Background(), ConfigFromEnv())
	if err == nil {
		t.Fatal("bad settings accepted")
	}
	for _, value := range bad {
		if !strings.Contains(err.Error(), strconv.Quote(value)) {
			t.Errorf("%q is not reported in: %v", value, err)
		}
	}
}

func TestPoolDefaults(t *testing.T) {
	for _, c := range []struct {
		config  Config
		dialect Dialect
		want    int
	}{{Config{}, PostgreSQL, 10}, {Config{MaxOpenConns: 7}, MySQL, 7}, {Config{MaxOpenConns: -1}, MySQL, 0}, {Config{}, SQLite, 0}} {
		db, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		applyPool(db, poolDefaults(c.config, c.dialect))
		if got := db.Stats().MaxOpenConnections; got != c.want {
			t.Errorf("%s %d: max open = %d, want %d", c.dialect, c.config.MaxOpenConns, got, c.want)
		}
		_ = db.Close()
	}
}

func TestEncryptionForPublicHosts(t *testing.T) {
	for host, private := range map[string]bool{
		"127.0.0.1": true, "::1": true, "10.0.0.5": true, "localhost": true, "db": true, "/run/postgresql": true, "pg.internal": true,
		"db.example.com": false, "8.8.8.8": false,
	} {
		setEnv(t, map[string]string{"DB_DIALECT": "postgres", "DB_DSN": "", "DATABASE_URL": "", "POSTGRES_HOST": host, "POSTGRES_SSLMODE": "", "MYSQL_HOST": host})
		if dsn := ConfigFromEnv().DSN; strings.HasSuffix(dsn, "sslmode=disable") != private || strings.HasSuffix(dsn, "sslmode=require") == private {
			t.Errorf("postgres %s: %s", host, dsn)
		}
		t.Setenv("DB_DIALECT", "mysql")
		if dsn := ConfigFromEnv().DSN; strings.Contains(dsn, "tls=skip-verify") == private {
			t.Errorf("mysql %s: %s", host, dsn)
		}
	}
	for param, want := range map[string]string{"ssl-mode=REQUIRED": "tls=skip-verify", "ssl-mode=VERIFY_IDENTITY": "tls=true", "ssl-mode=DISABLED": "tls=false", "charset=utf8mb4": "charset=utf8mb4"} {
		dsn, err := normalizeMySQLDSN("mysql://u:p@db.example.com/app?parseTime=true&" + param)
		if err != nil || dsn != "u:p@tcp(db.example.com:3306)/app?parseTime=true&"+want {
			t.Errorf("%s: %s %v", param, dsn, err)
		}
	}
}

func TestMemoryDatabaseKeepsTables(t *testing.T) {
	c, err := Open(context.Background(), Config{DSN: ":memory:", MaxOpenConns: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.DB.Exec("CREATE TABLE t (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	failed := make(chan error, 20)
	for range 20 {
		go func() {
			_, err := c.DB.Exec("INSERT INTO t VALUES (1)")
			failed <- err
		}()
	}
	for range 20 {
		if err := <-failed; err != nil {
			t.Fatal(err)
		}
	}
}

func TestSQLiteFileIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	for range 2 {
		c, err := Open(context.Background(), Config{DSN: filepath.Join(dir, "app.db")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.DB.Exec("CREATE TABLE IF NOT EXISTS t (id INTEGER)"); err != nil {
			t.Fatal(err)
		}
		for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "app.db"): 0o600, filepath.Join(dir, "app.db-wal"): 0o600} {
			info, err := os.Stat(path)
			if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != want {
				t.Errorf("%s = %v %v", path, info, err)
			}
		}
		c.Close()
	}
}
