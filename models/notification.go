package models

import (
	"fmt"
	"time"
)

// Notification represents a notification stored in DynamoDB
// Schema matches dynamodb-go-api/models/notif.go
type Notification struct {
	Id           string    `dynamodbav:"id" json:"id"`
	Owner        string    `dynamodbav:"owner" json:"owner"`                 // User receiving notification
	UserId       string    `dynamodbav:"userid" json:"userid"`               // User who triggered action
	UserName     string    `dynamodbav:"username" json:"username"`           // Trigger user's name
	UserPic      string    `dynamodbav:"userpic" json:"userpic"`             // Trigger user's picture
	UserBio      string    `dynamodbav:"userbio" json:"userbio"`             // Trigger user's bio
	Action       int       `dynamodbav:"action" json:"action"`               // Action type
	ResourceType string    `dynamodbav:"resource_type" json:"resource_type"` // POST, COMMENT, etc.
	ResourceId   string    `dynamodbav:"resource_id" json:"resource_id"`     // ID of the resource
	Excerpt      string    `dynamodbav:"excerpt" json:"excerpt"`             // Optional preview text
	ActionKey    string    `dynamodbav:"action_key" json:"action_key"`       // Legacy composite key (kept during migration)
	ReadStatus   bool      `dynamodbav:"read_status" json:"read_status"`     // Read status
	CreatedAt    time.Time `dynamodbav:"created_at" json:"created_at"`       // Time (stored as String in DynamoDB)

	// Canonical fields (bridge-first: populated alongside the legacy fields above so the
	// read API can serve one stable shape and dedupe can key on dedupe_key, not action_key).
	OwnerID    string `dynamodbav:"owner_id" json:"owner_id"`       // mirrors Owner
	ActorID    string `dynamodbav:"actor_id" json:"actor_id"`       // mirrors UserId
	Type       string `dynamodbav:"type" json:"type"`               // e.g. notifications.post.like
	TargetKind string `dynamodbav:"target_kind" json:"target_kind"` // navigation target kind
	TargetID   string `dynamodbav:"target_id" json:"target_id"`     // navigation target id
	EntityKind string `dynamodbav:"entity_kind" json:"entity_kind"` // created entity kind
	EntityID   string `dynamodbav:"entity_id" json:"entity_id"`     // created entity id
	DedupeKey  string `dynamodbav:"dedupe_key" json:"dedupe_key"`   // business collapse identity

	// GroupName is denormalised at publish time so the client can render
	// "X joined <group>" without a lookup. Empty for non-group notifications.
	GroupName string `dynamodbav:"group_name" json:"group_name"`
}

// GenerateActionKey builds the DynamoDB sort key. The table's primary key is
// (userid, action_key) and PutItem replaces on key collision, so this key must be
// unique per notification — a shared key silently deletes the previous record
// (e.g. two replies by one actor on the same post). Business dedupe is dedupe_key's
// job (see EnsureDedupeKey), not this key's. Requires Id and CreatedAt to be set.
// Format: {userid}#{resource_id}#{action}#{created_at_RFC3339}#{id}.
func (n *Notification) GenerateActionKey() string {
	return fmt.Sprintf("%s#%s#%d#%s#%s",
		n.UserId, n.ResourceId, n.Action, n.CreatedAt.UTC().Format(time.RFC3339), n.Id)
}

// EnsureDedupeKey fills DedupeKey for records that arrived without one (legacy events).
// Canonical events already carry an action-aware dedupe_key set by the publisher.
func (n *Notification) EnsureDedupeKey() {
	if n.DedupeKey != "" {
		return
	}
	n.DedupeKey = fmt.Sprintf("legacy:%s:%d:%s", n.UserId, n.Action, n.ResourceId)
}
