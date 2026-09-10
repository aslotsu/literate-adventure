package models

// NotificationEvent represents an event published to NATS
// that should trigger a notification creation
type NotificationEvent struct {
	Owner        string `json:"owner"`         // User who receives the notification
	TriggerUser  string `json:"trigger_user"`  // User who triggered the action
	Username     string `json:"username"`      // Trigger user's display name
	UserPicture  string `json:"user_picture"`  // Trigger user's profile picture
	UserBio      string `json:"user_bio"`      // Trigger user's bio
	Action       int    `json:"action"`        // Action type (1=like post, 2=like comment, etc.)
	ResourceType string `json:"resource_type"` // Type of resource (POST, COMMENT, etc.)
	ResourceID   string `json:"resource_id"`   // ID of the resource
	Excerpt      string `json:"excerpt"`       // Optional excerpt/preview text
	CreatedAt    int64  `json:"created_at"`    // Unix timestamp
}

// Action types
const (
	ActionLikePost     = 1
	ActionLikeComment  = 2
	ActionReplyPost    = 3
	ActionReplyComment = 4
	ActionMention      = 5
	ActionFollow       = 6
	ActionGroupJoin    = 7
	ActionMeetingRSVP  = 8
	// Friend request sent to / accepted by the notification's owner (handlers/friend_events.go).
	ActionFriendRequest  = 9
	ActionFriendAccepted = 10
)

// Resource types
const (
	ResourceTypePost    = "POST"
	ResourceTypeComment = "COMMENT"
	ResourceTypeUser    = "USER"
	ResourceTypeGroup   = "GROUP"
	ResourceTypeMeeting = "MEETING"
)

// Canonical subject and target kind for group membership events.
//
// These live here rather than in exobook-go-common because that module is consumed as a
// pinned version (v0.1.0) with no replace directive, so adding them upstream would need a
// tagged release plus a go.mod bump in every consumer before this worker could see them.
// exo-be publishes the same literals from its own controllers/group_notifications.go.
const (
	SubjectGroupMemberJoined = "notifications.group.member_joined"
	KindGroup                = "group"
)

// Canonical subject and target kind for meeting RSVP events. Same rationale as the group
// constants above; exo-be publishes the same literals from controllers/meeting_notifications.go.
const (
	SubjectMeetingRSVP = "notifications.meeting.rsvp"
	KindMeeting        = "meeting"
)

// Friend events. The friends service publishes these with a bare {from_id, to_id} body
// (backend/friends/repository/friends_repo.go), not the canonical Event shape, so
// handlers/friend_events.go translates them. A declined, cancelled or removed friendship
// is published too but deliberately never becomes a notification.
const (
	SubjectFriendRequestSent     = "notifications.friend.request_sent"
	SubjectFriendRequestAccepted = "notifications.friend.request_accepted"
	KindUser                     = "user"
)

// Canonical subject and action code for thread activity: a new comment on a post the
// recipient has already commented on.
//
// Unlike every other subject in this file, nothing publishes this to NATS. The worker
// synthesises it from a reply.post / reply.comment event (handlers/thread_fanout.go), so
// exobook-go-common needs no new constant and neither consumer needs a go.mod bump.
// Push is deliberately suppressed for it — see triggerPushNotification.
const (
	SubjectReplyThread = "notifications.reply.thread"
	ActionReplyThread  = 11
)
