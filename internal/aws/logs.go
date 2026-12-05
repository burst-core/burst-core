package aws

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"

	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// WorkerLogGroup is the CloudWatch Logs group that worker task definitions
// send container output to (awslogs driver).
const WorkerLogGroup = "/burst/workers"

// WorkerLogRetentionDays is the retention burst-core setup puts on
// WorkerLogGroup when the group has none (CloudWatch's default is to keep logs
// forever). A retention the user set is left alone. Must be a value
// PutRetentionPolicy accepts (1, 3, 5, 7, 14, 30, 60, 90, ...).
const WorkerLogRetentionDays int32 = 30

// logsAPI is a narrow interface over the cloudwatchlogs.Client methods used here.
type logsAPI interface {
	DescribeLogGroups(ctx context.Context, in *cloudwatchlogs.DescribeLogGroupsInput, opts ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeLogGroupsOutput, error)
	CreateLogGroup(ctx context.Context, in *cloudwatchlogs.CreateLogGroupInput, opts ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.CreateLogGroupOutput, error)
	PutRetentionPolicy(ctx context.Context, in *cloudwatchlogs.PutRetentionPolicyInput, opts ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.PutRetentionPolicyOutput, error)
	DeleteLogGroup(ctx context.Context, in *cloudwatchlogs.DeleteLogGroupInput, opts ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DeleteLogGroupOutput, error)
}

// LogsClient wraps CloudWatch Logs operations used by burst-core.
type LogsClient struct {
	client logsAPI
}

// NewLogsClient creates a LogsClient from an AWS config.
func NewLogsClient(cfg aws.Config) *LogsClient {
	return &LogsClient{client: cloudwatchlogs.NewFromConfig(cfg)}
}

// LogGroupInfo describes a log group as DescribeLogGroup found it.
type LogGroupInfo struct {
	Exists bool
	// RetentionDays is the group's retention; 0 means it has none and logs
	// never expire.
	RetentionDays int32
}

// LogGroupSetup reports what EnsureLogGroup did.
type LogGroupSetup struct {
	// Created is true if the group did not exist and was created.
	Created bool
	// RetentionSet is true if the group had no retention and EnsureLogGroup
	// set it. False means the group's own retention was kept.
	RetentionSet bool
	// RetentionDays is the group's retention after the call.
	RetentionDays int32
}

// DescribeLogGroup reports whether the log group exists and its retention.
func (c *LogsClient) DescribeLogGroup(ctx context.Context, name string) (LogGroupInfo, error) {
	var nextToken *string
	for {
		out, err := c.client.DescribeLogGroups(ctx, &cloudwatchlogs.DescribeLogGroupsInput{
			LogGroupNamePrefix: aws.String(name),
			NextToken:          nextToken,
		})
		if err != nil {
			return LogGroupInfo{}, fmt.Errorf("describing log group %q: %w", name, err)
		}
		// The prefix also matches e.g. /burst/workers-old; only an exact name counts.
		for _, g := range out.LogGroups {
			if aws.ToString(g.LogGroupName) == name {
				return LogGroupInfo{Exists: true, RetentionDays: aws.ToInt32(g.RetentionInDays)}, nil
			}
		}
		if out.NextToken == nil {
			return LogGroupInfo{}, nil
		}
		nextToken = out.NextToken
	}
}

// EnsureLogGroup creates the log group if it does not exist. If the group has
// no retention policy, it sets retentionDays; a retention already on the group
// is kept. Safe to call on every setup run.
func (c *LogsClient) EnsureLogGroup(ctx context.Context, name string, retentionDays int32) (LogGroupSetup, error) {
	info, err := c.DescribeLogGroup(ctx, name)
	if err != nil {
		return LogGroupSetup{}, &protocol.BurstSetupError{
			Step:        "check CloudWatch log group",
			Cause:       err.Error(),
			Remediation: "ensure your AWS identity has logs:DescribeLogGroups permission",
		}
	}

	var res LogGroupSetup
	if !info.Exists {
		_, err := c.client.CreateLogGroup(ctx, &cloudwatchlogs.CreateLogGroupInput{
			LogGroupName: aws.String(name),
		})
		var exists *types.ResourceAlreadyExistsException
		switch {
		case err == nil:
			res.Created = true
		case errors.As(err, &exists):
			// Created since we looked (e.g. by a worker's awslogs driver);
			// re-read it so a retention set meanwhile is kept.
			if info, err = c.DescribeLogGroup(ctx, name); err != nil {
				return LogGroupSetup{}, &protocol.BurstSetupError{Step: "check CloudWatch log group", Cause: err.Error()}
			}
		default:
			return LogGroupSetup{}, &protocol.BurstSetupError{
				Step:        "create CloudWatch log group",
				Cause:       err.Error(),
				Remediation: "ensure your AWS identity has logs:CreateLogGroup permission",
			}
		}
	}

	if info.RetentionDays > 0 {
		res.RetentionDays = info.RetentionDays
		return res, nil
	}

	if _, err := c.client.PutRetentionPolicy(ctx, &cloudwatchlogs.PutRetentionPolicyInput{
		LogGroupName:    aws.String(name),
		RetentionInDays: aws.Int32(retentionDays),
	}); err != nil {
		return LogGroupSetup{}, &protocol.BurstSetupError{
			Step:        "set CloudWatch log group retention",
			Cause:       err.Error(),
			Remediation: "ensure your AWS identity has logs:PutRetentionPolicy permission",
		}
	}
	res.RetentionSet = true
	res.RetentionDays = retentionDays
	return res, nil
}

// DeleteLogGroup deletes the log group and all its log streams. deleted is
// false, with a nil error, if the group did not exist.
func (c *LogsClient) DeleteLogGroup(ctx context.Context, name string) (deleted bool, err error) {
	_, err = c.client.DeleteLogGroup(ctx, &cloudwatchlogs.DeleteLogGroupInput{
		LogGroupName: aws.String(name),
	})
	if err == nil {
		return true, nil
	}
	var notFound *types.ResourceNotFoundException
	if errors.As(err, &notFound) {
		return false, nil
	}
	return false, fmt.Errorf("deleting log group %q: %w", name, err)
}
