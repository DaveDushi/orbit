package codevm

// publish.go: Orbit's GitHub side of a task. The commit, the branch and the pull request are made here with the Git
// Data API (blobs, a tree on the base commit, a commit, a new ref, a pull) and a token for the one repository, so the
// write token never reaches the VM. The branch is always new and under orbit/: GitHub refuses to create a ref that
// exists, and Orbit refuses any name that is not under orbit/ or that is the default branch. The read tools
// (repo_read_file, repo_search) use the contents and code search APIs with a read token.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/github"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// BranchPrefix is the prefix of every branch Orbit makes.
const BranchPrefix = "orbit/"

func repoPath(repository, rest string) string {
	owner, name, _ := strings.Cut(repository, "/")
	return "repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + rest
}

func defaultBranch(ctx context.Context, client *github.Client, token, repository string) (string, error) {
	value, err := client.Rest(ctx, token, http.MethodGet, repoPath(repository, ""), nil)
	if err != nil {
		return "", err
	}
	branch, _ := field(value, "default_branch").(string)
	if !safeWord.MatchString(branch) || strings.Contains(branch, "..") {
		return "", errors.New("the repository's default branch has a name Orbit does not use")
	}
	return branch, nil
}

// integer is a JSON number of the GitHub client (it decodes with UseNumber).
func integer(value any) int64 {
	number, _ := value.(json.Number)
	n, _ := number.Int64()
	return n
}

func field(value any, key string) any {
	object, _ := value.(map[string]any)
	return object[key]
}

var slugJunk = regexp.MustCompile(`[^a-z0-9]+`)

// scopeQualifier is a search qualifier that names other repositories (any case).
var scopeQualifier = regexp.MustCompile(`(?i)\b(repo|org|user|owner):`)

// BranchName is the task's new branch: orbit/<words of the title>-<end of the task id>.
func BranchName(task id.ID, brief string) string {
	slug := strings.Trim(slugJunk.ReplaceAllString(strings.ToLower(title(brief)), "-"), "-")
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
	}
	if slug == "" {
		slug = "task"
	}
	text := strings.ReplaceAll(task.String(), "-", "")
	return BranchPrefix + slug + "-" + text[len(text)-8:]
}

// checkBranch is the branch-only rule: a new branch under orbit/, never the default branch.
func checkBranch(branch, defaultBranch string) error {
	if !strings.HasPrefix(branch, BranchPrefix) || branch == defaultBranch || !safeWord.MatchString(branch) ||
		strings.Contains(branch, "..") || strings.HasSuffix(branch, ".lock") {
		return errors.New("Orbit only pushes new branches under " + BranchPrefix)
	}
	return nil
}

type pullResult struct {
	branch string
	number int64
	url    string
}

// publish makes the commit on the base commit, the new branch and the pull request.
func (s *Service) publish(ctx context.Context, token string, task *taskRow, manifest *Manifest) (*pullResult, error) {
	repository, base, baseBranch := task.Repository, *task.BaseSHA, *task.BaseBranch
	branch := BranchName(task.ID, task.Brief)
	if err := checkBranch(branch, baseBranch); err != nil {
		return nil, err
	}
	rest := func(method, path string, body any) (any, error) {
		return s.github.Rest(ctx, token, method, repoPath(repository, path), body)
	}
	baseCommit, err := rest(http.MethodGet, "/git/commits/"+base, nil)
	if err != nil {
		return nil, err
	}
	baseTree, _ := field(field(baseCommit, "tree"), "sha").(string)
	if baseTree == "" {
		return nil, errors.New("GitHub sent no tree for the base commit")
	}
	entries := make([]map[string]any, 0, len(manifest.Files))
	for _, file := range manifest.Files {
		if file.Status == "D" {
			entries = append(entries, map[string]any{"path": file.Path, "mode": "100644", "type": "blob", "sha": nil})
			continue
		}
		blob, err := rest(http.MethodPost, "/git/blobs", map[string]any{
			"content": base64.StdEncoding.EncodeToString(file.Content), "encoding": "base64"})
		if err != nil {
			return nil, err
		}
		sha, _ := field(blob, "sha").(string)
		entries = append(entries, map[string]any{"path": file.Path, "mode": file.Mode, "type": "blob", "sha": sha})
	}
	tree, err := rest(http.MethodPost, "/git/trees", map[string]any{"base_tree": baseTree, "tree": entries})
	if err != nil {
		return nil, err
	}
	treeSHA, _ := field(tree, "sha").(string)
	summary := strings.TrimSpace(deref(task.Result))
	message := title(task.Brief) + "\n\n" + clip(summary, 2000) + "\n\nMade by a coding agent through Orbit (code task " +
		task.ID.String() + ")."
	commit, err := rest(http.MethodPost, "/git/commits", map[string]any{"message": message, "tree": treeSHA,
		"parents": []string{base}})
	if err != nil {
		return nil, err
	}
	commitSHA, _ := field(commit, "sha").(string)
	if _, err := rest(http.MethodPost, "/git/refs", map[string]any{"ref": "refs/heads/" + branch, "sha": commitSHA}); err != nil {
		// A step that is run again finds its own branch (the name has the task id): only reuse it with its pull.
		if !github.IsKind(err, github.Unprocessable) {
			return nil, err
		}
		if pull, found, findErr := s.findPull(ctx, token, repository, branch); findErr != nil || found {
			return pull, findErr
		}
	}
	body := "## Brief\n\n" + quote(clip(task.Brief, 6000)) + "\n\n## The coding agent's summary\n\n" +
		quote(clip(orNone(summary), 6000)) + "\n\n---\nOpened by Orbit from a code task (" + task.ID.String() +
		"). Orbit never merges: review and merge it yourself."
	pull, err := rest(http.MethodPost, "/pulls", map[string]any{"title": title(task.Brief), "head": branch,
		"base": baseBranch, "body": body, "maintainer_can_modify": true})
	if err != nil {
		return nil, err
	}
	link, _ := field(pull, "html_url").(string)
	return &pullResult{branch: branch, number: integer(field(pull, "number")), url: link}, nil
}

