//go:build integration

package repositories

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"isnan.eu/meal-planner/functions/internal/emulatortest"
)

// emuCfg is the emulator SDK config, used by tests to assert on raw state without
// going through the adapter under test.
var emuCfg aws.Config

// TestMain provisions the table, user pool and alerting topic in the emulator, then
// points the adapters at them. The adapters read their settings from package-level
// variables initialised from the Lambda environment (env.go); being in the same
// package, the suite assigns them directly, so no production code changes to be
// testable and the generated pool id / topic ARN need no environment plumbing.
func TestMain(m *testing.M) {
	os.Exit(emulatortest.Run(m, func(ctx context.Context, cfg aws.Config) error {
		emuCfg = cfg
		region = emulatortest.Region
		tableName = "meal-planner-data"

		if err := emulatortest.CreateTable(ctx, cfg, tableName); err != nil {
			return err
		}
		poolId, err := emulatortest.CreateUserPool(ctx, cfg, "meal-planner")
		if err != nil {
			return err
		}
		userPoolId = poolId
		topicArn, err := emulatortest.CreateTopic(ctx, cfg, "alerting-events")
		if err != nil {
			return err
		}
		snsTopicArn = topicArn
		return nil
	}))
}

// now returns a timestamp rounded to the second: some attributes are stored as unix
// seconds (ExpiresAt), so sub-second precision would make round-trip equality flaky.
func now() *time.Time {
	t := time.Now().UTC().Truncate(time.Second)
	return &t
}
