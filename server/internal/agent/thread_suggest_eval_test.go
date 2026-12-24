//go:build eval

package agent

// The related-messages check against the real model (Claude Haiku): realistic channels where people and the agent talk
// about several topics at once; one message is moved into a thread, then the check runs as in the app. It prints
// recall and precision at several thresholds, and the cost. Not part of the normal tests (it costs money):
//
//	ORBIT_EVAL_APP_KEY_FILE=<app key file> ORBIT_EVAL_SEALED_HEX=<file with hex(agent_model_keys.sealed)> \
//	ORBIT_EVAL_MODEL=claude-sonnet-5-5 go test -tags eval ./server/internal/agent/ -run TestThreadSuggestEval -v
//
// The workspace key stays sealed in the files; only Orbit's own code opens it in this process.

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/config"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// evalLine is one message: who wrote it ("agent" is the team agent), its text, and whether it belongs to the thread.
type evalLine struct {
	who, body string
	belongs   bool
}

type evalCase struct {
	name string
	// lines[0] is the root; lines[moved] is the message moved into its thread.
	lines []evalLine
	moved int
}

var evalCases = []evalCase{
	{name: "release", moved: 1, lines: []evalLine{
		{"ana", "Should we ship 2.4 on Friday, or wait for the iPhone build on Monday?", true},
		{"ben", "Friday works for me if QA signs off on the checkout fix by Thursday noon.", true},
		{"cleo", "Anyone up for lunch at the Thai place?", false},
		{"agent", "I checked the board: 3 of the 4 release blockers are closed. The last one is the checkout fix (ORB-812), in review since yesterday.", true},
		{"dan", "Reminder: the office is closed on the 24th.", false},
		{"cleo", "I'm in for Thai, 12:30?", false},
		{"ben", "Review done on ORB-812, merging now.", true},
		{"ana", "Great. Then Friday it is, unless QA finds something.", true},
		{"dan", "Can someone send me the new logo files for the newsletter?", false},
		{"cleo", "@Dan they are in Drive › Brand › 2026", false},
		{"agent", "Draft release notes for 2.4 are in Docs › Releases › 2.4. I listed the checkout fix, the new search and the dark mode tweaks.", true},
		{"ben", "Notes look good, I added the search speed numbers.", true},
		{"dan", "Thanks Cleo, found them.", false},
		{"ana", "QA passed on staging 🎉", true},
		{"cleo", "Lunch moved to 1pm, the place is full.", false},
	}},
	{name: "incident", moved: 2, lines: []evalLine{
		{"ben", "Checkout is throwing 500s for some customers since 10:40, looking into it.", true},
		{"cleo", "Who is doing interviews tomorrow? I need one more person for the 2pm slot.", false},
		{"ana", "I see the same on mobile: payment page fails after the address step.", true},
		{"agent", "The error logs since 10:40 show 214 errors, all `stripe: rate limit exceeded` from the payment intent call. They started right after the 10:38 deploy.", true},
		{"dan", "I can take the 2pm interview.", false},
		{"ben", "So the new retry loop hammers Stripe. Rolling back the 10:38 deploy.", true},
		{"cleo", "Thanks Dan! Sending you the CV.", false},
		{"ana", "Rollback is out, errors are dropping.", true},
		{"dan", "Happy birthday Cleo 🎂", false},
		{"cleo", "Thank you 😊", false},
		{"agent", "Since the rollback: 0 errors in the last 10 minutes, checkout success rate back to 98%.", true},
		{"ben", "I'll write the postmortem and fix the retry with a backoff.", true},
		{"ana", "👍", true},
		{"dan", "Is the design sync still on for Thursday?", false},
	}},
	{name: "two-live-topics", moved: 3, lines: []evalLine{
		{"ana", "A customer (order #48213) says the Rox bottle arrived cracked. What's our replacement process now?", true},
		{"dan", "For the January campaign: are we going with the blue or the green banner?", false},
		{"cleo", "Blue, it tested better last time.", false},
		{"ben", "We send a new one at once and ask for a photo of the damage, no return needed.", true},
		{"agent", "Order #48213 was shipped on Dec 19 with DHL, one Rox 750 ml. I can create the replacement order if you want.", true},
		{"dan", "OK blue. I'll ask the designer for the 3 sizes.", false},
		{"ana", "Yes please create it, and add a 10% code as an apology.", true},
		{"cleo", "Also the campaign copy needs a review before Friday.", false},
		{"agent", "Done: replacement order #48377 created, code SORRY10 attached. The customer gets the shipping mail when it leaves the warehouse.", true},
		{"dan", "I'll review the copy tomorrow morning.", false},
		{"ben", "Thanks! Can you also tag the order as 'damaged in transit' so we can claim it from DHL?", true},
		{"agent", "Tagged #48213 as damaged in transit.", true},
		{"cleo", "Banner sizes: 1200×628, 1080×1080 and 1080×1920.", false},
	}},
	{name: "offsite", moved: 1, lines: []evalLine{
		{"cleo", "Offsite planning: I'd like to do it in Lisbon in March. Thoughts?", true},
		{"dan", "Lisbon in March sounds great, the weather should be fine.", true},
		{"ben", "The login page is broken on Safari again, anyone seen this?", false},
		{"ana", "@Ben yes, it's the cookie banner, I have a fix in a branch.", false},
		{"ana", "For the offsite, first or second week? I'm away the 10th to the 14th.", true},
		{"agent", "Hotels in Lisbon for 6 people, Mar 2–5: Hotel Avenida (€145/night), Memmo Alfama (€210/night), LX Boutique (€120/night). All have a meeting room.", true},
		{"ben", "Thanks Ana, merged your Safari fix.", false},
		{"dan", "LX Boutique looks good and cheap.", true},
		{"cleo", "OK then first week, Mar 2–5, LX Boutique. I'll book.", true},
		{"ben", "Can we have one day without laptops?", true},
		{"dan", "Also, the printer on floor 2 is out of toner.", false},
		{"cleo", "Booked ✅", true},
	}},
	{name: "short-replies", moved: 1, lines: []evalLine{
		{"dan", "Can someone review my PR for the new invoice export? https://github.com/acme/app/pull/912", true},
		{"ana", "On it", true},
		{"cleo", "Standup is moved to 10:30 today.", false},
		{"ben", "Who has the key to the storage room?", false},
		{"ana", "Left 2 comments, the date format is wrong for German invoices.", true},
		{"cleo", "@Ben I do, come by.", false},
		{"dan", "Fixed, thanks!", true},
		{"agent", "I ran the invoice export test suite on PR 912: 48 passed, 0 failed.", true},
		{"ana", "Approved ✅", true},
		{"ben", "Thanks Cleo", false},
		{"dan", "Merged 🚀", true},
	}},
	{name: "busy-channel", moved: 1, lines: []evalLine{
		{"ana", "Thinking about moving our newsletter from Mailchimp to Klaviyo. Opinions?", true},
		{"ben", "Klaviyo has the Shopify flows built in, that alone would save us hours.", true},
		{"cleo", "Morning all ☀️", false},
		{"dan", "Morning!", false},
		{"cleo", "The warehouse called: the pallet from Poland arrives Thursday, not Wednesday.", false},
		{"dan", "OK, I'll move the stock count to Friday then.", false},
		{"ben", "Did anyone change the Shopify shipping rates? Germany shows €9.90 now.", false},
		{"ana", "Yes, DHL raised prices on Dec 1, I updated them.", false},
		{"cleo", "Can we get a second monitor for the packing station?", false},
		{"dan", "I'll order one, any size preference?", false},
		{"cleo", "27\" is fine", false},
		{"ben", "Customer asked if we ship to Switzerland — do we?", false},
		{"ana", "Yes, but customs are on them, it's in the FAQ.", false},
		{"dan", "Monitor ordered, arrives Monday.", false},
		{"cleo", "🙏", false},
		{"ben", "Who is on support duty over the holidays?", false},
		{"dan", "Me until the 28th, then Cleo.", false},
		{"cleo", "Correct.", false},
		{"ana", "The photo shoot for the new bottle colors is on Jan 8.", false},
		{"ben", "Nice, which colors?", false},
		{"ana", "Sage, sand and a deep blue.", false},
		{"agent", "Mailchimp vs Klaviyo for your list (8,400 contacts): Mailchimp Standard costs $135/month, Klaviyo Email $150/month. Klaviyo syncs Shopify orders, so abandoned-cart and post-purchase flows need no Zapier.", true},
		{"dan", "Is the 15% off still running on the starter set?", false},
		{"cleo", "Until Sunday.", false},
		{"dan", "$15 more for Klaviyo is nothing if the abandoned cart flow works.", true},
		{"ben", "Can we keep our existing templates though? Cleo spent weeks on them.", true},
		{"agent", "Klaviyo can import Mailchimp templates as HTML, but the drag-and-drop blocks have to be rebuilt. The list, tags and unsubscribes import directly.", true},
		{"cleo", "I can rebuild the 4 main templates in a day, no problem.", true},
		{"dan", "Lunch order going out in 10 minutes, anyone?", false},
		{"ben", "Pad thai for me please", false},
		{"ana", "OK let's do it: Klaviyo from January. Cleo, can you start the template rebuild next week?", true},
		{"cleo", "Yes, I'll start Monday.", true},
		{"dan", "Lunch ordered.", false},
		{"ben", "I'll cancel Mailchimp once the first Klaviyo campaign is out.", true},
	}},
}

