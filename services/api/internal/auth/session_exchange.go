package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const exchangeTTL = 2 * time.Minute
var errInvalidExchange = errors.New("invalid or expired exchange code")

type exchangeRecord struct {
	Hash string `gorm:"primaryKey;size:64"`
	UserID uuid.UUID `gorm:"type:uuid;not null"`
	ExpiresAt time.Time `gorm:"index;not null"`
}

func (exchangeRecord) TableName() string { return "oauth_session_exchanges" }

type exchangeStore interface {
	put(context.Context, exchangeRecord) error
	take(context.Context, string, time.Time) (uuid.UUID, error)
}

type postgresExchangeStore struct { db *gorm.DB }
func MigrateExchanges(db *gorm.DB) error { return db.AutoMigrate(&exchangeRecord{}) }
func (h *Handler) WithPostgresExchanges(db *gorm.DB) *Handler {
	h.exchanges = &postgresExchangeStore{db: db}
	return h
}

func (s *postgresExchangeStore) put(ctx context.Context, record exchangeRecord) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at <= ?", time.Now().UTC()).Delete(&exchangeRecord{}).Error; err != nil { return err }
		return tx.Create(&record).Error
	})
}

func (s *postgresExchangeStore) take(ctx context.Context, hash string, now time.Time) (uuid.UUID, error) {
	var record exchangeRecord
	result := s.db.WithContext(ctx).Raw("DELETE FROM oauth_session_exchanges WHERE hash = ? AND expires_at > ? RETURNING user_id", hash, now).Scan(&record)
	if result.Error != nil { return uuid.Nil, result.Error }
	if result.RowsAffected != 1 || record.UserID == uuid.Nil { return uuid.Nil, errInvalidExchange }
	return record.UserID, nil
}

type memoryExchangeStore struct {
	mu sync.Mutex
	records map[string]exchangeRecord
}
func newMemoryExchangeStore() *memoryExchangeStore { return &memoryExchangeStore{records: make(map[string]exchangeRecord)} }
func (s *memoryExchangeStore) put(_ context.Context, record exchangeRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, value := range s.records { if !value.ExpiresAt.After(time.Now()) { delete(s.records, key) } }
	if len(s.records) >= 1024 { return errors.New("exchange capacity reached") }
	s.records[record.Hash] = record
	return nil
}
func (s *memoryExchangeStore) take(_ context.Context, hash string, now time.Time) (uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.records[hash]
	delete(s.records, hash)
	if !ok || !record.ExpiresAt.After(now) { return uuid.Nil, errInvalidExchange }
	return record.UserID, nil
}

func hashExchange(code string) string {
	hash := sha256.Sum256([]byte(code))
	return hex.EncodeToString(hash[:])
}

func issueExchange(ctx context.Context, store exchangeStore, id uuid.UUID) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil { return "", err }
	code := base64.RawURLEncoding.EncodeToString(raw)
	err := store.put(ctx, exchangeRecord{Hash: hashExchange(code), UserID: id, ExpiresAt: time.Now().UTC().Add(exchangeTTL)})
	if err != nil { return "", err }
	return code, nil
}

func (h *Handler) ExchangeSession(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var request struct { Code string `json:"code"` }
	if err := c.ShouldBindJSON(&request); err != nil || len(request.Code) != 43 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_exchange"})
		return
	}
	id, err := h.exchanges.take(c.Request.Context(), hashExchange(request.Code), time.Now().UTC())
	if err != nil {
		if errors.Is(err, errInvalidExchange) { c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_exchange"}) } else { c.JSON(http.StatusInternalServerError, gin.H{"error": "internal"}) }
		return
	}
	token, err := h.service.jwtManager.Issue(id, defaultTTL)
	if err != nil { c.JSON(http.StatusInternalServerError, gin.H{"error": "internal"}); return }
	c.JSON(http.StatusOK, gin.H{"token": token})
}
