---
name: fork-rebase
description: Rebase the run-a-bot CLIProxyAPI fork onto the current upstream main, keep fork features in their original commits, refresh the management UI bundle, and verify the result.
---

# Rebase the fork

1. Check worktree status and preserve local changes. Use local `main` for the maintained fork history. If a temporary branch helps with conflict resolution, move the verified result back to local `main` and remove the temporary branch.
2. Run `git fetch upstream main`. Verify and record the fetched `upstream/main` commit. Rebase the fork changes onto that commit. Check the resulting commit range and retain each fork patch unless upstream supersedes its behavior.
3. Fold fixes to existing fork features into the commits that introduced those features. Fold a management UI bundle refresh into the bundle commit and trusted-header login changes into the trusted-header feature commit. Update the matching sections and upstream base in [patch.md](../../../patch.md).
4. Check the latest Management Center release and test its HTML asset using the [UI refresh instructions](../../../patch.md#how-to-find-newest-compatible-release). Verify trusted-header login in a fresh browser session. Keep the newest release that works with the rebased fork.
5. Run `go test ./...` and `go build -o test-output ./cmd/server && rm test-output`. Use the [OTLP development loop](../otel-dev-loop/SKILL.md) to verify gRPC and HTTP export. Re-run checks if the code changes after verification.
6. Fetch `upstream main` again before handoff or publication. If the target advanced, rebase and verify again when the task calls for the latest tip. Report the exact tested upstream and fork commits.
7. Push to `origin/main` when requested. A rebase usually rewrites published history. Get explicit approval for that rewrite and lease the force-push against the observed remote `main` commit.
