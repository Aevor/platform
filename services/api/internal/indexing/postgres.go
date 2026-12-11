package indexing

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const snapshotTable = "repository_index_snapshots"

type PostgresStore struct{ db *gorm.DB }

func NewPostgresStore(db *gorm.DB) *PostgresStore { return &PostgresStore{db: db} }

func MigratePostgres(db *gorm.DB) error {
	return db.Exec(`CREATE TABLE IF NOT EXISTS repository_index_snapshots (
		repository_id uuid PRIMARY KEY REFERENCES selected_repositories(id) ON DELETE CASCADE,
		generation bigint NOT NULL CHECK (generation > 0),
		revision varchar(40) NOT NULL,
		records jsonb NOT NULL,
		entry_count integer NOT NULL CHECK (entry_count >= 0)
	)`).Error
}

type persistedSnapshot struct {
	Generation int64
	Revision   string
	Records    string
	EntryCount int
}

func (s *PostgresStore) Read(ctx context.Context, repositoryID string) (*Snapshot, error) {
	if _, err := uuid.Parse(repositoryID); err != nil {
		return nil, ErrInvalidRepositoryID
	}
	var row persistedSnapshot
	result := s.db.WithContext(ctx).Table(snapshotTable).Where("repository_id = ?", repositoryID).Take(&row)
	if errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if result.Error != nil {
		return nil, result.Error
	}
	if row.EntryCount < 0 || row.EntryCount > DefaultMaxEntriesTotal || len(row.Records) > 64*1024*1024 {
		return nil, ErrEntryLimit
	}
	var records []Record
	if err := json.Unmarshal([]byte(row.Records), &records); err != nil || len(records) != row.EntryCount {
		return nil, ErrInvalidRepresentation
	}
	for _, record := range records {
		if record.RepositoryID != repositoryID {
			return nil, ErrRepositoryMismatch
		}
	}
	return &Snapshot{Generation: row.Generation, Revision: row.Revision, Records: records}, nil
}

func (s *PostgresStore) Publish(ctx context.Context, repositoryID string, generation int64, revision string, records []Record, limits Options) error {
	if _, err := uuid.Parse(repositoryID); err != nil {
		return ErrInvalidRepositoryID
	}
	if _, err := hex.DecodeString(revision); len(revision) != 40 || err != nil || generation < 0 {
		return ErrInvalidRepresentation
	}
	if len(records) > limits.maxEntriesPerRepository() {
		return ErrEntryLimit
	}
	for _, record := range records {
		if record.RepositoryID != repositoryID {
			return ErrRepositoryMismatch
		}
	}
	encoded, err := json.Marshal(records)
	if err != nil {
		return err
	}
	if len(encoded) > 64*1024*1024 {
		return ErrEntryLimit
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize shared capacity checks and publication across API processes.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(730014116)").Error; err != nil {
			return err
		}
		var previous persistedSnapshot
		result := tx.Table(snapshotTable).Select("generation", "entry_count").Where("repository_id = ?", repositoryID).Take(&previous)
		exists := result.Error == nil
		if result.Error != nil && !errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return result.Error
		}
		if previous.Generation != generation {
			return ErrStaleSnapshot
		}
		var totals struct {
			Repositories int64
			Entries      int64
		}
		if err := tx.Raw("SELECT COUNT(*) AS repositories, COALESCE(SUM(entry_count),0) AS entries FROM repository_index_snapshots").Scan(&totals).Error; err != nil {
			return err
		}
		if !exists && totals.Repositories >= int64(limits.maxRepositories()) {
			return ErrRepositoryLimit
		}
		if totals.Entries-int64(previous.EntryCount)+int64(len(records)) > int64(limits.maxEntriesTotal()) {
			return ErrEntryLimit
		}
		return tx.Exec(`INSERT INTO repository_index_snapshots (repository_id,generation,revision,records,entry_count)
			VALUES (?,?,?,CAST(? AS jsonb),?)
			ON CONFLICT (repository_id) DO UPDATE SET generation=EXCLUDED.generation,
			revision=EXCLUDED.revision,records=EXCLUDED.records,entry_count=EXCLUDED.entry_count`,
			repositoryID, generation+1, revision, string(encoded), len(records)).Error
	})
}
