package agent

// Agent Skills packages (Rust agent/skill_package.rs, https://agentskills.io/specification): a folder with
// SKILL.md (YAML front matter with name and description, then a Markdown body) and optional files such as scripts/,
// references/ and assets/. Read from a .zip or a public GitHub folder (also a skills.sh entry). A package is
// untrusted input: paths stay below the skill folder, symbolic links are refused, and every size is limited before
// and while it is read. Nothing here runs a script.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxSkillNameChars   = 64
	maxSkillDescription = 1_024
	maxSkillMDBytes     = 256 * 1024
	maxSkillFiles       = 100
	maxSkillFileBytes   = 512 * 1024
	maxSkillTotalBytes  = 2 * 1024 * 1024
	// MaxSkillZipBytes is the largest uploaded .zip.
	MaxSkillZipBytes  = 4 * 1024 * 1024
	maxZipEntries     = 500
	maxTreeBytes      = 8 * 1024 * 1024
	maxSkillPathChars = 200
	maxSkillPathDepth = 8
)

// SkillFile is one file of a skill, by its path below the skill folder.
type SkillFile struct {
	Path    string
	Content []byte
}

// SkillPackage is a checked skill.
type SkillPackage struct {
	Name, Description, Body string
	Files                   []SkillFile
}

// CheckedSkillName is a name as the spec wants it: 1–64 lowercase letters, digits and hyphens, no hyphen at either
// end and no two in a row.
func CheckedSkillName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	valid := name != "" && utf8.RuneCountInString(name) <= maxSkillNameChars && !strings.HasPrefix(name, "-") &&
		!strings.HasSuffix(name, "-") && !strings.Contains(name, "--")
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			valid = false
		}
	}
	if valid {
		return name, nil
	}
	return "", fmt.Errorf("The name \"%s\" is not valid: use 1–64 lowercase letters, digits and single hyphens "+
		"(for example pdf-forms).", truncateRunes(name, 80))
}

// CheckedSkillDescription is the description on one line: 1–1,024 characters, no control characters.
func CheckedSkillDescription(raw string) (string, error) {
	description := strings.Join(strings.FieldsFunc(raw, unicode.IsSpace), " ")
	if description == "" {
		return "", errors.New("The skill needs a description: what it does and when to use it.")
	}
	if utf8.RuneCountInString(description) > maxSkillDescription {
		return "", errors.New("The description may have at most 1,024 characters.")
	}
	if strings.ContainsFunc(description, unicode.IsControl) {
		return "", errors.New("The description may not contain control characters.")
	}
	return description, nil
}

