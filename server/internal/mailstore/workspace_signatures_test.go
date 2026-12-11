package mailstore

import (
	"context"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func signatureOf(t *testing.T, addresses []FromAddress, address id.ID) (string, string) {
	t.Helper()
	for _, found := range addresses {
		if found.AddressID == address {
			if found.SignatureHTML == nil {
				return "", found.SignatureSource
			}
			return *found.SignatureHTML, found.SignatureSource
		}
	}
	t.Fatalf("address %s is not sendable", address)
	return "", ""
}

// The workspace template is filled for each member (escaped values, no empty title line); a member's own signature
// wins; a shared mailbox uses its own signature, else the template with the mailbox's name. Only owners and admins
// change the template and other members' titles; a member sets their own.
func TestWorkspaceSignatureIsEachMembersEffectiveSignature(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := newDraftFixture(t, database)
		s := f.store
		f.exec("UPDATE users SET display_name = 'Ann <b>Lee</b>' WHERE id = $1", f.annUser)
		template := `<table cellpadding="0" style="font-family:Arial"><tr><td style="color:#00796b;font-weight:bold">{name}</td></tr>` +
			`<tr><td>{title}</td></tr><tr><td><a href="mailto:{email}">{email}</a> · {phone}</td></tr>` +
			`<tr><td><img src="https://cdn.test/logo.png" width="120" alt="{company}"></td></tr></table>`

		// Nothing set: no signature.
		addresses, err := s.FromAddresses(ctx, f.ann, f.workspace, nil)
		if err != nil {
			t.Fatal(err)
		}
		if html, source := signatureOf(t, addresses, f.annPrimary); html != "" || source != "" {
			t.Fatalf("no template: %q %q", html, source)
		}

		// A member cannot set the template, nor another member's title.
		if _, err := s.PutWorkspaceSignature(ctx, f.workspace, f.annUser, template, "r"); !isForbidden(err) {
			t.Fatalf("member put template: %v", err)
		}
		if _, err := s.WorkspaceSignature(ctx, f.workspace, f.annUser); !isForbidden(err) {
			t.Fatalf("member read template: %v", err)
		}
		if _, err := s.PutSignatureFields(ctx, f.workspace, f.annUser, f.bob, "CEO", "", "r"); !isForbidden(err) {
			t.Fatalf("member put other's title: %v", err)
		}
		if _, err := s.PutMailboxSignature(ctx, f.workspace, f.annUser, f.team, "<p>x</p>", "r"); !isForbidden(err) {
			t.Fatalf("member put mailbox signature: %v", err)
		}

		// The owner sets the template; ann sets her own phone, the owner her title.
		stored, err := s.PutWorkspaceSignature(ctx, f.workspace, f.ownerUser, template+`<script>x()</script>`, "r")
		if err != nil || strings.Contains(stored, "script") || !strings.Contains(stored, "color: #00796b") {
			t.Fatalf("put template: %q %v", stored, err)
		}
		if _, err := s.PutSignatureFields(ctx, f.workspace, f.annUser, f.ann, "", "+1 555 0100", "r"); err != nil {
			t.Fatal(err)
		}
		member, err := s.PutSignatureFields(ctx, f.workspace, f.ownerUser, f.ann, "Head of <Sales>", "+1 555 0100", "r")
		if err != nil || member.Title != "Head of <Sales>" || member.Email != "ann@one.test" {
			t.Fatalf("owner put ann's title: %+v %v", member, err)
		}

		addresses, err = s.FromAddresses(ctx, f.ann, f.workspace, nil)
		if err != nil {
			t.Fatal(err)
		}
		html, source := signatureOf(t, addresses, f.annPrimary)
		for _, want := range []string{"Ann &lt;b&gt;Lee&lt;/b&gt;", "Head of &lt;Sales&gt;", `href="mailto:ann@one.test"`,
			"+1 555 0100", `alt="Orbit"`, `style="color: #00796b; font-weight: bold"`, `width="120"`} {
			if !strings.Contains(html, want) {
				t.Errorf("missing %s in %s", want, html)
			}
		}
		if source != SignatureWorkspace || strings.Contains(html, "<b>") {
			t.Fatalf("%q %s", source, html)
		}

		// The shared mailbox Team: the template with the mailbox's name and address, no member values.
		html, source = signatureOf(t, addresses, f.teamPrimary)
		if source != SignatureWorkspace || !strings.Contains(html, ">Team<") || !strings.Contains(html, "team@one.test") ||
			strings.Contains(html, "Sales") || strings.Contains(html, "555") {
			t.Fatalf("team: %q %s", source, html)
		}
		// The alias of Team gets its own address.
		if html, _ = signatureOf(t, addresses, f.support); !strings.Contains(html, "support@one.test") {
			t.Fatal(html)
		}
		// A shared mailbox signature wins over the template; a personal mailbox cannot have one.
		if _, err := s.PutMailboxSignature(ctx, f.workspace, f.ownerUser, f.team,
			`<p style="color:#00796b">Wellrox Team</p>`, "r"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PutMailboxSignature(ctx, f.workspace, f.ownerUser, f.annBox, "<p>x</p>", "r"); !isConflict(err) {
			t.Fatalf("personal mailbox: %v", err)
		}
		addresses, _ = s.FromAddresses(ctx, f.ann, f.workspace, nil)
		if html, source = signatureOf(t, addresses, f.teamPrimary); source != SignatureMailbox ||
			html != `<p style="color: #00796b">Wellrox Team</p>` {
			t.Fatalf("team mailbox signature: %q %s", source, html)
		}

		// Ann's own signature wins for that address only.
		if _, err := s.PutSignature(ctx, f.ann, f.workspace, f.annPrimary, "<p>Ann's own</p>"); err != nil {
			t.Fatal(err)
		}
		addresses, _ = s.FromAddresses(ctx, f.ann, f.workspace, nil)
		if html, source = signatureOf(t, addresses, f.annPrimary); source != SignatureOwn || html != "<p>Ann's own</p>" {
			t.Fatalf("own: %q %s", source, html)
		}
		if _, source = signatureOf(t, addresses, f.teamPrimary); source != SignatureMailbox {
			t.Fatal(source)
		}

		// Without a title, the title row goes.
		if _, err := s.PutSignatureFields(ctx, f.workspace, f.ownerUser, f.owner, "", "", "r"); err != nil {
			t.Fatal(err)
		}
		preview, err := s.PreviewSignature(ctx, f.workspace, f.ownerUser, nil, &f.owner, nil)
		if err != nil || strings.Count(preview, "<tr>") != 3 || !strings.Contains(preview, "owner@example.com") {
			t.Fatalf("preview owner: %q %v", preview, err)
		}
		// The preview of the shared mailbox shows its own signature; of a new template for ann, that template.
		if preview, err = s.PreviewSignature(ctx, f.workspace, f.ownerUser, nil, nil, &f.team); err != nil ||
			!strings.Contains(preview, "Wellrox Team") {
			t.Fatalf("preview team: %q %v", preview, err)
		}
		other := "<p>{name} – {company}</p>"
		if preview, err = s.PreviewSignature(ctx, f.workspace, f.ownerUser, &other, &f.ann, nil); err != nil ||
			preview != "<p>Ann &lt;b&gt;Lee&lt;/b&gt; – Orbit</p>" {
			t.Fatalf("preview ann: %q %v", preview, err)
		}
		if _, err := s.PreviewSignature(ctx, f.workspace, f.annUser, nil, &f.ann, nil); !isForbidden(err) {
			t.Fatalf("member preview: %v", err)
		}

		view, err := s.WorkspaceSignature(ctx, f.workspace, f.ownerUser)
		if err != nil || len(view.Members) != 3 || len(view.Mailboxes) != 2 || view.Company != "Orbit" {
			t.Fatalf("view: %+v %v", view, err)
		}
		var audits int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_events WHERE workspace_id = $1 "+
			"AND action IN ('mail.workspace_signature_updated', 'mail.signature_fields_updated', "+
			"'mail.mailbox_signature_updated')", f.workspace).Scan(&audits); err != nil || audits != 5 {
			t.Fatalf("audits %d %v", audits, err)
		}

		// Removing the template and the mailbox signature: no signature again (ann keeps her own).
		if _, err := s.PutWorkspaceSignature(ctx, f.workspace, f.ownerUser, " ", "r"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PutMailboxSignature(ctx, f.workspace, f.ownerUser, f.team, "", "r"); err != nil {
			t.Fatal(err)
		}
		addresses, _ = s.FromAddresses(ctx, f.ann, f.workspace, nil)
		if html, _ = signatureOf(t, addresses, f.teamPrimary); html != "" {
			t.Fatal(html)
		}
		if _, source = signatureOf(t, addresses, f.annPrimary); source != SignatureOwn {
			t.Fatal(source)
		}
	})
}

func isForbidden(err error) bool {
	e, ok := err.(*Error)
	return ok && e.Kind == KindForbidden
}

func isConflict(err error) bool {
	e, ok := err.(*Error)
	return ok && e.Kind == KindConflict
}
