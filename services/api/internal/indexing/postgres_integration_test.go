package indexing

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPostgresSnapshotPersistenceAndFencing(t *testing.T) {
	dsn := os.Getenv("AEVOR_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("set AEVOR_TEST_DATABASE_DSN for disposable PostgreSQL")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || !strings.HasSuffix(config.Database, "_test") {
		t.Fatal("expected disposable _test database")
	}
	open := func() *gorm.DB {
		db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxOpenConns(1)
		t.Cleanup(func() { pool.Close() })
		return db
	}
	a, b := open(), open()
	schema := "index_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := a.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Exec("DROP SCHEMA " + schema + " CASCADE") })
	for _, db := range []*gorm.DB{a, b} {
		if err := db.Exec("SET search_path TO " + schema).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Exec("CREATE TABLE selected_repositories (id uuid PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if err := MigratePostgres(a); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	if err := a.Exec("INSERT INTO selected_repositories(id) VALUES (?)", id).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	first, second := NewPostgresStore(a), NewPostgresStore(b)
	rev1, rev2 := strings.Repeat("a", 40), strings.Repeat("b", 40)
	rows := []Record{{ID: "one", RepositoryID: id, FilePath: "main.go"}}
	limits := Options{MaxRepositories: 2, MaxEntriesPerRepository: 2, MaxEntriesTotal: 2}
	if err := first.Publish(ctx, id, 0, rev1, rows, limits); err != nil {
		t.Fatal(err)
	}
	got, err := second.Read(ctx, id)
	if err != nil || got == nil || got.Generation != 1 || got.Revision != rev1 || got.Records[0].FilePath != "main.go" {
		t.Fatalf("shared snapshot unavailable: %v %v", got, err)
	}
	rows[0].FilePath = "next.go"
	if err := second.Publish(ctx, id, 1, rev2, rows, limits); err != nil {
		t.Fatal(err)
	}
	if err := first.Publish(ctx, id, 1, rev1, rows, limits); !errors.Is(err, ErrStaleSnapshot) {
		t.Fatalf("stale refresh not rejected: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := first.Publish(cancelled, id, 2, rev1, rows, limits); err == nil {
		t.Fatal("cancelled refresh published")
	}
	got, err = first.Read(ctx, id)
	if err != nil || got == nil || got.Generation != 2 || got.Revision != rev2 || got.Records[0].FilePath != "next.go" {
		t.Fatal("previous snapshot was not preserved")
	}
	if err := a.Exec("DELETE FROM selected_repositories WHERE id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	got, err = second.Read(ctx, id)
	if err != nil || got != nil {
		t.Fatal("repository deletion did not cascade")
	}
}
