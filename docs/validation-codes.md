# Validation & Doctor Codes Reference

This document describes all diagnostic codes emitted by `arm validate` (errors E2–E10, E12–E13 and warnings W1–W8, W10–W11) and `arm doctor` (checks D1–D15).

## Runtime Git floor

Armature requires **Git 2.34+** (release; prereleases such as `2.34.0-rc1`
are below the floor). Before resolving a repo, `arm` runs
`adapters.RequireMinGit` and refuses with an `IO` Command Failure when the
installed `git --version` is below `2.34.0`. The cause always names the
installed and required versions (for example
`installed git 2.33.0 is below the required minimum git 2.34.0`). Next
actions point at upgrading Git and `docs/getting-started.md`. Commands that
override the root pre-run (`worker-init`, `bootstrap`) still enforce the same
floor. Graph Findings and doctor checks are not emitted for this case — the
process exits before validate/doctor run. See README prerequisites and
`docs/design/architecture.md` (Git Dependency).

## Validation Codes (arm validate)

The `arm validate` command checks the issue graph for semantic and structural consistency. It reports **errors** that prevent execution and **warnings** that indicate potential issues.

**Basic usage:**
```bash
# Check full graph
arm validate

# Treat warnings as errors
arm validate --strict

# Exit non-zero if errors found (CI mode)
arm validate --ci

# Check only a subtree
arm validate --scope EPIC-001

# Suppress INFO lines (e.g., phantom-scope notices)
arm validate --quiet
```

**Output format:**
```
ERROR: <error-code>: <message>
WARNING: <warning-code>: <message>
INFO: <info-code>: <message>          # only if --quiet not set
COVERAGE: <cited>/<total> cited
OK: no issues found
```

---

### Errors (E2–E10, E12–E13)

#### E2: Unresolved Parent Link

**Trigger:** A task or story references a parent issue ID that does not exist in the graph.

**Message:** `unresolved parent: <parent-id> for node <issue-id>`

**Fix:**
1. Verify the parent ID is spelled correctly: `arm show <parent-id>`
2. If parent was deleted, remove the parent link: `arm amend <issue-id> --parent ""`
3. If parent should exist but doesn't, recreate it: `arm create --id <parent-id> --title "..." --type story`

**Example:**
```bash
# Task TASK-001 refers to non-existent parent STORY-999
ERROR: unresolved parent: STORY-999 for node TASK-001

# Fix: amend the task to remove the bad parent link
arm amend TASK-001 --parent ""
```

---

#### E3: Unresolved Link Target

**Trigger:** An issue references a blocker (dependency) that does not exist in the graph.

**Message:** `unresolved link target: <blocker-id> from <issue-id>`

**Fix:**
1. Check if the blocker ID exists: `arm show <blocker-id>`
2. If the blocker was deleted or renamed, update the link: `arm link --source <issue-id> --rel blocked_by --dep <correct-id>`
3. If the blocker should not exist, remove it: `arm link --source <issue-id> --rel blocked_by --dep <blocker-id>` (re-run to remove)

**Example:**
```bash
# Task TASK-003 is blocked by non-existent TASK-002
ERROR: unresolved link target: TASK-002 from TASK-003

# Fix: link to the correct blocker
arm link --source TASK-003 --rel blocked_by --dep TASK-002-CORRECT
```

---

#### E4: Cycle Detected

**Trigger:** Two or more issues form a circular dependency (A blocks B, B blocks A, etc.).

**Message:** `cycle detected: <issue-a> → ... → <issue-a>`

**Fix:**
1. Identify the cycle: `arm show <issue-a>` and check `BlockedBy` field
2. Remove one link in the cycle to break it
3. Test: `arm validate` should pass

**Example:**
```bash
# TASK-001 blocks TASK-002 blocks TASK-001 (cycle)
ERROR: cycle detected: TASK-001 → ... → TASK-001

# Fix: examine the chain
arm show TASK-001
# BlockedBy: [TASK-002]

arm show TASK-002
# BlockedBy: [TASK-001]

# Remove one link to break the cycle
arm link --source TASK-002 --rel blocked_by --dep TASK-001  # toggle to remove
```

---

#### E5: Invalid Type Hierarchy

**Trigger:** A task or story has a child of an invalid type (e.g., epic cannot be a child of task).

**Message:** `invalid hierarchy: <parent-type> <parent-id> cannot parent <child-type> <child-id>`

