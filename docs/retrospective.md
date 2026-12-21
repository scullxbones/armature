# What we'll take from Armature

*A retrospective for the next project, December 2026*

The most useful question we asked in nine months was also one of the cheapest. **What happens if we take Armature away?** We asked it seriously in December. We should have asked it in March, then again whenever the models or the way we deployed them changed.

The [postmortem](../POSTMORTEM.md) explains the archive decision. This is the part to read before starting another project with agents.

## What went well

### We kept enough evidence to change our minds

We wrote decisions down when the alternatives were still live. We captured problems encountered while using Armature to build itself, including [techniques that worked](dogfood/findings/themes/effective-patterns/README.md). We kept the original evaluation verdicts when later checks overturned parts of them. That made it possible to tell a bad diagnosis from a bad outcome.

One example was a worker that knew the right convention, wrote the right code and left it on the wrong branch. The commit, task record, prompt and graded tree let us separate those facts. A final score and an agent summary would have lost the distinction.

**Repeat this cheaply.** For a surprising failure, save the input, expected outcome, observed artifact and one way to inspect it. Record the decision that follows, the alternative we rejected and the observation that would reverse it. Keep the original finding when correcting it.

### We gave different people and tools different jobs

In the evaluations, one agent helped design the experiment, another executed it, and a later review checked the evidence against the conclusions. The most productive reviews compared specific artifacts. Reading the actual diff overturned the duplicate-report claim. Reading the worker prompt explained the maintenance failure. Reading push outputs changed the timing result.

On implementation work, parallel changes were useful where ownership was clear. When findings touched the same build machinery, a single integrator could handle them in sequence. The useful distinction was whether two changes could be verified and landed independently.

**Repeat this cheaply.** Ask a reviewer to find a counterexample to a specific claim. Give them the diff, acceptance criteria and reproduction steps. Use independent workers when the changes are separable. Give one person or agent responsibility for the final integrated result. A human still decides whether the outcome is acceptable.

### We made stopping a legitimate result

We defined what would justify more investment before seeing the numbers. We gave the strongest surviving idea a smaller second trial. The trial exposed a real coordination benefit and still left us free to stop. Keeping the original verdict separate from later analysis made it possible to criticize our method without moving the target.

## Where we spent too much

### We optimized the machinery before measuring the job

A new feature created more states. Those states needed diagnostics, recovery commands, schema rules, documentation, compatibility tests and instructions for each harness. Each individual addition could be defended with an example from our own repository. Together they consumed months before we knew how often an ordinary project needed any of it.

Our own use gave us excellent evidence about the cost of operating Armature. It gave us much weaker evidence about the cost of living without it. A worker who can't publish a coordination log has a real problem. Removing the requirement to publish the log also removes that problem.

For the next project, tag each finding with one question. **Would this incident still exist if we removed our tool?** If yes, record the user's loss. If no, count it against the cost of owning the tool. Try deleting the troublesome step before adding another recovery mechanism.

### We let the ability to finish work decide what to start

Once agents could take a well-described issue through implementation and review, it was easy to turn every rough edge into a task. A detailed plan made the next improvement feel inevitable. The person deciding what to build still had to read the results, own the new behavior and decide when the project was good enough.

Give a change a stopping condition before handing it to an agent. For example, “A worker can retry a failed delivery without losing the original evidence.” Ask the agent to report adjacent improvements separately. Leave those suggestions out of the active queue until a real use case earns them a place. Reserve careful engineering for failures that lose work, corrupt evidence or mislead the operator. Let harmless inconvenience stay inconvenient for a while.

### We sometimes rewarded a metric twice

[ADR 0015](adr/0015-recalibrate-mutation-and-coverage-gates.md) compared statement coverage with mutant coverage. Different denominators made the thresholds look very different, yet both drew much of their signal from the same execution profile. Mutation efficacy answered another useful question about whether tests actually detect changes.

For every expensive check, name a defect it can catch that a cheaper check misses. Keep a small failing example. Run the check close to the decision it protects. If two checks keep reporting the same failure, measure their incremental value before ratcheting either threshold.

### We designed for an operator who disappeared

