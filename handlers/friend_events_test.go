package handlers

import (
	"testing"
	"time"

	"github.com/aslotsu/notification-worker/models"
)

func TestFriendNotificationEventDirection(t *testing.T) {
	at := time.Date(2026, 9, 5, 14, 30, 0, 0, time.UTC)
	ev := friendEvent{FromID: "requester", ToID: "recipient"}

	sent, ok := friendNotificationEvent(models.SubjectFriendRequestSent, ev, at)
	if !ok {
		t.Fatal("request_sent should produce a notification")
	}
	if sent.OwnerID != "recipient" || sent.ActorID != "requester" {
		t.Errorf("request_sent owner/actor = %s/%s, want recipient/requester", sent.OwnerID, sent.ActorID)
	}
	if sent.Type != models.SubjectFriendRequestSent || sent.TargetKind != models.KindUser || sent.TargetID != "requester" {
		t.Errorf("request_sent type/target = %s %s/%s, want subject user/requester", sent.Type, sent.TargetKind, sent.TargetID)
	}
	if sent.DedupeKey != "friend:request:requester:recipient:2026-09-05" {
		t.Errorf("request_sent dedupe key = %q", sent.DedupeKey)
	}
	if !sent.IsCanonical() || sent.EventID == "" || sent.OccurredAt != "2026-09-05T14:30:00Z" {
		t.Errorf("request_sent is not a complete canonical event: %+v", sent)
	}

	accepted, ok := friendNotificationEvent(models.SubjectFriendRequestAccepted, ev, at)
	if !ok {
		t.Fatal("request_accepted should produce a notification")
	}
	if accepted.OwnerID != "requester" || accepted.ActorID != "recipient" {
		t.Errorf("request_accepted owner/actor = %s/%s, want requester/recipient", accepted.OwnerID, accepted.ActorID)
	}
	if accepted.DedupeKey != "friend:accepted:requester:recipient:2026-09-05" {
		t.Errorf("request_accepted dedupe key = %q", accepted.DedupeKey)
	}
}

func TestFriendNotificationEventSilentSubjects(t *testing.T) {
	ev := friendEvent{FromID: "a", ToID: "b"}
	for _, subject := range []string{
		"notifications.friend.request_declined",
		"notifications.friend.request_cancelled",
		"notifications.friend.removed",
	} {
		if _, ok := friendNotificationEvent(subject, ev, time.Now()); ok {
			t.Errorf("%s should not produce a notification", subject)
		}
	}
}

func TestFriendNotificationEventRequiresBothIDs(t *testing.T) {
	for _, ev := range []friendEvent{{FromID: "a"}, {ToID: "b"}, {}} {
		if _, ok := friendNotificationEvent(models.SubjectFriendRequestSent, ev, time.Now()); ok {
			t.Errorf("incomplete event %+v should be rejected", ev)
		}
	}
}

func TestFriendSubjectsMapToLegacyMirrors(t *testing.T) {
	if got := legacyActionForType(models.SubjectFriendRequestSent); got != models.ActionFriendRequest {
		t.Errorf("request_sent action = %d, want %d", got, models.ActionFriendRequest)
	}
	if got := legacyActionForType(models.SubjectFriendRequestAccepted); got != models.ActionFriendAccepted {
		t.Errorf("request_accepted action = %d, want %d", got, models.ActionFriendAccepted)
	}
	if got := legacyResourceTypeForKind(models.KindUser); got != models.ResourceTypeUser {
		t.Errorf("user kind resource type = %q, want %q", got, models.ResourceTypeUser)
	}
}