**Valid hierarchies:**
- Epic → Story, Task, Bug
- Story → Task, Bug
- Task, Bug → (no children; terminal)

**Fix:**
1. Identify the invalid parent-child pair from the error message
2. Promote the parent to a valid type, or demote the child
3. Typical fix: change Task to Story if it has children: `arm amend <task-id> --type story`

**Example:**
```bash
# Bug TASK-001 has Story STORY-001 as child (invalid)
ERROR: invalid hierarchy: bug TASK-001 cannot parent story STORY-001

# Fix: promote the bug to a story
arm amend TASK-001 --type story
```

---

#### E6: Missing Required Field

**Trigger:** A non-terminal task is missing one of: `scope`, `acceptance`, or `definition_of_done`.

**Message:** `missing required field: <field> on task <issue-id>`

**Required fields for tasks (open/in-progress/blocked):**
- `scope`: File globs the task will modify (e.g., `["cmd/app/*.go", "internal/core/"]`)
- `acceptance`: JSON array of acceptance criteria
- `definition_of_done`: Plain-text definition of done (1–500 chars)

**Fix:**
```bash
# Add missing scope
arm amend TASK-001 --scope 'cmd/app/*.go' --scope 'internal/*.go'

# Add missing acceptance criteria (as JSON)
arm amend TASK-001 --acceptance '[{"type": "test_passes", "description": "all tests pass"}]'

# Add missing definition of done
arm amend TASK-001 --dod "Code is merged to main and deployed to staging"
```

---

#### E9: Definition of Done Exceeds Max Length

**Trigger:** An issue's `definition_of_done` field exceeds 500 characters.

**Message:** `definition_of_done exceeds 500 chars on <issue-id>`

**Fix:**
1. Shorten the definition of done to ≤500 chars
2. Move detailed context to a note or decision
```bash
# Shorten the DoD
arm amend TASK-001 --dod "Brief, clear definition of done"

# Add detailed context as a note if needed
arm note TASK-001 --msg "Additional context: ..."
```

---

#### E10: Invalid Glob Pattern

**Trigger:** An issue's `scope` contains an invalid glob pattern that cannot be parsed.

**Message:** `invalid glob: <glob> on <issue-id>`

**Valid glob patterns:**
- Literal paths: `cmd/app/main.go`
- Directory globs: `cmd/**/*.go`, `internal/*.go`, `**/*.md`
- Wildcard characters: `*` (any chars in one level), `**` (recursive), `?` (single char), `[a-z]` (char class)

**Fix:**
```bash
# Remove the invalid glob and add a correct one
arm amend TASK-001 --scope 'cmd/**/*.go'  # fixes invalid patterns
```

---

#### E12: Unknown Source in Citation

**Trigger:** An issue references a source ID that does not exist in the source manifest.

**Message:** `unknown source: <source-id> in citation for <issue-id>` or `uncited node: <issue-id>`

**Fix:**
1. Verify the source exists: `arm sources list` or check `.armature/sources/manifest.json`
2. If source was deleted, remove the citation: `arm sources link <issue-id>` (no --source-id)
3. If you need to cite a source, add it first: `arm sources add --url <url> --type <type>`
4. Then link: `arm sources link <issue-id> --source-id <source-id>`

---

#### E13: Cross-Task Gate Coupling

**Trigger:** A task's scope touches a censused surface (`cmd/**`) without owning any
of the documentation files that surface's drift check reads, while a sibling task in
the same story owns them. Stories deliver vertical slices, not horizontal layers: the
flag's census row and command documentation belong to the task adding the flag.

The censused surfaces and the doc files each one reads are listed in the Censused
Surfaces table in `docs/design/surface-census.md`.

A repo-wide scope (`.`, `./`, `**` - a lint sweep, a dependency bump) is neither a
code task on a censused surface nor an owner of its doc lines: it covers the repo by
construction rather than naming anything. Such a task is ignored on both sides of the
rule, so it neither trips E13 itself nor makes well-formed siblings trip it. A scope
that names a directory actually containing the doc files (`docs/**`) *is* an owner -
that is the horizontal split E13 exists to catch.

**Message:** `E13: <task-a> touches censused surface "cmd/**" while <task-b> owns <file-list> that surface's drift check reads; co-locate the census/doc lines with the code task`

**Scope:** E13 is a plan-release gate. It fails `arm validate` and
`arm dag transition --to verified`, but is deliberately exempt from the write-time
introduction check, so `arm create` / `arm amend` / `arm link` are never refused for
it - decomposition adds tasks one at a time and the graph is transiently ill-shaped
between writes. A task in a terminal status (`merged`, `done`, `cancelled`) is not
considered, so E13 does not fire against already-merged history.

