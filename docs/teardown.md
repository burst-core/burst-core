# Teardown

`burst-core teardown --force` deletes everything `burst-core setup` and the libraries created in the account and region, including every session's data in the bucket. It cannot be undone. Without `--force` it does nothing and exits with code 2.

```bash
burst-core teardown --force
burst-core teardown --force --profile research --region us-west-2
```

It removes, in order:

| Step | Resource |
|---|---|
| 1 | ECR repositories named `burst-workers-*`, with their images |
| 2 | ECS task definitions in families starting with `burst-` (the libraries register one family per session) |
| 3 | ECS cluster `burst-cluster` |
| 4 | CloudWatch log group `/burst/workers` (a missing group counts as done) |
| 5 | IAM roles `burst-execution-role` and `burst-task-role`, with their policies |
| 6 | The S3 bucket, chosen as in setup (`--bucket`, then the config, then `burst-{account}-{region}`), emptied first, and only if your account owns it |
| 7 | `~/.burst/config.json` |

Each step runs even if an earlier one failed. If any step failed, teardown lists the errors at the end and exits with code 3; fix the cause and run it again.

!!! warning "Wait for running jobs"
    Teardown doesn't stop running workers. ECS refuses to delete a cluster that still has tasks, so let jobs finish first (`burst-core session list` shows them).

The identity running teardown needs the delete permissions matching the setup permissions, plus `logs:DeleteLogGroup`.

To remove only old data and keep the setup, use `burst-core session cleanup --all --older-than 7d` and `burst-core image prune --older-than 30d` instead.
