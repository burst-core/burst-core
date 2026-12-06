# Why burst-core

## The practical reason

Most parallel work on a laptop or workstation is a map: the same function over a list of independent items. Every language has a primitive for it, and every one of them stops at the number of cores in the machine. The next step up is usually a cluster, a batch system or a workflow engine, each with its own concepts, configuration and operations burden, and each a rewrite of code that was one line.

burst-core keeps the one line. The cloud version of the map takes the same function and the same items, and runs them on AWS Fargate workers instead of local processes.

## The model

1. **One primitive.** Every library exposes a `map()`. There are no new concepts to learn before the first run.
2. **Drop-in substitution.** Switching from the local primitive to the cloud one is meant to be a one-line change.
3. **No infrastructure to own.** `burst-core setup` creates an S3 bucket, two IAM roles, an ECS cluster and a log group, once. There are no instances, clusters or images to manage after that; the libraries build and push worker images themselves.
4. **Cost is visible.** Every run prints an estimated hourly cost before it launches anything and, when it finishes, the cost of the run computed from its duration and Fargate prices, in the same format in every language. `burst-core cost report` shows what AWS actually billed.
5. **Language-native.** Each library uses its own language's tools for capturing the environment, serializing work and reporting errors.
6. **One backend.** All libraries share the AWS resource layout, the S3 key schema, the session model and the worker protocol. They differ only at the language boundary.

## Your account, your data

There is no burst-core service. The CLI and the libraries call AWS APIs with your credentials, and everything they create is in your account and region: the bucket, the roles, the cluster, the images, the logs. Task inputs and results pass through your S3 bucket and nowhere else. `burst-core teardown --force` removes what `setup` created.

## What fits and what doesn't

**Fits:** independent items that each take seconds to hours, inputs and results that serialize to modest sizes, and batches big enough that a minute or two of worker startup is small next to the total runtime. Parameter sweeps, simulation ensembles, per-file or per-record processing, cross-validation folds, Monte Carlo.

**Fits with care:** very large inputs or outputs (they go through S3, so pass references to data already in S3 rather than the data itself), and long runs on Fargate Spot (a Spot interruption fails that worker's chunk; the error types report which items failed).

**Doesn't fit:**

- Latency-sensitive work. Workers start in about a minute or two (Fargate provisioning and image pull), so a map of sub-second items finishes faster locally.
- GPUs. Fargate has none.
- Work whose items talk to each other. Workers don't communicate; each chunk is independent.
- Pipelines and DAGs. burst-core runs one map at a time; use a workflow engine to chain steps, and burst-core inside a step if it helps.
- Tasks bigger than a Fargate task size (up to 16 vCPU and 120 GB per worker).

## What this is not

- Not a hosted service and not a scheduler. It launches ECS tasks and waits for them.
- Not a replacement for AWS Batch, Kubernetes or Slurm when you need queues, priorities, quotas across users or multi-step jobs.
- Not affiliated with AWS. See the [disclaimer](disclaimer.md).
