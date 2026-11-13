//go:build integration

// Package emulatortest provisions, inside a local AWS Emulator, the AWS resources the
// integration tests need, and refuses to run against anything that is not the emulator.
//
// It lives in the shared functions/internal tree so the api and user-approval test
// suites reuse one harness instead of importing each other's packages. The build tag
// keeps it out of every Lambda binary.
package emulatortest

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	idptypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// Region matches the deployed stack (eu-central-1). The emulator accepts any Region
// without partitioning by it; using the production one keeps ARNs and client config
// identical to what the Lambdas see in AWS.
const Region = "eu-central-1"

// emulatorAccount is the single account every emulator request runs in. Seeing any
// other account means requests are reaching real AWS.
const emulatorAccount = "000000000000"

// Config loads the SDK configuration the code under test will also resolve (it reads
// the same AWS_* environment variables) and proves it targets the emulator: the
// endpoint override must be a loopback address AND STS must answer with the emulator
// account. Both checks are needed — the endpoint check alone would not catch a
// service-specific override, and the STS check alone would already have sent a signed
// request to AWS if the endpoint were wrong.
func Config(ctx context.Context) (aws.Config, error) {
	endpoint := os.Getenv("AWS_ENDPOINT_URL")
	u, err := url.Parse(endpoint)
	if endpoint == "" || err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
		return aws.Config{}, fmt.Errorf("AWS_ENDPOINT_URL=%q is not a local emulator endpoint", endpoint)
	}

	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(Region))
	if err != nil {
		return aws.Config{}, fmt.Errorf("load AWS config: %w", err)
	}

	id, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return aws.Config{}, fmt.Errorf("reach the emulator: %w", err)
	}
	if aws.ToString(id.Account) != emulatorAccount {
		return aws.Config{}, fmt.Errorf("caller account is %q, not the emulator's %q: refusing to run", aws.ToString(id.Account), emulatorAccount)
	}
	return cfg, nil
}

// Run is the body of a TestMain: it resolves the emulator config, runs setup (which
// creates the suite's resources), then the tests. A missing emulator is a hard failure
// rather than a skip, so a misconfigured CI job cannot report green without testing.
func Run(m *testing.M, setup func(ctx context.Context, cfg aws.Config) error) int {
	ctx := context.Background()
	cfg, err := Config(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "integration tests need a running AWS Emulator (use `make test-integration`): %s\n", err)
		return 1
	}
	if err := setup(ctx, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "integration setup failed: %s\n", err)
		return 1
	}
	return m.Run()
}

// CreateTable creates the single table with the same shape as
// packages/infrastructure/dynamodb.tf (PK/SK, GSI1 with ALL projection, on-demand,
// TTL on ExpiresAt), so queries are validated against the real key schema. It waits
// for ACTIVE because, as on AWS, a table still CREATING rejects TTL changes and writes.
func CreateTable(ctx context.Context, cfg aws.Config, name string) error {
	client := dynamodb.NewFromConfig(cfg)
	str := ddbtypes.ScalarAttributeTypeS
	_, err := client.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName:   aws.String(name),
		BillingMode: ddbtypes.BillingModePayPerRequest,
		AttributeDefinitions: []ddbtypes.AttributeDefinition{
			{AttributeName: aws.String("PK"), AttributeType: str},
			{AttributeName: aws.String("SK"), AttributeType: str},
			{AttributeName: aws.String("GSI1PK"), AttributeType: str},
			{AttributeName: aws.String("GSI1SK"), AttributeType: str},
		},
		KeySchema: []ddbtypes.KeySchemaElement{
			{AttributeName: aws.String("PK"), KeyType: ddbtypes.KeyTypeHash},
			{AttributeName: aws.String("SK"), KeyType: ddbtypes.KeyTypeRange},
		},
		GlobalSecondaryIndexes: []ddbtypes.GlobalSecondaryIndex{{
			IndexName: aws.String("GSI1"),
			KeySchema: []ddbtypes.KeySchemaElement{
				{AttributeName: aws.String("GSI1PK"), KeyType: ddbtypes.KeyTypeHash},
				{AttributeName: aws.String("GSI1SK"), KeyType: ddbtypes.KeyTypeRange},
			},
			Projection: &ddbtypes.Projection{ProjectionType: ddbtypes.ProjectionTypeAll},
		}},
	})
	// A table left over from an earlier run on a long-lived emulator is fine: every
	// test uses fresh random ids, so leftover rows never collide.
	var inUse *ddbtypes.ResourceInUseException
	if err != nil && !errors.As(err, &inUse) {
		return fmt.Errorf("create table %s: %w", name, err)
	}
	created := err == nil

	waiter := dynamodb.NewTableExistsWaiter(client)
	if err := waiter.Wait(ctx, &dynamodb.DescribeTableInput{TableName: aws.String(name)}, time.Minute); err != nil {
		return fmt.Errorf("wait for table %s: %w", name, err)
	}

	// TTL is only set on a table we just created; an existing one already has it.
	if created {
		_, err = client.UpdateTimeToLive(ctx, &dynamodb.UpdateTimeToLiveInput{
			TableName: aws.String(name),
			TimeToLiveSpecification: &ddbtypes.TimeToLiveSpecification{
				AttributeName: aws.String("ExpiresAt"),
				Enabled:       aws.Bool(true),
			},
		})
		if err != nil {
			return fmt.Errorf("enable TTL on %s: %w", name, err)
		}
	}
	return nil
}

