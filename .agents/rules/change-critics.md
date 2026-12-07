---
trigger: always_on
---

# Mandatory Change Critics Review

Before finalizing, committing, or opening a pull request for any task that modifies repository files, look up and follow the **`change-critics`** skill (`.agents/skills/change-critics/SKILL.md`): verify changes first, run parallel read-only **`minimality-critic`** and **`code-quality-critic`** subagents, resolve all `BLOCKING` findings (re-verifying after edits), and summarize both verdicts in the final response.

**Exceptions**: Skip critic review only for read-only tasks with no file modifications, when the user explicitly asks to skip it, or inside subagents where the parent agent owns the critic review.