// CheckedSkillBody is the Markdown body: \n line breaks, no NUL, at most 256 KiB.
func CheckedSkillBody(raw string) (string, error) {
	body := strings.Trim(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	if len(body) > maxSkillMDBytes {
		return "", errors.New("SKILL.md may have at most 256 KiB.")
	}
	if strings.Contains(body, "\x00") {
		return "", errors.New("SKILL.md may not contain NUL characters.")
	}
	return body, nil
}

// SafeSkillPath is a file path below the skill folder, or false when it could leave it: relative, / only, no empty,
// . or .. part, no \, : or control characters, at most 8 levels.
func SafeSkillPath(raw string) bool {
	if raw == "" || utf8.RuneCountInString(raw) > maxSkillPathChars || strings.HasPrefix(raw, "/") ||
		strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || r == '\\' || r == ':' }) {
		return false
	}
	parts := strings.Split(raw, "/")
	if len(parts) > maxSkillPathDepth {
		return false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// ParseSkillMD is name, description and the body of a SKILL.md.
func ParseSkillMD(text string) (string, string, string, error) {
	text = strings.ReplaceAll(strings.TrimLeft(text, "\uFEFF"), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return "", "", "", errors.New("SKILL.md must start with YAML front matter between --- lines.")
	}
	var front []string
	var body *string
	for rest != "" {
		line, after, found := strings.Cut(rest, "\n")
		if found {
			rest = after
		} else {
			rest = ""
		}
		bare := strings.TrimRightFunc(line, unicode.IsSpace)
		if bare == "---" || bare == "..." {
			remaining := rest
			body = &remaining
			break
		}
		front = append(front, bare)
	}
	if body == nil {
		return "", "", "", errors.New("The front matter of SKILL.md has no closing --- line.")
	}
	fields := frontMatter(front)
	field := func(key string) (string, bool) {
		for _, entry := range fields {
			if entry[0] == key {
				return entry[1], true
			}
		}
		return "", false
	}
	rawName, ok := field("name")
	if !ok {
		return "", "", "", errors.New("The front matter has no name.")
	}
	name, err := CheckedSkillName(rawName)
	if err != nil {
		return "", "", "", err
	}
	rawDescription, _ := field("description")
	description, err := CheckedSkillDescription(rawDescription)
	if err != nil {
		return "", "", "", err
	}
	checked, err := CheckedSkillBody(*body)
	if err != nil {
		return "", "", "", err
	}
	return name, description, checked, nil
}

func indented(line string) bool { return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") }

// frontMatter is the top-level scalar fields of a small YAML mapping: plain, quoted, folded (>) and literal (|)
// values, and plain values that go on over indented lines. Nested mappings and lists are skipped.
func frontMatter(lines []string) [][2]string {
	var fields [][2]string
	for index := 0; index < len(lines); {
		line := lines[index]
		index++
		if indented(line) || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") || strings.TrimSpace(line) == "" {
			continue
		}
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		start := index
		for index < len(lines) && (indented(lines[index]) || strings.TrimSpace(lines[index]) == "") {
			index++
		}
		more := lines[start:index]
		var parsed string
		switch {
		case strings.HasPrefix(value, "|") || strings.HasPrefix(value, ">"):
			indent := -1
			for _, item := range more {
				if strings.TrimSpace(item) != "" {
					width := len(item) - len(strings.TrimLeftFunc(item, unicode.IsSpace))
					if indent < 0 || width < indent {
						indent = width
					}
				}
			}
			indent = max(indent, 0)
			block := make([]string, 0, len(more))
			for _, item := range more {
				if len(item) >= indent {
					block = append(block, strings.TrimRightFunc(item[indent:], unicode.IsSpace))
				} else {
					block = append(block, "")
				}
			}
			if strings.HasPrefix(value, "|") {
				parsed = strings.TrimSpace(strings.Join(block, "\n"))
			} else {
				parsed = strings.TrimSpace(strings.Join(block, " "))
			}
		case strings.HasPrefix(value, `"`):
			parts := []string{value[1:]}
			for _, item := range more {
				parts = append(parts, strings.TrimSpace(item))
			}
			parsed = doubleQuoted(strings.Join(parts, " "))
		case strings.HasPrefix(value, "'"):
			parts := []string{value[1:]}
			for _, item := range more {
				parts = append(parts, strings.TrimSpace(item))
			}
			joined := strings.Join(parts, " ")
			end := strings.LastIndex(joined, "'")
			if end < 0 {
				end = len(joined)
			}
			parsed = strings.ReplaceAll(joined[:end], "''", "'")
		case value == "":
			// A nested mapping or list.
			continue
		default:
			parts := []string{value}
			for _, item := range more {
				if trimmed := strings.TrimSpace(item); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
			parsed = strings.Join(parts, " ")
		}
		fields = append(fields, [2]string{key, parsed})
	}
	return fields
}

// doubleQuoted is the text of a YAML double-quoted value (after its opening quote).
func doubleQuoted(raw string) string {
	var text strings.Builder
	runes := []rune(raw)
	for index := 0; index < len(runes); index++ {
		switch runes[index] {
		case '"':
			return text.String()
		case '\\':
			index++
			if index >= len(runes) {
				return text.String()
			}
			switch runes[index] {
			case 'n':
				text.WriteByte('\n')
			case 't':
				text.WriteByte('\t')
			default:
				text.WriteRune(runes[index])
			}
		default:
			text.WriteRune(runes[index])
		}
	}
	return text.String()
}

// NewSkillPackage is a package from SKILL.md and the other files, with every limit checked.
func NewSkillPackage(skillMD []byte, files []SkillFile) (*SkillPackage, error) {
	if len(skillMD) > maxSkillMDBytes {
		return nil, errors.New("SKILL.md may have at most 256 KiB.")
	}
	if !utf8.Valid(skillMD) {
		return nil, errors.New("SKILL.md is not UTF-8 text.")
	}
	name, description, body, err := ParseSkillMD(string(skillMD))
	if err != nil {
		return nil, err
	}
	if len(files) > maxSkillFiles {
		return nil, fmt.Errorf("A skill may have at most %d files besides SKILL.md.", maxSkillFiles)
	}
	total := len(skillMD)
	for _, file := range files {
		if !SafeSkillPath(file.Path) {
			return nil, fmt.Errorf("The path %s is not allowed.", file.Path)
		}
		if len(file.Content) > maxSkillFileBytes {
			return nil, fmt.Errorf("%s is larger than 512 KiB.", file.Path)
		}
		total += len(file.Content)
	}
	if total > maxSkillTotalBytes {
		return nil, errors.New("A skill may have at most 2 MiB of files.")
	}
	return &SkillPackage{Name: name, Description: description, Body: body, Files: files}, nil
}

// skippedZipPath: files that zip tools add and a skill never needs.
func skippedZipPath(path string) bool {
	return strings.HasPrefix(path, "__MACOSX/") || path[strings.LastIndexByte(path, '/')+1:] == ".DS_Store"
}

// SkillFromZip is a package from an uploaded .zip: SKILL.md at its top, or in its one top folder. Any entry whose
// path could leave the folder, any symbolic link and any encrypted entry refuse the whole file; sizes are checked
// while reading, not only from the zip's own (untrusted) numbers.
func SkillFromZip(data []byte) (*SkillPackage, error) {
	if len(data) > MaxSkillZipBytes {
		return nil, errors.New("The .zip may have at most 4 MiB.")
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("The file is not a valid .zip.")
	}
	if len(archive.File) > maxZipEntries {
		return nil, fmt.Errorf("The .zip may have at most %d entries.", maxZipEntries)
	}
	type entry struct {
		file     *zip.File
		path     string
		declared uint64
	}
	var entries []entry
	for _, file := range archive.File {
		name := file.Name
		if file.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("The .zip has a symbolic link (%s); skills may not have links.", name)
		}
		if file.Flags&0x1 != 0 {
			return nil, errors.New("The .zip has encrypted entries.")
		}
		isDir := strings.HasSuffix(name, "/")
		path := strings.TrimRight(name, "/")
		if path == "" && isDir {
			continue
		}
		if !SafeSkillPath(path) {
			return nil, fmt.Errorf("The .zip has an entry whose path is not allowed (%s).", truncateRunes(name, 120))
		}
		if !isDir && !skippedZipPath(path) {
			entries = append(entries, entry{file, path, file.UncompressedSize64})
		}
	}
	prefix := ""
	hasTop := false
	var tops []string
	for _, item := range entries {
		if item.path == "SKILL.md" {
			hasTop = true
		}
		if folder, ok := strings.CutSuffix(item.path, "/SKILL.md"); ok && !strings.Contains(folder, "/") {
			tops = append(tops, folder)
		}
	}
	if !hasTop {
		switch len(tops) {
		case 0:
			return nil, errors.New("The .zip has no SKILL.md at its top or in one top folder.")
		case 1:
			prefix = tops[0] + "/"
		default:
			return nil, errors.New("The .zip has more than one skill; upload one skill per .zip.")
		}
	}
	var skillMD []byte
	var files []SkillFile
	total := 0
	for _, item := range entries {
		relative, ok := strings.CutPrefix(item.path, prefix)
		if !ok {
			continue
		}
		limit := maxSkillFileBytes
		if relative == "SKILL.md" {
			limit = maxSkillMDBytes
		}
		if item.declared > uint64(limit) {
			return nil, fmt.Errorf("%s is too large.", relative)
		}
		reader, err := item.file.Open()
		if err != nil {
			return nil, errors.New("The .zip could not be read.")
		}
		content, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
		reader.Close()
		if err != nil {
			return nil, errors.New("The .zip could not be read.")
		}
		if len(content) > limit {
			return nil, fmt.Errorf("%s is too large.", relative)
		}
		total += len(content)
		if total > maxSkillTotalBytes {
			return nil, errors.New("A skill may have at most 2 MiB of files.")
		}
		if relative == "SKILL.md" {
			skillMD = content
		} else {
			if len(files) >= maxSkillFiles {
				return nil, fmt.Errorf("A skill may have at most %d files besides SKILL.md.", maxSkillFiles)
			}
			files = append(files, SkillFile{Path: relative, Content: content})
		}
	}
	if skillMD == nil {
		return nil, errors.New("The .zip has no SKILL.md.")
	}
	return NewSkillPackage(skillMD, files)
}

// ---------------------------------------------------------------------------------------------
// GitHub and skills.sh

// GitSource is where a skill is on GitHub.
type GitSource struct {
	// Kind is github or skills_sh.
	Kind, Owner, Repo string
	// GitRef is a branch, tag or commit; HEAD: the default branch.
	GitRef string
	// Path is the skill folder, or where to look for Skill; "": the repository's top.
	Path string
	// Skill is the folder name to find below Path (skills.sh, owner/repo@skill); "" for none.
	Skill string
	// URL is the address as given, for the skill's source.
	URL string
}

// SkillSources are the GitHub hosts Orbit reads from (tests point them at a local server).
type SkillSources struct{ API, Raw *url.URL }

// SkillSourcesFromEnv is ORBIT_AGENT_SKILLS_GITHUB_API and ORBIT_AGENT_SKILLS_GITHUB_RAW: for local tests only.
func SkillSourcesFromEnv() SkillSources {
	sources := SkillSources{}
	sources.API, _ = url.Parse("https://api.github.com")
	sources.Raw, _ = url.Parse("https://raw.githubusercontent.com")
	read := func(key string) *url.URL {
		parsed, err := parseURL(os.Getenv(key))
		if err != nil {
			return nil
		}
		return parsed
	}
	if api := read("ORBIT_AGENT_SKILLS_GITHUB_API"); api != nil {
		slog.Warn("ORBIT_AGENT_SKILLS_GITHUB_API is set: for local tests only", "api", api.String())
		sources.API = api
	}
	if raw := read("ORBIT_AGENT_SKILLS_GITHUB_RAW"); raw != nil {
		sources.Raw = raw
	}
	return sources
}

func asciiAll(text string, allowed func(r rune) bool) bool {
	for _, r := range text {
		if r >= 128 || !allowed(r) {
			return false
		}
	}
	return true
}

func alnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func ownerOK(owner string) bool {
	return len(owner) >= 1 && len(owner) <= 39 && asciiAll(owner, func(r rune) bool { return alnum(r) || r == '-' })
}

func repoOK(repo string) bool {
	return len(repo) >= 1 && len(repo) <= 100 && repo != "." && repo != ".." &&
		asciiAll(repo, func(r rune) bool { return alnum(r) || r == '-' || r == '_' || r == '.' })
}

func refOK(ref string) bool {
	return len(ref) >= 1 && len(ref) <= 200 && !strings.Contains(ref, "..") && !strings.HasPrefix(ref, "/") &&
		asciiAll(ref, func(r rune) bool { return alnum(r) || r == '-' || r == '_' || r == '.' || r == '/' })
}

// ParseSkillSource reads a source an admin entered: a GitHub folder, a skills.sh entry, or the skills CLI forms
// owner/repo, owner/repo/path and owner/repo@skill.
func ParseSkillSource(raw string) (*GitSource, error) {
	raw = strings.TrimSpace(raw)
	refuse := errors.New("Enter a GitHub folder (https://github.com/owner/repo/tree/main/skills/name), a skills.sh " +
		"page (https://skills.sh/owner/repo/name) or owner/repo@name.")
	var kind string
	var parts []string
	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "https" || parsed.Port() != "" || parsed.User != nil {
			return nil, refuse
		}
		switch strings.ToLower(parsed.Hostname()) {
		case "github.com", "www.github.com":
			kind = "github"
		case "skills.sh", "www.skills.sh":
			kind = "skills_sh"
		default:
			return nil, errors.New("Skills install only from github.com or skills.sh.")
		}
		for _, part := range strings.Split(parsed.EscapedPath(), "/") {
			if part == "" {
				continue
			}
			decoded, err := url.PathUnescape(part)
			if err != nil {
				decoded = part
			}
			parts = append(parts, strings.ToValidUTF8(decoded, "�"))
		}
	} else {
		path, skill, hasSkill := strings.Cut(raw, "@")
		for _, part := range strings.Split(path, "/") {
			if part != "" {
				parts = append(parts, part)
			}
		}
		if hasSkill {
			if len(parts) != 2 {
				return nil, refuse
			}
			parts = append(parts, skill)
			kind = "skills_sh"
		} else {
			if len(parts) < 2 {
				return nil, refuse
			}
			github := []string{parts[0], parts[1]}
			if len(parts) > 2 {
				github = append(github, "tree", "HEAD")
				github = append(github, parts[2:]...)
			}
			parts, kind = github, "github"
		}
	}
	if len(parts) < 2 {
		return nil, refuse
	}
	owner, repo, rest := parts[0], strings.TrimSuffix(parts[1], ".git"), parts[2:]
	if !ownerOK(owner) || !repoOK(repo) {
		return nil, refuse
	}
	source := &GitSource{Kind: kind, Owner: owner, Repo: repo, GitRef: "HEAD", URL: truncateRunes(raw, 500)}
	if kind == "skills_sh" {
		if len(rest) != 1 {
			return nil, refuse
		}
		skill, err := CheckedSkillName(rest[0])
		if err != nil {
			return nil, err
		}
		source.Skill = skill
	} else if len(rest) > 0 {
		if len(rest) < 2 || (rest[0] != "tree" && rest[0] != "blob") {
			return nil, refuse
		}
		path := rest[2:]
		if rest[0] == "blob" {
			if len(path) == 0 || path[len(path)-1] != "SKILL.md" {
				return nil, refuse
			}
			path = path[:len(path)-1]
		}
		source.GitRef, source.Path = rest[1], strings.Join(path, "/")
	}
	if !refOK(source.GitRef) || (source.Path != "" && !SafeSkillPath(source.Path)) {
		return nil, refuse
	}
	return source, nil
}

