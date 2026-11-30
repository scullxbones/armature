# Armature — Agent Setup

Armature is a git-native work orchestration system: state is append-only ops materialized into task state under `.armature/`, with no external DB or server.

Go project. Build with `make`, not raw `go build`. Writing python tools is a last resort. Instead use standard tools like LSP, Read, Edit, Write, Grep, Glob before Bash. When using bash use `jq` for JSON, and `rg` instead of grep. To check command success when redirecting output, use standard bash conditional printing instead, e.g. `make check > log.txt 2>&1 && echo "STATUS_SUCCESS" || echo "STATUS_FAILED"`

## Constitution

**Version:** 2 — ratified by ADR 0009; T1 amended by ADR 0024. Amendments require a new ADR; wording-only fixes don't. See `docs/adr/0009-ratify-the-armature-constitution.md`, `docs/adr/0024-arm-mcp-stdio-session-is-not-t1.md`, and the full text in `CONSTITUTION.md`.

**Invariants** (we will / we will never):
- **I1 — Git-native.** All state lives in git. No database, no server, no daemon.
- **I2 — Append-only.** History is never rewritten.
- **I3 — Merge-conflict-free by construction.** Each worker writes exclusively to its own log file.
- **I4 — Agents are the primary users.** Defaults, docs, and UX optimize for agent consumption first.
- **I5 — Deterministic gates decide.** LLM judgment is advisory only, never an automated merge decision.
- **I6 — `done` ≠ `merged`.** Self-reported completion and confirmed-on-main are distinct states.
- **I7 — Humans are accountable.** Armature, harnesses, and LLMs are tools; humans own the outcome. Accountability never transfers to the system, however reliably it functions.

**Non-goals:** not a CI system (N1); not an agent framework (N2); not a chat bus (N3); not a merge authority (N4); not a human-first PM suite (N5).

**Tripwires** — dies on contact, cite don't re-argue: needs a long-running process (T1; amended by ADR 0024 — one exemption: harness-spawned `arm mcp` stdio session, no socket, in-process `arm` tool calls, exits on stdin EOF or signal); rewrites history (T2); syncs bidirectionally with a mutable remote (T3).

## First-time setup

```bash
make install                                 # build → ~/.local/bin/arm
arm bootstrap                                # init repo + deploy skills to .claude/skills/, .gemini/skills/, .codex/skills/
arm worker-init --check || arm worker-init   # register worker identity once per clone (don't rerun without --check)
```

## Details

- [Workflow & operating model](docs/agents/workflow.md)
- [Quality gates — TDD, `make check`, coverage/mutation thresholds](docs/agents/quality-gates.md). PR coverage quotes come from the head SHA's `coverage-check.log`. Editing the PR body reruns quote-only `check-core` on that same SHA (the required check). An empty retrigger commit does not belong in the flow. The internal 86% floor is unchanged.
- [Dogfood findings capture](docs/agents/dogfood-findings.md)
- [Repo-local skills](docs/agents/skills.md) — `.agents/skills` is canonical; `.cursor/skills` entries are symlinks.

## Enforced agent rules

| Mistake class | What fails |
|---|---|
| Second decoder of `sources/manifest.json` (typed `sourceEntry` copies or `json.RawMessage` entries; PRs #333 and #362) | `scripts/repoguard` (`make lint` / `make check`). Decode with `sources.Manifest.Unmarshal` or `sources.ReadManifest`, then pass `validate.KnownSources` / `validate.UnreadableSources`. |
| Hard-coded 40-hex-only git object-id pattern (misses SHA-256 64-hex; ADR 0025 / PV-70) | `scripts/repoguard -check object-id` (`make lint` / `make check`). Use `internal/gitoid.Valid` (equals `gitoid.PatternLower`: lowercase 40\|64 hex). |
| Ad hoc remote-network git (`fetch`, `push`, `ls-remote`, `pull`, `clone` against a named remote or remote URL) outside `networkCmd` | `scripts/repoguard -check git-network` (`make lint` / `make check`). Build the child with `Client.networkCmd` (deadline, process-group cancel, named-remote transport). A local bundle or bare path needs its own `gitnetallow` site, not a file-wide exemption. |
| Error-discard helper (`swallowErr`, `swallowClose`, or any function whose only effect is dropping an `error` parameter or a call's error) | `scripts/repoguard -check err-swallow` (`make lint` / `make check`). Discard at the call: `_ = call() //nolint:errcheck // <why this site ignores the error>`. |

## Canonical references

- `docs/conventions.md` — test naming, commit format, branch naming conventions (required reading for workers)
- `docs/commands.md` — CLI surface
- `docs/harness-hook.md` — harness integration
- `docs/design/architecture.md` — architecture and repo model
- `CONTEXT.md` — domain glossary
- `docs/schemas/` and `docs/json-schema-examples.md` — JSON schemas (plan, review-bundle, conformance-assessment) and worked examples
