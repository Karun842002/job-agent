# ADR-0011: Bounded board observations and reusable test snapshots

- **Status:** Accepted
- **Date:** 2026-12-06
- **Decision owner / approver:** Project owner
- **Approval evidence:** Project conversation, 2026-12-06: “Do a one time bounded read of job boards, and persist the results locally for reuse during testing for all future related issues in this area. This decision is approved, and can be recorded.”
- **Related GitHub Issue:** [#19](https://github.com/Karun842002/job-agent/issues/19)
- **Issue ADR backlink:** Issue #19 decisions section
- **Affected specification:** FR-25, P1-004, §3.4
- **Supersedes:** None

## Context and clarification

The Phase 1 board validator lacks job title and location observations needed for the approved relevance rule. The approved issue excluded later polling, so the owner was asked to choose between a bounded permitted board read in Phase 1 and supplied observations until Phase 2.

On 2026-12-06 the owner approved a one-time bounded board read and locally persisted results for reuse in future related tests. This permits a bounded initial board read in Phase 1, not recurring polling. Source policies and existing access controls remain in force. ADR-0005's specifically authorised provider-owned Greenhouse and Ashby boards are the initial permitted live test sources; this decision does not approve unrelated sources.

## Options and decision

Read permitted public listings once and reuse a minimal local snapshot for offline testing. This supports reproducible provider integration without repeated live test traffic. The alternative, relying on supplied observations until Phase 2, leaves automatic Phase 1 detection incomplete. Snapshot data may become stale and is evidence of a point in time, not current vacancies. Store only fields needed for tests; do not store job descriptions, candidate information or credentials.

## Requirements and verification

Issue #19 AC1 includes a bounded, source-permitted initial board observation read; scheduled polling remains outside Phase 1. AC2 uses both synthetic candidate evidence and reusable, minimal local provider snapshots, with repeated offline discovery proving deduplication and no model calls. Verify denied sources and execution modes fail closed, no recurring network dependency in tests, and no raw candidate facts or descriptions are saved in snapshots.

## Resolution and Issue reconciliation

- **Approved by:** Project owner, project conversation, 2026-12-06 (quoted above).
- **Issue backlink and affected ACs:** [#19](https://github.com/Karun842002/job-agent/issues/19), AC1–2; the owner explicitly approved this decision and its implementation direction.
- **Implementation PR:** [#52](https://github.com/Karun842002/job-agent/pull/52).
- **Remaining uncertainty:** No additional source permissions are implied. The snapshot records observed public board fields at capture time.
