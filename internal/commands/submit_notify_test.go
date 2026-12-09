package commands

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/models"
)

const (
	dmOpenPath = "/users/@me/channels"
	dmSendPath = "/channels/msg-1/messages" // the mock answers every POST with id msg-1
)

// stagePendingSubmission inserts a pending row for submitterID with staged
// bytes so approve and reject have something to act on.
func stagePendingSubmission(t *testing.T, sh *submitHarness, submitterID string) int64 {
	t.Helper()
	sub := models.Submission{
		Month: 12, Day: 8, DayKey: "12-08",
		PendingKey: "abcd1234_0123456789ab.png",
		SHA256:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PHash:      "0123456789abcdef", Width: 1, Height: 1,
		SubmitterID: submitterID, SubmitterName: "alice",
		ReviewChannelID: "rev-ch", ReviewMessageID: "rev-msg-1",
	}
	if err := sh.h.Blobs.PutPending(context.Background(), sub.PendingKey, []byte("staged-png")); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	id, err := sh.db.CreateSubmission(context.Background(), &sub, 0, 0)
	if err != nil {
		t.Fatalf("CreateSubmission: %v", err)
	}
	return id
}

// decide clicks action on submission id as the configured owner and returns
// the DM-channel open bodies, the DM message bodies and the owner's final reply.
func decide(t *testing.T, sh *submitHarness, action string, id int64) (opens, dms []string, reply string) {
	t.Helper()
	sh.h.OwnerUserID = "owner"
	sh.h.HandleReviewButton(sh.s, makeClick("rev-ch", "g1", "owner", 0, fmt.Sprintf("sub:%s:%d", action, id)))

	for _, r := range sh.tr.snapshot() {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.Path, dmOpenPath):
			opens = append(opens, string(r.Body))
		case r.Method == http.MethodPost && strings.HasSuffix(r.Path, dmSendPath):
			dms = append(dms, string(r.Body))
		case r.Method == http.MethodPatch && strings.Contains(r.Path, "/webhooks/"):
			reply = string(r.Body)
		}
	}
	return opens, dms, reply
}

func TestApproveAndRejectDMTheSubmitter(t *testing.T) {
	cases := []struct {
		action, wantReply, wantDM string
	}{
		{"approve", "Approved submission #1", "Your AniDay submission #1 for December 08 was approved"},
		{"reject", "Rejected submission #1.", "Your AniDay submission #1 for December 08 was not accepted this time. Thanks for contributing, and feel free to try again tomorrow."},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			sh := newSubmitHarness(t)
			id := stagePendingSubmission(t, sh, charUser)

			opens, dms, reply := decide(t, sh, tc.action, id)
			if !strings.Contains(reply, tc.wantReply) {
				t.Fatalf("moderator reply = %s, want %q", reply, tc.wantReply)
			}
			if len(opens) != 1 || !strings.Contains(opens[0], charUser) {
				t.Fatalf("DM channel opens = %v, want one for %s", opens, charUser)
			}
			if len(dms) != 1 || !strings.Contains(dms[0], tc.wantDM) {
				t.Fatalf("DMs = %v, want one containing %q", dms, tc.wantDM)
			}
		})
	}
}

func TestApproveSucceedsWhenSubmitterCannotBeDMed(t *testing.T) {
	cases := []struct {
		name    string
		code    int
		wantLog bool
	}{
		{"50007 cannot DM is silent", discordgo.ErrCodeCannotSendMessagesToThisUser, false},
		{"other DM errors are logged", discordgo.ErrCodeMissingAccess, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sh := newSubmitHarness(t)
			var logs bytes.Buffer
			sh.h.Logger = log.New(&logs, "", 0)
			sh.tr.fail = map[string]int{dmSendPath: http.StatusForbidden}
			sh.tr.failCode = tc.code
			id := stagePendingSubmission(t, sh, charUser)

			_, dms, reply := decide(t, sh, "approve", id)
			if !strings.Contains(reply, "Approved submission #1") || len(dms) != 1 {
				t.Fatalf("approve reply = %s, DM attempts = %d", reply, len(dms))
			}
			sub, _ := sh.db.GetSubmission(context.Background(), id)
			if sub == nil || sub.Status != models.SubmissionStatusApproved {
				t.Fatalf("submission not approved: %+v", sub)
			}
			if logged := strings.Contains(logs.String(), "notify submitter"); logged != tc.wantLog {
				t.Fatalf("notify logged = %v, want %v; logs:\n%s", logged, tc.wantLog, logs.String())
			}
		})
	}
}

func TestRejectWithoutSubmitterIDSendsNoDM(t *testing.T) {
	sh := newSubmitHarness(t)
	id := stagePendingSubmission(t, sh, "")

	opens, dms, reply := decide(t, sh, "reject", id)
	if !strings.Contains(reply, "Rejected submission #1.") || len(opens) != 0 || len(dms) != 0 {
		t.Fatalf("reply = %s, DM opens = %d, DMs = %d", reply, len(opens), len(dms))
	}
}
