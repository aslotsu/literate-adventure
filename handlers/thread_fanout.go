package handlers

import (
	"context"
	"log/slog"
	"time"

	notifications "github.com/aslotsu/exobook-go-common/notifications"
	"github.com/aslotsu/notification-worker/models"
)

// Thread-activity fan-out: when someone comments on a post, everyone who already commented
// on that post hears about it, not just the post owner.
//
// exo-be publishes exactly one reply event with one owner_id (controllers/reply.go
// replyNotificationOwner). The extra recipients are derived here rather than at publish time
// because this worker already holds the Postgres pool, the DynamoDB client, Pusher and the
// dedupe path — the publisher would have to grow all four to do the same job.
//
// Deliberately in-app only (no FCM): one comment can notify up to maxThreadParticipants
// people, and pushing that to every one of them is the classic notification-spam failure.
const (
	// maxThreadParticipants caps one comment's fan-out. Participants are taken most-recent
	// first, so on a very active thread the people still talking are the ones notified.
	maxThreadParticipants = 50

	// maxThreadRootHops bounds the climb from a reply to its post in threadRoot. Real
	// threads need one or two hops; the bound only exists so malformed parent links
	// (a cycle, a dangling id) can't spin.
	maxThreadRootHops = 5

	// threadFanOutTimeout bounds the whole fan-out. It runs off the NATS callback
	// goroutine, so a slow query must not pin a worker slot indefinitely.
	threadFanOutTimeout = 15 * time.Second
)

// isThreadFanOutEvent reports whether a canonical event should produce thread activity.
func isThreadFanOutEvent(eventType string) bool {
	return eventType == notifications.SubjectReplyPost || eventType == notifications.SubjectReplyComment
}

// FanOutThreadActivity notifies prior commenters on the post a new reply landed under.
//
// primaryOwner is the recipient of the direct notification for the same reply (the post
// owner, or the parent comment's owner for a nested reply); they are skipped here so one
// comment never produces two rows for the same person. The actor is skipped for the same
// reason handleCanonicalEvent skips self-notifications.
//
// Every failure path is a no-op rather than an error: thread activity is an enhancement on
// top of the direct notification, which has already been stored by the time this runs.
func (s *NotificationService) FanOutThreadActivity(e notifications.Event, primaryOwner string) {
	if s.pgPool == nil {
		return // No Postgres connection; participants can't be resolved
	}
	if e.EntityID == "" || e.ActorID == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), threadFanOutTimeout)
	defer cancel()

	root := s.threadRoot(ctx, e.EntityID)
	if root == "" {
		slog.Warn("thread fan-out: could not resolve thread root", "reply_id", e.EntityID)
		return
	}

	createdAt := time.Now()
	if e.OccurredAt != "" {
		if t, err := time.Parse(time.RFC3339, e.OccurredAt); err == nil {
			createdAt = t
		}
	}

	participants := s.threadParticipants(ctx, root, maxThreadParticipants)

	sent := 0
	for _, userID := range threadRecipients(participants, e.ActorID, primaryOwner) {
		notification := models.Notification{
			// canonical
			OwnerID:    userID,
			ActorID:    e.ActorID,
			Type:       models.SubjectReplyThread,
			TargetKind: notifications.KindPost,
			TargetID:   root,
			EntityKind: notifications.KindReply,
			EntityID:   e.EntityID,
			// One reply produces one row per participant, so the dedupe key is per
			// (recipient, reply) — CreateNotification scopes its dedupe query by owner.
			// The "thread:" prefix keeps it from ever colliding with the direct reply
			// notification's key for a recipient who is somehow both.
			DedupeKey: "thread:" + notifications.ReplyToPostKey(e.EntityID),
			// legacy mirrors (keep reads + fanout working)
			Owner:        userID,
			UserId:       e.ActorID,
			UserName:     e.Payload.ActorName,
			UserPic:      e.Payload.ActorPicture,
			UserBio:      e.Payload.ActorBio,
			Excerpt:      e.Payload.Excerpt,
			Action:       models.ActionReplyThread,
			ResourceType: models.ResourceTypePost,
			ResourceId:   root,
			CreatedAt:    createdAt,
		}

		if err := s.CreateNotification(notification); err != nil {
			slog.Error("thread fan-out: failed to create notification", "error", err, "owner", userID)
			continue
		}
		sent++
	}

	slog.Info(
		"thread fan-out complete",
		"reply_id", e.EntityID,
		"post_id", root,
		"notified", sent,
	)
}

