package repositories

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Aevor/platform/services/api/internal/auth"
	"github.com/Aevor/platform/services/api/internal/github"
	"github.com/Aevor/platform/services/api/internal/users"
)

// RecommendationSummary describes a synced open issue, not a fabricated
// personal match. Skill evidence and match scores remain absent.
type RecommendationSummary struct {
	ID uuid.UUID `json:"id"`
	SelectedRepositoryID uuid.UUID `json:"selected_repository_id"`
	IssueNumber int `json:"issue_number"`
	Title string `json:"title"`
	Repository string `json:"repository"`
}

func (s *gormStore) ListOpenIssueCandidates(userID uuid.UUID) ([]RecommendationSummary, error) {
	rows := make([]RecommendationSummary, 0)
	err := s.db.Table("repository_issues AS i").
		Select("i.id, i.selected_repository_id, i.number AS issue_number, i.title, r.full_name AS repository").
		Joins("JOIN selected_repositories r ON r.id = i.selected_repository_id").
		Where("r.user_id = ? AND i.state = ?", userID, "open").
		Order("i.github_updated_at DESC, i.id ASC").Limit(100).Scan(&rows).Error
	return rows, err
}

func (h *Handler) GetRecommendations(c *gin.Context) {
	userID, ok := auth.GetAuthenticatedUserID(c)
	if !ok { c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"}); return }
	store, ok := h.service.store.(interface { ListOpenIssueCandidates(uuid.UUID) ([]RecommendationSummary, error) })
	if !ok { c.JSON(http.StatusServiceUnavailable, gin.H{"error": "recommendations_unavailable"}); return }
	rows, err := store.ListOpenIssueCandidates(userID)
	if err != nil { c.JSON(http.StatusInternalServerError, gin.H{"error": "internal"}); return }
	c.JSON(http.StatusOK, rows)
}

type IssueDetailResponse struct {
	SelectedRepositoryID uuid.UUID `json:"selected_repository_id"`
	IssueNumber int `json:"issue_number"`
	GithubIssueID int64 `json:"github_issue_id"`
	Repository string `json:"repository"`
	Title string `json:"title"`
	State string `json:"state"`
	AuthorLogin string `json:"author_login,omitempty"`
	Body *string `json:"body"`
	Labels []string `json:"labels"`
	HTMLURL string `json:"html_url,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	ClosedAt *time.Time `json:"closed_at,omitempty"`
}

func (h *Handler) GetIssueDetails(c *gin.Context) {
	userID, ok := auth.GetAuthenticatedUserID(c)
	if !ok { c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"}); return }
	id, err := uuid.Parse(c.Param("id"))
	number, numberErr := strconv.Atoi(c.Param("issueID"))
	if err != nil || numberErr != nil || number < 1 { c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"}); return }
	selected, err := h.service.store.FindByUserAndID(userID, id)
	if errors.Is(err, ErrSelectedNotFound) { c.JSON(http.StatusNotFound, gin.H{"error": "repository_not_found"}); return }
	if err != nil { c.JSON(http.StatusInternalServerError, gin.H{"error": "internal"}); return }
	token, err := h.service.users.DecryptedGitHubToken(userID, h.service.encryptionKey)
	if errors.Is(err, users.ErrGitHubTokenMissing) { c.JSON(http.StatusForbidden, gin.H{"error": "github_token_missing"}); return }
	if err != nil { c.JSON(http.StatusInternalServerError, gin.H{"error": "internal"}); return }
	issue, err := h.service.github.GetIssue(c.Request.Context(), token, selected.OwnerLogin, selected.Name, number)
	if err != nil {
		switch {
		case errors.Is(err, github.ErrRepositoryNotFound): c.JSON(http.StatusNotFound, gin.H{"error": "issue_not_found"})
		case errors.Is(err, github.ErrUnauthorized): c.JSON(http.StatusForbidden, gin.H{"error": "github_access_denied"})
		case errors.Is(err, github.ErrRateLimited): c.JSON(http.StatusTooManyRequests, gin.H{"error": "github_rate_limited"})
		default: c.JSON(http.StatusBadGateway, gin.H{"error": "github_unavailable"})
		}
		return
	}
	labels := make([]string, 0, len(issue.Labels))
	for _, label := range issue.Labels { if label.Name != "" { labels = append(labels, label.Name) } }
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, IssueDetailResponse{SelectedRepositoryID: id, IssueNumber: issue.Number, GithubIssueID: issue.ID, Repository: selected.FullName, Title: issue.Title, State: issue.State, AuthorLogin: issue.User.Login, Body: issue.Body, Labels: labels, HTMLURL: issue.HTMLURL, CreatedAt: issue.CreatedAt, UpdatedAt: issue.UpdatedAt, ClosedAt: issue.ClosedAt})
}
