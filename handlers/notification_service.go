package handlers

import (
	"context"
	"fmt"
	"log/slog"

	notifications "github.com/aslotsu/exobook-go-common/notifications"
	"github.com/aslotsu/notification-worker/models"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pusher/pusher-http-go/v5"
)

type NotificationService struct {
	client       *dynamodb.Client
	tableName    string
	pusherClient *pusher.Client
	fcmClient    *FCMClient
	pgPool       *pgxpool.Pool
}

// NewNotificationService creates a new notification service
func NewNotificationService(region, tableName, pusherAppID, pusherKey, pusherSecret, pusherCluster, firebaseCredsPath, postgresDSN string) (*NotificationService, error) {
	// Load AWS SDK configuration
	cfg, err := config.LoadDefaultConfig(context.TODO(), config.WithRegion(region))
	if err != nil {
		return nil, fmt.Errorf("unable to load SDK config: %v", err)
	}

	// Create DynamoDB client
	client := dynamodb.NewFromConfig(cfg)

	// Initialize Pusher client for real-time notifications
	var pusherClient *pusher.Client
	if pusherAppID != "" && pusherKey != "" && pusherSecret != "" {
		pusherClient = &pusher.Client{
			AppID:   pusherAppID,
			Key:     pusherKey,
			Secret:  pusherSecret,
			Cluster: pusherCluster,
			Secure:  true,
		}
		slog.Info("Pusher client initialized for real-time notifications")
	} else {
		slog.Warn("Pusher credentials not provided; real-time notifications disabled")
	}

	// Initialize FCM client for push notifications
	var fcmClient *FCMClient
	if firebaseCredsPath != "" {
		fcmClient, err = NewFCMClient(firebaseCredsPath)
		if err != nil {
			slog.Warn("failed to initialize FCM client; push notifications disabled", "error", err)
			fcmClient = nil // Continue without FCM
		}
	} else {
		slog.Warn("Firebase credentials not provided; push notifications disabled")
	}

	// Initialize Postgres connection for device tokens
	var pgPool *pgxpool.Pool
	if postgresDSN != "" {
		pgPool, err = pgxpool.New(context.Background(), postgresDSN)
		if err != nil {
			slog.Warn("failed to connect to Postgres; device token lookups disabled", "error", err)
			pgPool = nil // Continue without Postgres
		} else {
			// Test connection
			if err := pgPool.Ping(context.Background()); err != nil {
				slog.Warn("Postgres ping failed; device token lookups disabled", "error", err)
				pgPool.Close()
				pgPool = nil
			} else {
				slog.Info("connected to Postgres for device token lookups")
			}
		}
	} else {
		slog.Warn("Postgres DSN not provided; device token lookups disabled")
	}

	return &NotificationService{
		client:       client,
		tableName:    tableName,
		pusherClient: pusherClient,
		fcmClient:    fcmClient,
		pgPool:       pgPool,
	}, nil
}

// CreateNotification creates a notification in DynamoDB
func (s *NotificationService) CreateNotification(notif models.Notification) error {
	// Generate unique ID
	notif.Id = uuid.New().String()

	// Keep the legacy action key during migration, and ensure a canonical dedupe key.
	notif.ActionKey = notif.GenerateActionKey()
	notif.EnsureDedupeKey()

	// Set read status to false by default
	notif.ReadStatus = false

	// Marshal to DynamoDB format
	item, err := attributevalue.MarshalMap(notif)
	if err != nil {
		return fmt.Errorf("failed to marshal notification: %v", err)
	}

	// Check if notification already exists (deduplication)
	// We use action_key to prevent duplicate notifications
	// For example: user likes same post multiple times, only create one notification
	existing, err := s.client.Query(context.TODO(), &dynamodb.QueryInput{
		TableName:              aws.String(s.tableName),
		IndexName:              aws.String("OwnerIndex"),
		KeyConditionExpression: aws.String("#owner = :owner"),
		FilterExpression:       aws.String("dedupe_key = :dedupe_key"),
		ExpressionAttributeNames: map[string]string{
			"#owner": "owner", // 'owner' is a reserved keyword
		},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":owner":      &types.AttributeValueMemberS{Value: notif.Owner},
			":dedupe_key": &types.AttributeValueMemberS{Value: notif.DedupeKey},
		},
		Limit: aws.Int32(1),
	})

	if err != nil {
		slog.Warn("failed to check for duplicate notification", "error", err, "owner", notif.Owner, "dedupe_key", notif.DedupeKey)
		// Continue anyway - better to have duplicate than miss notification
	} else if existing.Count > 0 {
		slog.Info("notification already exists; skipping", "owner", notif.Owner, "dedupe_key", notif.DedupeKey)
		return nil // Not an error, just skip
	}

	// Store in DynamoDB
	_, err = s.client.PutItem(context.TODO(), &dynamodb.PutItemInput{
		TableName: aws.String(s.tableName),
		Item:      item,
	})

	if err != nil {
		return fmt.Errorf("failed to create notification: %v", err)
	}

	slog.Info(
		"created notification",
		"owner", notif.Owner,
		"action", notif.Action,
		"resource_id", notif.ResourceId,
		"dedupe_key", notif.DedupeKey,
	)

	// Trigger Pusher event for real-time notification delivery
	if s.pusherClient != nil {
		go s.triggerPusherNotification(notif)
	}

	return nil
}

