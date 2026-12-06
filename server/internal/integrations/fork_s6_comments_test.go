package integrations

import (
	"testing"
)

// Fork (S6): the mapping of GitHub comment deliveries (Rust github_comments.rs).
func TestGithubCommentMapping(t *testing.T) {
	slug := "orbit-demo"
	if !writtenByApp(map[string]any{"performed_via_github_app": map[string]any{"id": float64(7)}}, 7, nil) ||
		!writtenByApp(map[string]any{"user": map[string]any{"login": "orbit-demo[bot]"}}, 7, &slug) ||
		writtenByApp(map[string]any{"user": map[string]any{"login": "octo"}}, 7, &slug) {
		t.Fatal("own copies")
	}
	comment, ok := parseGithubComment(map[string]any{"id": float64(5), "body": "hi",
		"user": map[string]any{"login": "bad login!", "avatar_url": "https://evil.test/a.png"}})
	if !ok || comment.Login != "ghost" || comment.AvatarURL != nil || comment.ID != 5 {
		t.Fatalf("%+v", comment)
	}
	if _, ok := parseGithubComment(map[string]any{"id": float64(0)}); ok {
		t.Fatal("id 0")
	}
	labels := githubTaskLabels([]any{
		map[string]any{"name": "Orbit", "color": "ff0000"},
		map[string]any{"name": " bug ", "color": "D73A4A"},
		map[string]any{"name": "", "color": "ff0000"},
		map[string]any{"name": "docs", "color": "zz"},
	}, "orbit")
	if len(labels) != 2 || labels[0].Name != "bug" || labels[0].Color != "#d73a4a" || labels[1].Color != "#6e7681" {
		t.Fatalf("%+v", labels)
	}
}
