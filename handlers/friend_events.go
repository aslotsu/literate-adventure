package handlers

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	notifications "github.com/aslotsu/exobook-go-common/notifications"
	"github.com/aslotsu/notification-worker/models"
	"github.com/google/uuid"
)

// friendEvent is the body the friends service publishes on notifications.friend.*
// (backend/friends/repository/friends_repo.go): who sent the request and who received it.
// It carries no profile data and no schema_version, so it fails both the canonical and
// legacy decodes in handleEvent — before this translation existed every friend event was
// logged as invalid and dropped, which is why friend requests never notified anyone.
type friendEvent struct {
	FromID string `json:"from_id"`
	ToID   string `json:"to_id"`
}

// friendNotificationEvent translates a friends-service event into the canonical shape.
// Only a sent request (notify the recipient) and an accepted one (notify the requester)
// produce a notification; declines, cancellations and removals stay silent, as they do
// in both clients' realtime handlers. ok is false when the subject needs no notification
// or the body is incomplete. The payload is left for the caller to fill in.
func friendNotificationEvent(subject string, ev friendEvent, occurredAt time.Time) (notifications.Event, bool) {
	if ev.FromID == "" || ev.ToID == "" {
		return notifications.Event{}, false
	}

	var ownerID, actorID, dedupePrefix string
	switch subject {
	case models.SubjectFriendRequestSent:
		ownerID, actorID, dedupePrefix = ev.ToID, ev.FromID, "friend:request"
	case models.SubjectFriendRequestAccepted:
		ownerID, actorID, dedupePrefix = ev.FromID, ev.ToID, "friend:accepted"
	default:
		return notifications.Event{}, false
	}

	occurredAt = occurredAt.UTC()
	return notifications.Event{
		EventID:       uuid.New().String(),
		SchemaVersion: notifications.SchemaVersion,
		Type:          subject,
		OwnerID:       ownerID,
		ActorID:       actorID,
		// The actor's profile is where a tap lands (accept the request, or see who accepted).
		TargetKind: models.KindUser,
		TargetID:   actorID,
		EntityKind: "friend_request",
		EntityID:   ev.FromID + ":" + ev.ToID,
		// Day-scoped: a request re-sent after a cancel or decline notifies again, while a
		// same-day retry collapses (CreateNotification dedupes on this key).
		DedupeKey:  fmt.Sprintf("%s:%s:%s:%s", dedupePrefix, ev.FromID, ev.ToID, occurredAt.Format("2006-01-02")),
		OccurredAt: occurredAt.Format(time.RFC3339),
	}, true
}

// handleFriendEvent materialises a friends-service event through the canonical path.
// The friends service has no profile data, so the actor's name/picture/bio are looked up
// here (Postgres users table) rather than denormalised at publish time.
func (w *NotificationWorker) handleFriendEvent(startTime time.Time, subject string, data []byte) {
	var ev friendEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		slog.Error("failed to unmarshal friend event", "subject", subject, "error", err, "raw_data", string(data))
		return
	}

	canon, ok := friendNotificationEvent(subject, ev, time.Now())
	if !ok {
		slog.Info("friend event needs no notification", "subject", subject, "from_id", ev.FromID, "to_id", ev.ToID)
		return
	}
	canon.Payload = w.notificationService.actorPayload(canon.ActorID)

	w.handleCanonicalEvent(startTime, canon, "")
}