// triggerPusherNotification sends a real-time notification via Pusher
func (s *NotificationService) triggerPusherNotification(notif models.Notification) {
	channelName := fmt.Sprintf("user-%s-notifications", notif.Owner)

	// Create event data matching frontend expectations.
	//
	// The canonical fields below are what the client keys off to tell notification kinds
	// apart. Sending only the legacy mirrors meant a group join arrived as action 0 with
	// resource_type POST, so the client showed the generic "interacted with your content"
	// copy and linked to /post/<groupId>.
	eventData := map[string]interface{}{
		"id":            notif.Id,
		"action":        notif.Action,
		"username":      notif.UserName,
		"user_id":       notif.UserId,
		"user_pic":      notif.UserPic,
		"resource_id":   notif.ResourceId,
		"resource_type": notif.ResourceType,
		"excerpt":       notif.Excerpt,
		"read_status":   notif.ReadStatus,
		"created_at":    notif.CreatedAt,
		"action_key":    notif.ActionKey,

		// canonical
		"type":        notif.Type,
		"owner_id":    notif.OwnerID,
		"actor_id":    notif.ActorID,
		"target_kind": notif.TargetKind,
		"target_id":   notif.TargetID,
		"entity_kind": notif.EntityKind,
		"entity_id":   notif.EntityID,
		"payload": map[string]interface{}{
			"actor_name":    notif.UserName,
			"actor_picture": notif.UserPic,
			"actor_bio":     notif.UserBio,
			"excerpt":       notif.Excerpt,
			"group_name":    notif.GroupName,
		},
	}

	err := s.pusherClient.Trigger(channelName, "new-notification", eventData)
	if err != nil {
		slog.Error("failed to trigger Pusher notification", "error", err, "owner", notif.Owner)
	} else {
		slog.Info("Pusher notification sent", "channel", channelName)
	}

	// Also trigger push notification via FCM
	go s.triggerPushNotification(notif)
}

// triggerPushNotification sends a push notification via FCM
func (s *NotificationService) triggerPushNotification(notif models.Notification) {
	if s.fcmClient == nil {
		return // FCM not configured
	}

	if s.pgPool == nil {
		return // No Postgres connection for device tokens
	}

	if pushSuppressed(notif) {
		return
	}

	// Fetch device tokens from Postgres
	deviceTokens := s.getDeviceTokens(notif.Owner)
	if len(deviceTokens) == 0 {
		slog.Info("no device tokens found", "owner", notif.Owner)
		return
	}

	// Format notification based on action type
	title, body := s.formatNotificationMessage(notif)

	// Send FCM notification
	err := s.fcmClient.SendToDevices(
		deviceTokens,
		title,
		body,
		notif.ResourceId,
		s.getNotificationType(notif.Action),
		notif.UserId,
		notif.UserName,
		notif.UserPic,
	)

	if err != nil {
		slog.Error("failed to send FCM notification", "error", err, "owner", notif.Owner)
	} else {
		slog.Info("FCM push notification sent", "owner", notif.Owner, "device_count", len(deviceTokens))
	}
}

