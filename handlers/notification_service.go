package handlers

import (
	"context"
	"fmt"
	"log"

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
		log.Println("✅ Pusher client initialized for real-time notifications")
	} else {
		log.Println("⚠️ Pusher credentials not provided - real-time notifications disabled")
	}

	// Initialize FCM client for push notifications
	var fcmClient *FCMClient
	if firebaseCredsPath != "" {
		fcmClient, err = NewFCMClient(firebaseCredsPath)
		if err != nil {
			log.Printf("⚠️ Failed to initialize FCM client: %v - push notifications disabled", err)
			fcmClient = nil // Continue without FCM
		}
	} else {
		log.Println("⚠️ Firebase credentials not provided - push notifications disabled")
	}

	// Initialize Postgres connection for device tokens
	var pgPool *pgxpool.Pool
	if postgresDSN != "" {
		pgPool, err = pgxpool.New(context.Background(), postgresDSN)
		if err != nil {
			log.Printf("⚠️ Failed to connect to Postgres: %v - device token lookups disabled", err)
			pgPool = nil // Continue without Postgres
		} else {
			// Test connection
			if err := pgPool.Ping(context.Background()); err != nil {
				log.Printf("⚠️ Postgres ping failed: %v - device token lookups disabled", err)
				pgPool.Close()
				pgPool = nil
			} else {
				log.Println("✅ Connected to Postgres for device token lookups")
			}
		}
	} else {
		log.Println("⚠️ Postgres DSN not provided - device token lookups disabled")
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
		log.Printf("Warning: Failed to check for duplicate notification: %v", err)
		// Continue anyway - better to have duplicate than miss notification
	} else if existing.Count > 0 {
		log.Printf("Notification already exists for dedupe_key: %s, skipping", notif.DedupeKey)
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

	log.Printf("✅ Created notification: owner=%s, action=%d, resource=%s",
		notif.Owner, notif.Action, notif.ResourceId)

	// Trigger Pusher event for real-time notification delivery
	if s.pusherClient != nil {
		go s.triggerPusherNotification(notif)
	}

	return nil
}

// triggerPusherNotification sends a real-time notification via Pusher
func (s *NotificationService) triggerPusherNotification(notif models.Notification) {
	channelName := fmt.Sprintf("user-%s-notifications", notif.Owner)

	// Create event data matching frontend expectations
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
	}

	err := s.pusherClient.Trigger(channelName, "new-notification", eventData)
	if err != nil {
		log.Printf("❌ Failed to trigger Pusher notification for user %s: %v", notif.Owner, err)
	} else {
		log.Printf("📤 Pusher notification sent to channel: %s", channelName)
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

	// Fetch device tokens from Postgres
	deviceTokens := s.getDeviceTokens(notif.Owner)
	if len(deviceTokens) == 0 {
		log.Printf("ℹ️  No device tokens found for user %s", notif.Owner)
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
	)

	if err != nil {
		log.Printf("❌ Failed to send FCM notification to user %s: %v", notif.Owner, err)
	} else {
		log.Printf("✅ FCM push notification sent to user %s (%d devices)", notif.Owner, len(deviceTokens))
	}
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
		log.Printf("❌ Failed to fetch device tokens for user %s: %v", userID, err)
		return []string{}
	}
	defer rows.Close()

	var tokens []string
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			log.Printf("⚠️  Error scanning device token: %v", err)
			continue
		}
		tokens = append(tokens, token)
	}

	return tokens
}

// formatNotificationMessage creates user-friendly notification text
func (s *NotificationService) formatNotificationMessage(notif models.Notification) (string, string) {
	var title, body string

	switch notif.Action {
	case 1: // Like
		title = "👍 New Like"
		body = fmt.Sprintf("%s liked your post", notif.UserName)
	case 2: // Comment/Reply
		title = "💬 New Comment"
		body = fmt.Sprintf("%s commented on your post", notif.UserName)
	case 3: // Follow
		title = "👤 New Follower"
		body = fmt.Sprintf("%s started following you", notif.UserName)
	case 4: // Mention
		title = "📢 Mention"
		body = fmt.Sprintf("%s mentioned you", notif.UserName)
	case 5: // Chat message
		title = "💬 New Message"
		body = fmt.Sprintf("%s: %s", notif.UserName, notif.Excerpt)
	default:
		title = "🔔 New Notification"
		body = fmt.Sprintf("%s", notif.UserName)
	}

	return title, body
}

// getNotificationType converts action code to notification type string
func (s *NotificationService) getNotificationType(action int) string {
	switch action {
	case 1:
		return "post_like"
	case 2:
		return "post_comment"
	case 3:
		return "follow"
	case 4:
		return "mention"
	case 5:
		return "chat_message"
	default:
		return "notification"
	}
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
