package agent

// The Rust unit tests of skill_package.rs and shopify.rs.

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

const testSkill = "---\nname: pdf-forms\ndescription: Fill PDF forms. Use when the driver sends a form.\n---\n# PDF forms\n\nRun scripts/fill.sh.\n"

func zipOf(t *testing.T, entries [][2]string) []byte {
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, entry := range entries {
		file, err := writer.Create(entry[0])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte(entry[1]))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestSkillNamesFollowTheSpec(t *testing.T) {
	for _, good := range []string{"pdf", "pdf-forms", "a1-b2"} {
		if name, err := CheckedSkillName(good); err != nil || name != good {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{"", "PDF", "-pdf", "pdf-", "pdf--forms", "pdf_forms", "pdf forms", strings.Repeat("a", 65)} {
		if _, err := CheckedSkillName(bad); err == nil {
			t.Errorf("%q is not a name", bad)
		}
	}
}

func TestFrontMatterReadsPlainQuotedAndBlockValues(t *testing.T) {
	name, description, body, err := ParseSkillMD("---\nname: \"brand-voice\"\nlicense: MIT\nmetadata:\n  author: someone\n" +
		"  version: \"1\"\ndescription: >\n  Write in the brand voice.\n  Use for blog posts.\n---\n\nBody line\n")
	if err != nil || name != "brand-voice" || description != "Write in the brand voice. Use for blog posts." ||
		body != "Body line" {
		t.Fatalf("%q %q %q %v", name, description, body, err)
	}
	if _, description, _, err := ParseSkillMD("---\r\nname: x\r\ndescription: 'It''s short'\r\n---\r\nB"); err != nil ||
		description != "It's short" {
		t.Fatalf("%q %v", description, err)
	}
	for _, bad := range []string{"# no front matter", "---\nname: x\n", "---\nname: x\n---\nbody"} {
		if _, _, _, err := ParseSkillMD(bad); err == nil {
			t.Errorf("%q is refused", bad)
		}
	}
}

func TestAZipWithSkillMDAtTheTopOrInOneFolderIsRead(t *testing.T) {
	p, err := SkillFromZip(zipOf(t, [][2]string{{"SKILL.md", testSkill}, {"scripts/fill.sh", "echo hi"}}))
	if err != nil || p.Name != "pdf-forms" || len(p.Files) != 1 || p.Files[0].Path != "scripts/fill.sh" ||
		string(p.Files[0].Content) != "echo hi" {
		t.Fatal(p, err)
	}
	p, err = SkillFromZip(zipOf(t, [][2]string{{"pdf-forms/SKILL.md", testSkill}, {"pdf-forms/references/fields.md", "x"},
		{"__MACOSX/pdf-forms/._SKILL.md", "junk"}}))
	if err != nil || len(p.Files) != 1 || p.Files[0].Path != "references/fields.md" {
		t.Fatal(p, err)
	}
	if _, err := SkillFromZip(zipOf(t, [][2]string{{"README.md", "x"}})); err == nil {
		t.Fatal("no SKILL.md")
	}
	if _, err := SkillFromZip([]byte("not a zip")); err == nil {
		t.Fatal("not a zip")
	}
	for _, evil := range []string{"../evil.sh", "/etc/passwd", "a/../../b", "a\\..\\b", "C:/x", "./x"} {
		_, err := SkillFromZip(zipOf(t, [][2]string{{"SKILL.md", testSkill}, {evil, "x"}}))
		if err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("%s: %v", evil, err)
		}
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	file, _ := writer.Create("SKILL.md")
	_, _ = file.Write([]byte(testSkill))
	header := &zip.FileHeader{Name: "scripts/secret"}
	header.SetMode(os.ModeSymlink | 0o777)
	link, _ := writer.CreateHeader(header)
	_, _ = link.Write([]byte("/etc/shadow"))
	_ = writer.Close()
	if _, err := SkillFromZip(out.Bytes()); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatal(err)
	}
}

func TestSkillSizesAndCountsAreLimited(t *testing.T) {
	big := strings.Repeat("a", maxSkillFileBytes+1)
	if _, err := SkillFromZip(zipOf(t, [][2]string{{"SKILL.md", testSkill}, {"big.txt", big}})); err == nil ||
		!strings.Contains(err.Error(), "too large") {
		t.Fatal(err)
	}
	entries := [][2]string{{"SKILL.md", testSkill}}
	for i := 0; i <= maxSkillFiles; i++ {
		entries = append(entries, [2]string{fmt.Sprintf("f%d.txt", i), "x"})
	}
	if _, err := SkillFromZip(zipOf(t, entries)); err == nil || !strings.Contains(err.Error(), "at most 100 files") {
		t.Fatal(err)
	}
	part := strings.Repeat("a", maxSkillFileBytes)
	entries = [][2]string{{"SKILL.md", testSkill}}
	for i := 0; i < 5; i++ {
		entries = append(entries, [2]string{fmt.Sprintf("p%d.txt", i), part})
	}
	if _, err := SkillFromZip(zipOf(t, entries)); err == nil || !strings.Contains(err.Error(), "2 MiB") {
		t.Fatal(err)
	}
	if _, err := SkillFromZip(make([]byte, MaxSkillZipBytes+1)); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatal(err)
	}
}

func TestSkillSourcesAreReadFromGitHubSkillsShAndShortForms(t *testing.T) {
	tree, err := ParseSkillSource("https://github.com/acme/skills/tree/main/skills/pdf-forms")
	if err != nil || tree.Kind != "github" || tree.Owner != "acme" || tree.Repo != "skills" || tree.GitRef != "main" ||
		tree.Path != "skills/pdf-forms" || tree.Skill != "" {
		t.Fatal(tree, err)
	}
	if blob, err := ParseSkillSource("https://github.com/acme/skills/blob/v1/pdf/SKILL.md"); err != nil ||
		blob.GitRef != "v1" || blob.Path != "pdf" {
		t.Fatal(blob, err)
	}
	if repo, err := ParseSkillSource("https://github.com/acme/one-skill.git"); err != nil || repo.Repo != "one-skill" ||
		repo.GitRef != "HEAD" || repo.Path != "" {
		t.Fatal(repo, err)
	}
	if sh, err := ParseSkillSource("https://skills.sh/acme/skills/pdf-forms"); err != nil || sh.Kind != "skills_sh" ||
		sh.Skill != "pdf-forms" {
		t.Fatal(sh, err)
	}
	if short, err := ParseSkillSource("acme/skills@pdf-forms"); err != nil || short.Skill != "pdf-forms" {
		t.Fatal(short, err)
	}
	if path, err := ParseSkillSource("acme/skills/skills/pdf"); err != nil || path.Path != "skills/pdf" {
		t.Fatal(path, err)
	}
	for _, bad := range []string{"http://github.com/a/b", "https://evil.example/a/b", "https://github.com:8443/a/b",
		"https://user@github.com/a/b", "https://github.com/a", "a/b/../x", "https://github.com/a/b/tree/..%2f/x",
		"https://skills.sh/a/b", "a"} {
		if _, err := ParseSkillSource(bad); err == nil {
			t.Errorf("%s is refused", bad)
		}
	}
}

func TestShopifyHelpers(t *testing.T) {
	for data, want := range map[string]string{"\xFF\xD8\xFF\xE0rest": "image/jpeg", "\x89PNG\r\n\x1a\nrest": "image/png",
		"GIF89a..": "image/gif", "RIFF\x00\x00\x00\x00WEBPVP8 ": "image/webp", "<svg xmlns='http://www.w3.org/2000/svg'/>": "",
		"%PDF-1.7": "", "": ""} {
		if mime, _, _ := ImageType([]byte(data)); mime != want {
			t.Errorf("%q: %s", data, mime)
		}
	}
	if uploadName("Hero shot (final).PNG", "jpg") != "Hero-shot--final.jpg" || uploadName("\"><script>.png", "png") != "script.png" ||
		uploadName("...", "gif") != "image.gif" {
		t.Fatal(uploadName("Hero shot (final).PNG", "jpg"), uploadName("\"><script>.png", "png"), uploadName("...", "gif"))
	}
	if gid, ok := articleGID("635382366358"); !ok || gid != "gid://shopify/Article/635382366358" {
		t.Fatal(gid)
	}
	if gid, ok := articleGID("gid://shopify/Article/7"); !ok || gid != "gid://shopify/Article/7" {
		t.Fatal(gid)
	}
	for _, bad := range []string{"", "gid://shopify/Product/7", "7 OR 1", "gid://shopify/Article/"} {
		if _, ok := articleGID(bad); ok {
			t.Errorf("%q", bad)
		}
	}
	alt := "\"><script>"
	if ImageHTML("https://cdn.shopify.com/a.jpg?v=1&x=2", &alt) !=
		`<p><img src="https://cdn.shopify.com/a.jpg?v=1&amp;x=2" alt="&quot;&gt;&lt;script&gt;"></p>` {
		t.Fatal(ImageHTML("https://cdn.shopify.com/a.jpg?v=1&x=2", &alt))
	}
}
