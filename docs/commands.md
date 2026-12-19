# Armature Command Reference

`arm` is a git-native work orchestration tool. This document provides a complete reference for every `arm` subcommand.

## Global Flags

The following flags are available for all commands:

- `--debug`: Dump debug diagnostics on error.
- `--format string`: Output format: `human`, `json`, `agent` (default "human").
- `--repo string`: Repository path (default: current directory).
- `--worker-id string`: Override worker id for this invocation (highest ResolveIdentity source).
- `--non-interactive`: Skip TUI and emit structured output (auto-set when --format=agent or non-TTY).

Unknown or inapplicable flags fail by name at exit 2 (`USAGE`) and list the valid flags for that command.

Root-only (not inherited by subcommands): `--version`, `-v`, and `-V` are the same version query as `arm version`.

With no subcommand, a TTY still prints the command listing. A non-TTY prints the ready queue when `--repo` (or cwd) is an Armature repository. Snapshot warnings from that home view go to stderr, the same as `arm ready`. Absence of an Armature layout (no `armature.ops-worktree-path`) is a successful empty `{count, issues, help}` envelope whose `help` names the missing layout. Config missing, malformed, or unreadable — and other context-resolution failures — remain non-zero Command Failures. Unknown root arguments (for example `arm orchestrate`) are unknown-command errors.

---

## amend

Amend fields on an existing issue.

**Synopsis:**
`arm amend [issue-id] [flags]`

**Flags:**
- `--acceptance string`: Acceptance criteria as JSON array.
- `--dod string`: Definition of done.
- `--issue string`: Issue ID to amend.
- `--scope strings`: File scope globs.
- `--type string`: New type (epic, story, task).

**Example:**
```bash
arm amend TASK-001 --type story --dod "Feature is fully tested and documented."
```

---

## assign

Assign an issue to a worker.

**Synopsis:**
`arm assign [issue-id] [flags]`

**Flags:**
- `--issue string`: Issue ID to assign.
- `--worker string`: Worker ID to assign to.

**Example:**
```bash
arm assign TASK-001 --worker "brian"
```

---

## bootstrap

Bootstrap Armature: initialize repository and deploy harness artifacts.

**Synopsis:**
`arm bootstrap [flags]`

**Description:**
Initializes a repository for Armature coordination and optionally deploys harness artifacts
(skills, plugin metadata, harness hook configs).

By default, artifacts deploy to `.claude/` (local). Use `--global` to deploy to `~/.claude/` instead.
Use `--with-hooks` to also write harness hook configuration (both require `--platform` support).
Use `--platform` to restrict bootstrap to specific platforms (can be repeated); default is all verified platforms.

The command is idempotent: running it multiple times has the same effect as running it once.
It regenerates ops scaffolding on every run, so a later ops `FetchAndRebase` is not
blocked by dirty tracked scaffolding. Only `.gitignore` and `ops/SCHEMA` are committed
on `_armature`, and only when they differ from HEAD. Both propagate monotonically:
each carries a scaffolding-version header, and a clone rewrites them only when its
own `arm` is at least that new, so an older binary reads them rather than committing
a downgrade. Bump `ops.ScaffoldingVersion` whenever either generator's output changes.

Hook templates are local-only, regenerated from the running binary on every bootstrap
and read only by the bootstrap that wrote them. Gate logs and reviewer assessment JSON
under `.armature/gates/` and `.armature/review/` are local-only too. All three are
gitignored, and copies committed by earlier versions are untracked on the next
bootstrap, keeping the local files.

**Flags:**
- `--global`: Deploy to `~/.claude/` instead of `.claude/` (local).
- `--platform string`: Restrict to specific platform(s) (can be repeated; default: all verified platforms).
- `--with-hooks`: Also write harness hook configuration.
- `--repo string`: Repository path (default: current directory).

**Examples:**
```bash
# Initialize Armature in the current repo
arm bootstrap

# Deploy skills globally
arm bootstrap --global

# Deploy only Claude Code platform harness config with hooks
arm bootstrap --platform claude --with-hooks
```

---

## claim

Claim a ready task and associate it with a git worktree.

