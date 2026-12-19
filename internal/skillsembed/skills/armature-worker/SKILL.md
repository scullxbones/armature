---
name: armature-worker
description: >
  Minimal worker path for an armature-managed repository: ready, claim a
  worktree, commit, mark done, then merge and promote. Requires arm on PATH.
compatibility: Designed for Claude Code and Gemini CLI. Requires arm on PATH.
---

# Armature worker

If `arm` is not found, stop and resolve this before proceeding.

Work one claimed issue in its bound worktree. `done` is not `merged`.

## Path

1. Confirm identity and pick work.

```bash
arm worker-init --check || arm worker-init
arm ready --format agent --non-interactive
```

2. Claim into a worktree and enter it.

```bash
arm claim --issue ISSUE-ID --worktree
cd .worktrees/ISSUE-ID
```

3. Implement only the issue scope. Commit with a conventional subject:

```bash
git add -A
git commit -m "feat(ISSUE-ID): short summary"
```

The delivery gate requires a clean tree. Paths ignored by a tracked
`.gitignore` (for example `.pytest_cache/`) do not count as dirt.

4. Mark the issue done from inside the claim worktree. Do not pass `--force`
on this happy path.

```bash
arm transition --issue ISSUE-ID --to done --outcome "what landed and how it was verified"
```

If the command warns that the tip is not on `main`, the issue is `done` on
its branch only.

5. Merge the task branch into the integration branch, then promote.

```bash
git checkout main
git merge task/ISSUE-ID
arm merged --issue ISSUE-ID
```

`arm merged` succeeds once the delivery commit is on the integration branch.
It refuses while the tip is still off that branch. After promotion the issue
status is `merged`.

## Stop conditions

- Stay inside the claimed worktree until `arm transition --to done` succeeds.
- Do not treat `done` as finished integration.
- If `arm doctor` or `arm list` reports a done tip that is not on `main`,
  merge and run `arm merged --issue ISSUE-ID`.
