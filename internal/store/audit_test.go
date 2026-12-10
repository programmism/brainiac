// Regression coverage for upgrading an audit log with pre-existing entries.

package store

import (
	"context"
	"os"
	"testing"
)

func TestAuditSchemaVersionUpgrade(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping audit migration test")
	}
	ctx := context.Background()
	pool, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "CREATE SCHEMA audit_upgrade_test; SET LOCAL search_path TO audit_upgrade_test"); err != nil {
		t.Fatal(err)
	}
	migrate := func(name string) {
		t.Helper()
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			t.Fatal(err)
		}
	}
	insertLegacy := func(target string) {
		t.Helper()
		if _, err := tx.Exec(ctx, `INSERT INTO audit_log (principal, operation, target, namespace)
			VALUES ('fixture-actor', 'remember', $1, 'fixture-project')`, target); err != nil {
			t.Fatal(err)
		}
	}
	migrate("0013_audit_log.sql")
	insertLegacy("before upgrade")
	migrate("0025_audit_schema_version.sql")
	insertLegacy("old writer")
	if err := InsertAuditEntry(ctx, tx, AuditEntry{Principal: "fixture-actor", Operation: "consolidate", Target: "report"}); err != nil {
		t.Fatal(err)
	}

	got, err := RecentAuditEntries(ctx, tx, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []AuditEntry{
		{SchemaVersion: 2, Principal: "fixture-actor", Operation: "consolidate", Target: "report"},
		{SchemaVersion: 1, Principal: "fixture-actor", Operation: "remember", Target: "old writer", Namespace: "fixture-project"},
		{SchemaVersion: 1, Principal: "fixture-actor", Operation: "remember", Target: "before upgrade", Namespace: "fixture-project"},
	}
	if len(got) != len(want) {
		t.Fatalf("audit entries = %+v, want %d rows", got, len(want))
	}
	for i := range want {
		want[i].At = got[i].At
		if got[i].At.IsZero() || got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
