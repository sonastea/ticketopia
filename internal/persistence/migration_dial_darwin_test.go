package persistence

import (
	"context"
	"database/sql"
	"net"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestMariaDBMigrationRelay(t *testing.T) {
	f := newMaria(t)
	f.migrate(t)
	d, err := f.migration.driverConfig()
	if err != nil {
		t.Fatal(err)
	}
	d.DialFunc = func(_ context.Context, _, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		return dialMigrationRelay(host, port, d.Timeout)
	}
	connector, err := mysql.NewConnector(d)
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	var version int
	err = db.QueryRowContext(t.Context(), `SELECT MAX(version_id) FROM goose_db_version`).Scan(&version)
	if err != nil || version != SupportedSchemaVersion {
		t.Fatalf("relay schema version %d: %v", version, safeError("schema read", err))
	}
}
