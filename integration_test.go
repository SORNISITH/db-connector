package dbconnector

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// These integration tests run automatically when the matching Docker Compose
// service is reachable, or fail loudly when an explicit test DSN is supplied.

func TestPostgresIntegration(t *testing.T) {
	explicit := strings.TrimSpace(os.Getenv("DB_TEST_POSTGRES_DSN"))
	dsn := explicit
	if dsn == "" {
		dsn = "postgres://nzshare:nzshare@127.0.0.1:5432/nzshare?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	connector := New(Config{Dialect: PostgreSQL, DSN: dsn})
	if err := connector.Init(ctx); err != nil {
		if explicit != "" {
			t.Fatalf("PostgreSQL integration Init: %v", err)
		}
		t.Skipf("PostgreSQL not reachable (start db-connector/docker-compose.yml): %v", err)
	}
	defer func() { _ = connector.Close() }()
	exerciseServerDialect(t, connector, "postgres")
}

func TestMySQLIntegration(t *testing.T) {
	explicit := strings.TrimSpace(os.Getenv("DB_TEST_MYSQL_DSN"))
	dsn := explicit
	if dsn == "" {
		dsn = "nzshare:nzshare@tcp(127.0.0.1:3306)/nzshare?parseTime=true"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	connector := New(Config{Dialect: MySQL, DSN: dsn})
	if err := connector.Init(ctx); err != nil {
		if explicit != "" {
			t.Fatalf("MySQL integration Init: %v", err)
		}
		t.Skipf("MySQL not reachable (start db-connector/docker-compose.yml): %v", err)
	}
	defer func() { _ = connector.Close() }()
	exerciseServerDialect(t, connector, "mysql")
}

func exerciseServerDialect(t *testing.T, connector *Connector, label string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	table := fmt.Sprintf("db_connector_test_%d", time.Now().UnixNano())
	if _, err := connector.DB.ExecContext(ctx, fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY)", table)); err != nil {
		t.Fatalf("%s create table: %v", label, err)
	}
	defer func() {
		_, _ = connector.DB.ExecContext(context.Background(), fmt.Sprintf("DROP TABLE IF EXISTS %s", table))
	}()
	exists, err := connector.TableExists(ctx, table)
	if err != nil || !exists {
		t.Fatalf("%s TableExists(%s) = %v, %v", label, table, exists, err)
	}
	tables, err := connector.Tables(ctx)
	if err != nil {
		t.Fatalf("%s Tables: %v", label, err)
	}
	found := false
	for _, name := range tables {
		if name == table {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("%s Tables did not include %s: %v", label, table, tables)
	}
	status := connector.Status(ctx)
	if !status.Connected || !status.OK || status.Dialect != connector.Dialect || status.Error != "" {
		t.Fatalf("%s unexpected status: %+v", label, status)
	}
}