// threadRecipients filters a thread's participants down to who is actually owed a
// notification, preserving the input order (most recently active first).
//
// Two people are always dropped: the actor, for the same reason handleCanonicalEvent skips
// self-notifications, and primaryOwner — the recipient of the direct notification for this
// same reply — so one comment never produces two rows for one person. Repeats are dropped
// too; threadParticipants groups by user_id, but the guard belongs with the rule rather
// than with the query that currently makes it redundant.
func threadRecipients(participants []string, actorID, primaryOwner string) []string {
	seen := map[string]bool{"": true, actorID: true}
	if primaryOwner != "" {
		seen[primaryOwner] = true
	}

	recipients := make([]string, 0, len(participants))
	for _, userID := range participants {
		if seen[userID] {
			continue
		}
		seen[userID] = true
		recipients = append(recipients, userID)
	}
	return recipients
}

// threadRoot resolves the post a reply ultimately hangs under.
//
// The parent link is deliberately not trusted in one direction only: both clients write
// original = the root post id at every depth (web AddCommentBar.svelte, iOS
// PostDetailView.postComment), while exo-be's models/posts/reply.go doc comment claims
// original is the top-level *reply* id once level > 1. Rather than pick a side, this climbs
// until it lands on a row that is actually a post, which is correct under either
// convention — and one extra query in the common case, where the first candidate is the post.
func (s *NotificationService) threadRoot(ctx context.Context, replyID string) string {
	candidate, ok := s.replyParent(ctx, replyID)
	if !ok {
		return ""
	}

	for hop := 0; hop < maxThreadRootHops; hop++ {
		if candidate == "" {
			return ""
		}
		if s.isPost(ctx, candidate) {
			return candidate
		}
		next, ok := s.replyParent(ctx, candidate)
		if !ok {
			return "" // Neither a post nor a reply — dangling parent id
		}
		candidate = next
	}

	slog.Warn("thread fan-out: parent chain too deep", "reply_id", replyID)
	return ""
}

// replyParent returns a reply's best candidate for its thread root, preferring `original`
// (the root post under the client convention) over `post_id` (the immediate parent).
// The bool reports whether the id names a reply at all.
func (s *NotificationService) replyParent(ctx context.Context, id string) (string, bool) {
	var postID, original string
	err := s.pgPool.QueryRow(ctx,
		`SELECT COALESCE(post_id, ''), COALESCE(original, '') FROM replies WHERE id = $1`,
		id,
	).Scan(&postID, &original)
	if err != nil {
		return "", false
	}
	if original != "" {
		return original, true
	}
	return postID, true
}

// isPost reports whether an id names a post rather than a reply.
func (s *NotificationService) isPost(ctx context.Context, id string) bool {
	var exists int
	return s.pgPool.QueryRow(ctx, `SELECT 1 FROM posts WHERE id = $1`, id).Scan(&exists) == nil
}

// threadParticipants returns the distinct authors of every comment under a post, most
// recently active first.
//
// The walk is recursive over post_id (each reply's immediate parent) rather than a flat
// match on `original`, because that is how the app itself lists a thread — exo-be's
// AllReplies is `WHERE post_id = <parent>` at every level. That makes the result
// independent of what `original` happens to hold, which is the same ambiguity threadRoot
// works around. UNION (not UNION ALL) dedupes, so a malformed cycle terminates.
func (s *NotificationService) threadParticipants(ctx context.Context, rootID string, limit int) []string {
	rows, err := s.pgPool.Query(ctx,
		`WITH RECURSIVE thread AS (
		     SELECT id, user_id, created_at FROM replies WHERE post_id = $1
		     UNION
		     SELECT r.id, r.user_id, r.created_at FROM replies r JOIN thread t ON r.post_id = t.id
		 )
		 SELECT user_id FROM thread
		  GROUP BY user_id
		  ORDER BY MAX(created_at) DESC
		  LIMIT $2`,
		rootID, limit,
	)
	if err != nil {
		slog.Error("thread fan-out: failed to query participants", "error", err, "post_id", rootID)
		return nil
	}
	defer rows.Close()

	var participants []string
	for rows.Next() {
		var userID string
		if err := rows.Scan(&userID); err != nil {
			slog.Warn("thread fan-out: error scanning participant", "error", err)
			continue
		}
		participants = append(participants, userID)
	}

	return participants
}