// CreateUserPool creates a pool carrying the two custom attributes declared in
// packages/infrastructure/cognito.tf (Id, Approved), and returns its id.
func CreateUserPool(ctx context.Context, cfg aws.Config, name string) (string, error) {
	out, err := cognitoidentityprovider.NewFromConfig(cfg).CreateUserPool(ctx, &cognitoidentityprovider.CreateUserPoolInput{
		PoolName: aws.String(name),
		Schema: []idptypes.SchemaAttributeType{
			customStringAttribute("Id", 1, 50),
			customStringAttribute("Approved", 1, 5),
		},
	})
	if err != nil {
		return "", fmt.Errorf("create user pool %s: %w", name, err)
	}
	return aws.ToString(out.UserPool.Id), nil
}

func customStringAttribute(name string, minLen, maxLen int) idptypes.SchemaAttributeType {
	return idptypes.SchemaAttributeType{
		Name:              aws.String(name),
		AttributeDataType: idptypes.AttributeDataTypeString,
		Mutable:           aws.Bool(true),
		StringAttributeConstraints: &idptypes.StringAttributeConstraintsType{
			MinLength: aws.String(fmt.Sprint(minLen)),
			MaxLength: aws.String(fmt.Sprint(maxLen)),
		},
	}
}

// CreateUser adds a user with the given attributes (e.g. "custom:Approved"). The
// welcome message is suppressed: there is nobody to deliver it to.
func CreateUser(ctx context.Context, cfg aws.Config, poolId, username string, attributes map[string]string) error {
	attrs := make([]idptypes.AttributeType, 0, len(attributes))
	for k, v := range attributes {
		attrs = append(attrs, idptypes.AttributeType{Name: aws.String(k), Value: aws.String(v)})
	}
	_, err := cognitoidentityprovider.NewFromConfig(cfg).AdminCreateUser(ctx, &cognitoidentityprovider.AdminCreateUserInput{
		UserPoolId:     aws.String(poolId),
		Username:       aws.String(username),
		UserAttributes: attrs,
		MessageAction:  idptypes.MessageActionTypeSuppress,
	})
	if err != nil {
		return fmt.Errorf("create user %s: %w", username, err)
	}
	return nil
}

// UserAttribute reads one attribute of a user straight from Cognito, so assertions do
// not depend on the adapter under test. found is false when the user has no such
// attribute; a missing user is returned as the SDK's UserNotFoundException.
func UserAttribute(ctx context.Context, cfg aws.Config, poolId, username, name string) (value string, found bool, err error) {
	out, err := cognitoidentityprovider.NewFromConfig(cfg).AdminGetUser(ctx, &cognitoidentityprovider.AdminGetUserInput{
		UserPoolId: aws.String(poolId),
		Username:   aws.String(username),
	})
	if err != nil {
		return "", false, err
	}
	for _, a := range out.UserAttributes {
		if aws.ToString(a.Name) == name {
			return aws.ToString(a.Value), true, nil
		}
	}
	return "", false, nil
}

// CreateTopic creates an SNS topic and returns its ARN.
func CreateTopic(ctx context.Context, cfg aws.Config, name string) (string, error) {
	out, err := sns.NewFromConfig(cfg).CreateTopic(ctx, &sns.CreateTopicInput{Name: aws.String(name)})
	if err != nil {
		return "", fmt.Errorf("create topic %s: %w", name, err)
	}
	return aws.ToString(out.TopicArn), nil
}