type treeEntry struct {
	Path string  `json:"path"`
	Kind string  `json:"type"`
	Mode string  `json:"mode"`
	Size *uint64 `json:"size"`
}

// joinedURL is base + segments, each segment percent-encoded.
func joinedURL(base *url.URL, segments ...string) *url.URL {
	copied := *base
	path := strings.TrimSuffix(copied.Path, "/")
	escaped := strings.TrimSuffix(copied.EscapedPath(), "/")
	for _, segment := range segments {
		path += "/" + segment
		escaped += "/" + url.PathEscape(segment)
	}
	copied.Path, copied.RawPath = path, escaped
	return &copied
}

func githubStatusFailure(status int, what string) error {
	switch status {
	case 301, 302, 307, 308:
		return fmt.Errorf("GitHub answered with a redirect for %s: the repository may have moved. Use its new address.", what)
	case 404:
		return fmt.Errorf("%s was not found on GitHub. Only public repositories can be installed.", what)
	case 403, 429:
		return errors.New("GitHub refused the request (rate limit). Try again later.")
	}
	return fmt.Errorf("GitHub answered HTTP %d for %s.", status, what)
}

// skillFolder is the folder of the skill in the repository's listing.
func skillFolder(source *GitSource, tree []treeEntry) (string, error) {
	below := func(path string) bool {
		return source.Path == "" || path == source.Path || strings.HasPrefix(path, source.Path+"/")
	}
	if source.Skill == "" {
		wanted := "SKILL.md"
		if source.Path != "" {
			wanted = source.Path + "/SKILL.md"
		}
		for _, entry := range tree {
			if entry.Kind == "blob" && entry.Path == wanted {
				return source.Path, nil
			}
		}
		where := source.Path
		if where == "" {
			where = "the repository's top"
		}
		return "", fmt.Errorf("No SKILL.md in %s. Link the skill's folder (the one with SKILL.md).", where)
	}
	var found []string
	for _, entry := range tree {
		if entry.Kind != "blob" {
			continue
		}
		folder := ""
		if entry.Path != "SKILL.md" {
			var ok bool
			if folder, ok = strings.CutSuffix(entry.Path, "/SKILL.md"); !ok {
				continue
			}
		}
		named := folder[strings.LastIndexByte(folder, '/')+1:]
		if named == "" {
			named = source.Repo
		}
		if named == source.Skill && below(folder) {
			found = append(found, folder)
		}
	}
	if len(found) == 0 {
		return "", fmt.Errorf("No folder named %s with a SKILL.md in %s/%s.", source.Skill, source.Owner, source.Repo)
	}
	sort.Slice(found, func(a, b int) bool {
		depthA, depthB := strings.Count(found[a], "/"), strings.Count(found[b], "/")
		if depthA != depthB {
			return depthA < depthB
		}
		return found[a] < found[b]
	})
	return found[0], nil
}