Ownership is the `Owner` of the **published** `_armature` prefix (ops on
`origin/_armature`, or this command's just-succeeded push), folded in
**commit order** after cutover C0 (`git config armature.oporder-cutover`, a
commit SHA on the ops worktree). Unset C0 keeps all history in claim-ttl
timestamp order (epoch 0). Ops first introduced before C0 keep
claim-ttl timestamp order among themselves. Steal `now` is the introducing
commit's committer time, not the worker's `op.Timestamp`. An unpublished
local claim stays in JSONL as pending and does not win the race. After a
successful publish, the CLI win check uses that published `Owner` (token +
holder), not `HeldByExactWorkerAndClaimToken`.

**Synopsis:**
`arm claim [issue-id] [flags]`

**Flags:**
- `--force`: Override scope overlap warning and proceed with claim.
- `--from string`: Seed an explicit new `--worktree <path>` from the current branch and tip of this parent worktree.
- `--issue string`: Issue ID to claim.
- `--ttl int`: Claim TTL in minutes (default 60). Must be `> 0`; `--ttl 0` and negative values fail with the same out-of-range rule as config `default_ttl` D10.
- `--worktree [new-path]`: Enable worktree provisioning (required). Without a value, provisions at `.worktrees/<issue-id>`; with an explicit path, provisions there instead. Both forms create a binding-managed worktree and a derived branch (`task/<id>`, `fix/<id>`, or `feat/<id>`).

**Example:**
```bash
arm claim TASK-001 --worktree
arm claim TASK-001 --worktree ./child --from ./parent
arm claim TASK-001 --ttl 120 --worktree

# Create a sub-task worktree from the current story worktree
arm claim TASK-002 --worktree /path/to/new-task-worktree --from /path/to/story-worktree
```

---

## completion

Generate shell completion script.

**Synopsis:**
`arm completion [bash|zsh|fish|powershell]`

---

## confirm

Promote an inferred node from draft to verified confidence.

Plan release requires a strict-green `arm validate` of the whole graph.
Happy-path failures name the Graph Finding and withdraw-the-draft
(`arm dag revert` / `arm transition --to cancelled`).

**Synopsis:**
`arm confirm <node-id> [flags]`

**Example:**
```bash
arm confirm STORY-001
```

---

## context-history

Show commits where an issue's context changed.

**Synopsis:**
`arm context-history [flags]`

**Flags:**
- `--issue string`: Issue ID (required).
- `--limit int`: Maximum number of commits to scan. Default is complete history (`0`). A positive `--limit` is a disclosed query boundary; `--limit 0` (and other nonpositive values) is unbounded.

Structured output (`--format json`, `--format agent`) is one Agent Output Contract envelope: `{count, commits, help}`. Without `--limit`, or with a nonpositive `--limit`, the command scans complete history and does not disclose a `limit` adjunct. A positive `--limit N` bounds the scan; `count` equals the matching commits inside that window, and the envelope discloses `limit` plus a help line that the result is bounded.

**Example:**
```bash
arm context-history --issue TASK-001 --limit 50
```

---

## context-report

Price fixture-measured structured stdout for main-path CLI commands.

**Synopsis:**
`arm context-report`

**Description:**
Measures json/agent payload bytes for `list`, `ready`, `show`,
`render-context`, and `review` against the fixture graph embedded in the
binary. `list`, `ready`, and `show` are compact AOC envelopes from the live
writers. Also prices a fixture `render-context` bundle. Estimated tokens use
bytes/4 (integer division), matching the `token_budget` convention. `--repo`
is not required.
Non-TTY invocations without `--format` follow the shared TTY auto-detect
(agent/JSON). `make context-report` passes `--format human` explicitly.

**Example:**
```bash
arm context-report --format json
make context-report
```

---

## create

Create a new work item.

**Synopsis:**
`arm create [flags]`

**Flags:**
- `--confidence string`: Ignored. Birth is always draft.
- `--dod string`: Definition of done.
- `--id string`: Explicit ID (auto-generated if empty).
- `--parent string`: Parent node ID.
- `--priority string`: Priority: `critical`, `high`, `medium`, `low`.
- `--scope strings`: File scope globs.
- `--title string`: Item title.
- `--type string`: Item type: `epic`, `story`, `task` (default "task").

**Example:**
```bash
arm create --title "Implement user login" --type story --parent EPIC-001
```

---

## dag

Manage the Directed Acyclic Graph (DAG) of issues.

**Synopsis:**
`arm dag [command]`

**Subcommands:**

### dag apply

Apply a decomposition plan to the issue graph.

Every issue in the plan must include a `source` (source entry ID). Apply is
source-atomic: each create is emitted with its source-link in the same batch.
Writes that would introduce a Graph Finding on a targeted issue are refused.
`--dry-run` is how a planner iterates.

`--schema` and `--example` remain Artifact Output (the plan schema and a sample
plan, written verbatim). Ordinary apply and `--dry-run` are agent-facing:
structured output is `{count, issues, help}` with each row's `action` set to
`created` or `would_create`. Human output is unchanged.

**Synopsis:**
`arm dag apply [flags]`

**Flags:**
- `--dry-run`: Validate and preview what would be created without writing ops.
- `--example`: Print a minimal valid example plan JSON and exit.
- `--generate-ids`: Replace plan IDs with system-generated UUIDs.
- `--plan string`: Path to plan JSON file.
- `--root string`: Override inferred root: attach top-level plan issues to this existing issue ID.
- `--schema`: Print a JSON Schema document describing the plan format and exit.

**Example:**
```bash
arm dag apply --plan plan.json
arm dag apply --plan plan.json --dry-run
```

**Example Plan JSON:**
```json artifact_type=plan
{
  "version": 1,
  "title": "Example Decomposition Plan",
  "issues": [
    {
      "id": "STORY-001",
      "title": "User authentication story",
      "type": "story",
      "scope": "",
      "priority": "",
      "dod": "",
      "parent": "",
      "blocked_by": null,
      "notes": null
    },
    {
      "id": "TASK-001",
      "title": "Implement login endpoint",
      "type": "task",
      "scope": "",
      "priority": "high",
      "dod": "Login endpoint returns JWT on valid credentials",
      "parent": "STORY-001",
      "blocked_by": [],
      "notes": null
    },
    {
      "id": "TASK-002",
      "title": "Write login integration tests",
      "type": "task",
      "scope": "",
      "priority": "medium",
      "dod": "Integration tests cover happy path and error cases",
      "parent": "STORY-001",
      "blocked_by": [
        "TASK-001"
      ],
      "notes": null
    }
  ]
}
```

---

### dag context

Build decomposition context with template interpolation.

**Synopsis:**
`arm dag context [flags]`

**Flags:**
- `--existing-dag`: Include existing DAG issues in context.
- `--format string`: Output format: `text` or `json` (default "text").
- `--output string`: Write output to file instead of stdout.
- `--plan string`: Path to plan JSON file.
- `--sources string`: Comma-separated source IDs to include.
- `--template string`: Prompt template with placeholders.

---

### dag revert

Revert a decomposition plan from the issue graph.

**Synopsis:**
`arm dag revert [flags]`

Cancellation ops are one locked batch commit, then the high-stakes `_armature` publish. Revert refuses when an issue not in the plan has a planned issue as its parent (checked again after integrating remote ops). A rerun that finds nothing left to cancel still publishes the retained local tip.

**Flags:**
- `--plan string`: Path to plan JSON file.
- `--dry-run`: Print which nodes would be cancelled without writing ops.

---

### dag summary

Interactive TUI for reviewing and signing off DAG items.

**Synopsis:**
`arm dag summary [flags]`

**Flags:**
- `--approve-all`: Auto-approve all pending draft items in agent mode.
- `--issue string`: Root issue ID of the subtree to review (default: all draft nodes).

---

### dag transition

Promote all draft nodes in a subtree to verified.

**Synopsis:**
`arm dag transition [flags]`

Promotion to `verified` (plan release) requires a strict-green `arm validate` of
the whole graph so a planner cannot release a dirty plan. Demotion to `draft`
is not gated. Happy-path failures name the Graph Finding and withdraw-the-draft
(`arm dag revert` / `arm transition --to cancelled`).

**Flags:**
- `--issue string`: Root issue ID of the subtree to promote.
- `--to string`: Target confidence level (default: `verified`).

---

### dag override-release

Record a human Release Override for a draft subtree. Requires a controlling
terminal, an interactive type-the-id, and a recorded `--reason`. The op sets
`skipped_validate_gate` plus the reason. Success is never "green."

**Synopsis:**
`arm dag override-release <issue-id> --reason <text>`

**Flags:**
- `--reason string`: Recorded reason for the override (required).

---

## decision

Record an architectural decision.

**Synopsis:**
`arm decision [issue-id] [flags]`

**Flags:**
- `--affects strings`: Affected scope globs.
- `--choice string`: Chosen option.
- `--issue string`: Issue ID.
- `--rationale string`: Why this choice.
- `--topic string`: Decision topic.

**Example:**
```bash
arm decision TASK-001 --topic "Database Choice" --choice "PostgreSQL" --rationale "Industry standard and supports JSONB."
```

---

## delivery

Record a delivery snapshot for an issue. `arm transition --to done` from a bound
worktree writes this snapshot automatically. Use `arm delivery record` when there
is no bound worktree: it writes the same record as
`arm transition --to done --base abc123 --tip def456` when both objects exist, the
base ancestors the tip, and the range is non-empty. Tip must sit on recorded
branch or claim provenance. Missing objects, an empty range, a disagreeing
worktree HEAD, or missing provenance exit `DELIVERY-1` and do not mark `done`.

**Synopsis:**
`arm delivery [command]`

**Subcommands:**

### delivery record

Write `refs/armature/deliveries/ISSUE-ID` at `--tip` and record `branch`,
`base`, `tip`, and `integration_branch` on a `done` transition.

**Synopsis:**
`arm delivery record [flags]`

**Flags:**
- `--issue string`: Issue ID (required).
- `--base string`: Base commit SHA (required).
- `--tip string`: Tip commit SHA (required).

**Example:**
```bash
arm delivery record --issue TASK-001 --base abc123 --tip def456
```

---

## doctor

Run repository health checks (D1-D15).

**Synopsis:**
`arm doctor [flags]`

**Flags:**
- `--strict`: Promote warnings to errors.
- `--verbose`: Show file:line context for D3 violations; name uncited issue IDs for D6.
- `--explain`: Guided narrative and Suggested remediation for non-OK checks. Human format prints Explanation/Suggested lines. Agent/json add structured `explanation` and `suggested` fields on those checks. Without `--explain`, Finding fields stay as today inside the `{count, checks[], help[]}` envelope.
- `--fix`: Deterministically reconcile expired claims per the claim-liveness matrix in
  [docs/design/recovery-state-machine.md](./design/recovery-state-machine.md): a `claimed`
  issue with an expired TTL is released back to `open`; an `in-progress` issue with an
  expired TTL is transitioned to `blocked` pending manual investigation (the worker may
  have left in-flight work). Each fix is appended as new ops — the append-only op log is
  never rewritten. Re-running `--fix` after applying it is a no-op, since the affected
  issues are no longer claimed/in-progress with an expired claim.
- `--dry-run`: With `--fix`, list the planned fixes without writing any ops.

**Subcommands:**
- `arm doctor quarantine --log <worker.log> --line N`: copy a corrupt physical line into
  `<worker.log>.quarantine` next to the log and append a `log-quarantine` op. The original
  line is left in place (append-only). Re-running the same file and line is a no-op.
  After it succeeds, a normal load skips that line.

**Examples:**
```bash
arm doctor --fix --dry-run   # preview planned reconciliation
arm doctor --fix             # apply it
arm doctor quarantine --log worker-a1.log --line 2
```

**Doctor Checks:**
See [Validation & Doctor Codes Reference](./validation-codes.md) for complete documentation of all doctor checks (D1–D15), their triggers, and remediation steps.

**D9 — Unrecognized managed worktrees.** A worktree living under the managed
`.worktrees/` root that carries no issue binding is reported as a health problem
(warning). Because it is a warning, plain `arm doctor` still exits 0 but flags it,
and `arm doctor --strict` promotes it to an error and exits non-zero — so an agent
cannot proceed past an unrecognized managed worktree. This enforces the anomaly
rather than merely printing it. Note that `arm worktree list` deliberately keeps
exit code 0 on the same anomaly: it is the routine inventory command that exists to
report it, so it must not fail on what it is designed to surface. Remediate by
binding the worktree to its issue or removing the stray checkout.

**D10 — Config health.** `.armature/config.json` must decode strictly (unknown
fields rejected by name) and every present field must be in range. A missing
file fails open. Malformed JSON, unknown keys, a zero `low_stakes_push_threshold`,
an empty hook/gate executable, a `default_ttl` that would overflow claim
staleness arithmetic, or a `local_only_ops_stale_hours` that overflows duration
conversion are errors, so `arm doctor` exits non-zero.

**D11 — Ops remote tracking (G2.2).** When the ops worktree exists, `arm doctor`
fetches `_armature` into a per-run throwaway ref (does not rewrite shared
`origin/_armature` tracking). Missing remote tip or local-only ops older than
`local_only_ops_stale_hours` (default 24h) are warnings; probe failures are
errors. Staleness ages from the oldest committer among **all** commits in
`origin/_armature..HEAD` (not first-parent only). Remediation is `arm push-ops`
(in the finding `items`). Unreadable config that would supply the stale window
warns that D11 fell back to 24h (D10 also errors). Missing worktree skips OK.
D11 is not part of `doctor --fix`.

**D12 — Ops worktree lag.** When the ops worktree exists, `arm doctor` fetches
`origin/_armature` in that worktree without moving HEAD. If HEAD is N>0 commits
behind after a successful fetch, D12 is an error (plain `arm doctor` exits 1):
the DAG cannot be confirmed fresh, and warnings are ignored. If that fetch
fails (offline, auth, missing remote) the check still reports lag from the
existing local tracking ref when it can, as an error: the remote could not be
fetched and the result may be stale, with the fetch error text. Missing
worktree or missing `origin/_armature` (lag not computable) skips OK. D12 is
not part of `doctor --fix`.

**D13 — Merged without delivery match.** Warns when a `merged` leaf has no
stored delivery match (`matched_commit`), which only `arm sync` and
`arm merged` record (ADR 0022). Such issues stay `merged`: D13 never demotes
and appends no ops. Parents are skipped because rollup never records a
delivery. D13 is not part of `doctor --fix`.

**D14 — Done under merged parent.** Warns when an issue is still `done` while
any ancestor is already `merged` (stuck `done → merged` promotion), and when
open/claimed/in-progress work sits under a merged ancestor. Merged children
under a cancelled parent (ORCRUN leftover) are not reported. `--explain` uses
the same tree-walk remediations as MERGED-1 / sync. A remediation counts only
if running it repairs the finding: pending work under a merged ancestor gets a
**complete** tree-repair set first — **Option A** reopens the full merged-ancestor
chain; **Option B** (open/claimed/in-progress subjects only) cancels that open
work (**never** cancels a `done` node; done subjects get reopen-only and promote
via more-steps). Never `arm claim` under merged. Further descendant promotion steps are listed after
`more steps follow…` and are Decide-checked against each Option's resulting
graph. Done leaves in a healthy tree get `arm delivery record` (filled SHAs when
knowable, plus `arm review record` assessment step; else a **legacy** `<sha>`
template). All-cancelled children do not roll up (needs ≥1 merged child) —
cancel/reopen the parent when not under a merged ancestor. All-merged children
are owned by materialize rollup. D14 is not part of `doctor --fix`.

**D15 — Done tip not on integration branch.** Warns when a `done` leaf's
recorded delivery tip is not contained in the integration branch. `done` is
not `merged`. Merge the tip, then run `arm merged --issue <id>`. D15 is not
part of `doctor --fix`.

---

## gate

Run a repository-configured quality-gate profile and record wrapper-observed evidence.

**Synopsis:**
`arm gate run <profile>`

**Subcommands:**

### gate run

Execute the command declared for `<profile>` in the blob at `HEAD:gates.json` of the invoking checkout (`--repo` or the current directory — not the parent repo `ResolveContext` walks to, not the ops worktree, not `.armature/config.json`, and not the worktree file, which skip-worktree can hide). Stream stdout/stderr to a log file under `.armature/gates/`, and append a `gate-evidence` op to the invoking worker's own log (`profile`, `command`, `head_sha`, `start`, `end`, `exit`, `uncommitted`, `ci`, `output_hash`, `output_head`, `output_tail`, `log_path`). Profile name `full` is reserved as the publish profile. A working tree that is dirty before the command, or that the command dirties, still executes but records the run as `uncommitted` (not citable). The op records `ci=true` only when `GITHUB_ACTIONS=true` and both `GITHUB_RUN_ID` and `GITHUB_REPOSITORY` are non-empty, and then also stores `actions_run_id` and `actions_repository`. A lone `GITHUB_ACTIONS=true` stays `ci=false`. `PromotionReadyEvidence` is still citable + `ci` + `profile=full` + matching head; it does not read the run id. The promotion-ready CI job passes `--actions-run-id` so a pre-seeded op from another run does not satisfy that job (ADR 0026). Repos with no `HEAD:gates.json` (or an empty map) get a clear error — armature does not infer make or Go. A porcelain `!!` path is exempt only when `git check-ignore -v --no-index` names a source that is a tracked file at HEAD (typically a committed `.gitignore`). `.git/info/exclude`, `core.excludesFile`, and XDG/global gitignore never appear in `Delivery.Diff` and mark the run `uncommitted`. The dirty check recurses into populated submodules with `--ignore-submodules=none --untracked-files=all`. A gitlink directory that has files but no `.git` is dirty. skip-worktree and assume-unchanged (`git ls-files -v` tags `S` or lowercase) are walked in the superproject and populated submodules. The gate git client pins `--work-tree` / `--git-dir` from the filesystem `.git` so `GIT_WORK_TREE`, `GIT_DIR`, and `core.worktree` cannot point the check at a clean export.

**Synopsis:**
`arm gate run <profile>`

**Example:**
```bash
arm gate run full
arm gate run fast
```

---

## promotion-ready

Verify-only pre-merge poka-yoke for ID-scoped deliveries (ADR 0026 N1). Does not author assessments and does not call a model.

**Synopsis:**
`arm promotion-ready --issue <id> [--issue <id> ...] --base <sha> --head <sha> [--actions-run-id <id>]`

**Flags:**
- `--issue stringArray`: Issue ID to verify (repeatable; required).
- `--base string`: Delivery base SHA (required).
- `--head string`: Delivery tip / current head SHA (required).
- `--actions-run-id string`: When set, R2 evidence must also carry this GitHub Actions run id. `PromotionReadyEvidence` itself is unchanged.

**Behavior:**
- (R4) Unknown scope IDs and empty contracts (missing/blank DoD or empty acceptance) fail.
- (R2) Requires citable `profile=full` gate evidence recorded in CI (`ci=true`) at `--head`.
- (R3) Requires a valid assessment attestation keyed by delivery `(base, tip)` matching `--base`/`--head`. One assessment for a shared delivery covers several leaves.
- (Jidoka) An active tree-scoped promotion stop covering any `--issue` fails for that tree only.

**Example:**
```bash
arm promotion-ready --issue task-01 --base "$BASE" --head "$HEAD"
```

### promotion-ready scope

Derive the `--issue` IDs and `--base` values for a pull request from ops state. Does not read the PR body.

A done leaf (no children) is in the delivery when its recorded tip is an ancestor of `--head`, including `--head` itself, and is not an ancestor of `--boundary`. `--boundary` is the pull request base SHA (`github.event.pull_request.base.sha`). A tip object that is not in this clone is outside the range. `--base` is the leaf's recorded delivery base. Leaves that share a base are one delivery. A tip in range with no recorded base fails `PROMOTION-READY-1`.

`kind=no-scope` means `arm land` has no done leaf to promote from this range, so a pass does not waive R2/R3/R4 for a delivery. `stacked=true` when `--boundary-ref` is not the integration branch. Pass/fail is still R2/R3/R4 on each recorded delivery base at this head. A parent-branch tip is an ancestor of the PR base SHA and is not this PR's delivery.

Normative order: the head commit exists, `arm review record` writes the assessment for that exact `(base, head)`, `arm push-ops` publishes it, then the branch is pushed. The CI job refetches `_armature` until the assessments are present or `PROMOTION_OPS_WAIT_SECONDS` (default 45) elapses. It does not refetch after `arm gate run full`.

**Synopsis:**
`arm promotion-ready scope --head <sha> --boundary <sha> [--boundary-ref <name>]`

**Flags:**
- `--head string`: Pull request head SHA (required).
- `--boundary string`: Pull request base SHA (required).
- `--boundary-ref string`: Pull request base ref name.

**Example:**
```bash
arm promotion-ready scope --head "$HEAD" --boundary "$BASE_SHA" --boundary-ref main
```

---

## promotion-stop

Manage jidoka tree-scoped promotion stops (ADR 0026). `arm land` / the land Action trip a stop on post-merge or sweep drift; clearing requires a root-cause note.

### promotion-stop clear

**Synopsis:**
`arm promotion-stop clear --issue <id> --msg <root-cause>`

**Flags:**
- `--issue string`: Issue ID covered by the stop (required).
- `--msg string`: Root-cause note (required). Appended as `jidoka-root-cause: …` on the tree root, then the stop is cleared.

**Example:**
```bash
arm promotion-stop clear --issue task-01 --msg "squash landed without attestation"
```

---

## heartbeat

Send heartbeat for an active claim. The caller must be the published `Owner`
(`NOT-CLAIM-OWNER` otherwise; nothing is appended). A renewing heartbeat
publishes immediately (high-stakes), not on the low-stakes coalesce threshold.

**Synopsis:**
`arm heartbeat [issue-id] [flags]`

**Flags:**
- `--issue string`: Issue ID.

---

## harness-hook

Internal hook entrypoint used by harness-native guardrails.

**Synopsis:**
`arm harness-hook`

**Behavior:**
- Selects the platform adapter from `ARMATURE_HOOK_PLATFORM`.
- Decodes hook event JSON from stdin.
- Resolves the issue binding via the ADR-0007 4-step chain, most specific first.
- Returns a platform-native allow or block decision; all internal failures fail open (pass through with a stderr warning).

**Environment:**
- `ARMATURE_HOOK_PLATFORM` (required): one of `claude`, `codex`, or `devin`.
- `ARMATURE_ISSUE_ID` (optional): last-resort binding fallback.

See [Harness Hook Integration Guide](./harness-hook.md) for the full resolution and logging model.

---

## mcp

Hidden Protocol Output command. Serves one MCP session over stdio with a single
tool named `arm` (ADR 0024). The process lives only as long as the parent's
stdio pipes and exits on EOF. It opens no socket, does not detach, and does not
survive the parent.

**Synopsis:**
`arm mcp [--repo <path>]`

**Behavior:**
- Speaks newline-delimited JSON-RPC on stdin/stdout (MCP `initialize`,
  `tools/list`, `tools/call`).
- `tools/list` exposes one tool, `arm`, whose argument is `args` (string array).
- Each `tools/call` runs one in-process `arm` command via `Run` (TTY false,
  empty stdin). Protocol Output, Artifact Output, `harness-hook`, `hook`,
  `mcp`, and `worker-init` are refused before `Run`.
- `--worker-id` is an error. Set `ARM_WORKER_ID` in the host environment instead.
- `--repo` is one `os.Chdir` before the session starts.

**Host config (example):**
```json
{
  "mcpServers": {
    "armature": {
      "type": "stdio",
      "command": "arm",
      "args": ["mcp", "--repo", "${workspaceFolder}"]
    }
  }
}
```

---

## import

Import issues from a CSV or JSON file.

**Synopsis:**
`arm import <file> [flags]`

**Flags:**
- `--dry-run`: Show what would be imported without writing ops.
- `--source string`: Source ID to link imported items to.

---

## link

Add a dependency link between issues.

**Synopsis:**
`arm link [flags]`

**Flags:**
- `--dep string`: Dependency issue ID.
- `--rel string`: Relationship type (default "blocked_by").
- `--source string`: Source issue ID.
- `--override-validate`: Human escape hatch. Write the link despite introduced Graph Findings. Requires `--reason` and a controlling terminal. Records `skipped_validate_gate`. Never green.
- `--reason string`: Recorded reason for `--override-validate`.

---

## list

List issues with optional filters. Structured output (`--format json`, `--format agent`, and the non-TTY default) is one Agent Output Contract envelope object on stdout: `{count, issues, help}`. It is never a bare array.

Default `issues[]` rows have exactly four string keys: `id`, `type`, `status`, `title`. `outcome` is omitted entirely (not truncated). Use `arm show <id>` for outcome, scope, and acceptance. `count` is the true length of `issues` and is not capped.

`--group` is honoured in structured output. `issues` stays the flat complete list. A `groups` adjunct lists status buckets in workflow order, each `{status, ids}`. Human format still prints `=== STATUS ===` section headers.

An empty match is still the envelope: `{count: 0, "issues": [], "help": [...]}` with exit 0.

**Synopsis:**
`arm list [flags]`

**Flags:**
- `--external-ref string`: Keep issues whose live host names contain this github.com issue URL. The value is parsed with `ParseGitHubIssueURL` (canonical form). Invalid URLs are a command error. Human lines print live names, roles, and which name is current. List does not fetch and does not print a body.
- `--group`: Group issues by status. Human format uses `=== STATUS ===` headers sorted by workflow priority. Structured output adds a `groups` adjunct and does not drop or cap `issues`.
- `--parent string`: Filter by parent issue ID.
- `--status string`: Filter by status: `open`, `in-progress`, `done`, `merged`, `cancelled`, `blocked`.
- `--terminal`: Filter to all terminal statuses (`done`, `merged`, `cancelled`).
- `--type string`: Filter by issue type: `task`, `story`, `feature`, `bug`.

**Examples:**
```bash
arm list --status done
arm list --status open --parent STORY-001
arm list --group
arm list --external-ref https://github.com/scullxbones/armature/issues/383
```

---

## log

Show the audit log of ops.

**Synopsis:**
`arm log [flags]`

**Flags:**
- `--issue string`: Filter by issue ID.
- `--json`: Output as JSONL.
- `--since string`: Filter entries since this time (RFC3339 or YYYY-MM-DD).
- `--worker string`: Filter by worker ID.

---

## materialize

Replay op logs and update materialized state files. `materialize.Run` with
`Options.OpsWorktree` set to a git checkout uses committed order via
`LocateOps` (incremental from `checkpoint.last_materialized_commit` when
present). Production `snapshot.Load` / `LoadReadOnly` always pass the ops
worktree from `newSnapshotStore`, so claim/list/show and other readers see
the same order as cold materialize — never timestamp-sorted `runFileConcat`.
File-concat remains only for non-git test layouts that omit `OpsWorktree`.

**Synopsis:**
`arm materialize [flags]`

**Flags:**
- `--exclude-worker string`: Skip all ops from this worker ID.

---

## merged

Promote one done leaf when its recorded delivery is on the integration branch.
A recorded `arm review record` assessment is not required. The merged op stores
the target SHA, combined patch-id, and matched commit, then deletes
`refs/armature/deliveries/<id>` and removes the worktree. Otherwise the leaf
stays `done` and a `promotion-check` op is appended. `--pr` may be stored and
is not evidence. `--force` remains the hook-log override only; it does not
waive the git check. `arm merged` refuses while the delivery is not on the
integration branch.

Non-leaves are refused (`MERGED-1` / `not-leaf`); `next_actions` comes from the
typed `promotion.RemediationsPlanOpts` (same model as doctor `--explain` suggested):
mutually exclusive **Option A:… / Option B:…** alternatives (ordered steps each),
then optional `more steps follow…` promotion steps. Never a flat reopen-then-cancel
sequence. Pending nodes under a merged ancestor → Options reopen the full merged
ancestor chain **or** cancel every open/claimed/in-progress descendant (never a
`done` node; expired foreign: `arm doctor --fix` then cancel open targets);
live foreign leases hide Option B and print holder/TTL guidance once.
More-steps promote after an Option and are Decide-checked against that Option's
resulting graph — never re-print claim on a still-claimed node under a merged
ancestor. Done leaves with known Base/Tip get filled `arm delivery record …`
plus **required-input** `arm review record … --assessment <assessment.json>
--bundle <bundle.json>` with a concrete how-to (prepare → author per schema →
validate); only missing provenance uses a legacy `<sha>` template.
All-cancelled-only children (no merged ancestor) → Options cancel **or** reopen
the parent (rollup will not promote). Healthy open leaves get
`arm claim --issue … --worktree`. Never `arm merged` on a non-leaf, and never a
`;`-joined argv in one entry. An issue that is already `merged` is an intentional
no-op/retry that tears down leftover delivery artifacts and prints
`<id> is already merged` (exit 0), not a second “Marked … as merged” promotion claim.

A refusal is `MERGED-1` with `next_actions` naming recovery commands and
issue ids. `arm transition --to merged` is refused (`TRANSITION-1`,
`arm merged --issue <id>`).

**Synopsis:**
`arm merged [flags]`

**Flags:**
- `--issue string`: Issue ID (required).
- `--pr string`: PR number or URL.
- `--force`: Override hook-log violations only.

**Example:**
```bash
arm merged --issue TASK-001
arm merged --issue TASK-001 --pr 42
```

---

## note

Add a note to an issue.

**Synopsis:**
`arm note [issue-id] [flags]`

**Flags:**
- `--issue string`: Issue ID.
- `--msg string`: Note message.

**Example:**
```bash
arm note TASK-001 --msg "Started implementation after architectural review."
```

---

## push-ops

Push the `_armature` ops branch to origin. This is the command that publishes
**local HEAD** (including unpublished local-only ops commits). Doctor **D11**
points missing / stale-local-only findings here — not at `ops-backup
snapshot|restore-plan`, which only cover the already-published tip.

**Synopsis:**
`arm push-ops [flags]`

Before pushing, rebases onto the current `origin/_armature` tip and runs the
same fail-closed contract as `arm validate --ci` / `make validate-graph`.
Warnings (including W1 scope overlap) fail the run. Findings are printed and
the command exits non-zero; origin is not updated.

**Flags:**
- `--override-validate`: Human escape hatch. Publish despite a dirty graph.
  Requires `--reason` and a controlling terminal. Records
  `skipped_validate_gate`. Never a green publish.
- `--reason string`: Recorded reason for `--override-validate`.

GitHub Actions publishes with the job `GITHUB_TOKEN`. `arm` sends it as a
host-scoped `Authorization: basic` header (`base64(x-access-token:TOKEN)`),
not as a bearer token and not in the remote URL. When
`ARM_LAND_PROOF_REF` is `refs/heads/_armature-ci-proof/<id>`, the push goes
to that ref and `origin/_armature` is left unchanged. Any other value is
refused. The Arm land workflow sets it only for `workflow_dispatch` proof
runs and deletes the ref afterwards.

---

## ops-backup

Durable tip copy for the published `_armature` orphan branch. This is the
supported recovery surface for ops durability (narrow-gaps G2.1 / G2.3 as a
tested CLI lever). Doctor **D11** (G2.2) warns on a missing or stale
`origin/_armature` tip; its remediation lands in the finding's `items`
(e.g. `arm push-ops`, which publishes local HEAD). `snapshot` / `restore-plan`
do not preserve unpublished local-only commits — they only cover the published tip.
Do not maintain parallel bash cookbooks.

### Ops durability guarantees (G2.1)

What Armature does **not** guarantee today without this lever (and still does
not automate on a schedule):

- The forge will retain `refs/heads/_armature`. The branch is unprotected; a
  delete, corruption, or force-push can remove or rewrite the shared tip.
- Green doctor **D12** (lag) is not proof the tip was never damaged. D12 is a
  catch-up probe after a tracking fetch, not a backup.
- `arm push-ops` success is publish success, not backup success.
- Divergent orphan histories are never merged by product code (I2 / T2). A
  diverge disposition names aside ref `_armature-recovered` and exits
  non-zero; a human or agent must escalate.

What `arm ops-backup` does guarantee when it exits 0:

- `snapshot` refreshed the published tip with
  `FetchBranchToRef` (`git fetch --no-tags --refmap= origin
  +refs/heads/_armature:<dst>` — named remote so `remote.origin.*` applies and
  multi-valued URLs stay first-wins; empty `--refmap=` so the remote's
  configured refspec cannot also touch the shared tip; `--no-tags` so the
  clone's tag set is unchanged), into a **per-run** destination under
  `refs/remotes/origin/_armature-run/<nonce>` (live-pid lease; never writes
  `refs/remotes/origin/_armature`), then wrote a bundle that advertises
  restorable `refs/heads/_armature`. Refresh failure is fail-closed (no
  bundle). Live `refs/heads/_armature` is never rewound. Overlapping cron
  runs on one clone all succeed even while the origin tip keeps moving.
- `verify` confirms that advertisement is present and the object pack is
  restorable (fetch into a throwaway bare — not header-only `list-heads`).
- `restore-plan` compares the bundle tip to `origin/_armature` with network
  git inside the user's clone (clone transport/config applies natively —
  network probes address the named `origin` remote so `remote.origin.*` such
  as `proxy` / `tagOpt` apply; first of multi-valued URLs wins; `--no-tags`
  on every fetch) and per-call `refs/armature-tmp/<run-id>/` staging (live-pid
  lease; never `refs/remotes/origin/*` or user branches), so overlapping runs
  cannot cross-read each other's refs. Prints
  `missing | fast-forward | already-contained | diverge→_armature-recovered`.
  Printed fields are durable only (recovered SHA, bundle path, optional aside
  publish name). An absent `origin/_armature` is `missing` only when
  `git ls-remote --refs` reports no exact `refs/heads/_armature` (structural —
  pattern/suffix peers such as `…/archive/refs/heads/_armature` do not count);
  unreachable origin and every other ls-remote/fetch/resolve/ancestry failure
  stay fail-closed. A recovered tip that is a strict ancestor of current
  `origin/_armature` is `already-contained` (exit 0, no aside — tip already
  in published history). Unrelated tips are
  `diverge→_armature-recovered` (exit 1). It does not apply the publish
  (`--apply` is not in v1). Structured json/agent output for all three verbs
  is exactly one N2 envelope `{count, <payload>[], help[]}` per invocation
  (diverge included: plan help carries escalation; exit 1 via ADR 0020 §7 —
  no second error envelope). Crash leftovers under managed per-run namespaces
  (`refs/armature-tmp/`, `refs/remotes/origin/_armature-run/`,
  `<common-git-dir>/armature-tmp-work/`, aged `.armature-ops-backup-*.bundle`
  temps) are swept at the next run start without deleting a live concurrent
  nonce (pid lease in the common git directory, visible across linked
  worktrees).

Cron or CI may invoke `snapshot`; Armature itself starts no daemon (T1).

**Synopsis:**
`arm ops-backup snapshot|verify|restore-plan`

### ops-backup snapshot

**Synopsis:**
`arm ops-backup snapshot --output <bundle>`

**Flags:**
- `--output string`: Bundle output path (required).

### ops-backup verify

**Synopsis:**
`arm ops-backup verify <bundle>`

### ops-backup restore-plan

**Synopsis:**
`arm ops-backup restore-plan --from <bundle>`

Prints disposition and exits non-zero on diverge (plan envelope + ADR 0020 §7 protocol exit; no second error envelope).

**Flags:**
- `--from string`: Bundle path (required).

---

## ready

Show tasks ready to be claimed. Structured output (`--format json`, `--format agent`, and the non-TTY default) is one Agent Output Contract envelope object on stdout: `{count, issues, help}`. It is never a bare array, never `null`, and never a second JSON value on stderr.

`issues[]` rows include `id`, `type`, `status`, and `title`, plus ready-specific fields already useful to agents (`priority`, `scope`, `parent`, `estimated_complexity`, `requires_confirmation`, `assigned_worker` when set). `outcome` is omitted. `count` equals `len(issues)` and is not capped. Ready-queue rows are `open` issues only.

`--waves` stays on the same envelope. `issues` is still the flat complete list. A `waves` adjunct lists id groups, each inner array one scope-disjoint wave. Rows are not duplicated into the adjunct (N2). Human format is unchanged and does not print waves.

An empty ready queue is still the envelope: `{count: 0, "issues": [], "help": [...]}` with exit 0. `help` names why the queue is empty and still points at `arm show`. When `--parent` or `--assigned-to` filtered the queue to nothing, `help[0]` names that filter instead of blaming blockers or claims. When the empty queue has expired claims and no filter, `help[0]` names the `expired_claims` adjunct.

**Synopsis:**
`arm ready [flags]`

**Flags:**
- `--parent string`: Filter to descendants of this issue ID.
- `--worker string`: Worker ID for assignment-aware sorting.
- `--assigned-to string`: Filter to tasks assigned to this worker ID.
- `--explain`: Diagnose why open tasks are not in the ready queue. Structured output stays on the same envelope: `issues[]` rows are `{id, type, status, title, reason}` for excluded open tasks. Empty diagnosis is `{count: 0, "issues": [], "help": [...]}`. Human format stays `ID: reason` lines.
- `--waves`: Partition ready entries into scope-disjoint waves. Structured output adds a `waves` adjunct of issue-id groups and does not drop or cap `issues`.

**Description:**
The `--waves` flag partitions ready-eligible entries using a greedy first-fit algorithm that respects priority boundaries:
- Priority tier is a hard boundary: items from different priority tiers are never placed in the same wave.
- Within a tier, items are ordered by scope-conflict degree (how many other ready items share scope with them), placing high-conflict items first for better partitioning.
- Ancestor/descendant pairs are excluded from the same wave (e.g., a parent story and its child task cannot be in the same wave).
- Overlap detection uses glob-pattern matching on file scopes.

**Structured output:**
```json
{
  "count": 2,
  "issues": [
    {"id": "TASK-001", "type": "task", "status": "open", "title": "First", "priority": "high", "scope": ["src/a/**"]},
    {"id": "TASK-002", "type": "task", "status": "open", "title": "Second", "priority": "high", "scope": ["src/b/**"]}
  ],
  "waves": [
    ["TASK-001", "TASK-002"]
  ],
  "expired_claims": [],
  "help": [
    "dispatch one wave at a time",
    "arm show <id> for outcome, scope, and acceptance"
  ]
}
```
`waves` is present only when `--waves` is set. Each inner array is a wave of issue ids that can be claimed in parallel without scope conflicts. Full rows stay in `issues`.

**Expired claims:** issues in `claimed` or `in-progress` status whose claim TTL has
lapsed without renewal are never part of the ready queue itself (only `open` issues
are). They are not folded into `issues`.
- Text output: an "Expired claims (TTL lapsed without renewal):" section is always
  printed after the ready list (even when the ready list itself is non-empty).
- `--format json` / `--format agent`: expired claims are an `expired_claims` adjunct
  on the stdout envelope (`id`, `title`, `status`, `claimed_by`, timestamps, TTL).
  Structured stderr is not a results channel for that data. An agent that runs
  `2>/dev/null` still sees them. `help` notes the adjunct when it is non-empty.

---

## ref

Record or withdraw a GitHub issue URL name on an Armature issue.

**Synopsis:**
`arm ref ISSUE URL [--role ROLE]`
`arm ref ISSUE URL --withdraw`

**Description:**
Parses the URL with `ParseGitHubIssueURL` and appends an `external-ref` op.
`--role` is an open label (empty allowed). Recording the same canonical URL and
role while that pair is already the current live name is a no-op at exit 0
(ADR 0018); a repeated no-op still publishes an unpublished local tip.
Withdrawing a URL that is not live is also a no-op. `--role` and `--withdraw`
together are a command error. Replay always appends; the command decides the
no-op before write. Does not fetch host content and does not write to GitHub.

**Flags:**
- `--role string`: Role label for the host name (for example `support` or `engineering`).
- `--withdraw`: Withdraw a live host name.

**Example:**
```bash
arm ref TASK-001 https://github.com/octocat/hello-world/issues/1 --role engineering
arm ref TASK-001 https://github.com/octocat/hello-world/issues/1 --withdraw
```

---

## ref-read

Print the title and body of a live host ref for an issue. With no `--url`,
reads the current live name. With `--url`, that URL must already be live on
the issue. Uses `GITHUB_TOKEN` from the environment. Appends no op and does
not write the host.

Human output is the title, a blank line, and the body. `--format json` prints
a JSON object with `url`, `title`, and `body`.

**Synopsis:**
`arm ref-read [issue-id] [flags]`

**Flags:**
- `--url string`: Live host URL to read (default: current).


---

## render-context

Render assembled context for an issue. When a published live owner exists,
the caller must be that owner (`NOT-CLAIM-OWNER` otherwise). Unheld issues
may still be rendered.

**Synopsis:**
`arm render-context [issue-id] [flags]`

**Flags:**
- `--at string`: Replay context as of this git commit SHA.
- `--budget int`: Token budget (default 4000).
- `--issue string`: Issue ID.
- `--raw`: Skip truncation.

---

## reopen

Reopen a done, blocked, claimed, cancelled, or merged issue.

**Synopsis:**
`arm reopen [issue-id] [flags]`

**Flags:**
- `--issue string`: Issue ID to reopen.

---

## review

Manage conformance reviews for issues.

**Synopsis:**
`arm review [command]`

**Subcommands:**

### review commits

List delivery commits for an issue across all conventional-commit types.

**Synopsis:**
`arm review commits <issue-id> [flags]`

**Flags:**
- `--issue string`: Issue ID (alternative to positional argument).
- `--branch string`: Branch to scan for commits (default `HEAD`).
- `--format string`: Output format.

Structured output (`--format json`, `--format agent`) is `{count, commits, help}`.

**Example:**
```bash
arm review commits TASK-001
arm review commits --issue TASK-001 --format json
```

---

### review prepare

Create a semantic review bundle for an issue from its issue contract and delivery diff.

**Synopsis:**
`arm review prepare [flags]`

**Flags:**
- `--issue string`: Issue ID (required).
- `--base string`: Base git SHA (required).
- `--head string`: Head git SHA (required).
- `--format string`: Output format: `json`, `agent` (default "json").
- `--output string`: Write the ReviewBundle artifact to a file.

Stdout without `--output` is Artifact Output (the ReviewBundle schema, verbatim).
`--output <file>` writes that artifact to disk and prints an agent-facing envelope
`{count, bundles, help}` describing the file.

**Example:**
```bash
arm review prepare --issue TASK-001 --base abc123 --head def456
arm review prepare --issue TASK-001 --base abc123 --head def456 --output bundle.json
```

---

### review schema

Emit the ConformanceAssessment JSON Schema shipped with the binary (so user repos without `docs/schemas` can still author assessments).

**Synopsis:**
`arm review schema [flags]`

**Flags:**
- `--output string`: Output file (default: stdout).

**Example:**
```bash
arm review schema --output conformance-assessment.schema.json
```

---

### review record

Record a semantic conformance assessment for a completed task.

**Synopsis:**
`arm review record [flags]`

**Flags:**
- `--issue string`: Issue ID (required).
- `--assessment string`: Path to assessment JSON file (required).

Structured output (`--format json`, `--format agent`) is `{count, assessments, help}` with `status` `recorded` or `duplicate`.

**Example:**
```bash
# Produce assessment.json when delivery SHAs are known (required input, not legacy):
arm review prepare --issue TASK-001 --base abc123 --head def456 --output bundle.json
arm review schema --output conformance-assessment.schema.json
# Author ConformanceAssessment per that schema (bundle_id + fingerprints from
# bundle; criterion results with citations).
arm review validate --assessment assessment.json --bundle bundle.json
arm review record --issue TASK-001 --assessment assessment.json --bundle bundle.json
```

---

### review validate

Validate a conformance assessment against a review bundle without recording it. Runs the same schema, criterion-ID, fingerprint, coverage, and citation line-bounds checks as `review record`, and prints an auto-fix suggestion for every failure. No ops are appended; `review record` remains the enforcement gate.

**Synopsis:**
`arm review validate [flags]`

**Flags:**
- `--assessment string`: Assessment file path or `-` for stdin (required).
- `--bundle string`: Review bundle file path (required).

**Output:**
- Human: `Assessment is valid`, or `Assessment is invalid:` plus each failure and its suggestion.
- JSON / agent: `{"valid":true}` or `{"valid":false,"failures":[{"message":"...","suggestion":"...","fixable":true}]}`. `fixable` is true when rewriting the assessment can apply the suggestion.

**Exit codes:**
- `0` — assessment is valid.
- `1` — assessment is invalid (advisory; not a Command Failure).

**Example:**
```bash
arm review validate --assessment assessment.json --bundle bundle.json
arm review validate --assessment assessment.json --bundle bundle.json --format json
```

---

## scope-delete

Remove an exact file path from all issue scopes.

**Synopsis:**
`arm scope-delete <path>`

**Example:**
```bash
arm scope-delete cmd/armature/main.go
```

---

## scope-rename

Rename a scope path across all issues using substring matching.

**Synopsis:**
`arm scope-rename <old-path> <new-path>`

**Examples:**
```bash
arm scope-rename cmd/trellis/main.go cmd/armature/main.go
arm scope-rename cmd/trellis cmd/armature
```

---

## stats

Derived metrics from the ops log.

**Synopsis:**
`arm stats [flags]`

**Description:**
The `--cost` view sums recorded token counts into per-story and per-wave
dollar estimates. Counts come from optional `input_tokens` / `output_tokens`
on transition outcome payloads and assessment attestations (G1.1). Zero or
omitted means unset.

Dollars are USD per million tokens. Built-in rates (not a billing guarantee):

- `default` / `claude-sonnet-4-5`: $3.00 input / $15.00 output
- `claude-haiku-4-5`: $1.00 input / $5.00 output
- `claude-opus-4-5`: $15.00 input / $75.00 output
- `gpt-4.1`: $2.00 input / $8.00 output
- `gpt-4.1-mini`: $0.40 input / $1.60 out

Override with `--rates` (JSON `{"models":{"name":{"input_usd_per_mtok":3,"output_usd_per_mtok":15}}}`)
or `.armature/cost-rates.json`. Unlisted models keep built-in rates. Outcome
records resolve model as payload `preferred_model`, then the issue's
`preferred_model`, then `default`. Assessment records use attestation
`model_identity` or `default`; they do not inherit the issue's preferred model.

Waves are greedy first-fit groups of issues that recorded usage and do not share
overlapping scope. Stories roll up descendant usage. Spend uses the same captured
validated op set as snapshot materialization. Idempotent assessment attestations
(same issue and `result_fingerprint`) are counted once.

Without `--cost`, the command prints a hint. Latency and rework analytics are
not implemented yet.

**Flags:**
- `--cost`: Aggregate recorded token counts into dollar estimates.
- `--rates string`: JSON rate table path.

**Example:**
```bash
arm stats --cost
arm stats --cost --format json
arm stats --cost --rates .armature/cost-rates.json
```

---

## show

Show a human-readable summary of one or more issues. Structured output (`--format json`, `--format agent`, and the non-TTY default) is one Agent Output Contract envelope object on stdout: `{count, issues, help}`. It is never a bare issue object and never a top-level array.

`issues[]` is the detail view. A found issue has `count` 1. Several positional IDs share one envelope whose `count` equals the number of issues shown. A missing ID is an error, not an empty envelope. Rows keep the existing issue fields (`id`, `type`, `status`, `title`, plus outcome, scope, notes, `branch`, `base`, `tip`, `pr`, `derived` when `RollupStatusBefore` is set, and the rest of the detail schema).

Large text fields (`outcome`, `definition_of_done`) are truncated by default at 512 bytes. Truncation keeps a prefix, states the total size in a `truncated` adjunct (`field`, `shown_bytes`, `total_bytes`), and puts `--full` in `help[0]`. `--full` returns complete fields and omits the adjunct. `--full` is offered in `help` only when truncation actually happened.

`--field` stays a scalar extractor (N1.5). Even with `--format json` or `--format agent`, stdout is the requested values as plain text, one per line, never the envelope. Command substitution such as `$(arm show ID --field claimed_by)` captures a bare value.

Human TTY output still uses `RenderIssue` plus a `Spend-to-date` line. Structured and `--field` output do not load spend.

**Synopsis:**
`arm show [issue-id ...] [flags]`

**Flags:**
- `--field string`: Extract field values as plain text, one per line (e.g. `status` or `status,outcome,title`). Never an envelope.
- `--full`: Return complete large text fields in structured output.
- `--issue string`: Issue ID to show.

**Structured output:**
```json
{
  "count": 1,
  "issues": [
    {"id": "TASK-001", "type": "task", "status": "open", "title": "Example"}
  ],
  "help": [
    "arm show <id> --field <name> extracts a scalar value, never an envelope"
  ]
}
```

Coordinator remedia-cycle recovery reads notes from `.issues[0].notes`, not a top-level `.notes` parser.

---

## sources

Manage external knowledge sources.

**Synopsis:**
`arm sources [command]`

**Subcommands:**

### sources accept-citation

Accept a citation for an issue with a recorded rationale.

**Synopsis:**
`arm sources accept-citation [issue-id] [flags]`

**Flags:**
- `--ci`: Bypass interactive prompt (non-interactive/CI mode).
- `--issue string`: Issue ID to accept citation for (repeatable).
- `--rationale string`: Rationale for accepting the citation (>=3 words).
- `--force`: Skip confirmation prompt and proceed (alias for --ci).

**Example:**
```bash
arm sources accept-citation E5-S4-T3 --rationale "Documentation is complete and reviewed."
```

---

### sources add

Add a new source to the manifest.

**Synopsis:**
`arm sources add [flags]`

**Flags:**
- `--url string`: URL or path of the source (required).
- `--type string`: Provider type: filesystem, confluence, sharepoint (required).
- `--title string`: Optional title for the source.

**Example:**
```bash
arm sources add --url "https://example.com/docs" --type filesystem
```

---

### sources link

Link one or more issues to a source entry in the manifest.

**Synopsis:**
`arm sources link [issue-id] [flags]`

**Flags:**
- `--issue string`: Issue ID to link (repeatable).
- `--source-id string`: UUID of the source entry in the manifest (required).

**Example:**
```bash
arm sources link TASK-001 --source-id abc-def-123
```

---

### sources stale-review

Review sources whose cached content has changed since last sync.

**Synopsis:**
`arm sources stale-review [flags]`

**Description:**
Detects sources with changed fingerprints and presents an interactive review for confirming or flagging changes.

---

### sources sync

Fetch and cache content for all sources.

**Synopsis:**
`arm sources sync`

---

### sources verify

Verify cached content matches stored fingerprints.

**Synopsis:**
`arm sources verify`

---

## land

Apply the stored promotion result for GitHub PR `N` after merge (ADR 0026 N1).

**Synopsis:**
`arm land --pr <N> [--dry-run]`

**Description:**
Fetches `refs/pull/N/head` so the delivery tip remains reachable after a squash
(R1). Selects done leaves whose tip is that pull head (or an ancestor of it),
runs the same ADR 0022 matcher as `arm sync` / `arm merged`, and appends
`merged` with the matched squash SHA when done + attestation are already
stored. `--dry-run` writes nothing (early warning before merge, or after
merge when every scoped leaf is already `merged` — empty sync envelope, no
new ops). Idempotent: a second apply is a no-op. The post-merge GitHub
Action and scheduled sweep call this verb; they publish `_armature` only
via `arm push-ops`. On `missing-assessment` or `check-failed`, jidoka arms
a tree-scoped promotion stop and opens exactly one andon GitHub issue (PR,
ID, failing step). A repeated failure kind opens a dogfood finding instead
of a second andon. Host operator settings after N1 lands stay human-owned (do not flip settings from a PR).

**Flags:**
- `--pr string`: PR number (required). Digits, `#N`, or a GitHub pull URL.
- `--dry-run`: Classify without writing ops, promotion-check records, delivery-ref deletes, or worktree removals. Does not trip jidoka.

**Output:** the same ADR 0017 sync envelope (`count`, `issues[]`, `help[]`).

**Exit:**
- 0 when no scoped leaf is `missing-assessment` or `check-failed`.
- 1 when a delivery is on the target and the assessment is missing, or a recorded delivery cannot be checked (after arming jidoka when applicable).
- `LAND-1` Command Failure when PR parse, pull-head fetch, or snapshot/ops load/persist fails.

## sync

Classify every done leaf with the same promotion check as `arm merged`. A pass appends `merged` (and deletes the delivery ref / bound worktree). `--dry-run` writes nothing. The post-merge hook calls the same function, prints the same envelope, and exits 0.

**Synopsis:**
`arm sync [flags]`

**Flags:**
- `--into string`: Override the integration branch for every leaf. Default: each issue's recorded `integration_branch`, else config `integration_branch` (`main`). A missing `--into` ref is classified per leaf that has a delivery record (`kind=check-failed`) and fails the command; a snapshot/ops load failure is `SYNC-1` and replaces the envelope.
- `--dry-run`: Classify without writing ops, promotion-check records, delivery-ref deletes, or worktree removals. Same exit rule as a live run.

**Output:** an ADR 0017 envelope even when the exit code is non-zero:

```json
{"count":1,"issues":[{"id":"TASK-001","type":"task","status":"done","title":"Landed without assessment","kind":"missing-assessment","next_action":"arm review record --issue TASK-001 --assessment <assessment.json> --bundle <bundle.json>"}],"help":["arm review record --issue TASK-001 --assessment <assessment.json> --bundle <bundle.json>"]}
```

`help[0]` is the most actionable `arm` command with the issue id filled in. Each blocked row carries that row's command in `next_action`.

**Exit:**
- 0 when no leaf is `missing-assessment` or `check-failed`. A legacy `done` with no delivery record is listed (`kind=legacy`) and does not fail.
- 1 when a delivery is on the target and the assessment is missing, or a recorded delivery cannot be checked.
- `SYNC-1` Command Failure when snapshot/ops load (or persist) fails; that replaces the envelope.

---

## transition

Transition an issue to a new status. When the issue is `claimed` or
`in-progress`, the caller must be the published `Owner` (`NOT-CLAIM-OWNER`
otherwise; a loser cannot `--to done`). Doctor and unassign stay privileged.

**Synopsis:**
`arm transition [issue-id] [flags]`

**Flags:**
- `--branch string`: Feature branch name.
- `--issue string`: Issue ID.
- `--outcome string`: Outcome description.
- `--pr string`: PR number.
- `--to string`: Target status.
- `--base string`: Delivery base SHA. With `--tip`, writes the same snapshot as `arm delivery record`.
- `--tip string`: Delivery tip SHA.
- `--skip-delivery-gate`: Skip the delivery gate check only when transitioning to `done`; it is rejected for other states. The transition op records `Payload.SkippedDeliveryGate` (`skipped_delivery_gate` in the op log) as the audit flag. Supply `--outcome` with the reason for the override. See [Delivery Gate](use-cases.md#the-delivery-gate). `--skip-delivery-gate` and `--force` do not skip the delivery snapshot.

When `--to done` runs from a bound worktree, Armature records `branch`, `base`,
`tip`, and `integration_branch` and writes `refs/armature/deliveries/ISSUE-ID`
at the tip. Without a worktree (and without `--base`/`--tip`) the command exits
`TRANSITION-1` with next_actions naming
`arm delivery record --issue TASK-001 --base abc123 --tip def456`
(SHAs are placeholders in the live recovery argv).

`--to merged` is refused (`TRANSITION-1`) with `next_actions` naming
`arm merged --issue <id>`.

**Example:**
```bash
arm transition TASK-001 --to in-progress --branch feature/login
```

---

## tui

Interactive kanban board with auto-refresh.

**Synopsis:**
`arm tui [flags]`

---

## unassign

Remove worker assignment from an issue.

**Synopsis:**
`arm unassign [issue-id] [flags]`

**Flags:**
- `--issue string`: Issue ID to unassign.

---

## unlink

Remove a dependency link between issues.

**Synopsis:**
`arm unlink [flags]`

**Flags:**
- `--source string`: Source issue ID.
- `--dep string`: Dependency issue ID.
- `--override-validate`: Human escape hatch. Write the unlink despite introduced Graph Findings. Requires `--reason` and a controlling terminal. Records `skipped_validate_gate`. Never green.
- `--reason string`: Recorded reason for `--override-validate`.

---

## validate

Validate the issue graph and documentation.

**Synopsis:**
`arm validate [flags]`

Validation is **strict by default**: warnings fail the run, a green run prints a
single summary line (`OK: no issues found` plus coverage when present), and any
error or (under `--strict`) warning exits non-zero. Findings stay in their
native buckets: JSON `warnings` still lists W-codes when strict. Structured
output is `{count, findings, help}` with `errors`, `warnings`, and `infos` as
adjuncts. Snapshot/materialization warnings (rejected or malformed ops) are
included in `findings` and `warnings` so `count: 0` cannot mean a clean graph
when ops were excluded; default-strict validate fails in that case. `--ci` is the
CI alias for the same fail-closed contract (`make validate-graph`); it is not
part of the per-task `make check` publish gate. `--ci --strict=false` is
rejected as contradictory. There are no waivers and no scoping flags; the
whole graph is validated or not at all. Rules that fire on intentional
states are fixed or deleted.

**Subcommands:**

**Flags:**
- `--ci`: Exit non-zero if errors or (implied) warnings found. Used by CI / `make validate-graph`. Contradicts `--strict=false`.
- `--strict`: Treat warnings as failures (default `true`; pass `--strict=false` to keep warnings as warnings and print INFOs).
- `--quiet`: Suppress INFO lines on a failing run.

**Validation Codes:**
See [Validation & Doctor Codes Reference](./validation-codes.md) for complete documentation of all error codes and warnings.

---

### validate doc-examples

Validate typed JSON examples in canonical documentation.

**Synopsis:**
`arm validate doc-examples [flags]`

**Flags:**
- `--repo string`: Repository root (default ".").

**Description:**
Hidden command used by `make check` to validate JSON examples in documentation are well-typed and valid.

---

## version

Print `arm` version. Root `--version`, `-v`, and `-V` are the same query.

Human format prints the existing bare line `arm version <string>` and exits 0 when `--format human` is explicit, or when the invocation is an interactive TTY default.

Structured format (`--format json`, `--format agent`, `--non-interactive` implying structured unless `--format human` is explicit, or a non-TTY default) is one Agent Output Contract envelope `{count, versions, help}` with `count` 1 and a single row whose `version` member is the version string.

**Synopsis:**
`arm version`

**Structured output:**
```json
{
  "count": 1,
  "versions": [{"version": "dev"}],
  "help": ["arm version reports the build identity of this binary"]
}
```

---

## worker-init

Generate or check worker identity. Writes a worktree-scoped `armature.worker-id`
(never copies a baked clone-level id). `--id` must match `^[a-z0-9_-]{1,64}$`.
A published `ops/<id>.log` is `WORKER-ID-IN-USE` unless `--reuse`.

**Synopsis:**
`arm worker-init [flags]`

**Flags:**
- `--check`: Verify existing worker ID without modifying state.
- `--id string`: Worker id to write; omit to generate a UUID.
- `--reuse`: Allow `--id` that already has a published log.
- `--repo string`: Repository path (default: current directory).

---

## workers

Show worker activity status.

**Synopsis:**
`arm workers [flags]`

Structured output (`--format json`, `--format agent`, or `--json`) is one Agent
Output Contract envelope `{count, workers, help}`. It is never JSONL.

Statuses: `active` (live claim), `stale` (expired claim), `idle` (no live claim,
last op within `2 × default_ttl`), `inactive` (no last op, or last op beyond
that window).

**Flags:**
- `--json`: Output as JSON envelope (legacy alias of `--format json`).

---

## worktree

Manage managed worktrees and reconcile them against claim state.

**Synopsis:**
`arm worktree [command]`

**Subcommands:**

### worktree list

List managed worktrees classified as bound, orphan, ghost, gc-ready, unrecognized, or ambiguous.

Structured output is `{count, worktrees, help}` with class buckets as adjuncts (`bound`, `orphans`, `ghosts`, `gc_ready`, `unrecognized`, `ambiguous`).

### worktree gc

Remove worktrees for merged or cancelled issues. `--dry-run` previews removals.

Structured output is `{count, worktrees, help}` with each row's `action` set to `removed`, `would_remove`, `skipped`, `failed`, or `ambiguous`.

---

## Environment Variables

### ARM_LOG_SLOT

**Type:** string

**Behavior:**
Appends `~<slot>` to the worker UUID, forming the log filename. For example, a worker with UUID `abc123` and `ARM_LOG_SLOT=2` writes to `ops/abc123~2.log` instead of `ops/abc123.log`.

**Purpose:**
Enables parallel agent dispatch while preserving the single-writer-per-log invariant (MRDT). Each concurrent process must have a distinct slot to avoid log conflicts when multiple workers with the same identity run simultaneously.

**Usage:**
Export before invoking any `arm` command:

```bash
export ARM_LOG_SLOT=<n>
# See the concrete, copyable examples above for command syntax.
```
