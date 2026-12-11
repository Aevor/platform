package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetIssueDetail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/example/project/issues/7" || r.Header.Get("Authorization") != "Bearer test-token" { t.Error("wrong issue request") }
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":9,"number":7,"title":"Real issue","state":"open","body":"Real body","user":{"login":"real-author"},"labels":[{"name":"bug"}],"html_url":"https://github.com/example/project/issues/7"}`))
	}))
	defer server.Close()
	client := NewClient(server.Client(), WithBaseURL(server.URL))
	issue, err := client.GetIssue(context.Background(), "test-token", "example", "project", 7)
	if err != nil || issue.Body == nil || *issue.Body != "Real body" || issue.User.Login != "real-author" || len(issue.Labels) != 1 { t.Fatalf("unexpected issue detail: %v", err) }
}
