# Setup

`burst-core setup` provisions the AWS resources every burst library uses, in one account and region, and writes `~/.burst/config.json`. Run it once per account and region. It is idempotent: running it again checks each resource, creates anything missing and refreshes the IAM policies.

```bash
burst-core setup                         # default credentials and region
burst-core setup --profile research --region us-west-2
burst-core setup --bucket my-burst-bucket
```

## What it creates

| Step | Resource | Notes |
|---|---|---|
| 1 | — | Checks your credentials with STS and reads the account ID. |
| 2 | S3 bucket | Holds session manifests, tasks and results. Name: `--bucket` if given; otherwise the `s3_bucket` of an existing config for the same region; otherwise `burst-{account}-{region}`. An existing bucket must be owned by your account. |
| 3 | IAM roles `burst-execution-role`, `burst-task-role` | The execution role lets ECS pull images and write logs. The task role gives workers access to the bucket only. Their inline policies are rewritten on every run, so they always match the current bucket. |
| 4 | ECS cluster `burst-cluster` | Fargate and Fargate Spot capacity. |
| 5 | CloudWatch log group `/burst/workers` | Worker stdout and stderr. Setup sets a 30-day retention unless the group already has one. |
| 6 | — | Reads your Fargate on-demand vCPU quota and prints it. If Service Quotas has no value, it prints "unknown" and carries on. |
| 7 | `~/.burst/config.json` | Region, bucket, cluster, ECR base URI, role ARNs and defaults. Every library reads this file. |

The libraries create the ECR repositories (`burst-workers-{lang}`) and register a task definition per session themselves.

Workers run in your region's **default VPC**, in its default subnets, with a public IP and the default security group, so they can reach S3, ECR and CloudWatch without NAT. If the region has no default VPC, launching workers fails with a `BurstSetupError` that says so.

## Output

```
  ✓  AWS credentials validated (123456789012 / us-west-2)
  ✓  S3 bucket: burst-123456789012-us-west-2 (created)
  ✓  IAM roles: burst-execution-role, burst-task-role (S3 access: burst-123456789012-us-west-2)
  ✓  ECS cluster: burst-cluster (ACTIVE)
  ✓  CloudWatch log group: /burst/workers (created, retention 30 days)
  ✓  Fargate quota: 256 vCPUs on-demand
  ✓  Config saved: /Users/you/.burst/config.json
```

Exit codes: `2` for a usage or config problem (no region, an unreadable config, a bad bucket name), `3` for an AWS error (credentials, permissions, a bucket owned by another account), `4` if the quota lookup fails outright.

## Permissions

The identity that runs `setup` needs permission to create the roles, bucket, cluster and log group, and the identity that runs the libraries needs a few ECS read permissions as well. The full list is in the architecture contract: [IAM permissions required by caller](burst-core/architecture.md#iam-permissions-required-by-caller).

## What it costs while idle

Nothing runs between jobs. Idle costs are S3 storage for sessions you haven't cleaned up, ECR storage for worker images, and CloudWatch Logs storage until the retention expires. `burst-core session cleanup` and `burst-core image prune` clear the first two.

## The config file

```json
{
  "region": "us-west-2",
  "s3_bucket": "burst-123456789012-us-west-2",
  "ecs_cluster": "burst-cluster",
  "ecr_base_uri": "123456789012.dkr.ecr.us-west-2.amazonaws.com",
  "execution_role_arn": "arn:aws:iam::123456789012:role/burst-execution-role",
  "task_role_arn": "arn:aws:iam::123456789012:role/burst-task-role",
  "default_cpu": 2,
  "default_memory_gb": 4,
  "default_workers": 10,
  "max_cost_per_job": null,
  "cost_alert_threshold": null,
  "backend": "fargate",
  "spot": false
}
```

Edit the defaults to change what every library uses when a call doesn't say otherwise. Options passed to a library call override the file, and the file overrides built-in defaults.

!!! warning
    Running `burst-core setup` again rewrites this file and resets the defaults (`default_*`, `max_cost_per_job`, `cost_alert_threshold`, `spot`) to their built-in values ([#63](https://github.com/burst-core/burst-core/issues/63)). Keep a copy of your edits, or set them per call.

## Check it

```bash
burst-core status
```

`status` checks each resource and the config, and exits non-zero if something is missing.
