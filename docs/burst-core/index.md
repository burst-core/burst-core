# burst-core CLI

`burst-core` provisions the shared AWS resources, and inspects and cleans up what the libraries leave in them. The libraries call AWS directly while a job runs; the CLI is not in that path.

Every command takes these global flags:

| Flag | Meaning |
|---|---|
| `--region string` | AWS region (otherwise `AWS_REGION` or the profile's region) |
| `--profile string` | AWS profile |
| `--bucket string` | Override the S3 bucket name |
| `--json` | Output as JSON |

Run `burst-core <command> --help` for the same information in the terminal.

## `burst-core setup`

Provisions the S3 bucket, IAM roles, ECS cluster and worker log group, and writes `~/.burst/config.json`. Idempotent. See [Setup](../setup.md).

## `burst-core teardown --force`

Removes everything `setup` and the libraries created: ECR repositories, task definitions, the cluster, the log group, the roles, the bucket and the config. `--force` is required. See [Teardown](../teardown.md).

## `burst-core status`

Checks each provisioned resource and the config, including the log group's retention. Exits with code 2 if there is no config and 3 if a check fails. `--json` adds `worker_log_group` and `worker_log_retention_days`.

## `burst-core session`

Sessions are the S3 records a library writes for each job: a manifest, plus a task, status, result and error file per chunk.

| Command | What it does |
|---|---|
| `session list` | List all sessions in the bucket. |
| `session status <session-id>` | Show one session's status and task counts. |
| `session cleanup [session-id]` | Delete a session's S3 artifacts. |

`session cleanup` flags:

| Flag | Meaning |
|---|---|
| `--all` | Clean up all sessions (use with `--older-than`) |
| `--older-than string` | Only sessions older than this duration, e.g. `7d`, `24h` |
| `--force` | Delete even if the session is still running |

## `burst-core image`

Worker images live in ECR repositories named `burst-workers-{lang}`.

| Command | What it does |
|---|---|
| `image build` | Build a worker image and push it to ECR. Prints the full image URI to stdout, for the language libraries to capture. |
| `image list` | List burst worker images in ECR. |
| `image prune` | Delete old worker images (`--older-than`, default `30d`). |

`image build` flags. Exactly one of `--dockerfile` and `--build-dir` is required:

| Flag | Meaning |
|---|---|
| `--lang string` | Language tag: `python`, `typescript`, `julia`, `java`, `csharp`, `go`, `rust` (required) |
| `--env-hash string` | Environment hash, used as the image tag (required) |
| `--dockerfile string` | Path to a Dockerfile; its parent directory is the build context |
| `--build-dir string` | Directory containing a Dockerfile and all build files |
| `--arch string` | `amd64` (default) or `arm64` |
| `--build-arg stringArray` | Docker build argument, `KEY=VALUE`, repeatable |

`--arch` sets the image platform, `linux/amd64` or `linux/arm64`, whatever the host is. It must match the CPU architecture of the ECS tasks that run the image. Building for an architecture other than the host's (amd64 on Apple Silicon, for example) runs the Dockerfile's `RUN` steps under emulation, which Docker Desktop and Podman machine include; it works but is slower. The tag is the env hash alone, so give each architecture its own `--env-hash`.

## `burst-core quota check`

Shows your Fargate on-demand and Spot vCPU quotas for the region. A quota Service Quotas has no value for is shown as unknown. Libraries use the same quotas to cap the number of workers they launch at once.

## `burst-core cost report`

Daily AWS cost of burst-core resources, from Cost Explorer, for the last `--days` days (default 30).

!!! note
    The report filters on the `managed-by=burst-core` tag that burst-core puts on its ECS, ECR and IAM resources. Cost Explorer only filters by a tag after it is activated as a cost allocation tag in the AWS Billing console, and only for costs incurred after activation ([#55](https://github.com/burst-core/burst-core/issues/55)). The identity also needs `ce:GetCostAndUsage`.

## `burst-core version`

Prints the version.

## `burst-core completion`

Generates a shell completion script: `burst-core completion bash|zsh|fish|powershell`.
