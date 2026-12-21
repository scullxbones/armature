# Why we're archiving Armature

*December 2026 · March–December project retrospective*

Four agents started the same task. All four wrote a configuration resolver. Three threw their work away. Only one implementation made it into the git history.

That happened in our third Flash baseline run. It was exactly the problem we built Armature to prevent. Then we looked at **when working software reached the main branch**. Across four Flash runs, the median time to a passing push was about 616 seconds with a Markdown checklist and 643 with Armature. On Astra, the baseline workers avoided duplicate implementation altogether and delivered sooner in every comparison.

**We're ending active development.** For the work we set out to improve, we couldn't show that asking every worker to operate Armature paid for itself. We're preserving the repository, the evidence behind the decision, and a [retrospective for the next project](docs/retrospective.md).

## What we built

We started Armature in March as Trellis. The intended user was [one person running several coding agents on a real repository](docs/design/strategy-memo.md). An agent could disappear, a fresh session could forget a decision, and a worker could say “done” while the fix sat on a branch nobody would merge. We wanted that person to be able to walk away and later answer three questions.

- What work can safely start?
- Which requirements and decisions explain this change?
- What actually reached the integration branch, and what evidence supports it?

We built a Go CLI called `arm`. Each worker wrote its own append-only log in git. Replaying the logs produced the current task graph. Separate logs avoided concurrent edits to one tracking file. Workers could still race for a claim or edit the same code, so Armature also tracked ownership, dependencies, scope and worktrees.

A planner could turn a specification into a validated graph of tasks with source references. A worker could claim ready work, render context, record decisions, run checks and report completion. A reviewer could tie acceptance criteria to lines in a diff. The promotion code could match a recorded delivery to a commit on the target branch, even after a squash. We also built harness integrations, diagnostic commands and recovery procedures for when those pieces disagreed.

That last sentence describes a growing share of the project. Every new guarantee gave us another state a worker could get stuck in and another recovery path to maintain.

## How we tested it

We compared two revisions in Amp on small, well-specified greenfield Python projects. Both sides received requirements and a task breakdown. The baseline generally used git and a shared `TASKS.md`. In at least one first-round run, workers had to reconstruct a missing checklist. We tested DeepSeek V4.1 Flash and GPT-6.3 Astra, with Flash carrying most of the repetitions. We excluded pilots and superseded runs.

### Round 1 · [Full workflow](https://github.com/scullxbones/armature/tree/9fe675b2b8cfeaadd268440140e660496c457aaa)

We kept 35 runs across solo implementation, three-worker implementation and maintenance across fresh sessions. In the loose condition the repository advertised Armature. In the strict condition the prompt required workers to follow its workflow. Some loose workers barely used it.

| Outcome | Baseline | Loose | Strict |
|---|---:|---:|---:|
| Solo and parallel implementation, hidden tests | 48/48 | 48/48 | 48/48 |
| Flash maintenance on main, median | 6/6 | 5/6 | 3/6 |
| Flash knowledge quiz, every run | 10/10 | 10/10 | 10/10 |
| Flash solo tokens relative to baseline, median | 1× | 0.9× | 4.1× |
| Flash parallel tokens relative to baseline, median | 1× | 1.5× | 1.8× |
| Flash maintenance tokens relative to baseline, median | 1× | 1.2× | 7.7× |

The implementation tasks left no room to improve the final score. The maintenance failures taught us more. All three strict workers produced fixes that respected both disputed conventions. Two left their fixes on task branches. Earlier prompts explicitly required integration. The maintenance prompt omitted that instruction, the strict workflow ended at `done`, and the grader inspected main. We had measured a missing handoff and initially called it forgetting.

We also retracted two findings. Walking first-parent history removed the supposed main-line regressions. A commit claiming to implement two reports actually changed validation and storage. Its subject had led us to count duplicate work. And some green verification records said “no tests ran,” so this round couldn't establish the benefit of the gates.

### Round 2 · [Thin worker workflow](https://github.com/scullxbones/armature/tree/1badb318e89e3ed635162fcd26b9dd47ec5f2a79)

We reduced the worker instructions, fixed worktree and empty-test friction, and added warnings for completed work still off main. Four workers tackled 16 tasks sharing files and interfaces. We ran four repetitions per condition on Flash and three on Astra.

