# ADR-0014: Resolve role policy for board-level polling

- **Status:** Proposed
- **Date proposed:** 2026-12-07
- **Decision owner / approver:** Human project owner
- **Approval evidence:** Pending
- **Related GitHub Issue:** [#55](https://github.com/Karun842002/job-agent/issues/55)
- **Issue ADR backlink:** See #55 decision references
- **Work status:** Board-level policy implementation blocked pending acceptance and issue reconciliation
- **Affected specification:** `PHASED_SPEC.md` §3.4–3.5, §7 Phase 2; P2-002, P2-011
- **Supersedes:** None

## Context

A board contains jobs across role families. The existing policy requires both company and role tier decisions before polling, but the roles in a new response are unknown before it is read. Choosing a board-level rule affects what can be fetched and what can be processed.

## Clarification

On 2026-12-07 the owner answered the question about board-level reads: “Allow the read when the company and at least one assigned role tier permit it, then enforce each job’s role policy”. The answer was provided in the project conversation. Explicit acceptance of this ADR and the affected issue change remains pending.

## Alternatives considered

- Require every enabled role tier to permit a read. This can suppress jobs belonging to permitted tiers.
- Use the company tier alone for the read. This permits a board read without an eligible role tier.

## Proposed decision

Permit the board-level read when the company and at least one assigned role tier permit it, subject to global and source policy. Evaluate each job against its own role tier before subsequent processing. The chosen rule must preserve the existing most-restrictive LIVE/AUDIT/OFF and unassigned-role restrictions. The exact combined mode must be documented and tested before implementation.

## Consequences and verification

The board may contain postings from disabled or unassigned roles, which must be filtered at the job policy boundary. Tests must cover mixed tier modes, disabled and unassigned tiers, policy changes during reads and audit isolation. The spec and issue #55 require reconciliation and renewed approval after acceptance. Reliability, cost and privacy depend on the permitted board response size and the existing source controls.

## Resolution

Acceptance, issue changes and implementation PR are pending. This record does not authorize a new policy interpretation until accepted.