// FetchSkill downloads a skill from public GitHub with the guarded client. The listing gives every size first, so
// a too large skill fails before any file is downloaded.
func FetchSkill(ctx context.Context, outbound *Outbound, sources SkillSources, source *GitSource) (*SkillPackage, error) {
	failure := func(err error) error { return fmt.Errorf("GitHub could not be read: %s.", err.Error()) }
	treeURL := joinedURL(sources.API, "repos", source.Owner, source.Repo, "git", "trees", source.GitRef)
	treeURL.RawQuery = "recursive=1"
	status, data, err := outbound.GetBytes(ctx, treeURL, maxTreeBytes)
	if err != nil {
		return nil, failure(err)
	}
	if status != 200 {
		return nil, githubStatusFailure(status, source.Owner+"/"+source.Repo)
	}
	var tree struct {
		Tree      []treeEntry `json:"tree"`
		Truncated bool        `json:"truncated"`
	}
	if json.Unmarshal(data, &tree) != nil {
		return nil, errors.New("GitHub answered in an unexpected way.")
	}
	folder, err := skillFolder(source, tree.Tree)
	if err != nil {
		if tree.Truncated {
			return nil, errors.New("The repository is too large to list. Link the skill's folder (…/tree/<branch>/<folder>).")
		}
		return nil, err
	}
	prefix := ""
	if folder != "" {
		prefix = folder + "/"
	}
	var wanted []string
	var total uint64
	for _, entry := range tree.Tree {
		relative, ok := strings.CutPrefix(entry.Path, prefix)
		// A nested skill is its own skill.
		if !ok || entry.Kind == "tree" || entry.Kind == "commit" || relative == "" {
			continue
		}
		if entry.Mode == "120000" {
			return nil, fmt.Errorf("%s is a symbolic link; skills may not have links.", relative)
		}
		if !SafeSkillPath(relative) {
			return nil, fmt.Errorf("The path %s is not allowed.", relative)
		}
		var size uint64
		if entry.Size != nil {
			size = *entry.Size
		}
		limit := uint64(maxSkillFileBytes)
		if relative == "SKILL.md" {
			limit = maxSkillMDBytes
		}
		if size > limit {
			return nil, fmt.Errorf("%s is too large.", relative)
		}
		total += size
		wanted = append(wanted, relative)
	}
	if len(wanted) > maxSkillFiles+1 {
		return nil, fmt.Errorf("A skill may have at most %d files besides SKILL.md.", maxSkillFiles)
	}
	if total > maxSkillTotalBytes {
		return nil, errors.New("A skill may have at most 2 MiB of files.")
	}
	var skillMD []byte
	var files []SkillFile
	for _, relative := range wanted {
		segments := []string{source.Owner, source.Repo}
		segments = append(segments, strings.Split(source.GitRef, "/")...)
		segments = append(segments, strings.Split(prefix+relative, "/")...)
		limit := maxSkillFileBytes
		if relative == "SKILL.md" {
			limit = maxSkillMDBytes
		}
		status, content, err := outbound.GetBytes(ctx, joinedURL(sources.Raw, segments...), limit)
		if err != nil {
			return nil, failure(err)
		}
		if status != 200 {
			return nil, githubStatusFailure(status, relative)
		}
		if relative == "SKILL.md" {
			skillMD = content
		} else {
			files = append(files, SkillFile{Path: relative, Content: content})
		}
	}
	if skillMD == nil {
		return nil, errors.New("The folder has no SKILL.md.")
	}
	return NewSkillPackage(skillMD, files)
}
