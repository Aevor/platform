package indexing

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/Aevor/platform/services/api/internal/representation"
)

var ErrStaleSnapshot = errors.New("index snapshot changed during refresh")

type Snapshot struct {
	Generation int64
	Revision   string
	Records    []Record
}

// SnapshotStore publishes a complete metadata snapshot using an atomic
// generation comparison and shared capacity checks.
type SnapshotStore interface {
	Read(context.Context, string) (*Snapshot, error)
	Publish(context.Context, string, int64, string, []Record, Options) error
}

func NewPersistent(options Options, store SnapshotStore) *Index {
	index := New(options)
	index.store = store
	return index
}

func (i *Index) Persistent() bool { return i.store != nil }

func (i *Index) Current(ctx context.Context, repositoryID string) (*Snapshot, error) {
	if !validRepositoryID(repositoryID) {
		return nil, ErrInvalidRepositoryID
	}
	if i.store == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return i.store.Read(ctx, repositoryID)
}

func (i *Index) ReplaceVersioned(ctx context.Context, repositoryID string, generation int64, revision string, items []representation.Representation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if i.store == nil {
		return i.Replace(repositoryID, items)
	}
	if !validRepositoryID(repositoryID) {
		return ErrInvalidRepositoryID
	}
	if len(items) > i.options.maxEntriesPerRepository() {
		return ErrEntryLimit
	}
	candidate, err := buildSnapshot(repositoryID, items)
	if err != nil {
		return err
	}
	records := make([]Record, 0, len(candidate.records))
	for _, record := range candidate.records {
		records = append(records, copyRecord(record))
	}
	sortRecords(records)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return i.store.Publish(ctx, repositoryID, generation, revision, records, i.options)
}

func (i *Index) FilesContext(ctx context.Context, repositoryID string) ([]string, error) {
	if i.store == nil {
		return i.Files(repositoryID), nil
	}
	snapshot, err := i.Current(ctx, repositoryID)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0)
	if snapshot == nil {
		return files, nil
	}
	seen := make(map[string]bool)
	for _, record := range snapshot.Records {
		if !seen[record.FilePath] {
			files = append(files, record.FilePath)
			seen[record.FilePath] = true
		}
	}
	sort.Strings(files)
	return files, nil
}

func (i *Index) LookupContext(ctx context.Context, query Query) ([]Record, error) {
	if i.store == nil {
		return i.Lookup(query), nil
	}
	snapshot, err := i.Current(ctx, query.RepositoryID)
	if err != nil {
		return nil, err
	}
	records := make([]Record, 0)
	if snapshot != nil {
		for _, record := range snapshot.Records {
			if matches(record, query) {
				records = append(records, copyRecord(record))
			}
		}
	}
	sortRecords(records)
	return records, nil
}