// findPull is the open pull request of branch, when there is one.
func (s *Service) findPull(ctx context.Context, token, repository, branch string) (*pullResult, bool, error) {
	owner, _, _ := strings.Cut(repository, "/")
	value, err := s.github.Rest(ctx, token, http.MethodGet, repoPath(repository, "/pulls?state=all&head="+
		url.QueryEscape(owner+":"+branch)), nil)
	if err != nil {
		return nil, false, err
	}
	list, _ := value.([]any)
	if len(list) == 0 {
		return nil, false, nil
	}
	link, _ := field(list[0], "html_url").(string)
	return &pullResult{branch: branch, number: integer(field(list[0], "number")), url: link}, true, nil
}

func quote(text string) string { return "> " + strings.ReplaceAll(text, "\n", "\n> ") }

func orNone(text string) string {
	if text == "" {
		return "(none)"
	}
	return text
}

func clip(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	return string([]rune(text)[:n]) + "…"
}

// ---------------------------------------------------------------------------------------------
// The read tools

const maxReadBytes = 200_000

// readable is the project for a read tool, with a read token.
func (s *Service) readable(ctx context.Context, workspaceID, user, projectID id.ID) (string, string, string, error) {
	p, err := s.loadProject(ctx, workspaceID.String(), projectID.String(), user)
	if errors.Is(err, errProjectNotFound) {
		return "", "", noProject, nil
	}
	if err != nil {
		return "", "", "", err
	}
	if p.row == nil || !p.row.Enabled || p.repository == nil {
		return "", "", noProject, nil
	}
	repo, err := s.repoAccessOf(ctx, workspaceID, projectID)
	if err != nil {
		return "", "", "", err
	}
	token, err := s.token(ctx, repo, map[string]string{"contents": "read", "metadata": "read"})
	if err != nil {
		return "", "", "", err
	}
	return repo.repository, token, "", nil
}

func (s *Service) ReadFile(ctx context.Context, workspaceID, user, projectID id.ID, path, ref string) (*agent.CodeFile, string, error) {
	path = strings.Trim(path, "/")
	if !validRepoPath(path) || (ref != "" && (!safeWord.MatchString(ref) || strings.Contains(ref, ".."))) {
		return nil, "Give a file path inside the repository (and a branch, tag or commit as ref, or none).", nil
	}
	repository, token, refusal, err := s.readable(ctx, workspaceID, user, projectID)
	if err != nil || refusal != "" {
		return nil, refusal, err
	}
	query := ""
	if ref != "" {
		query = "?ref=" + url.QueryEscape(ref)
	}
	escaped := make([]string, 0, 8)
	for _, part := range strings.Split(path, "/") {
		escaped = append(escaped, url.PathEscape(part))
	}
	value, err := s.github.Rest(ctx, token, http.MethodGet, repoPath(repository, "/contents/"+strings.Join(escaped, "/")+query), nil)
	if github.IsKind(err, github.NotFound) {
		return nil, "There is no such file in " + repository + ".", nil
	}
	if err != nil {
		return nil, "", err
	}
	if list, isDir := value.([]any); isDir {
		names := make([]string, 0, len(list))
		for _, item := range list {
			name, _ := field(item, "name").(string)
			if kind, _ := field(item, "type").(string); kind == "dir" {
				name += "/"
			}
			names = append(names, name)
		}
		return &agent.CodeFile{Path: path, Ref: ref, Text: "A folder with: " + strings.Join(names, ", ")}, "", nil
	}
	encoded, _ := field(value, "content").(string)
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(encoded, "\n", ""))
	if err != nil || (encoded == "" && integer(field(value, "size")) != 0) {
		return nil, "This file is too large for GitHub's contents API (over 1 MB).", nil
	}
	if !utf8.Valid(data) {
		return nil, "This is a binary file.", nil
	}
	file := &agent.CodeFile{Path: path, Ref: ref, Text: string(data)}
	if len(data) > maxReadBytes {
		file.Text, file.Truncated = strings.ToValidUTF8(string(data[:maxReadBytes]), ""), true
	}
	return file, "", nil
}

func (s *Service) Search(ctx context.Context, workspaceID, user, projectID id.ID, query string) ([]agent.CodeSearchHit, string, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 200 || strings.ContainsAny(query, "\r\n") {
		return nil, "Give words to search for (at most 200 characters).", nil
	}
	repository, token, refusal, err := s.readable(ctx, workspaceID, user, projectID)
	if err != nil || refusal != "" {
		return nil, refusal, err
	}
	// The repo: qualifier is Orbit's, after the words: a qualifier in the words cannot widen it to another repository.
	words := scopeQualifier.ReplaceAllString(query, "")
	value, err := s.github.Rest(ctx, token, http.MethodGet, "search/code?per_page=20&q="+
		url.QueryEscape(words+" repo:"+repository), nil)
	if err != nil {
		if github.IsKind(err, github.RateLimited) {
			return nil, "GitHub's code search limit is reached. Try again in a minute.", nil
		}
		return nil, "", err
	}
	items, _ := field(value, "items").([]any)
	hits := make([]agent.CodeSearchHit, 0, len(items))
	for _, item := range items {
		path, _ := field(item, "path").(string)
		hits = append(hits, agent.CodeSearchHit{Path: path, Fragments: []string{}})
	}
	return hits, "", nil
}
