//go:build integration

package repositories

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"isnan.eu/meal-planner/functions/api/internal/helper"
	"isnan.eu/meal-planner/functions/internal/emulatortest"
)

// newCognitoUser creates a user shaped like a real signup: a Cognito username plus
// the application id in custom:Id (the uuid normalised) and the approval flag.
func newCognitoUser(t *testing.T, name, approved string) (username, appId string) {
	t.Helper()
	username = helper.NewId()
	appId = helper.NewId()
	err := emulatortest.CreateUser(context.Background(), emuCfg, userPoolId, username, map[string]string{
		"name":            name,
		"custom:Id":       appId,
		"custom:Approved": approved,
	})
	if err != nil {
		t.Fatal(err)
	}
	return username, appId
}

func TestGetUserMapsCustomAttributes(t *testing.T) {
	username, appId := newCognitoUser(t, "Alice", "true")

	u, err := NewCognito().GetUser(username)
	if err != nil {
		t.Fatalf("GetUser: %v", err)
	}
	if u.Id != appId || u.Name != "Alice" || u.CreatedAt == nil {
		t.Errorf("GetUser = %+v; want id %s, name Alice and a creation date", u, appId)
	}
}

func TestGetUserUnknownReturnsUserNotFound(t *testing.T) {
	_, err := NewCognito().GetUser(helper.NewId())
	var notFound *types.UserNotFoundException
	if !errors.As(err, &notFound) {
		t.Fatalf("GetUser(unknown) error = %v; want UserNotFoundException", err)
	}
}

// Invite redeem auto-approves the caller by flipping custom:Approved. The check reads
// Cognito directly so it does not trust the adapter under test.
func TestApproveUserFlipsTheApprovalAttribute(t *testing.T) {
	username, _ := newCognitoUser(t, "Bob", "false")

	if err := NewCognito().ApproveUser(username); err != nil {
		t.Fatalf("ApproveUser: %v", err)
	}
	v, found, err := emulatortest.UserAttribute(context.Background(), emuCfg, userPoolId, username, "custom:Approved")
	if err != nil || !found || v != "true" {
		t.Errorf("custom:Approved = %q (found %v, err %v); want \"true\"", v, found, err)
	}

	// Redeem is retryable, so approving twice must stay a harmless no-op.
	if err := NewCognito().ApproveUser(username); err != nil {
		t.Errorf("second ApproveUser: %v", err)
	}
}

// Approval failure is surfaced to the client (redeem can be retried), so the adapter
// must return the error rather than swallow it.
func TestApproveUserUnknownFails(t *testing.T) {
	if err := NewCognito().ApproveUser(helper.NewId()); err == nil {
		t.Fatal("ApproveUser(unknown) succeeded; want an error")
	}
}

func TestNotifyPublishesToTheAlertingTopic(t *testing.T) {
	if err := NewNotifier().Notify("", "# Test alert"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
}

// A wrong topic ARN must fail loudly: the caller logs it, and a silent success would
// hide a broken deployment.
func TestNotifyToMissingTopicFails(t *testing.T) {
	n := NewNotifier()
	n.topicArn = "arn:aws:sns:" + emulatortest.Region + ":000000000000:does-not-exist"
	if err := n.Notify("", "# Test alert"); err == nil {
		t.Fatal("Notify to a missing topic succeeded; want an error")
	}
}
