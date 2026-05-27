package handlers

import (
	"context"
	"fmt"
	"log"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/messaging"
	"google.golang.org/api/option"
)

// FCMClient wraps Firebase Cloud Messaging client
type FCMClient struct {
	client *messaging.Client
}

// NewFCMClient initializes a new FCM client
func NewFCMClient(credentialsPath string) (*FCMClient, error) {
	opt := option.WithCredentialsFile(credentialsPath)
	app, err := firebase.NewApp(context.Background(), nil, opt)
	if err != nil {
		return nil, fmt.Errorf("error initializing firebase app: %w", err)
	}

	client, err := app.Messaging(context.Background())
	if err != nil {
		return nil, fmt.Errorf("error getting messaging client: %w", err)
	}

	log.Println("✅ FCM client initialized successfully")
	return &FCMClient{client: client}, nil
}

// SendToDevice sends a notification to a single device
func (f *FCMClient) SendToDevice(token, title, body, resourceID, notificationType string) error {
	message := &messaging.Message{
		Token: token,
		Notification: &messaging.Notification{
			Title: title,
			Body:  body,
		},
		Data: map[string]string{
			"resource_id": resourceID,
			"type":        notificationType,
		},
		APNS: &messaging.APNSConfig{
			Payload: &messaging.APNSPayload{
				Aps: &messaging.Aps{
					Badge: intPtr(1),
					Sound: "default",
					Alert: &messaging.ApsAlert{
						Title: title,
						Body:  body,
					},
				},
			},
		},
		Android: &messaging.AndroidConfig{
			Priority: "high",
			Notification: &messaging.AndroidNotification{
				Title: title,
				Body:  body,
				Sound: "default",
			},
		},
	}

	response, err := f.client.Send(context.Background(), message)
	if err != nil {
		return fmt.Errorf("error sending FCM message: %w", err)
	}

	log.Printf("✅ FCM notification sent successfully: %s", response)
	return nil
}

// SendToDevices sends a notification to multiple devices (multicast)
func (f *FCMClient) SendToDevices(tokens []string, title, body, resourceID, notificationType string) error {
	if len(tokens) == 0 {
		return fmt.Errorf("no tokens provided")
	}

	message := &messaging.MulticastMessage{
		Tokens: tokens,
		Notification: &messaging.Notification{
			Title: title,
			Body:  body,
		},
		Data: map[string]string{
			"resource_id": resourceID,
			"type":        notificationType,
		},
		APNS: &messaging.APNSConfig{
			Payload: &messaging.APNSPayload{
				Aps: &messaging.Aps{
					Badge: intPtr(1),
					Sound: "default",
					Alert: &messaging.ApsAlert{
						Title: title,
						Body:  body,
					},
				},
			},
		},
		Android: &messaging.AndroidConfig{
			Priority: "high",
			Notification: &messaging.AndroidNotification{
				Title: title,
				Body:  body,
				Sound: "default",
			},
		},
	}

	br, err := f.client.SendMulticast(context.Background(), message)
	if err != nil {
		return fmt.Errorf("error sending FCM multicast: %w", err)
	}

	log.Printf("✅ FCM notifications sent: %d successful, %d failed", br.SuccessCount, br.FailureCount)

	// Log failures
	if br.FailureCount > 0 {
		for idx, resp := range br.Responses {
			if !resp.Success {
				log.Printf("❌ Failed to send to token %s: %v", tokens[idx], resp.Error)
				// TODO: Handle invalid tokens (remove from database)
			}
		}
	}

	return nil
}

// SendToTopic sends a notification to a topic
func (f *FCMClient) SendToTopic(topic, title, body, resourceID, notificationType string) error {
	message := &messaging.Message{
		Topic: topic,
		Notification: &messaging.Notification{
			Title: title,
			Body:  body,
		},
		Data: map[string]string{
			"resource_id": resourceID,
			"type":        notificationType,
		},
		APNS: &messaging.APNSConfig{
			Payload: &messaging.APNSPayload{
				Aps: &messaging.Aps{
					Badge: intPtr(1),
					Sound: "default",
				},
			},
		},
		Android: &messaging.AndroidConfig{
			Priority: "high",
			Notification: &messaging.AndroidNotification{
				Title: title,
				Body:  body,
				Sound: "default",
			},
		},
	}

	response, err := f.client.Send(context.Background(), message)
	if err != nil {
		return fmt.Errorf("error sending FCM topic message: %w", err)
	}

	log.Printf("✅ FCM topic notification sent: %s", response)
	return nil
}

// Helper function
func intPtr(i int) *int {
	return &i
}
