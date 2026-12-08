# ADR-0015: Retain duplicate listings while application policies are explored

- **Status:** Accepted
- **Date proposed:** 2026-12-08
- **Decision owner / approver:** Human project owner
- **Approval evidence:** Owner accepted the ADR and issue changes in the project conversation on 2026-12-08: “Accept ADR and issue changes (Recommended)”.
- **Related GitHub Issues:** [#56](https://github.com/Karun842002/job-agent/issues/56), [#59](https://github.com/Karun842002/job-agent/issues/59)
- **Issue ADR backlink:** [#56](https://github.com/Karun842002/job-agent/issues/56) and [#59](https://github.com/Karun842002/job-agent/issues/59) decision sections.
- **Work status:** Unblocked after owner acceptance and issue reconciliation.
- **Affected specification:** `PHASED_SPEC.md` §4.3, §7 Phase 2, FR-09, P2-008; application-policy exploration #59.
- **Supersedes:** None.

## Context / problem

The catalog currently retains separate source listings, identifies potential cross-board duplicates using title and location, and permits dismissal. The approved specification describes conservative canonical matching and a possible shared-requisition identity; the #56 review criterion does not say whether a human must be able to merge a confirmed candidate. A merge affects job histories and later application identity.

## Agent–human clarification record

| Date | Agent question | Human response (confirmed fact) | Source | Still open? |
|---|---|---|---|---|
| 2026-12-08 | Should Phase 2 duplicate review include a human-confirmed merge or keep separate entries? | The owner asked about risks of retaining duplicates and duplicate applications, then said: “Lets retain the duplicate entires for now, and scope a scenario exploration and design discussion at the end of this phase, once the basic system is up and running and tested.” The owner identified company-wide application limits, internal role matching and application rate limits as scenarios. The owner then selected “Accept ADR and issue changes (Recommended)”. | Project conversation, 2026-12-08 | No; the later application design remains open for #59. |

The owner did not assert a verified policy for any particular employer or authorise applications, an automatic merge, or a new submission rule.

## Options considered

1. Retain each source listing and defer application-policy design until after basic Phase 2 bring-up. This preserves provenance and avoids premature merging, but the same vacancy may appear more than once.
2. Add human-confirmed merges now. This reduces duplicate listings but requires decisions about source history, later updates and closure before the wider application-policy discussion.

## Decision and rationale

Keep separate source listings in Phase 2. Continue to expose and dismiss suspected duplicate candidates; a merge action is deferred. At the end of the phase, after the basic services are running and tested, conduct the scoped scenario and design discussion in #59 before choosing application safeguards, non-merging links or future merging behavior.

## Consequences and migration

- Duplicate listings can generate repeated search results and downstream work. Separate storage preserves each source's history.
- Listing similarity is a review signal, not proof of identity. The catalog does not decide that an application to one source blocks another.
- Application safeguards, employer-wide limits, rate limits and internal role matching remain unresolved. No claims about a specific employer's current policy are made.
- This decision does not authorise application submissions or change existing submission permissions and approvals.
- No data migration is required for the current separate-record behavior.

## Requirement, task and verification changes

| Source | Current state | Proposed change | Approval / follow-up |
|---|---|---|---|
| `PHASED_SPEC.md` §4.3 / P2-008 | Describes conservative canonical matching and possible shared-requisition merging. | Clarify that Phase 2 retains separate source listings; later application identity and merge behavior are design subjects for #59. | Accepted on 2026-12-08. |
| #56 duplicate-review criterion | Ambiguous whether review must confirm and merge. | Require listing and dismissal of candidate pairs; defer confirmed merge. | Owner accepted the issue change on 2026-12-08. |
| #59 | Post-bring-up scenario exploration and design discussion is scoped. | Explore application identity, employer-wide policies and rate limits without assuming external rules. | Issue approval before discussion/design work. |
| Tests | Candidate generation and dismissal tests exist. | Verify separate entries and source histories survive review; no merge endpoint is offered. | Verify against the reconciled criterion before PR. |

## Resolution and Issue reconciliation

- **Approved by:** Human project owner.
- **Date & evidence:** 2026-12-08, project conversation: “Accept ADR and issue changes (Recommended)”.
- **Issue backlink URL / update confirmation:** [#56](https://github.com/Karun842002/job-agent/issues/56) and [#59](https://github.com/Karun842002/job-agent/issues/59) updated on 2026-12-08.
- **Affected Issue AC revisions and reapproval evidence:** Owner accepted the ADR and issue changes on 2026-12-08; #56 is reconciled to that decision.
- **Linked implementation PR(s):** [#60](https://github.com/Karun842002/job-agent/pull/60), pending human review and merge.
- **Supersession note:** None.
