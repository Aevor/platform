package repositories

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SyncCheckpoint records a bounded scan. The version prevents concurrent
// workers from committing stale progress; the checkpoint and rows are atomic.
type SyncCheckpoint struct {
	SelectedRepositoryID uuid.UUID `gorm:"type:uuid;primaryKey"`
	Resource string `gorm:"size:24;primaryKey"`
	Version uint64 `gorm:"not null"`
	NextPage int `gorm:"not null"`
	HighWater time.Time
	WindowStart time.Time
	BackfillComplete bool
}

func (SyncCheckpoint) TableName() string { return "repository_sync_checkpoints" }

var ErrSyncCheckpointConflict = errors.New("sync checkpoint changed; retry")

type checkpointStore interface {
	LoadSyncCheckpoint(context.Context, uuid.UUID, string) (SyncCheckpoint, error)
	CommitSyncCheckpoint(context.Context, uuid.UUID, string, SyncCheckpoint, any) error
}

func (s *gormStore) LoadSyncCheckpoint(ctx context.Context, id uuid.UUID, resource string) (SyncCheckpoint, error) {
	cp := SyncCheckpoint{SelectedRepositoryID: id, Resource: resource, NextPage: 1}
	err := s.db.WithContext(ctx).Where("selected_repository_id = ? AND resource = ?", id, resource).Take(&cp).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return SyncCheckpoint{SelectedRepositoryID: id, Resource: resource, NextPage: 1}, nil
	}
	return cp, err
}

// All upserts use the transaction connection, and the checkpoint only changes
// after the row writes succeed. Locking the selected row also fences deletion.
func (s *gormStore) CommitSyncCheckpoint(ctx context.Context, id uuid.UUID, resource string, cp SyncCheckpoint, rows any) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var selected SelectedRepository
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&selected).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) { return ErrSelectedNotFound }
			return err
		}
		store := &gormStore{db: tx}
		current, err := store.LoadSyncCheckpoint(ctx, id, resource)
		if err != nil { return err }
		if current.Version != cp.Version { return ErrSyncCheckpointConflict }
		switch batch := rows.(type) {
		case []RepositoryIssue:
			if resource != "issues" { return fmt.Errorf("invalid sync resource") }
			err = store.UpsertIssues(id, batch)
		case []RepositoryPullRequest:
			if resource != "pull_requests" { return fmt.Errorf("invalid sync resource") }
			err = store.UpsertPullRequests(id, batch)
		case []RepositoryCommit:
			if resource != "commits" { return fmt.Errorf("invalid sync resource") }
			err = store.UpsertCommits(id, batch)
		default:
			return fmt.Errorf("invalid sync batch")
		}
		if err != nil { return err }
		cp.SelectedRepositoryID, cp.Resource = id, resource
		cp.Version++
		return tx.Save(&cp).Error
	})
}

type backfillContextKey struct{}

// WithSyncBackfill requests an explicit bounded recovery scan. Only a
// successful transaction replaces the old checkpoint.
func WithSyncBackfill(ctx context.Context) context.Context {
	return context.WithValue(ctx, backfillContextKey{}, true)
}

func collectIncremental[T any](ctx context.Context, store Store, id uuid.UUID, resource string, timestamp func(T) time.Time, sorted bool, fetch func(context.Context, int, time.Time, time.Time) ([]T, bool, error)) ([]T, *SyncCheckpoint, error) {
	cs, ok := store.(checkpointStore)
	if !ok {
		items, err := collectBoundedPages(ctx, func(ctx context.Context, page int) ([]T, bool, error) {
			return fetch(ctx, page, time.Time{}, time.Time{})
		})
		return items, nil, err
	}
	cp, err := cs.LoadSyncCheckpoint(ctx, id, resource)
	if err != nil { return nil, nil, err }
	if reset, _ := ctx.Value(backfillContextKey{}).(bool); reset {
		cp.NextPage, cp.HighWater, cp.WindowStart, cp.BackfillComplete = 1, time.Time{}, time.Time{}, false
	}
	if cp.NextPage < 1 { cp.NextPage = 1 }
	if cp.WindowStart.IsZero() { cp.WindowStart = time.Now().UTC().Truncate(time.Second) }
	since := time.Time{}
	if cp.BackfillComplete && !cp.HighWater.IsZero() { since = cp.HighWater.Add(-2*time.Minute) }
	items := make([]T, 0)
	for n := 0; n < syncMaxPages; n++ {
		if err := ctx.Err(); err != nil { return nil, nil, err }
		batch, more, err := fetch(ctx, cp.NextPage, since, cp.WindowStart)
		if err != nil { return nil, nil, err }
		allOlder := len(batch) > 0 && sorted && !since.IsZero()
		for _, item := range batch {
			stamp := timestamp(item)
			if since.IsZero() || stamp.IsZero() || !stamp.Before(since) {
				items = append(items, item)
				allOlder = false
			}
		}
		if !more || allOlder {
			cp.HighWater = cp.WindowStart
			cp.WindowStart = time.Time{}
			cp.NextPage = 1
			cp.BackfillComplete = true
			break
		}
		cp.NextPage++
		if n == syncMaxPages-1 && cp.NextPage > 1 { cp.NextPage-- } // overlap last page across runs
	}
	// Existing dedup retains the first matching key. Prefer the newest upstream
	// representation when a record changes and appears on overlapping pages.
	sort.SliceStable(items, func(i, j int) bool { return timestamp(items[i]).After(timestamp(items[j])) })
	return items, &cp, nil
}

func persistIncremental(ctx context.Context, store Store, id uuid.UUID, resource string, cp *SyncCheckpoint, rows any, fallback func() error) error {
	if cp == nil { return fallback() }
	return store.(checkpointStore).CommitSyncCheckpoint(ctx, id, resource, *cp, rows)
}