// actorPayload fills the human-facing actor fields for an event whose publisher had no
// profile data to denormalise (the friends service knows only ids). Falls back to an
// empty payload — clients render "Someone" — when Postgres is unavailable or the user is
// unknown, so a lookup failure never drops the notification.
func (s *NotificationService) actorPayload(userID string) notifications.Payload {
	if s.pgPool == nil || userID == "" {
		return notifications.Payload{}
	}

	var payload notifications.Payload
	err := s.pgPool.QueryRow(context.Background(),
		`SELECT COALESCE(name, ''), COALESCE(picture, ''), COALESCE(bio, '')
		 FROM users WHERE id = $1`,
		userID,
	).Scan(&payload.ActorName, &payload.ActorPicture, &payload.ActorBio)
	if err != nil {
		slog.Warn("failed to look up actor profile", "error", err, "user_id", userID)
		return notifications.Payload{}
	}
	return payload
}

// getDeviceTokens fetches active device tokens for a user from Postgres
func (s *NotificationService) getDeviceTokens(userID string) []string {
	if s.pgPool == nil {
		return []string{}
	}

	rows, err := s.pgPool.Query(context.Background(),
		`SELECT token FROM device_tokens
		 WHERE user_id = $1 AND is_active = true
		 AND last_used_at > NOW() - INTERVAL '60 days'`,
		userID,
	)
	if err != nil {
		slog.Error("failed to fetch device tokens", "error", err, "user_id", userID)
		return []string{}
	}
	defer rows.Close()

	var tokens []string
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			slog.Warn("error scanning device token", "error", err)
			continue
		}
		tokens = append(tokens, token)
	}

	return tokens
}

// pushPresentation is how one action code is presented in a push notification.
//
// Copy and the FCM type live in one table because they were previously two switch
// statements over bare integers whose comments disagreed with models' action constants:
// action 3 (reply to a post) pushed "started following you" with type "follow", action 2
// (comment like) pushed "commented on your post", and action 4 (reply to a comment)
// pushed "mentioned you". Only action 1 was right. Keying off the named constants keeps
// the two halves from drifting apart again.
type pushPresentation struct {
	title string
	body  func(models.Notification) string
	// fcmType is the "type" field in the FCM data payload, which mobile clients route on.
	// These strings are the cross-platform contract: iOS decodes them into its
	// NotificationType enum (Services/NotificationManager.swift), and the mapping is
	// documented in ios/linkio/mobile-parity-doc.md. Do not rename one side alone.
	fcmType string
}

var pushPresentations = map[int]pushPresentation{
	models.ActionLikePost: {
		title:   "👍 New Like",
		body:    func(n models.Notification) string { return n.UserName + " liked your post" },
		fcmType: "post_like",
	},
	models.ActionLikeComment: {
		title:   "👍 New Like",
		body:    func(n models.Notification) string { return n.UserName + " liked your comment" },
		fcmType: "comment_like",
	},
	models.ActionReplyPost: {
		title:   "💬 New Comment",
		body:    func(n models.Notification) string { return n.UserName + " replied to your post" },
		fcmType: "post_comment",
	},
	models.ActionReplyComment: {
		title:   "💬 New Reply",
		body:    func(n models.Notification) string { return n.UserName + " replied to your comment" },
		fcmType: "comment_reply",
	},
	// models.ActionMention is 5. mobile-parity-doc.md instead lists 5 as a chat message,
	// but chat notifications never reach this worker (the chats service sends its own), so
	// the constant in this module governs. Revisit if that doc becomes authoritative.
	models.ActionMention: {
		title:   "📢 Mention",
		body:    func(n models.Notification) string { return n.UserName + " mentioned you" },
		fcmType: "mention",
	},
	models.ActionFollow: {
		title:   "👤 New Follower",
		body:    func(n models.Notification) string { return n.UserName + " started following you" },
		fcmType: "follow",
	},
	models.ActionGroupJoin: {
		title: "👥 New Group Member",
		body: func(n models.Notification) string {
			group := n.GroupName
			if group == "" {
				group = "your group"
			}
			return fmt.Sprintf("%s joined %s", n.UserName, group)
		},
		fcmType: "group_join",
	},
	// Normally unreachable: triggerPushNotification returns before this for canonical RSVP
	// records, since exo-be already pushes those. Kept for a legacy record that carries the
	// action code without the canonical Type that the check above keys on.
	models.ActionMeetingRSVP: {
		title:   "📅 Meeting RSVP",
		body:    func(n models.Notification) string { return n.UserName + " is attending your meeting" },
		fcmType: "meeting_rsvp",
	},
	// The actor's name comes from a Postgres lookup (actorPayload) rather than the
	// publisher, so unlike the entries above it can legitimately be empty.
	models.ActionFriendRequest: {
		title:   "👋 Friend Request",
		body:    func(n models.Notification) string { return actorName(n) + " sent you a friend request" },
		fcmType: "friend_request",
	},
	models.ActionFriendAccepted: {
		title:   "🤝 Request Accepted",
		body:    func(n models.Notification) string { return actorName(n) + " accepted your friend request" },
		fcmType: "friend_accepted",
	},
}

