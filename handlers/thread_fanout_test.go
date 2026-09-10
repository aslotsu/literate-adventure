package handlers

import (
	"strings"
	"testing"

	notifications "github.com/aslotsu/exobook-go-common/notifications"
	"github.com/aslotsu/notification-worker/models"
)

func TestIsThreadFanOutEvent(t *testing.T) {
	cases := map[string]bool{
		notifications.SubjectReplyPost:    true,
		notifications.SubjectReplyComment: true,
		notifications.SubjectPostLike:     false,
		notifications.SubjectCommentLike:  false,
		models.SubjectGroupMemberJoined:   false,
		models.SubjectMeetingRSVP:         false,
		"":                                false,
	}

	for eventType, want := range cases {
		if got := isThreadFanOutEvent(eventType); got != want {
			t.Errorf("isThreadFanOutEvent(%q) = %v, want %v", eventType, got, want)
		}
	}
}

// The skip rules are the whole correctness story of the fan-out: get them wrong and a
// person is either notified twice for one comment or notified about their own.
func TestThreadRecipients(t *testing.T) {
	cases := []struct {
		name         string
		participants []string
		actorID      string
		primaryOwner string
		want         []string
	}{
		{
			name:         "actor and post owner are both dropped",
			participants: []string{"carol", "alice", "bob"},
			actorID:      "bob",
			primaryOwner: "alice",
			want:         []string{"carol"},
		},
		{
			name:         "order is preserved, most recently active first",
			participants: []string{"carol", "dave", "erin"},
			actorID:      "bob",
			primaryOwner: "alice",
			want:         []string{"carol", "dave", "erin"},
		},
		{
			// A self-reply: exo-be still publishes an event whose owner is the actor, and
			// handleCanonicalEvent drops the direct notification for it — but the other
			// participants are still owed one, which is why the fan-out runs first.
			name:         "self-reply still notifies the other participants",
			participants: []string{"alice", "carol"},
			actorID:      "alice",
			primaryOwner: "alice",
			want:         []string{"carol"},
		},
		{
			name:         "repeats and empty ids are dropped",
			participants: []string{"carol", "", "carol", "dave"},
			actorID:      "bob",
			primaryOwner: "alice",
			want:         []string{"carol", "dave"},
		},
		{
			name:         "an unresolved primary owner drops nobody extra",
			participants: []string{"alice", "carol"},
			actorID:      "bob",
			primaryOwner: "",
			want:         []string{"alice", "carol"},
		},
		{
			name:         "a thread whose only commenter is the actor notifies nobody",
			participants: []string{"bob"},
			actorID:      "bob",
			primaryOwner: "alice",
			want:         []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := threadRecipients(tc.participants, tc.actorID, tc.primaryOwner)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("threadRecipients(%v, %q, %q) = %v, want %v",
					tc.participants, tc.actorID, tc.primaryOwner, got, tc.want)
			}
		})
	}
}

func TestPushSuppressed(t *testing.T) {
	cases := []struct {
		name  string
		notif models.Notification
		want  bool
	}{
		{
			name:  "thread activity never pushes",
			notif: models.Notification{Type: models.SubjectReplyThread, Action: models.ActionReplyThread},
			want:  true,
		},
		{
			name:  "thread activity that lost its canonical type still never pushes",
			notif: models.Notification{Action: models.ActionReplyThread},
			want:  true,
		},
		{
			name:  "meeting RSVP is pushed by exo-be instead",
			notif: models.Notification{Type: models.SubjectMeetingRSVP},
			want:  true,
		},
		{
			name:  "a direct reply to your post still pushes",
			notif: models.Notification{Type: notifications.SubjectReplyPost, Action: models.ActionReplyPost},
			want:  false,
		},
		{
			name:  "a like still pushes",
			notif: models.Notification{Type: notifications.SubjectPostLike, Action: models.ActionLikePost},
			want:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := pushSuppressed(tc.notif); got != tc.want {
				t.Errorf("pushSuppressed(%+v) = %v, want %v", tc.notif, got, tc.want)
			}
		})
	}
}
