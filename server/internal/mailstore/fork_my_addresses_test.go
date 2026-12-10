package mailstore

import (
	"context"
	"errors"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// A member's other address counts as theirs only once its code is entered; only they can add, confirm or remove
// it; a viewer's "not a lookalike" hides only that viewer's lookalike banner, never the DMARC one.
func TestOtherAddressesAndTrustedSendersEndTheLookalikeBanner(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := newDraftFixture(t, database)
		s := f.store
		f.exec("UPDATE users SET display_name = 'David Dusi' WHERE id = $1", f.ownerUser)
		f.exec("UPDATE users SET display_name = 'Ann' WHERE id = $1", f.annUser)
		// The message in team comes from "David Dusi" <DDusi@easytomanage.example>, and its DMARC failed.
		f.exec("UPDATE mail_messages SET from_name = 'David Dusi', from_addr = 'DDusi@easytomanage.example' WHERE id = $1",
			f.message)
		f.exec("UPDATE mail_receipts SET auth = $1 WHERE id = (SELECT receipt_id FROM mail_messages WHERE id = $2)",
			`{"spf":"none","dkim":"none","dmarc":{"result":"fail","policy":"quarantine"},"aligned_domain":null,`+
				`"temp_error":false,"spf_domain":null,"dkim_domain":null,"from_domain":"easytomanage.example"}`, f.message)
		banner := func(user interface{ String() string }, who string) (*string, bool, MailAuthResult) {
			t.Helper()
			var detail MailThreadDetail
			var err error
			if user.String() == f.ownerUser.String() {
				detail, err = s.GetThread(ctx, f.workspace, f.ownerUser, f.thread)
			} else {
				detail, err = s.GetThread(ctx, f.workspace, f.annUser, f.thread)
			}
			if err != nil {
				t.Fatalf("%s: %v", who, err)
			}
			m := detail.Messages[0]
			return m.LookalikeMember, m.LookalikeSelf, m.Auth.Dmarc
		}
		now := timestamp.Now()

		// Before: both see the lookalike banner; only David is told it is his name.
		if name, self, _ := banner(f.ownerUser, "owner"); name == nil || *name != "David Dusi" || !self {
			t.Fatalf("owner: %v %v", name, self)
		}
		if name, self, _ := banner(f.annUser, "ann"); name == nil || self {
			t.Fatalf("ann: %v %v", name, self)
		}

		// Ann hides it for herself: her banner goes, David's stays, and her DMARC banner stays.
		if _, err := s.SetTrustedSender(ctx, f.workspace, f.annUser, "ddusi@EASYTOMANAGE.example", true, now); err != nil {
			t.Fatal(err)
		}
		if name, _, dmarc := banner(f.annUser, "ann trusted"); name != nil || dmarc != MailAuthResultFail {
			t.Fatalf("ann trusted: %v %s", name, dmarc)
		}
		if name, _, _ := banner(f.ownerUser, "owner"); name == nil {
			t.Fatal("ann's trust hid the owner's banner")
		}
		if list, err := s.TrustedSenders(ctx, f.workspace, f.annUser); err != nil || len(list) != 1 ||
			list[0].Address != "ddusi@easytomanage.example" {
			t.Fatalf("trusted list %v %v", list, err)
		}
		if _, err := s.SetTrustedSender(ctx, f.workspace, f.annUser, "ddusi@easytomanage.example", false, now); err != nil {
			t.Fatal(err)
		}
		if name, _, _ := banner(f.annUser, "ann untrusted"); name == nil {
			t.Fatal("undo did not bring the banner back")
		}

		// David adds the address: unconfirmed, it does not count.
		alias, code, err := s.AddMyAddress(ctx, f.ownerUser, " DDusi@EasyToManage.example ", now)
		if err != nil || alias.Address != "ddusi@easytomanage.example" || len(code) != 6 {
			t.Fatalf("add: %+v %q %v", alias, code, err)
		}
		if name, _, _ := banner(f.annUser, "unverified"); name == nil {
			t.Fatal("an unconfirmed address ended the banner")
		}
		// Nobody else can confirm or remove it, and a new code needs a minute.
		if _, err := s.VerifyMyAddress(ctx, f.annUser, alias.ID, code, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ann verifies the owner's address: %v", err)
		}
		if err := s.DeleteMyAddress(ctx, f.annUser, alias.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ann deletes the owner's address: %v", err)
		}
		if _, _, err := s.AddMyAddress(ctx, f.ownerUser, "ddusi@easytomanage.example", now+1000); !errors.Is(err,
			Unprocessable("code_wait")) {
			t.Fatalf("resend within a minute: %v", err)
		}
		// Five wrong codes, then even the right one is refused until a new code.
		wrong := "000000"
		if code == wrong {
			wrong = "111111"
		}
		for i := 0; i < MyAddressAttempts; i++ {
			if _, err := s.VerifyMyAddress(ctx, f.ownerUser, alias.ID, wrong, now); !errors.Is(err,
				Unprocessable("code_wrong")) {
				t.Fatalf("wrong code %d: %v", i, err)
			}
		}
		if _, err := s.VerifyMyAddress(ctx, f.ownerUser, alias.ID, code, now); !errors.Is(err,
			Unprocessable("code_attempts")) {
			t.Fatalf("after 5 wrong codes: %v", err)
		}
		// A new code after a minute; it expires after 30 minutes.
		later := now + MyAddressResendAfter
		_, code, err = s.AddMyAddress(ctx, f.ownerUser, "ddusi@easytomanage.example", later)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.VerifyMyAddress(ctx, f.ownerUser, alias.ID, code, later+MyAddressCodeLifetime+1); !errors.Is(err,
			Unprocessable("code_expired")) {
			t.Fatalf("expired code: %v", err)
		}
		if verified, err := s.VerifyMyAddress(ctx, f.ownerUser, alias.ID, code, later+1000); err != nil || !verified.Verified {
			t.Fatalf("verify: %+v %v", verified, err)
		}
		// Confirmed: the banner is gone for every viewer; the DMARC result stays.
		if name, _, dmarc := banner(f.annUser, "verified"); name != nil || dmarc != MailAuthResultFail {
			t.Fatalf("after verify, ann: %v %s", name, dmarc)
		}
		if name, _, _ := banner(f.ownerUser, "verified"); name != nil {
			t.Fatalf("after verify, owner: %v", name)
		}
		// Another account cannot confirm the same address.
		if _, _, err := s.AddMyAddress(ctx, f.annUser, "ddusi@easytomanage.example", later); !errors.Is(err,
			Conflict("alias_taken")) {
			t.Fatalf("ann adds the owner's confirmed address: %v", err)
		}
		// Removed: the banner is back.
		if err := s.DeleteMyAddress(ctx, f.ownerUser, alias.ID); err != nil {
			t.Fatal(err)
		}
		if name, _, _ := banner(f.annUser, "removed"); name == nil {
			t.Fatal("a removed address still counts")
		}
		if list, err := s.MyAddresses(ctx, f.ownerUser); err != nil || len(list) != 0 {
			t.Fatalf("list after delete: %v %v", list, err)
		}
	})
}