// pushSuppressed reports whether a stored notification deliberately skips FCM. Storage and
// the Pusher fanout still happen for these — only the device push is withheld.
func pushSuppressed(notif models.Notification) bool {
	switch {
	// exo-be already pushes for meeting RSVPs, from controllers/community_push.go, and its
	// body names the meeting ("X is attending your meeting: Title"). The title is not stored
	// on the notification record, so formatNotificationMessage could only produce weaker
	// copy — and sending anything here would be the host's second push for one RSVP.
	case notif.Type == models.SubjectMeetingRSVP:
		return true

	// Thread activity (a comment on a post the recipient also commented on) is in-app only.
	// One comment fans out to up to maxThreadParticipants people, and pushing to every one
	// of them is how a useful feature becomes the reason someone turns notifications off.
	// Matched on the action code as well as the type, so a record that lost its canonical
	// Type on the way through still can't push.
	case notif.Type == models.SubjectReplyThread, notif.Action == models.ActionReplyThread:
		return true
	}
	return false
}

// actorName is the push copy's subject when the record may lack a denormalised name.
func actorName(n models.Notification) string {
	if n.UserName == "" {
		return "Someone"
	}
	return n.UserName
}

// formatNotificationMessage creates user-friendly notification text
func (s *NotificationService) formatNotificationMessage(notif models.Notification) (string, string) {
	presentation, ok := pushPresentations[notif.Action]
	if !ok {
		return "🔔 New Notification", notif.UserName
	}
	return presentation.title, presentation.body(notif)
}

// getNotificationType converts action code to notification type string
func (s *NotificationService) getNotificationType(action int) string {
	if presentation, ok := pushPresentations[action]; ok {
		return presentation.fcmType
	}
	return "notification"
}

// GetNotificationsByOwner retrieves notifications for a user
func (s *NotificationService) GetNotificationsByOwner(owner string, limit int32) ([]models.Notification, error) {
	resp, err := s.client.Query(context.TODO(), &dynamodb.QueryInput{
		TableName:              aws.String(s.tableName),
		IndexName:              aws.String("OwnerIndex"),
		KeyConditionExpression: aws.String("owner = :owner"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":owner": &types.AttributeValueMemberS{Value: owner},
		},
		ScanIndexForward: aws.Bool(false), // Latest first
		Limit:            aws.Int32(limit),
	})

	if err != nil {
		return nil, fmt.Errorf("failed to query notifications: %v", err)
	}

	var notifications []models.Notification
	err = attributevalue.UnmarshalListOfMaps(resp.Items, &notifications)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal notifications: %v", err)
	}

	return notifications, nil
}

// MarkAsRead marks a notification as read
func (s *NotificationService) MarkAsRead(owner, actionKey string) error {
	_, err := s.client.UpdateItem(context.TODO(), &dynamodb.UpdateItemInput{
		TableName: aws.String(s.tableName),
		Key: map[string]types.AttributeValue{
			"owner":      &types.AttributeValueMemberS{Value: owner},
			"action_key": &types.AttributeValueMemberS{Value: actionKey},
		},
		UpdateExpression: aws.String("SET #read = :true"),
		ExpressionAttributeNames: map[string]string{
			"#read": "read",
		},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":true": &types.AttributeValueMemberBOOL{Value: true},
		},
	})

	if err != nil {
		return fmt.Errorf("failed to mark notification as read: %v", err)
	}

	return nil
}
