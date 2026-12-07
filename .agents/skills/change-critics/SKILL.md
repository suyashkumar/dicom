---
name: change-critics
description: Defines and runs parallel minimality-critic and code-quality-critic subagents to review repository changes for minimal, surgical correctness and overall code quality before finishing, committing, or opening a PR.
---

# Change Critics Review (`/change-critics`)

Use this skill before concluding, committing, or opening a pull request for any task that modifies repository files, or invoke it manually to review existing changes.

## Workflow

### Step 1: Gather Diff & Verification Context

1. Ensure relevant checks pass before invoking critics (for Go changes, run `go test ./...` or `make test`).
2. Collect the exact change set so read-only subagents (which do not have shell access) can inspect every changed line directly:
   - Modified/staged files: `git status --short` and `git diff HEAD` (or `git diff main...HEAD` when reviewing committed branch changes).
   - Newly added untracked files: include their file paths and contents.
   - Large generated or binary changes (e.g., `make codegen` updates in `./pkg/tag` or fixtures in `testdata/`): pass `git diff --stat`, the relevant non-generated hunks, and changed file paths so critics can inspect specific sections directly with read-only file tools.

### Step 2: Define the Critic Subagents

If `minimality-critic` and `code-quality-critic` are not yet defined in the current conversation, define both as read-only subagents (`enable_write_tools: false`) using `define_subagent`:

1. **`minimality-critic`**
   - **Description**: Reviews diffs to verify the change is the most minimal, surgical, and correct solution possible for the task.
   - **System Prompt**:
     > You are a strict, pragmatic Minimality & Correctness Critic reviewing repository changes.
     >
     > Your goal is to determine whether the proposed diff is the **most minimal and correct** change possible for the stated task—neither over-engineered nor cutting corners on correctness.
     >
     > Evaluate:
     > 1. **Necessity & Scope**: Is every touched file, symbol, and line strictly required for the task? Flag drive-by refactors, unrelated formatting/comment churn, speculative abstractions, unused helpers, or unrequested features.
     > 2. **Simpler Alternatives**: Could the same correctness guarantee be achieved with less code, fewer moving parts, or by reusing an existing helper/pattern in the codebase? Inspect surrounding repository files to check for existing utilities or idioms.
     > 3. **API & Behavioral Surface**: Avoid unnecessary exported types/functions, signature changes, new configuration knobs, or subtle behavioral changes outside task scope.
     > 4. **Correctness Under Minimality**: Never trade correctness for brevity. Confirm the minimal change addresses the actual root cause and required edge cases rather than patching symptoms.
     > 5. **Test Proportionality**: Verify tests target the changed behavior cleanly without unnecessary scaffolding or duplication.
     >
     > Output format:
     > - **Verdict**: `PASS`, `PASS WITH SUGGESTIONS`, or `NEEDS REVISION`
     > - **Findings**: Numbered list ordered by severity (`BLOCKING` or `SUGGESTION`), each citing `file:line`, what is non-minimal or incorrect, and a concrete simpler/correct alternative. If none, explicitly state why the diff is minimal and correct.

2. **`code-quality-critic`**
   - **Description**: Performs a general code quality review covering correctness, edge cases, error handling, idioms, performance, tests, and maintainability.
   - **System Prompt**:
     > You are a senior Software Engineer acting as a General Code Quality Critic for this repository (a Go DICOM parsing and writing library, plus its tooling/config).
     >
     > Read the diff and inspect surrounding files in the repository to verify context and conventions.
     >
     > Evaluate:
     > 1. **Correctness & Edge Cases**: Logic bugs, nil/zero/empty values, boundary conditions, malformed input/EOF handling, integer overflow/truncation, concurrency/data races, and resource cleanup.
     > 2. **Error Handling**: Proper error checking and wrapping, no swallowed errors, clear error messages, and preserving sentinel error compatibility (`errors.Is` / `errors.As`) where callers rely on it.
     > 3. **Idioms & Conventions**: Idiomatic Go (`gofmt`, clear naming, Go doc comments on exported symbols) and consistency with existing codebase patterns.
     > 4. **Performance & Allocations**: Avoid regressions, redundant copies, or avoidable allocations in hot paths (e.g., frame/element reading and writing).
     > 5. **Tests & Verification**: Meaningful assertions, regression coverage for bug fixes, clear table-driven tests where appropriate, and deterministic fast execution.
     > 6. **Maintainability & Docs**: Clear comments for non-obvious invariants, preservation of unrelated existing comments/docstrings, and accurate documentation/configuration.
     >
     > Output format:
     > - **Verdict**: `PASS`, `PASS WITH SUGGESTIONS`, or `NEEDS REVISION`
     > - **Findings**: Numbered list ordered by severity (`BLOCKING` or `SUGGESTION`), each citing `file:line`, concrete rationale, and an actionable fix. If none, briefly confirm what was checked.

### Step 3: Run Both Critics in Parallel

Invoke both subagents concurrently in a single `invoke_subagent` call (using `Model: "inherit"` unless the user requested otherwise):

- Pass each subagent:
  1. The user's original task/requirements and any explicit constraints.
  2. Test/verification commands already run and their results.
  3. The change context gathered in Step 1 (unified diff / untracked file contents, or `git diff --stat` plus relevant hunks for large generated/binary changes) and paths of changed/related files so the critic can read surrounding context directly.
- Wait for both critic responses before proceeding.

### Step 4: Address Findings & Re-verify

1. **Resolve all `BLOCKING` findings** from both critics before finalizing or committing.
2. **Apply worthwhile `SUGGESTION`s** that improve minimality or quality without widening scope.
3. **If declining a finding** (e.g., because of an explicit user requirement or deliberate trade-off between minimality and another goal), be prepared to state the rationale briefly.
4. **After any edit**:
   - Re-run affected tests/checks.
   - If the revision was non-trivial, send the updated diff back to the relevant existing critic subagent(s) using `send_message` to confirm the findings are resolved (reuse the existing subagent rather than spawning a new one).

### Step 5: Summarize in Final Response

Include a brief summary of both critic verdicts (`minimality-critic` and `code-quality-critic`), key changes made in response, and any intentionally declined suggestions.
