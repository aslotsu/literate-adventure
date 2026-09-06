package main

import (
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/aslotsu/notification-worker/config"
	"github.com/aslotsu/notification-worker/handlers"
	"github.com/nats-io/nats.go"
)

// resolveFirebaseCredentials writes FIREBASE_CREDENTIALS_CONTENT to a temp file
// when only the JSON content is provided (e.g. Railway secret) rather than a path.
func resolveFirebaseCredentials(cfg *config.Config) {
	if cfg.FirebaseCredentialsPath != "" {
		return
	}
	content := os.Getenv("FIREBASE_CREDENTIALS_CONTENT")
	if content == "" {
		return
	}
	f, err := os.CreateTemp("", "firebase-creds-*.json")
	if err != nil {
		slog.Warn("could not create temp file for Firebase credentials", "error", err)
		return
	}
	if _, err := f.WriteString(content); err != nil {
		slog.Warn("could not write Firebase credentials to temp file", "error", err)
		f.Close()
		return
	}
	f.Close()
	cfg.FirebaseCredentialsPath = f.Name()
	slog.Info("Firebase credentials written to temp file", "path", f.Name())
}

// resolveNatsCredentials writes NATS_CREDS_CONTENT to a temp file
// when only the creds content is provided (e.g. Railway secret) rather than a file path.
func resolveNatsCredentials(cfg *config.Config) {
	if cfg.NatsCredsFile != "" {
		return
	}
	content := os.Getenv("NATS_CREDS_CONTENT")
	if content == "" {
		return
	}
	f, err := os.CreateTemp("", "nats-creds-*.creds")
	if err != nil {
		slog.Warn("could not create temp file for NATS credentials", "error", err)
		return
	}
	if _, err := f.WriteString(content); err != nil {
		slog.Warn("could not write NATS credentials to temp file", "error", err)
		f.Close()
		return
	}
	f.Close()
	cfg.NatsCredsFile = f.Name()
	slog.Info("NATS credentials written to temp file", "path", f.Name())
}

func main() {
	slog.Info("Exobook notification worker starting")

	// Load configuration
	cfg, err := config.LoadConfig()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	resolveFirebaseCredentials(cfg)
	resolveNatsCredentials(cfg)

	slog.Info(
		"configuration loaded",
		"environment", cfg.Environment,
		"region", cfg.AWSRegion,
		"nats_credentials_configured", cfg.NatsCredsFile != "",
		"firebase_configured", cfg.FirebaseCredentialsPath != "",
		"pusher_configured", cfg.PusherAppID != "" && cfg.PusherKey != "" && cfg.PusherSecret != "",
	)

	// Connect to NATS
	slog.Info("connecting to NATS", "url", cfg.NatsURL)

	var nc *nats.Conn
	if cfg.NatsCredsFile != "" {
		// Connect with credentials file
		nc, err = nats.Connect(
			cfg.NatsURL,
			nats.UserCredentials(cfg.NatsCredsFile),
			nats.Name("notification-worker"),
			nats.ReconnectWait(nats.DefaultReconnectWait),
			nats.MaxReconnects(-1), // Unlimited reconnects
		)
	} else {
		// Connect without credentials (for local dev)
		nc, err = nats.Connect(
			cfg.NatsURL,
			nats.Name("notification-worker"),
		)
	}

	if err != nil {
		slog.Error("failed to connect to NATS", "error", err)
		os.Exit(1)
	}
	defer nc.Close()

	slog.Info("connected to NATS")

	// Setup connection status callbacks
	nc.SetDisconnectErrHandler(func(nc *nats.Conn, err error) {
		if err != nil {
			slog.Warn("disconnected from NATS", "error", err)
		}
	})

	nc.SetReconnectHandler(func(nc *nats.Conn) {
		slog.Info("reconnected to NATS", "url", nc.ConnectedUrl())
	})

	nc.SetClosedHandler(func(nc *nats.Conn) {
		slog.Info("NATS connection closed")
	})

	// Initialize notification service
	slog.Info("initializing DynamoDB notification service", "table", cfg.NotifTableName)

	notifService, err := handlers.NewNotificationService(
		cfg.AWSRegion,
		cfg.NotifTableName,
		cfg.PusherAppID,
		cfg.PusherKey,
		cfg.PusherSecret,
		cfg.PusherCluster,
		cfg.FirebaseCredentialsPath,
		cfg.PostgresDSN,
	)
	if err != nil {
		slog.Error("failed to initialize notification service", "error", err)
		os.Exit(1)
	}

	slog.Info("notification service initialized")

	// Create and start worker
	worker := handlers.NewNotificationWorker(nc, notifService)

	if err := worker.Start(); err != nil {
		slog.Error("failed to start worker", "error", err)
		os.Exit(1)
	}

	slog.Info(
		"notification worker is running",
		"subscription", "notifications.>",
		"subjects", []string{
			"notifications.post.like",
			"notifications.post.unlike",
			"notifications.comment.like",
			"notifications.reply.post",
			"notifications.reply.comment",
			"notifications.group.member_joined",
			"notifications.meeting.rsvp",
			"notifications.friend.request_sent",
			"notifications.friend.request_accepted",
		},
	)

	// Wait for interrupt signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	// Block until signal received
	<-sigCh

	slog.Info("shutdown signal received, cleaning up")

	// Graceful shutdown
	if err := worker.Stop(); err != nil {
		slog.Warn("error stopping worker", "error", err)
	}

	slog.Info("notification worker stopped")
}
