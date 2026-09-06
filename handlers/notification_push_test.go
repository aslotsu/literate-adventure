package handlers

import (
	"testing"

	"github.com/aslotsu/notification-worker/models"
)

// Pins every action code to the copy and FCM type it is pushed with. These previously
// disagreed with the action constants — a reply to a post told the recipient someone had
// followed them — so the point of the table is that a change to one column is visible.
func TestPushPresentationPerAction(t *testing.T) {
	cases := []struct {
		name    string
		notif   models.Notification
		title   string
		body    string
		fcmType string
	}{
		{
			name:    "like on a post",
			notif:   models.Notification{Action: models.ActionLikePost, UserName: "Ada"},
			title:   "👍 New Like",
			body:    "Ada liked your post",
			fcmType: "post_like",
		},
		{
			name:    "like on a comment",
			notif:   models.Notification{Action: models.ActionLikeComment, UserName: "Ada"},
			title:   "👍 New Like",
			body:    "Ada liked your comment",
			fcmType: "comment_like",
		},
		{
			name:    "friend request sent",
			notif:   models.Notification{Action: models.ActionFriendRequest, UserName: "Ada"},
			title:   "👋 Friend Request",
			body:    "Ada sent you a friend request",
			fcmType: "friend_request",
		},
		{
			name:    "friend request accepted",
			notif:   models.Notification{Action: models.ActionFriendAccepted, UserName: "Ada"},
			title:   "🤝 Request Accepted",
			body:    "Ada accepted your friend request",
			fcmType: "friend_accepted",
		},
		{
			name:    "friend request without a resolved actor name",
			notif:   models.Notification{Action: models.ActionFriendRequest},
			title:   "👋 Friend Request",
			body:    "Someone sent you a friend request",
			fcmType: "friend_request",
		},
		{
			name:    "reply to a post",
			notif:   models.Notification{Action: models.ActionReplyPost, UserName: "Ada"},
			title:   "💬 New Comment",
			body:    "Ada replied to your post",
			fcmType: "post_comment",
		},
		{
			name:    "reply to a comment",
			notif:   models.Notification{Action: models.ActionReplyComment, UserName: "Ada"},
			title:   "💬 New Reply",
			body:    "Ada replied to your comment",
			fcmType: "comment_reply",
		},
		{
			name:    "mention",
			notif:   models.Notification{Action: models.ActionMention, UserName: "Ada"},
			title:   "📢 Mention",
			body:    "Ada mentioned you",
			fcmType: "mention",
		},
		{
			name:    "follow",
			notif:   models.Notification{Action: models.ActionFollow, UserName: "Ada"},
			title:   "👤 New Follower",
			body:    "Ada started following you",
			fcmType: "follow",
		},
		{
			name:    "group join names the group",
			notif:   models.Notification{Action: models.ActionGroupJoin, UserName: "Ada", GroupName: "Chem 101"},
			title:   "👥 New Group Member",
			body:    "Ada joined Chem 101",
			fcmType: "group_join",
		},
		{
			name:    "meeting rsvp",
			notif:   models.Notification{Action: models.ActionMeetingRSVP, UserName: "Ada"},
			title:   "📅 Meeting RSVP",
			body:    "Ada is attending your meeting",
			fcmType: "meeting_rsvp",
		},
	}

	service := &NotificationService{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, body := service.formatNotificationMessage(tc.notif)
			if title != tc.title {
				t.Errorf("title = %q, want %q", title, tc.title)
			}
			if body != tc.body {
				t.Errorf("body = %q, want %q", body, tc.body)
			}
			if got := service.getNotificationType(tc.notif.Action); got != tc.fcmType {
				t.Errorf("fcm type = %q, want %q", got, tc.fcmType)
			}
		})
	}
}

func TestGroupJoinFallsBackWhenGroupNameMissing(t *testing.T) {
	service := &NotificationService{}
	_, body := service.formatNotificationMessage(models.Notification{
		Action:   models.ActionGroupJoin,
		UserName: "Ada",
	})

	if body != "Ada joined your group" {
		t.Errorf("body = %q, want %q", body, "Ada joined your group")
	}
}

func TestUnknownActionFallsBackToGenericCopy(t *testing.T) {
	service := &NotificationService{}
	title, body := service.formatNotificationMessage(models.Notification{Action: 99, UserName: "Ada"})

	if title != "🔔 New Notification" {
		t.Errorf("title = %q, want %q", title, "🔔 New Notification")
	}
	if body != "Ada" {
		t.Errorf("body = %q, want %q", body, "Ada")
	}
	if got := service.getNotificationType(99); got != "notification" {
		t.Errorf("fcm type = %q, want %q", got, "notification")
	}
}

// Every action constant this worker can store must have copy: legacyActionForType maps
// canonical events onto these codes, so a new one without a table entry would silently
// push the generic fallback.
func TestEveryActionConstantHasPresentation(t *testing.T) {
	actions := []int{
		models.ActionLikePost,
		models.ActionLikeComment,
		models.ActionReplyPost,
		models.ActionReplyComment,
		models.ActionMention,
		models.ActionFollow,
		models.ActionGroupJoin,
		models.ActionMeetingRSVP,
		models.ActionFriendRequest,
		models.ActionFriendAccepted,
	}

	for _, action := range actions {
		if _, ok := pushPresentations[action]; !ok {
			t.Errorf("action %d has no push presentation", action)
		}
	}
}