| Median or total as indicated | Flash baseline | Flash Armature | Astra baseline | Astra Armature |
|---|---:|---:|---:|---:|
| First passing push, median | 616 s | 643 s | 153 s | 227 s |
| Last worker exit, median | 940 s | 803 s | 163 s | 232 s |
| Total tokens per run, median | 17.59M | 19.45M | 5.41M | 7.37M |
| Tasks with competing implementation commits or attempts, summed | 8 | 1 | 0 | 0 |
| Hidden tests passed in every run | 42/42 | 42/42 | 42/42 | 42/42 |

The [14-run ledger](docs/evals/s2-runs.csv) separates the original measurements from our later reconstruction. Three findings changed our interpretation.

**A claim race and a discarded implementation cost different amounts.** The official metric counted 41 baseline events and four with Armature. It added task IDs seen from multiple workers to conflict outputs. One incident could produce several events. All nine Astra baseline conflict outputs involved the checklist. Workers typically abandoned a losing claim and picked something else within seconds. Flash sometimes wrote substantial competing code. Even the 8-to-1 count above misses work discarded before a commit, including the four resolvers in the opening example.

**When the workers stop matters separately from when the code lands.** In Flash repetition four the baseline pushed a passing commit at about 556 seconds, then continued checking its work until 882 seconds. Armature pushed at 573 seconds and finished at 599. The original measure gave Armature a 283-second advantage. The passing code arrived about 17 seconds earlier on the baseline. Extra verification can have value. The acceptance scores couldn't distinguish it here.

**Token volume alone can't tell us the bill.** Astra used 36% more tokens at the median with Armature. Across its three runs per condition, cache reads accounted for 5,367,923 of the 5,377,716 extra tokens. We don't have comparable provider charges. The additional elapsed time is much clearer.

## Why we stopped

We had agreed in advance to require a clear improvement, a median token ratio no higher than 1.4, reliable use without bypasses, and clean delivery. The thinner workflow cleared the token threshold and left no orphaned completed tasks. Two Flash runs still used bypasses. The measured coordination gain missed our decision rule.

That rule had a flaw. We required the median gain to exceed the larger observed range. The worst Flash baseline run widened that range enough to make a win harder to demonstrate. We honored the investment decision while revisiting the evidence. **Even crediting Armature with a real reduction in duplicated work, we didn't see a consistent improvement in delivery.** That's the reason to stop.

This is consistent with one reading of the Bitter Lesson. A capable model used ordinary tools to establish ownership, detect a lost race and recover cheaply. The cost of teaching every worker our protocol remained. Two different model families on a small benchmark cannot establish a trend over time. We also supplied the plan, ran fast checks, and never measured how much human attention the system saved. The experiments tell us little about planning, months of maintenance, slow builds or audit work across independent teams.

Those limits leave interesting questions. They don't give us a reason to keep spending months on them. We'd reconsider if an ordinary project repeatedly lost expensive work, required manual delivery reconciliation, or left someone unable to explain a consequential change. We'd start with that incident and the smallest intervention we could measure.

## Evidence and corrections

In the ledger, `push_result_s` is the time to the first passing push and `wall_seconds` is the time through worker exit. In `commit_stage_overlaps`, `A1 w234` means workers 2, 3 and 4 attempted implementation commits for A1. A blank means no such overlap was found. The ledger comes from saved worker exports, usage records and first-parent grades. For each run we matched the first commit later graded 42/42 to the worker command that successfully pushed it to main. The recorded result time is an estimate relative to worker launch. The workers didn't see the hidden score. This measure and the distinction between tracking and implementation are retrospective. No benchmark was rerun for the audit.

We checked all 56 main-run worker exports and 343 first-parent grade records. We found no drops on that history. One Flash baseline worker in repetition two read a controller summary describing the comparison. Removing that pair leaves median first passing pushes of 556 seconds for baseline and 573 for Armature. Raw git object stores were withheld during redaction and some discarded commits were unrecoverable. The published ledger omits private transcripts, personal identifiers and access material.

The [engineering retrospective](docs/retrospective.md) records what we'll reuse, what we'll do differently, and how we'll decide when to stop next time.