Earlier delivery fixes assumed a local agent would record the merge. Cloud workers and an API-driven merger changed who was present after integration. The [November scope decision](https://github.com/scullxbones/armature/blob/1badb318e89e3ed635162fcd26b9dd47ec5f2a79/docs/adr/0026-armature-1-0-scope-keep-kill-defer.md) records that failure after a review of 178 findings. Repeating the instruction more clearly could never make an absent worker run it.

Before automating a handoff, draw one real delivery from request to deployed or merged result. At each step identify who is still running, what they can read and write, and which artifact proves success. Then remove the originating worker from the picture. If nobody can finish or safely retry the handoff, fix ownership first.

### We learned too late which baseline to beat

Our greenfield tasks had clear requirements, prewritten dependencies and cheap tests. The exercise was good at finding workflow friction. It had little ability to measure the burden on a human coordinating an unfamiliar codebase. We also made the baseline maintain a shared file, which created some of the very contention we counted.

Start with what we'd really do tomorrow. Let the current harness organize work from a specification. If the question is narrower, give both sides the same plan and say explicitly which part is being isolated. Save a run with no intervention before adding a feature. Measure elapsed time to an accepted artifact, human interventions, rework and actual charges where available. Count conflicts and tool calls to explain those outcomes.

## Concepts worth reusing

These are design patterns to borrow when a problem recurs. None needs a new library today.

| When this happens | What to borrow | Where to look |
|---|---|---|
| A worker reports completion but the recipient can't find the change | Record the base, tip and target. Verify reachability or a matching delivered patch, including squash merges. Keep completion and integration separate. | [Recorded delivery](adr/0022-promotion-is-a-recorded-delivery.md) and [matcher](../internal/promotion/plan.go) |
| A retry might erase a correction | Compare the meaningful payload. An identical retry can succeed without a second write. A changed explanation deserves a new record. | [Payload-keyed idempotency](adr/0018-payload-keyed-op-idempotency.md) |
| One worker's draft breaks unrelated work | Reject newly introduced violations at write time. Validate the whole plan when releasing it and the integrated result when landing it. | [Three-door validation](adr/0016-three-door-validation.md) |
| An agent keeps repeating a failed command | Return a stable error code, the cause and a concrete recovery action. Test the suggested action against the same rules as the original command. | [Error contract](adr/0020-agent-error-contract.md) and [output contract](adr/0017-agent-output-contract.md) |
| Several disconnected writers need an audit trail | Give each writer a separate append-only stream. Derive state by deterministic replay and retain evidence of losing claims. Explicitly decide how competing claims resolve. | [Operation ordering](../internal/oporder/) and [materialization](../internal/materialize/) |
| A reviewer cites evidence that may not exist | Bind the review to a specific diff and check that cited paths and lines exist. A valid location still requires judgment about what it proves. | [Review validation](../internal/review/validate.go) |
| A green check might have done nothing | Exercise the checker with a known bad fixture, missing tests, a zero-test success and the wrong revision. Capture the checked revision and what ran. | [Thin gate implementation](https://github.com/scullxbones/armature/blob/1badb318e89e3ed635162fcd26b9dd47ec5f2a79/internal/ops/gate_plan.go) |

Two examples are worth remembering. A replay of 9,172 operations found 43 repeated statuses. **29 were corrections and 14 were true duplicates.** Deduplicating by status would have silently erased most of the useful follow-up. And a whole-graph check once failed a Go worker over someone else's unfinished task description. Workers started bypassing it. Moving the check to the point where someone owned the entire graph made enforcement more credible.

## A short operating agreement for the next project

1. **Before writing the framework**, write down the last real failure, what it cost, and the simplest workaround. If we can't name one, keep the work explicitly exploratory and time-box it.
2. **Before adding a second feature**, complete one real job with the first one. Compare it with the workaround. Include the human minutes spent setting up, steering, reviewing and recovering.
3. **Before expanding the process**, try removing a step. Give agents a concrete example of the required output, freedom over the intermediate procedure, and a check they cannot satisfy by merely declaring success.
4. **Before adding another harness or abstraction**, find a second real use with a different constraint. Keep the first implementation local until the shared requirement is clear.
5. **Before trusting an evaluation**, inspect one failure and one apparent win end to end. Preserve actual prompts, tool results, timestamps, grade inputs and the delivered tree. Give each attempt a unique identity. Record claim races separately from code written, discarded, merged and shipped.
6. **When the model or workflow changes**, try the simple baseline again. Decide in advance what improvement would pay for continued maintenance. If the baseline catches up, retire the extra step.

One last question. If we stopped maintaining this tool today, who would notice next week, and what would they have to do by hand? The answer should determine the next piece of engineering.
