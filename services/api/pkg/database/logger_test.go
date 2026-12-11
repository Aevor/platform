package database

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestSafeLoggerRedactsQueryAndErrors(t *testing.T) {
	const secret = "sentinel-private-token-29d65"
	var output bytes.Buffer
	l := newSafeLogger(log.New(&output, "", 0)).LogMode(logger.Info).(*safeLogger)
	ctx := context.Background()

	// A raw literal and a database error can both contain values, even
	// when bound parameters are excluded from GORM's formatted SQL.
	l.Trace(ctx, time.Now(), func() (string, int64) {
		return "INSERT INTO users VALUES ('" + secret + "')", 1
	}, nil)
	l.Trace(ctx, time.Now(), func() (string, int64) {
		return "UPDATE users SET token = '" + secret + "'", 0
	}, &pgconn.PgError{Code: "23505", Message: secret, Detail: secret})
	l.Trace(ctx, time.Now().Add(-time.Second), func() (string, int64) {
		return "SELECT '" + secret + "'", 2
	}, nil)
	l.Info(ctx, "info: %s", secret)
	l.Warn(ctx, "warning: %s", secret)
	l.Error(ctx, "error: %s", secret)

	query, args := l.ParamsFilter(ctx, "SELECT $1", secret)
	if query != "SELECT $1" || len(args) != 0 {
		t.Fatal("bind values were not removed")
	}
	got := output.String()
	if strings.Contains(got, secret) {
		t.Fatal("sensitive value appeared in logs")
	}
	for _, expected := range []string{"operation=INSERT", "operation=UPDATE", "sqlstate=23505", "slow query", "operation=SELECT", "elapsed=", "rows=2"} {
		if !strings.Contains(got, expected) {
			t.Errorf("missing diagnostic %q in %q", expected, got)
		}
	}
}

func TestSafeLoggerGORMDryRun(t *testing.T) {
	const secret = "sentinel-dry-run-secret-5bafa"
	var output bytes.Buffer
	db, err := gorm.Open(postgres.Open("host=localhost user=test dbname=test sslmode=disable"), &gorm.Config{
		Logger:                newSafeLogger(log.New(&output, "", 0)).LogMode(logger.Info),
		DryRun:                true,
		DisableAutomaticPing: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE users SET token = ?", secret).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), secret) || !strings.Contains(output.String(), "operation=UPDATE") {
		t.Fatal("expected safe UPDATE diagnostics without the bind value")
	}
}

func TestSafeLoggerLogModeDoesNotMutateOriginal(t *testing.T) {
	var output bytes.Buffer
	original := newSafeLogger(log.New(&output, "", 0))
	silent := original.LogMode(logger.Silent)
	silent.Trace(context.Background(), time.Now(), func() (string, int64) {
		t.Fatal("silent logger evaluated SQL")
		return "", 0
	}, nil)
	if original.level != logger.Warn || output.Len() != 0 {
		t.Fatal("changing log mode mutated original logger or emitted output")
	}
}
