//go:build ignore

package main

import (
	"encoding/json"
	"log/slog"
	"os"
	"time"

	"github.com/nats-io/nats.go"
)

type TestEvent struct {
	Owner        string `json:"owner"`
	TriggerUser  string `json:"trigger_user"`
	Username     string `json:"username"`
	UserPicture  string `json:"user_picture"`
	UserBio      string `json:"user_bio"`
	Action       int    `json:"action"`
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	Excerpt      string `json:"excerpt"`
	CreatedAt    int64  `json:"created_at"`
}

func main() {
	slog.Info("publishing test notification event")

	// Connect to NATS
	nc, err := nats.Connect(
		"nats://connect.ngs.global",
		nats.UserCredentials("NGS-Default-exobook.creds"),
	)
	if err != nil {
		slog.Error("failed to connect", "error", err)
		os.Exit(1)
	}
	defer nc.Close()

	slog.Info("connected to NATS")

	// Create test event
	event := TestEvent{
		Owner:        "test-user-123",
		TriggerUser:  "test-user-456",
		Username:     "John Doe",
		UserPicture:  "https://example.com/pic.jpg",
		UserBio:      "Test user bio",
		Action:       1, // Like post
		ResourceType: "POST",
		ResourceID:   "test-post-789",
		Excerpt:      "This is a test notification",
		CreatedAt:    time.Now().Unix(),
	}

	// Marshal to JSON
	eventData, err := json.Marshal(event)
	if err != nil {
		slog.Error("failed to marshal event", "error", err)
		os.Exit(1)
	}

	// Publish event
	subject := "notifications.post.like"
	if err := nc.Publish(subject, eventData); err != nil {
		slog.Error("failed to publish", "error", err)
		os.Exit(1)
	}

	slog.Info(
		"published test notification event",
		"subject", subject,
		"owner", event.Owner,
		"trigger_user", event.TriggerUser,
		"username", event.Username,
		"resource_type", event.ResourceType,
		"resource_id", event.ResourceID,
	)

	// Wait for message to be delivered
	time.Sleep(2 * time.Second)

	slog.Info("test event published successfully")
}
