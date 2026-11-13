//go:build integration

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/google/uuid"
	"isnan.eu/meal-planner/functions/internal/emulatortest"
)

var (
	emuCfg   aws.Config
	poolId   string
	topicArn string
)

// TestMain provisions the user pool and the alerting topic the Lambda writes to. The
// suite then drives the real SNS handler (makeHandler) with real Cognito and SNS
// adapters: only the Lambda runtime wrapper (lambda.Start) is left out.
func TestMain(m *testing.M) {
	os.Exit(emulatortest.Run(m, func(ctx context.Context, cfg aws.Config) error {
		emuCfg = cfg
		var err error
		if poolId, err = emulatortest.CreateUserPool(ctx, cfg, "meal-planner"); err != nil {
			return err
		}
		topicArn, err = emulatortest.CreateTopic(ctx, cfg, "alerting-events")
		return err
	}))
}

func newHandler() func(context.Context, events.SNSEvent) error {
	return makeHandler(newCognito(emulatortest.Region, poolId), newNotifier(emulatortest.Region, topicArn))
}

func newPendingUser(t *testing.T, approved string) string {
	t.Helper()
	username := uuid.NewString()
	err := emulatortest.CreateUser(context.Background(), emuCfg, poolId, username, map[string]string{
		"email":           username + "@example.com",
		"custom:Approved": approved,
	})
	if err != nil {
		t.Fatal(err)
	}
	return username
}

// decisionEvent wraps decisions exactly as the alerter responder publishes them on the
// alerting-responses topic.
func decisionEvent(t *testing.T, ds ...decision) events.SNSEvent {
	t.Helper()
	e := events.SNSEvent{}
	for _, d := range ds {
		body, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		e.Records = append(e.Records, events.SNSEventRecord{SNS: events.SNSEntity{Message: string(body)}})
	}
	return e
}

func approval(t *testing.T, username string) string {
	t.Helper()
	v, _, err := emulatortest.UserAttribute(context.Background(), emuCfg, poolId, username, "custom:Approved")
	if err != nil {
		t.Fatalf("read custom:Approved: %v", err)
	}
	return v
}

func userExists(t *testing.T, username string) bool {
	t.Helper()
	_, _, err := emulatortest.UserAttribute(context.Background(), emuCfg, poolId, username, "custom:Approved")
	var notFound *types.UserNotFoundException
	if errors.As(err, &notFound) {
		return false
	}
	if err != nil {
		t.Fatalf("AdminGetUser: %v", err)
	}
	return true
}

func TestApproveDecisionApprovesTheUser(t *testing.T) {
	u := newPendingUser(t, "false")

	err := newHandler()(context.Background(), decisionEvent(t, decision{Source: appSource, CallbackID: u + "@example.com", Action: actionApprove, Payload: u}))
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if got := approval(t, u); got != "true" {
		t.Errorf("custom:Approved = %q; want \"true\"", got)
	}
}

func TestRejectDecisionDeletesAPendingUser(t *testing.T) {
	u := newPendingUser(t, "false")

	if err := newHandler()(context.Background(), decisionEvent(t, decision{Source: appSource, Action: actionReject, Payload: u})); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if userExists(t, u) {
		t.Error("rejected pending user still exists")
	}
}

// Slack buttons never expire: a Reject arriving after the user was approved elsewhere
// (invite, CLI, another admin) must not delete an active user and orphan their data.
func TestRejectDecisionKeepsAnAlreadyApprovedUser(t *testing.T) {
	u := newPendingUser(t, "true")

	if err := newHandler()(context.Background(), decisionEvent(t, decision{Source: appSource, Action: actionReject, Payload: u})); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if !userExists(t, u) {
		t.Fatal("an already-approved user was deleted by a late Reject")
	}
	if got := approval(t, u); got != "true" {
		t.Errorf("custom:Approved = %q; want it left \"true\"", got)
	}
}

// SNS may redeliver: a second Reject for a user that is already gone must be a no-op
// (DeleteUser and IsApproved both treat not-found as the desired end state).
func TestRejectDecisionIsIdempotent(t *testing.T) {
	u := newPendingUser(t, "false")
	h := newHandler()
	reject := decisionEvent(t, decision{Source: appSource, Action: actionReject, Payload: u})

	if err := h(context.Background(), reject); err != nil {
		t.Fatalf("first reject: %v", err)
	}
	if err := h(context.Background(), reject); err != nil {
		t.Fatalf("redelivered reject: %v", err)
	}
	if userExists(t, u) {
		t.Error("user exists after two rejects")
	}
}

// The handler re-checks the source even though the SNS filter policy should already
// guarantee it: another app's decision must never touch this pool.
func TestDecisionFromAnotherAppIsIgnored(t *testing.T) {
	u := newPendingUser(t, "false")

	err := newHandler()(context.Background(), decisionEvent(t,
		decision{Source: "some-other-app", Action: actionReject, Payload: u},
		decision{Source: "some-other-app", Action: actionApprove, Payload: u},
	))
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if !userExists(t, u) || approval(t, u) != "false" {
		t.Error("a decision from another app changed this user")
	}
}

// One bad record must not block the others in the same batch.
func TestMalformedRecordDoesNotBlockTheBatch(t *testing.T) {
	u := newPendingUser(t, "false")
	e := decisionEvent(t, decision{Source: appSource, Action: actionApprove, Payload: u})
	e.Records = append([]events.SNSEventRecord{{SNS: events.SNSEntity{Message: "{not json"}}}, e.Records...)

	if err := newHandler()(context.Background(), e); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if got := approval(t, u); got != "true" {
		t.Errorf("custom:Approved = %q; the valid record after a malformed one was not applied", got)
	}
}
