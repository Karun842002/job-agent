# ADR-0013: Public job descriptions in reusable test fixtures

- **Status:** Accepted
- **Date:** 2026-12-06
- **Decision owner / approver:** Project owner
- **Approval evidence:** After being asked whether to perform one additional bounded read of the previously authorized provider-owned boards and save redacted posting-content fixtures or use synthetic descriptions, the owner directed: “Use actual descriptions”.
- **Related GitHub Issue:** [#19](https://github.com/Karun842002/job-agent/issues/19)
- **Issue ADR backlink:** Issue #19 decisions section
- **Affected specification:** FR-25, P1-004, §3.4
- **Supersedes:** ADR-0011's exclusion of job descriptions from test snapshots; its remaining source-permission, bounded-read, and candidate-data restrictions remain in force.

## Context and decision

The first approved one-time captures retained only titles and locations. Their raw responses were discarded; skills-only test coverage needs posting content. The owner chose actual descriptions over synthetic descriptions in response to the specific proposal for one additional bounded read of the already authorized Greenhouse and Ashby provider-owned boards. Capture a small set of real descriptions for offline tests, redacting contact details and excluding candidate information and credentials. Do not repeatedly access the boards during tests or infer permission for other sources.

## Consequences and verification

Fixtures are historical public examples and may become stale. Review captured content for contact details and secrets before committing; retain only content needed for tests. Tests must run offline, use synthetic candidate evidence, cover skills-only matches and nonmatches, and prove no model calls. Source permissions, policy modes, and all other privacy controls remain applicable.

## Resolution and reconciliation

- **Approved by:** Project owner, project conversation, 2026-12-06: “Use actual descriptions”. This directly selects the proposed additional bounded read and redacted fixture approach.
- **Issue backlink and affected criteria:** [#19](https://github.com/Karun842002/job-agent/issues/19), AC1–2.
- **Implementation PR:** [#52](https://github.com/Karun842002/job-agent/pull/52).
- **Remaining uncertainty:** Do not assume permission to fetch other boards or expose candidate information.
