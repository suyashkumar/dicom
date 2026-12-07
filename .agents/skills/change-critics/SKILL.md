---
name: change-critics
description: Runs parallel minimality-critic and code-quality-critic subagents to review repository changes before finalizing, committing, or opening a PR.
---

# Change Critics

Before finalizing, committing, or opening a PR for any file-modifying task:

1. **Verify first**: Run relevant checks (for Go changes, `go test ./...`) and collect the diff (`git diff HEAD` or `git diff <base>...HEAD` if committed, plus untracked file contents; for large generated/binary diffs like `./pkg/tag` or `testdata/`, pass `git diff --stat`, key hunks, and file paths).
2. **Define critics** (if not yet defined in this conversation) via `define_subagent` with `enable_write_tools: true`:
   - **`minimality-critic`**: Assesses whether the change is the most minimal, surgical, and correct solution possible. Flags unnecessary scope, drive-by edits, speculative abstractions, or simpler alternatives without sacrificing correctness.
   - **`code-quality-critic`**: General review of correctness, edge cases, error handling, Go/repo idioms, performance/allocations, tests, and maintainability.
   - Instruct both to inspect surrounding files and return a **Verdict** (`PASS`, `PASS WITH SUGGESTIONS`, or `NEEDS REVISION`) plus findings tagged `BLOCKING` or `SUGGESTION` with `file:line` and concrete fixes. They should feel free to write temporary tests or small reproducers in an isolated temp dir (e.g., `mktemp -d`, copying the repo if testing internal changes) and run commands to validate hypotheses—without modifying or leaving files in the workspace, and cleaning up the temp dir when done.
3. **Run in parallel**: Call `invoke_subagent` with both critics concurrently (`Model: "inherit"`), passing the task goal, verification results, and diff/file paths.
4. **Resolve & re-verify**: Fix all `BLOCKING` findings (and worthwhile suggestions), re-run checks, re-verify non-trivial edits with the existing critic(s) via `send_message`, and summarize both verdicts in the final response.
