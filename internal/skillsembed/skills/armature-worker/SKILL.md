---
name: armature-worker
description: >
  Minimal worker path for an armature-managed repository: ready, claim a
  worktree, commit, mark done, then merge and promote. Requires arm on PATH.
compatibility: Designed for Claude Code and Gemini CLI. Requires arm on PATH.
---

# Armature worker

If `arm` is not found, stop and resolve this before proceeding.

Work one claimed issue in its bound worktree. Stay on that worktree until
the issue is `done`. `done` is not `merged`: a finished tip can still sit
off `main` until it is merged and promoted.

## Path

1. Confirm identity and pick work.

```bash
arm worker-init --check || arm worker-init
arm ready --format agent --non-interactive
```

`--check` keeps the existing worker id. Use the ready queue to choose one
issue. Do not start a second issue while the first is still claimed.

2. Claim into a worktree and enter it.

```bash
arm claim --issue ISSUE-ID --worktree
cd .worktrees/ISSUE-ID
```

The claim worktree is on branch `task/ISSUE-ID`. The primary checkout often
stays on `main`. Run later commands from inside the claim worktree so the
done-branch check sees `task/ISSUE-ID` rather than `main`.

3. Implement only the issue scope. Commit with a conventional subject:

```bash
git add -A
git commit -m "feat(ISSUE-ID): short summary"
```

The delivery gate requires a clean tree and a commit whose subject names
the issue. Paths ignored by a tracked `.gitignore` (for example
`.pytest_cache/`) do not count as dirt. Untracked files that are not
ignored, and dirty tracked files, still fail the gate. Commit or remove
those paths before transitioning.

4. Mark the issue done from inside the claim worktree. Do not pass `--force`
on this happy path.

```bash
arm transition --issue ISSUE-ID --to done --outcome "what landed and how it was verified"
```

Use a concrete outcome. If the command warns that the tip is not on
`main`, the issue is `done` on its branch only. That warning is expected
until the delivery is merged.

5. Merge the task branch into the integration branch, then promote.

```bash
git checkout main
git merge task/ISSUE-ID
arm merged --issue ISSUE-ID
```

`arm merged` succeeds once the delivery commit is on the integration
branch. It does not require a recorded review assessment. It refuses while
the tip is still off that branch. After promotion the issue status is
`merged`.

## Stop conditions

- Stay inside the claimed worktree until `arm transition --to done` succeeds.
- Do not treat `done` as finished integration.
- If `arm doctor` reports D15, or `arm list` / `arm show` warn that a done
  tip is not on `main`, merge the tip and run `arm merged --issue ISSUE-ID`.
- If `arm merged` refuses because the delivery is not on the integration
  branch, merge first and retry. Do not invent a review step to unblock it.
