package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
)

func newQuotaCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "quota",
		Short: "Check AWS service quotas for burst-core",
	}
	cmd.AddCommand(newQuotaCheckCmd())
	return cmd
}

func newQuotaCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Check Fargate vCPU quotas",
		Args:  cobra.NoArgs,
		Run:   runQuotaCheck,
	}
}

type quotaResult struct {
	OnDemandVCPU float64 `json:"fargate_on_demand_vcpu"`
	SpotVCPU     float64 `json:"fargate_spot_vcpu"`
	Region       string  `json:"region"`
}

func runQuotaCheck(cmd *cobra.Command, args []string) {
	ctx := context.Background()
	awsCfg, err := loadAWSConfig(ctx)
	if err != nil {
		exitWithCode(3, fmt.Sprintf("loading AWS config: %v", err))
	}

	region := awsCfg.Region
	quotaClient := internalaws.NewQuotaClient(awsCfg)

	onDemand, errOD := quotaClient.GetFargateOnDemandVCPUQuota(ctx)
	spot, errSpot := quotaClient.GetFargateSpotVCPUQuota(ctx)

	if rootFlags.json {
		result := quotaResult{Region: region}
		if errOD == nil {
			result.OnDemandVCPU = onDemand
		}
		if errSpot == nil {
			result.SpotVCPU = spot
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(result)
		return
	}

	consoleLink := fmt.Sprintf(
		"https://console.aws.amazon.com/servicequotas/home?region=%s#!/services/fargate/quotas",
		region,
	)

	switch classifyQuotaErr(errOD) {
	case quotaKnown:
		fmt.Printf("  %-28s %.1f vCPUs\n", "Fargate on-demand vCPUs:", onDemand)
	case quotaUnknown:
		fmt.Printf("  %-28s (quota not available in this region)\n", "Fargate on-demand vCPUs:")
	default:
		fmt.Printf("  %-28s error: %v\n", "Fargate on-demand vCPUs:", errOD)
	}

	switch classifyQuotaErr(errSpot) {
	case quotaKnown:
		fmt.Printf("  %-28s %.1f vCPUs\n", "Fargate Spot vCPUs:", spot)
	case quotaUnknown:
		fmt.Printf("  %-28s (quota not available in this region)\n", "Fargate Spot vCPUs:")
	default:
		fmt.Printf("  %-28s error: %v\n", "Fargate Spot vCPUs:", errSpot)
	}

	fmt.Printf("\n  Request increase: %s\n", consoleLink)
}

// quotaOutcome is how the CLI reports a Fargate quota lookup.
type quotaOutcome int

const (
	quotaKnown   quotaOutcome = iota // the lookup returned a value
	quotaUnknown                     // Service Quotas has no value; report "unknown" and carry on
	quotaFailed                      // the lookup itself failed
)

// classifyQuotaErr maps an error from a QuotaClient lookup to a quotaOutcome.
// QuotaClient wraps ErrQuotaNotFound with the service and quota codes, so the
// check must be errors.Is, not ==.
func classifyQuotaErr(err error) quotaOutcome {
	switch {
	case err == nil:
		return quotaKnown
	case errors.Is(err, internalaws.ErrQuotaNotFound):
		return quotaUnknown
	default:
		return quotaFailed
	}
}
