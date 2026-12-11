package database

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm/logger"
)

// safeLogger never writes SQL text, bind values or driver error messages.
// Parameterized SQL alone is insufficient: a PostgreSQL error may echo a
// value (for example, a duplicate key), and raw SQL can contain literals.
type safeLogger struct {
	out           *log.Logger
	level         logger.LogLevel
	slowThreshold time.Duration
}

var _ logger.Interface = (*safeLogger)(nil)

func newSafeLogger(out *log.Logger) *safeLogger {
	return &safeLogger{out: out, level: logger.Warn, slowThreshold: 200 * time.Millisecond}
}

func (l *safeLogger) LogMode(level logger.LogLevel) logger.Interface {
	copy := *l
	copy.level = level
	return &copy
}

// GORM recognizes this optional interface when constructing trace SQL.
func (l *safeLogger) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}

// GORM's formatted messages may contain arbitrary user/driver data.
func (l *safeLogger) Info(_ context.Context, _ string, _ ...any) {
	if l.level >= logger.Info {
		l.out.Print("gorm: info event")
	}
}

func (l *safeLogger) Warn(_ context.Context, _ string, _ ...any) {
	if l.level >= logger.Warn {
		l.out.Print("gorm: warning event")
	}
}

func (l *safeLogger) Error(_ context.Context, _ string, _ ...any) {
	if l.level >= logger.Error {
		l.out.Print("gorm: error event")
	}
}

func (l *safeLogger) Trace(_ context.Context, begin time.Time, fc func() (string, int64), err error) {
	if l.level <= logger.Silent {
		return
	}
	elapsed := time.Since(begin)
	var category string
	switch {
	case err != nil && l.level >= logger.Error:
		category = "error"
	case l.level >= logger.Warn && elapsed >= l.slowThreshold:
		category = "slow query"
	case l.level >= logger.Info:
		category = "query"
	default:
		return
	}

	sql, rows := fc()
	l.out.Printf("gorm: %s operation=%s elapsed=%s rows=%d sqlstate=%s", category, safeOperation(sql), elapsed, rows, safeSQLState(err))
}

func safeOperation(sql string) string {
	fields := strings.Fields(sql)
	if len(fields) > 0 {
		switch op := strings.ToUpper(fields[0]); op {
		case "SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "ALTER", "DROP", "WITH", "BEGIN", "COMMIT", "ROLLBACK":
			return op
		}
	}
	return "OTHER"
}

func safeSQLState(err error) string {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr == nil || len(pgErr.Code) != 5 {
		return "-"
	}
	for _, c := range pgErr.Code {
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z') {
			return "-"
		}
	}
	return pgErr.Code
}