**Fix:**
1. Preferred - co-locate: widen the code task's scope to own its own doc lines, and
   narrow the doc task's: `arm amend <task-a> --scope 'cmd/armature/flag.go,docs/commands.md'`
2. If the documentation genuinely stands alone (a catalog rewrite, a design note),
   move it out of the story: `arm reparent <task-b> --parent <other-story>`
3. If the split is deliberate and reviewed, release the plan with
   `arm dag override-release` and record why.

---

### Warnings (W1–W8, W10–W11)

Warnings highlight potential issues but do not prevent execution. Use `--strict` to treat them as errors.

#### W1: Scope Overlap Between Ready-Eligible Issues

**Trigger:** Two non-terminal ready-eligible issues (`task`, `bug`, `feature`, or `story`) have overlapping scope globs, neither is an ancestor/descendant of the other, and neither blocks the other (directly or transitively). Comparisons are graph-wide, including cross-parent pairs. Epics and terminal issues are ignored. Story/feature parents that have descendants are also ignored (their stored scope is a rollup; live children compete instead) — **unless the parent is itself explicitly claimed** with a claim still inside its TTL, in which case a worker is editing its declared files right now and it competes on that scope like any other live issue. (A parent merely promoted to `in-progress` by a child's claim has no claimant of its own and stays passive, as does one whose claim has expired.) Leaf stories/features with no descendants still compete on declared scope. Parent/child pairs are suppressed because a parent's scope is the union of its descendants.

**Message:** `scope overlap: <issue-a> and <issue-b> both modify <file-list>`

**Context:** Scope overlap is expected if issues execute serially (one blocks the other). This warning indicates potential parallel-execution conflicts across any ready-eligible types, not only sibling tasks.

**Fix:**
1. If issues should run in sequence, add a dependency: `arm link --source <issue-b> --rel blocked_by --dep <issue-a>`
2. If scope truly overlaps and can be parallelized, narrow one issue's scope: `arm amend <issue-b> --scope '...'`
3. If this is intentional (e.g., refactoring one file in parallel), add a note explaining: `arm note <issue-a> --msg "Intentional scope overlap with <issue-b>"`

---

#### W2: No Test Criteria

**Trigger:** A task has no acceptance criteria with `type: "test_passes"` or `type: "manual_review"`.

**Message:** `no test criteria on <issue-id>`

**Fix:**
```bash
# Add test acceptance criteria
arm amend TASK-001 --acceptance '[
  {"type": "test_passes", "description": "unit tests pass"},
  {"type": "manual_review", "description": "code reviewed by peer"}
]'
```

---

#### W3: Budget Exceeded

**Trigger:** A task's estimated token consumption (DoD length + title + context) exceeds 4000 tokens (~16k chars).

**Message:** `budget advisory: <issue-id> est. <tokens> tokens > 4000`

**Fix:**
1. Shorten the definition of done or context
2. Add a note with detailed requirements instead of embedding them in DoD
3. Split the task into smaller subtasks: `arm create --parent <task-id> --title "..."`

---

#### W4: Broad Scope

**Trigger:** A non-terminal task's scope is `**/*`, `**`, or `.` (entire repository).

**Message:** `broad scope: <issue-id> scope covers entire tree`

**Fix:**
```bash
# Narrow the scope to specific directories or file patterns
arm amend TASK-001 --scope 'cmd/**/*.go' --scope 'internal/**/*.go'
```

---

#### W5: Missing Context Files

**Trigger:** A non-terminal task has ≥3 distinct directories in its scope but no `context_files` specified.

**Message:** `missing context_files on <issue-id> with broad scope — split the task into smaller pieces or narrow scope via: arm amend <issue-id> --scope <glob>`

**Context:** `context_files` helps workers understand the codebase. Large multi-directory scopes without context files can be hard for AI to navigate.

**Fix:**
1. Specify context files: `arm amend TASK-001 --context-files 'README.md' --context-files 'docs/architecture.md'`
2. Or split the task: `arm create --parent <epic> --title "..." --scope 'cmd/**/*.go'` (smaller scope)
3. Or narrow scope: `arm amend TASK-001 --scope 'internal/**/*.go'` (fewer directories)

---

#### W6: Complexity Mismatch

**Trigger:** A task's `est_complexity` field doesn't match the scope size.

**Message:** `complexity mismatch: <issue-id> has <n> files but marked <complexity>`

**Thresholds:**
- `small`: ≤5 files
- `large`: ≥2 files (any size is "large")

**Fix:**
```bash
# Amend the estimated complexity to match scope
arm amend TASK-001 --est-complexity small  # if scope has ≤5 files
arm amend TASK-002 --est-complexity large  # if scope has ≥2 files
```

---

#### W7: Vague Definition of Done

**Trigger:** A task's DoD contains vague words: "properly", "correctly", "good", "well", "appropriate", "suitable".

**Message:** `vague DoD: <issue-id> contains "<vague-word>"`

**Fix:**
```bash
# Replace vague language with measurable criteria
# Before: "Code is properly tested"
# After: "All unit and integration tests pass with ≥80% coverage"

arm amend TASK-001 --dod "All unit tests pass (go test ./...), integration tests pass, ≥80% code coverage"
```

---

#### W8: Conflicting Decisions

**Trigger:** An issue records multiple conflicting decisions on the same topic.

**Message:** `conflicting decisions: topic "<topic>" has <n> choices: <choice-list> on <issue-id>`

**Fix:**
1. Identify the topic and the conflicting choices
2. Keep the chosen option and remove the others
3. Record the decision outcome as a note
```bash
# Example: issue has decisions "Use PostgreSQL" and "Use MongoDB" on topic "Database"
# Remove one: (use decision command to overwrite, or note the resolution)
arm note TASK-001 --msg "Resolved database choice: PostgreSQL selected for ACID compliance"
```

---

#### W10: Phantom Scope (Informational)

**Trigger:** A task declares a scope entry that doesn't match any file in the repository.

**Message:** `INFO: phantom scope: <path> on <issue-id> does not match any file`

**Context:** Phantom scope typically indicates:
- A typo in the glob pattern
- A planned file marked `(new)` that hasn't been created yet
- A file that was deleted after the task was created

**Note:** Planned files ending with ` (new)` are not treated as phantom.

**Fix:**
1. If it's a typo, fix the glob: `arm amend TASK-001 --scope 'correct/path/**/*.go'`
2. If it's a planned file, the ` (new)` suffix should be present: `internal/newmodule/main.go (new)`
3. If the file was deleted, remove it from scope: `arm amend TASK-001 --scope 'cmd/**/*.go'` (without the deleted file)

---

#### W11: Vague Outcome

**Trigger:** A done/merged issue has an outcome that is either <20 chars or is one of: "done", "completed", "finished", "ok", "fixed".

**Message:** `vague outcome: <issue-id> outcome is <n> chars`

**Fix:**
```bash
# Outcome must be ≥20 chars and descriptive
# Before: "done"
# After: "Implemented feature and merged PR #123 to main"

arm transition TASK-001 --to done --outcome "Implemented feature, all tests pass, merged PR #123 to production"
```

---

## Doctor Codes (arm doctor)

The `arm doctor` command runs structural health checks on the repository. It detects broken references, stale data, and synchronization issues.

**Basic usage:**
```bash
# Run all doctor checks
arm doctor

# Promote warnings to errors
arm doctor --strict

# Show file:line context for D3 violations and uncited issue IDs for D6
arm doctor --verbose

# Output as JSON
arm doctor --format json
```

**Output format:**
```
✓ D1: <message>       # OK
⚠ D2: <message>       # Warning
✗ D3: <message>       # Error
    - <item>
    - <item>
```

---

### D1: Git/Armature Divergence

**Check:** Scans recent git commits for issue IDs that are not in `done`/`merged` state.

**Trigger:** Code has been committed referencing an issue that is still `open`, `in-progress`, or `blocked`.

**Message:** `Git commits reference issues not in done/merged state`

**Items:** `<issue-id> (<current-status>)`

**Context:** This indicates the issue graph and git history are out of sync—git shows work done, but Armature shows the task incomplete.

**Fix:**
1. Transition the issue to `done` or `merged`: `arm transition <issue-id> --to done`
2. Or create a new issue for the work referenced in git: `arm create --title "..." --type task`
3. Link the git commit to the issue: `git commit --amend -m "message ISSUE-ID"` if needed

---

### D2: Stale Claims

**Check:** Identifies issues with active claims whose TTL (time-to-live) has expired.

**Trigger:** A worker claimed a task with a TTL (default 60 minutes), and the TTL has passed without a heartbeat or completion.

**Message:** `Claimed issues with expired TTL`

**Items:** `<issue-id>`

**Context:** Stale claims can block other workers. Worker should have sent a heartbeat: `arm heartbeat <issue-id>` before TTL expired.

**Fix:**
1. If worker is still active, send a heartbeat: `arm heartbeat <issue-id>`
2. If worker abandoned the task, unclaim it: `arm reopen <issue-id>` (resets status to open)
3. Review claim TTL in `arm claim` if workers need longer windows: `arm claim <issue-id> --ttl 120` (2 hours)

---

### D3: Orphaned Ops

**Check:** Finds operation log entries (ops) that reference issue IDs not in the graph.

**Trigger:** An op file contains a create/update for an issue ID that doesn't appear in the materialized graph (e.g., due to a revert or op file corruption).

**Message:** `Op files reference issue IDs not in the graph`

**Items:** `<issue-id>`

**Verbose output:** `<issue-id> (workerid.log:5, workerid.log:10)` shows which log files and line numbers

**Context:** Orphaned ops indicate either:
- A worker created an issue but it was later reverted
- Op log corruption (e.g., truncated file)
- A revert operation that removed an issue from the graph

**Fix:**
1. If the issue should exist, check if it was reverted: `arm log --issue <issue-id>`
2. If it should not exist, this is safe to ignore (the op is dead)
3. If log corruption is suspected, check file integrity: `ls -la .armature/ops/`
4. Contact a maintainer if op logs are corrupted

---

### D4: Broken Parent References

**Check:** Finds issues whose `parent` field points to a non-existent issue ID, or equals the issue’s own ID (self-parent).

**Trigger:** A parent issue was deleted while children still reference it, or an issue names itself as its parent. (D5 only walks `blocked_by` cycles, so self-parent is a D4 finding.)

**Message:** `Issues with broken parent references`

**Items:** `<child-id> -> <parent-id>` (self-parent appears as `<id> -> <id>`)

**Context:** This is a data consistency error. Children reference a missing parent, or a one-node parent loop that is not a valid hierarchy edge.

**Fix:**
1. Create the missing parent: `arm create --id <parent-id> --title "..." --type story`
2. Or remove the broken link: `arm amend <child-id> --parent ""`
3. Or re-parent to a different issue: `arm amend <child-id> --parent <correct-parent-id>`

---

### D5: Dependency Cycles

**Check:** Detects cycles in the `blocked_by` dependency graph.

**Trigger:** A chain of dependencies forms a loop: A blocks B, B blocks C, C blocks A.

**Message:** `Dependency cycles detected in blocked_by chains`

**Items:** `<issue-a> -> <issue-b>` (edges in the cycle)

**Context:** Cycles prevent task scheduling. All issues in the cycle will be permanently blocked.

**Fix:**
1. Identify all issues in the cycle from the items list
2. Remove one `blocked_by` link to break the cycle
3. Example:
   ```bash
   arm show TASK-A       # shows BlockedBy: [TASK-B]
   arm show TASK-B       # shows BlockedBy: [TASK-C]
   arm show TASK-C       # shows BlockedBy: [TASK-A]  <- remove this link
   
   arm link --source TASK-C --rel blocked_by --dep TASK-A  # toggle to remove
   ```

---

### D6: Uncited Issues

**Check:** Finds issues without source-link or accept-citation records.

**Trigger:** An issue exists but has no traceability to external documentation (no sources linked, no citations accepted).

**Message:** `Issues without source-link or accept-citation`

**Items:** `<issue-id>`

**Verbose output:** Names uncited issue IDs explicitly

**Context:** Uncited issues have no documented origin, which reduces traceability. They may be undocumented work or exploratory.

**Fix:**
1. Link to a source: `arm sources link <issue-id> --source-id <source-uuid>`
   - First add the source: `arm sources add --url <url> --type filesystem`
   - Then link: `arm sources link <issue-id> --source-id <source-uuid>`
2. Or accept citation risk: `arm sources accept-citation <issue-id> --rationale "Exploratory work; no external source available."`

---

### D7: Worker-ID Mismatches

**Check:** Surfaces ops-load warnings where a log line's worker ID does not match the owning log file.

**Trigger:** Validated ops stream reports worker-ID mismatch warnings.

**Message:** `Worker-ID mismatched ops detected`

**Items:** The mismatch warning strings from ops load.

**Severity:** Warning.

**Fix:** Quarantine or correct the mismatched log lines (`arm doctor quarantine`), then re-run `arm doctor`.

---

### D8: Out-of-Scope Artifacts

**Check:** For claimed / in-progress / recently completed tasks with scope, reports git-dirty paths outside that scope.

**Trigger:** Active or recently-completed scoped tasks leave unexplained dirty paths in the checkout.

**Message:** `Out-of-scope artifacts detected for active or recently-completed tasks`

**Items:** `<task-id>: <path-or-reason>`

**Severity:** Error (or error when dirty paths cannot be listed).

**Fix:** Move or remove the out-of-scope artifact, or amend the task scope to include the intended path.

---

### D9: Unrecognized Managed Worktrees

**Check:** Lists checkouts under the managed `.worktrees/` root that have no issue binding.

**Trigger:** A managed worktree path exists without a matching issue worktree binding.

**Message:** `Managed worktrees with no issue binding`

**Items:** Unrecognized worktree paths.

**Severity:** Warning. Plain `arm doctor` exits 0; `--strict` promotes to error.

**Fix:** Bind the worktree to its issue or remove the stray checkout.

---

### D10: Config Health

**Check:** `.armature/config.json` must decode strictly (unknown fields rejected) and every present field must be in range.

**Trigger:** Malformed JSON, unknown keys, or out-of-range present fields (including a present `0` for `default_ttl`, `token_budget`, `low_stakes_push_threshold`, or `local_only_ops_stale_hours`, and duration overflow for `default_ttl` / `local_only_ops_stale_hours`).

**Message:** `Config.json failed strict decode or range validation` (or `Config.json could not be read`)

**Items:** Named validation problems.

**Severity:** Error. A missing file fails open (OK).

**Fix:** Correct `.armature/config.json` (omit optional fields to use builtins; do not write present zeros for ranged integers).

---

### D11: Ops Remote Tracking (G2.2)

**Check:** Verifies `origin/_armature` with a fresh per-run fetch into a throwaway run ref (does not rewrite shared `refs/remotes/origin/_armature`), then classifies missing remote tip, stale unpublished local-only ops, healthy tip, or could-not-verify. Staleness ages from the oldest committer timestamp among **all** commits in `origin/_armature..HEAD` (same full set as the ahead count — not first-parent only), so a recent merge of an old unpublished side branch still warns.

**Trigger:** Missing `origin/_armature`; local-only `_armature` commits at least `local_only_ops_stale_hours` old (default 24h when omitted); fetch/resolve/rev-list/age probe failure; or configured `local_only_ops_stale_hours` that fails overflow-checked duration conversion. Unreadable config that would supply the stale window surfaces a warning that D11 fell back to the 24h default (D10 also errors on the same file). Conversion overflow is an error finding — never a silent 24h default.

**Message:** `Ops remote tracking tip is verified` (in sync) / `origin/_armature reachable; N unpublished local commit(s) within stale threshold` / `Ops branch has no verified remote tracking tip (origin/_armature missing)` / `Local-only ops on _armature are stale (...)` / `Could not verify ops remote tracking tip: ...` / `Invalid local_only_ops_stale_hours: ...` / config-fallback warning when applicable.

**Items:** Remediation `arm push-ops` on missing/stale; probe/conversion detail on errors.

**Severity:** Warning for missing/stale (and config-fallback); error for could-not-verify and duration conversion failure. Missing ops worktree skips OK. Not part of `doctor --fix`.

**Context:** D11 is disaster-recovery / unpublished-ops coverage. Do not confuse with D12 (read-time lag behind a reachable tip). `ops-backup snapshot|restore-plan` only cover the published tip and do not preserve unpublished local-only commits.

**Fix:**
```bash
arm push-ops
```

---

### D12: Ops Worktree Lag

**Check:** After a best-effort fetch of `origin/_armature` in the ops worktree (HEAD is not moved), reports whether this clone is behind that tracking ref.

**Trigger:** The ops worktree HEAD is N>0 commits behind `origin/_armature` after a successful fetch, or the fetch itself failed.

**Message:** `Ops worktree is N commit(s) behind origin/_armature` (behind, fetch succeeded) or `Could not fetch origin/_armature; ... (result may be stale)` (fetch failed).

**Items:** The behind count as a decimal string when lag is known; fetch-error text is appended when the fetch failed.

**Severity:** Error. A lagging ops worktree cannot confirm a fresh DAG. Warnings are ignored, so behind cannot stay a warning. Plain `arm doctor` exits 1. Fetch failure is also an error (the lag number may be stale). Missing ops worktree, or inability to count commits against `origin/_armature` (typically a missing tracking ref), skips OK as "not checked".

**Context:** Every CLI command materializes from the local ops worktree. Doctor D12 is the lag probe, not a fetch-on-every-read. `arm sync` is merge detection onto `main`, not this catch-up. D12 is not part of `doctor --fix`.

**Fix:**
```bash
git -C .armature fetch origin _armature
git -C .armature rebase origin/_armature
```

---

### D13: Merged Without Delivery Match

**Check:** Walks the materialized issues for leaves whose status is `merged` but carry no stored delivery match (`matched_commit`). Only `arm sync` and `arm merged` store that match when they promote a recorded delivery (ADR 0022).

**Trigger:** An issue with `status == merged`, no children, and an empty `matched_commit` — typically merged before ADR 0022 or by a path that bypassed the promotion check.

**Message:** `Merged issues with no stored delivery match` / `No merged issues without a stored delivery match`.

**Items:** Issue IDs, sorted.

**Severity:** Warning. Plain `arm doctor` still exits 0; `--strict` promotes. Not part of `doctor --fix`.

**Context:** ADR 0022 §8: issues already `merged` stay put. D13 never demotes and appends no ops. Parents are skipped: rollup derives a parent's `merged` and never records a delivery.

**Fix:** None required. Inspect the issue to confirm by hand that its work landed:
```bash
arm show --issue <issue-id>
```

---

### D14: Done Under Merged Parent

**Check:** Walks the materialized index for issues whose status is still `done` while their parent’s status is already `merged`.

**Trigger:** An issue with `status == done`, a non-empty `parent`, and that parent present in the index with `status == merged`.

**Message:** `Done work under a merged ancestor` / `No done issues under a merged parent`. CLI enrich folds open/claimed via `TreeConsistencyViolations` and then uses `Done or open/claimed work under a merged ancestor`.

**Items:** `child -> parent` pairs, sorted.

**Severity:** Warning. Plain `arm doctor` still exits 0; `--strict` promotes. Not part of `doctor --fix`.

**Context:** Catches stuck `done → merged` promotions after any ancestor story/epic has already rolled up to `merged`. Merged children under a **cancelled** parent (the ORCRUN cancel-of-parent leftover) are intentionally **not** reported — that shape is not a stuck promotion. Non-leaf done items stay in the warning (broad check). `--explain` remediations share `promotion.RemediationsPlanOpts` (CLI Decide) with MERGED-1 / sync.

---

### D15: Done Tip Not On Integration Branch

**Check:** Warns when a `done` leaf has a recorded delivery tip that is not contained in the integration branch.

**Trigger:** Issue `status == done`, a non-empty `tip`, no children, and `git merge-base --is-ancestor <tip> <integration>` is false.

**Message:** `Done issues whose delivery tip is not on the integration branch` / `No done issues with an unmerged delivery tip`.

**Items:** Issue IDs, sorted.

**Severity:** Warning. Plain `arm doctor` still exits 0; `--strict` promotes. Not part of `doctor --fix`.

**Context:** `done` is not `merged`. A finished worktree tip can sit off `main` until it is merged and promoted with `arm merged`.

**Fix:**
```bash
git merge task/<issue-id>
arm merged --issue <issue-id>
```

**Fix:** Remediations are a typed set of **alternatives** (Option A / Option B),
each with ordered steps — never a flat sequence that reopens then force-cancels.
Running either Option must clear the finding and obey the tree-consistency
invariant (no open/claimed work under a merged ancestor; done/merged untouched
unless that Option explicitly cancels/reopens; Option A reopens a merged ancestor to open with `arm reopen --issue <merged-ancestor-id>`). Shared
with MERGED-1 / sync via `promotion.RemediationsPlanOpts`.
```bash
# Options for done/open work under a merged ancestor (do not claim under merged).
# Option labels are their own lines; argv lines are paste-runnable.
# Nested merged ancestors (M1→M2→item): Option A reopens the FULL chain rootward-first.
Option A:
arm reopen --issue <merged-ancestor-id>
# …then each nearer merged ancestor…
Option B:
# SEQUENCE covering every open descendant + self (not a partial cancel list).
# Foreign live lease: Option B is NOT offered (claim --force is scope-overlap
# only; AcceptAt ignores force). Print honest guidance once per doctor run:
#   live <status> lease on <id> held by <worker> — owner must release
#   (cancel, or wait TTL then arm doctor --fix); left-behind .worktrees/<id>
#   may remain; prefer Option A if the holder is unavailable.
# Expired foreign: prepend doctor --fix (releases expired → open), then cancel
# every open descendant including those released leases.
arm doctor --fix
arm transition --issue <open-or-owned-id> --to cancelled --force
# …then each remaining open descendant, then self…

# more steps follow after tree repair to promote remaining descendants:
arm delivery record --issue <leaf-id> --base <sha> --tip <sha>
# required input (full provenance — not legacy):
#   arm review prepare --issue <leaf-id> --base <sha> --head <sha> --output bundle.json
#   arm review schema --output conformance-assessment.schema.json
#   author ConformanceAssessment per that schema
#   arm review validate --assessment assessment.json --bundle bundle.json
arm review record --issue <leaf-id> --assessment <assessment.json> --bundle <bundle.json>

# all-cancelled children only (rollup will not promote — needs ≥1 merged child):
Option A:
arm transition --issue <parent-id> --to cancelled --force
Option B:
arm reopen --issue <parent-id>

# open leaf with no merged ancestor (--worktree required; omit value for canonical path):
arm claim --issue <open-id> --worktree
```
Legacy `<sha>` templates apply only when delivery provenance is missing (same
honesty as promotion kind `legacy`). With known Base/Tip, assessment.json is
**required input** with the prepare/validate how-to above — not labeled legacy.
All-merged children under a non-leaf are promoted by materialize rollup.
Claim refuses creating a tree-consistency violation under a merged ancestor.

---

## Integration with Commands

### validate command flags

```bash
arm validate [flags]

--ci              Exit non-zero if errors found
--scope string    Validate only this subtree (issue ID)
--strict          Treat warnings as errors
--quiet           Suppress INFO lines; still print COVERAGE and OK
--format string   Output format: human, json, agent
```

### doctor command flags

```bash
arm doctor [flags]

--strict          Promote warnings to errors
--verbose         Show file:line context for D3; name uncited IDs for D6
--explain         Guided narrative and suggested remediation for non-OK checks
--format string   Output format: human, json, agent
```

---

## Quick Reference Table

| Code | Type | Severity | Category |
|------|------|----------|----------|
| E2 | Error | Critical | Graph structure (parent) |
| E3 | Error | Critical | Graph structure (blocker) |
| E4 | Error | Critical | Graph structure (cycles) |
| E5 | Error | Critical | Type hierarchy |
| E6 | Error | Critical | Required fields |
| E9 | Error | Critical | DoD length |
| E10 | Error | Critical | Scope syntax |
| E12 | Error | Critical | Citation/sources |
| E13 | Error | Critical | Plan shape (vertical slice) |
| W1 | Warning | Medium | Scope conflict |
| W2 | Warning | Medium | Testing |
| W3 | Warning | Medium | Token budget |
| W4 | Warning | Medium | Scope breadth |
| W5 | Warning | Medium | Context files |
| W6 | Warning | Low | Complexity mismatch |
| W7 | Warning | Low | Vague language (DoD) |
| W8 | Warning | Medium | Conflicting decisions |
| W10 | Info | Low | Phantom files |
| W11 | Warning | Medium | Vague outcome |
| D1 | Doctor | Warning | Git/Armature sync |
| D2 | Doctor | Warning | Stale claims |
| D3 | Doctor | Error | Orphaned ops |
| D4 | Doctor | Error | Broken parent refs |
| D5 | Doctor | Error | Dependency cycles |
| D6 | Doctor | Warning | Uncited issues |
| D7 | Doctor | Warning | Worker-ID mismatched ops |
| D8 | Doctor | Error | Out-of-scope artifacts |
| D9 | Doctor | Warning | Unrecognized managed worktrees |
| D10 | Doctor | Error | Config.json strict decode / range |
| D11 | Doctor | Warning | Ops remote missing / stale local-only ops (error if unverifiable) |
| D12 | Doctor | Error | Ops worktree behind origin/_armature, or fetch failed |
| D13 | Doctor | Warning | Merged leaf with no stored delivery match (never demotes) |
| D14 | Doctor | Warning | Done issue whose parent is already merged (not merged-under-cancelled) |
| D15 | Doctor | Warning | Done leaf whose delivery tip is not on the integration branch |

---

## See Also

- [Command Reference](./commands.md) — Full syntax for `arm validate` and `arm doctor`
- [Getting Started](./getting-started.md) — First steps with Armature
- [Design Docs](./design/) — Architectural decisions and data model
