package repositories

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

type checkpointTestStore struct { Store; cp SyncCheckpoint }
func (s *checkpointTestStore) LoadSyncCheckpoint(context.Context, uuid.UUID, string) (SyncCheckpoint, error) { return s.cp, nil }
func (s *checkpointTestStore) CommitSyncCheckpoint(context.Context, uuid.UUID, string, SyncCheckpoint, any) error { return nil }

func TestIncrementalCheckpointBackfillAndDelta(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	s := &checkpointTestStore{cp: SyncCheckpoint{NextPage: 1}}
	id := uuid.New()
	fetch := func(_ context.Context, page int, since, until time.Time) ([]time.Time, bool, error) {
		if until.IsZero() { t.Fatal("missing fixed window") }
		return []time.Time{now.Add(-time.Duration(page)*time.Hour)}, page < 12, nil
	}
	_, cp, err := collectIncremental(context.Background(), s, id, "issues", func(v time.Time) time.Time { return v }, true, fetch)
	if err != nil || cp.NextPage != 10 || cp.BackfillComplete { t.Fatalf("unexpected checkpoint: %+v %v", cp, err) }
	s.cp = *cp
	_, cp, err = collectIncremental(context.Background(), s, id, "issues", func(v time.Time) time.Time { return v }, true, fetch)
	if err != nil || !cp.BackfillComplete || cp.NextPage != 1 || cp.HighWater.IsZero() { t.Fatalf("unexpected completion: %+v %v", cp, err) }
	s.cp = *cp
	calls := 0
	delta := func(_ context.Context, page int, since, until time.Time) ([]time.Time, bool, error) {
		calls++
		if since.IsZero() { t.Fatal("missing delta lower bound") }
		return []time.Time{since.Add(-time.Second)}, true, nil
	}
	items, _, err := collectIncremental(context.Background(), s, id, "issues", func(v time.Time) time.Time { return v }, true, delta)
	if err != nil || len(items) != 0 || calls != 1 { t.Fatalf("empty delta: %d items, %d calls, %v", len(items), calls, err) }
}

func TestIncrementalFailureLeavesProgressUnchanged(t *testing.T) {
	s := &checkpointTestStore{cp: SyncCheckpoint{Version: 2, NextPage: 3}}
	fetch := func(_ context.Context, page int, _, _ time.Time) ([]time.Time, bool, error) {
		if page == 4 { return nil, false, errors.New("upstream failure") }
		return []time.Time{time.Now()}, true, nil
	}
	rows, cp, err := collectIncremental(context.Background(), s, uuid.New(), "issues", func(v time.Time) time.Time { return v }, true, fetch)
	if err == nil || rows != nil || cp != nil || s.cp.NextPage != 3 { t.Fatal("partial progress returned") }
}
