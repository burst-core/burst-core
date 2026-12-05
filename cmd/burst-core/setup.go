package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
	"github.com/scttfrdmn/burst-core/internal/config"
)

var (
	checkStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	crossStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

func check() string         { return checkStyle.Render("✓") }
func cross() string         { return crossStyle.Render("✗") }
func label(s string) string { return dimStyle.Render(s) }

func newSetupCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "setup",
		Short: "Provision AWS infrastructure for burst-core",
		Args:  cobra.NoArgs,
		Run:   runSetup,
	}
}

func runSetup(cmd *cobra.Command, args []string) {
	ctx := context.Background()

	cfg, err := loadAWSConfig(ctx)
	if err != nil {
		exitWithCode(3, fmt.Sprintf("loading AWS config: %v", err))
	}

	// Step 1: validate credentials and get account ID
	stsClient := internalaws.NewSTSClient(cfg)
	identity, err := stsClient.GetCallerIdentity(ctx)
	if err != nil {
		exitWithCode(3, fmt.Sprintf("%s  %s: %v", cross(), label("AWS credentials"), err))
	}

	region := cfg.Region
	if region == "" {
		exitWithCode(2, "region is required — set AWS_REGION, use --region, or configure a default region")
	}
	fmt.Printf("  %s  %s (%s / %s)\n", check(), label("AWS credentials validated"), identity.AccountID, region)

	// Step 2: S3 bucket. --bucket wins; otherwise an existing config for this
	// region keeps its bucket; otherwise burst-{account}-{region}.
	cfgPath, _ := config.ConfigPath()
	existing, err := config.Load()
	if err != nil {
		if !errors.Is(err, config.ErrNotFound) && rootFlags.bucket == "" {
			exitWithCode(2, fmt.Sprintf("%s  %s: %v\n     Fix or remove %s, or pass --bucket <name>.",
				cross(), label("existing config"), err, cfgPath))
		}
		existing = nil
	}
	bucketName, bucketSource, err := config.ResolveBucket(rootFlags.bucket, existing, region, identity.AccountID)
	if err != nil {
		exitWithCode(2, fmt.Sprintf("%s  %s: %v", cross(), label("S3 bucket"), err))
	}
	if bucketSource == config.BucketFromConfig {
		fmt.Printf("     %s\n", label(fmt.Sprintf(
			"Reusing s3_bucket %s from %s (region %s matches); pass --bucket to use another",
			bucketName, cfgPath, region)))
	}
	s3Client := internalaws.NewS3Client(cfg)
	created, err := s3Client.CreateBucket(ctx, bucketName, identity.AccountID)
	if err != nil {
		exitWithCode(3, fmt.Sprintf("%s  %s: %v", cross(), label("S3 bucket"), err))
	}
	bucketState := "created"
	if !created {
		bucketState = "exists, owned by " + identity.AccountID
	}
	fmt.Printf("  %s  %s: %s (%s)\n", check(), label("S3 bucket"), bucketName, bucketState)

	// Step 3: IAM roles
	iamClient := internalaws.NewIAMClient(cfg, identity.AccountID)
	execRoleARN, err := iamClient.CreateExecutionRole(ctx)
	if err != nil {
		exitWithCode(3, fmt.Sprintf("%s  %s: %v", cross(), label("IAM execution role"), err))
	}
	taskRoleARN, err := iamClient.CreateTaskRole(ctx, bucketName)
	if err != nil {
		exitWithCode(3, fmt.Sprintf("%s  %s: %v", cross(), label("IAM task role"), err))
	}
	fmt.Printf("  %s  %s: burst-execution-role, burst-task-role (S3 access: %s)\n", check(), label("IAM roles"), bucketName)

	// Step 4: ECS cluster
	ecsClient := internalaws.NewECSClient(cfg)
	if err := ecsClient.CreateCluster(ctx); err != nil {
		exitWithCode(3, fmt.Sprintf("%s  %s: %v", cross(), label("ECS cluster"), err))
	}
	fmt.Printf("  %s  %s: burst-cluster (ACTIVE)\n", check(), label("ECS cluster"))

	// Step 5: worker log group, with a retention so worker logs expire
	logsClient := internalaws.NewLogsClient(cfg)
	logGroup, err := logsClient.EnsureLogGroup(ctx, internalaws.WorkerLogGroup, internalaws.WorkerLogRetentionDays)
	if err != nil {
		exitWithCode(3, fmt.Sprintf("%s  %s: %v", cross(), label("CloudWatch log group"), err))
	}
	fmt.Printf("  %s  %s: %s (%s)\n", check(), label("CloudWatch log group"), internalaws.WorkerLogGroup, logGroupSetupState(logGroup))

	// Step 6: Fargate quota
	quotaClient := internalaws.NewQuotaClient(cfg)
	quota, err := quotaClient.GetFargateOnDemandVCPUQuota(ctx)
	if err != nil && err != internalaws.ErrQuotaNotFound {
		exitWithCode(4, fmt.Sprintf("%s  %s: %v", cross(), label("Fargate quota"), err))
	}
	if err == internalaws.ErrQuotaNotFound {
		fmt.Printf("  %s  %s: unknown (quota API unavailable)\n", check(), label("Fargate quota"))
	} else {
		fmt.Printf("  %s  %s: %.0f vCPUs on-demand\n", check(), label("Fargate quota"), quota)
	}

	// Step 7: write config
	ecrBase := fmt.Sprintf("%s.dkr.ecr.%s.amazonaws.com", identity.AccountID, region)
	cfg2 := config.DefaultConfig()
	cfg2.Region = region
	cfg2.S3Bucket = bucketName
	cfg2.ECSCluster = "burst-cluster"
	cfg2.ECRBaseURI = ecrBase
	cfg2.ExecutionRoleARN = execRoleARN
	cfg2.TaskRoleARN = taskRoleARN

	if err := cfg2.Save(); err != nil {
		exitWithCode(2, fmt.Sprintf("%s  %s: %v", cross(), label("config"), err))
	}
	fmt.Printf("  %s  %s: %s\n", check(), label("Config saved"), cfgPath)

	if rootFlags.json {
		out := map[string]any{
			"region":             region,
			"bucket":             bucketName,
			"account_id":         identity.AccountID,
			"ecr_base_uri":       ecrBase,
			"execution_role_arn": execRoleARN,
			"task_role_arn":      taskRoleARN,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return
	}

	fmt.Printf("\nburst-core setup complete. Run `burst-core status` to verify.\n")
}
