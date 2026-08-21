package models

import (
	"testing"
	"time"
)

// Two notifications from the same actor on the same resource with the same action
// (e.g. two replies to one post) must not share a sort key: the table's primary key
// is (userid, action_key) and PutItem replaces on collision, which deleted the
// earlier notification before the id/timestamp suffix was added.
func TestGenerateActionKeyUniquePerNotification(t *testing.T) {
	base := Notification{
		Id:         "id-1",
		UserId:     "actor-1",
		ResourceId: "post-1",
		Action:     3,
		CreatedAt:  time.Date(2026, 8, 21, 10, 0, 0, 0, time.UTC),
	}
	second := base
	second.Id = "id-2"

	if base.GenerateActionKey() == second.GenerateActionKey() {
		t.Fatalf("distinct notifications produced the same action key: %q", base.GenerateActionKey())
	}
}

func TestGenerateActionKeyFormat(t *testing.T) {
	n := Notification{
		Id:         "id-1",
		UserId:     "actor-1",
		ResourceId: "post-1",
		Action:     3,
		CreatedAt:  time.Date(2026, 8, 21, 10, 0, 0, 0, time.UTC),
	}

	want := "actor-1#post-1#3#2026-08-21T10:00:00Z#id-1"
	if got := n.GenerateActionKey(); got != want {
		t.Fatalf("action key = %q, want %q", got, want)
	}
}