func TestThreadSuggestEval(t *testing.T) {
	appKeyText, err := os.ReadFile(os.Getenv("ORBIT_EVAL_APP_KEY_FILE"))
	if err != nil {
		t.Skip("ORBIT_EVAL_APP_KEY_FILE: ", err)
	}
	appKey, ok := config.ParseAppKey(string(appKeyText))
	if !ok {
		t.Fatal("bad app key")
	}
	sealedHex, err := os.ReadFile(os.Getenv("ORBIT_EVAL_SEALED_HEX"))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := hex.DecodeString(strings.TrimSpace(string(sealedHex)))
	if err != nil {
		t.Fatal(err)
	}
	runs := 2
	ctx := context.Background()
	database := testdb.Sqlite(t)
	key := [32]byte(appKey)
	store := chat.NewStore(database)
	service := New(database, Options{AppKey: &key, Chat: store})
	people := map[string]id.ID{}
	for _, name := range []string{"ana", "ben", "cleo", "dan"} {
		people[name] = testdb.User(t, database, name+"@example.com")
		if _, err := database.Pool().ExecContext(ctx, "UPDATE users SET display_name = $1 WHERE id = $2",
			strings.ToUpper(name[:1])+name[1:], people[name]); err != nil {
			t.Fatal(err)
		}
	}
	workspace := testdb.Workspace(t, database, people["ana"], "Acme")
	for _, name := range []string{"ben", "cleo", "dan"} {
		testdb.Member(t, database, workspace, people[name], "member")
	}
	bot, err := EnsureBot(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := JoinWorkspaces(ctx, database, bot); err != nil {
		t.Fatal(err)
	}
	people["agent"] = bot
	model := os.Getenv("ORBIT_EVAL_MODEL")
	if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_model_keys (workspace_id, provider, sealed, last4, "+
		"model, updated_at) VALUES ($1, 'anthropic', $2, 'xxxx', $3, $4)", workspace, sealed, model, timestamp.Now()); err != nil {
		t.Fatal(err)
	}

	thresholds := []float64{0.3, 0.4, 0.5, 0.6, 0.7}
	type score struct{ tp, fp, fn int }
	totals := map[string]map[float64]*score{}
	var cost int64
	var calls int
	for _, c := range evalCases {
		for _, mover := range []string{c.lines[0].who, "other"} {
			if mover == "other" {
				// A member who wrote neither the root nor the moved message.
				for _, name := range []string{"dan", "cleo", "ben", "ana"} {
					if name != c.lines[0].who && name != c.lines[c.moved].who {
						mover = name
						break
					}
				}
			}
			label := "root author"
			if mover != c.lines[0].who {
				label = "other member"
			}
			members := []id.ID{}
			for _, name := range []string{"ana", "ben", "cleo", "dan", "agent"} {
				if name != "ana" {
					members = append(members, people[name])
				}
			}
			channel, err := store.CreateChannel(ctx, workspace, people["ana"], chat.ChannelCreate{
				Name: fmt.Sprintf("%s-%d", c.name, time.Now().UnixNano()%1e9), Kind: chat.KindPublic, MemberIDs: members})
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]id.ID, len(c.lines))
			for i, line := range c.lines {
				input := chat.SendInput{ConversationID: channel.Value.ID, Body: line.body, Nonce: id.New().String()}
				if line.who == "agent" {
					ended := time.Now().UnixMilli()
					blocks := []chat.MessageBlock{{Value: chat.ActivityBlock{Status: "done", StartedAt: ended - 5000,
						EndedAt: &ended, Steps: []chat.ActivityStep{}}}}
					input.Blocks = &blocks
				}
				written, err := store.SendMessage(ctx, workspace, people[line.who], input)
				if err != nil {
					t.Fatalf("%s line %d: %v", c.name, i, err)
				}
				ids[i] = written.Value.ID
			}
			want := map[id.ID]bool{}
			for i, line := range c.lines {
				if i > 0 && i != c.moved && line.belongs {
					want[ids[i]] = true
				}
			}
			var seen *chat.ThreadSuggestInput
			chat.SuggestThreadMessages = func(_ context.Context, input chat.ThreadSuggestInput) ([]id.ID, error) {
				seen = &input
				return nil, chat.ErrSuggestionsOff
			}
			if _, err := store.MoveToThread(ctx, workspace, people[mover], chat.ThreadMoveInput{ConversationID: channel.Value.ID,
				RootID: ids[0], MessageIDs: []id.ID{ids[c.moved]}}); err != nil {
				t.Logf("%s (%s): the move is refused: %v", c.name, label, err)
			} else if _, err := store.SuggestForThread(ctx, workspace, people[mover], ids[0]); err != nil {
				t.Fatal(err)
			}
			for run := 0; run < runs; run++ {
				suggested := map[float64]map[id.ID]bool{}
				for _, threshold := range thresholds {
					suggested[threshold] = map[id.ID]bool{}
				}
				var detail []string
				if seen != nil && len(seen.Candidates) > 0 {
					state, refs := threadDecisionState(*seen)
					if run == 0 && mover == c.lines[0].who && c.name == "release" {
						t.Logf("state:\n%s", state)
					}
					result, err := service.Decide(ctx, workspace, people[mover], threadDecision, state)
					if err != nil {
						t.Fatalf("%s: %v", c.name, err)
					}
					cost += result.CostMicros
					calls++
					for _, threshold := range thresholds {
						found, err := relatedIDs(result.Answer, refs, threshold)
						if err != nil {
							t.Logf("%s: the answer does not fit: %v", c.name, err)
						}
						for _, messageID := range found {
							suggested[threshold][messageID] = true
						}
					}
					detail = append(detail, string(result.Answer))
				}
				if totals[label] == nil {
					totals[label] = map[float64]*score{}
				}
				for _, threshold := range thresholds {
					s := totals[label][threshold]
					if s == nil {
						s = &score{}
						totals[label][threshold] = s
					}
					for messageID := range suggested[threshold] {
						if want[messageID] {
							s.tp++
						} else {
							s.fp++
						}
					}
					for messageID := range want {
						if !suggested[threshold][messageID] {
							s.fn++
						}
					}
				}
				candidates := 0
				if seen != nil {
					candidates = len(seen.Candidates)
				}
				t.Logf("%s (%s, run %d): %d candidates, %d belong, at 0.6: %d suggested; %s", c.name, label, run+1,
					candidates, len(want), len(suggested[0.6]), strings.Join(detail, " "))
			}
		}
	}
	for _, label := range []string{"root author", "other member"} {
		for _, threshold := range thresholds {
			s := totals[label][threshold]
			precision := 0.0
			if s.tp+s.fp > 0 {
				precision = float64(s.tp) / float64(s.tp+s.fp)
			}
			t.Logf("%-12s threshold %.1f: recall %d/%d = %.0f%%, precision %.0f%% (%d false)", label, threshold, s.tp,
				s.tp+s.fn, 100*float64(s.tp)/float64(s.tp+s.fn), 100*precision, s.fp)
		}
	}
	t.Logf("%d model calls, $%.4f (%.4f per call)", calls, float64(cost)/1e6, float64(cost)/1e6/float64(max(calls, 1)))
}
