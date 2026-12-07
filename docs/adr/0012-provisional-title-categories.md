# ADR-0012: Exact titles as provisional role categories

- **Status:** Accepted
- **Date proposed:** 2026-12-06
- **Decision owner / approver:** Project owner
- **Approval evidence:** Project conversation, 2026-12-06: “Accept ADR and issue changes”.
- **Related GitHub Issue:** [#19](https://github.com/Karun842002/job-agent/issues/19)
- **Issue ADR backlink:** Issue #19 decisions section
- **Affected specification:** FR-25, P1-004, §3.4
- **Supersedes:** None

## Context and clarification

Issue #19 requires deduplicated prompts for newly relevant role categories. Job board titles do not inherently identify a role family, and the product does not define an automatic grouping rule. The agent asked whether to use exact titles provisionally or require operator-defined role-family criteria. On 2026-12-06 the owner selected “Use exact titles as provisional categories”.

## Options and decision

Treat a job's exact title as a provisional category when no existing role family matches, deduplicating equivalent exact titles. The alternative is to require operator-defined family criteria, which avoids title proliferation but cannot discover wholly new categories automatically. Provisional categories remain unassigned and require human tier decisions; no application permission is inferred. Case and whitespace normalization can prevent superficial duplicates while retaining the original display title.

## Consequences and verification

Closely related titles may create separate prompts. Verify distinct titles remain distinct, case/whitespace variants deduplicate, unassigned policy applies, concurrent discovery cannot duplicate the category or prompt, and no model is called. Reconcile P1-004 and issue #19 acceptance criteria if accepted. Other source-permission and execution-mode requirements continue to apply.

## Resolution and issue reconciliation

- **Approved by:** Project owner, 2026-12-06; “Accept ADR and issue changes”.
- **Issue backlink:** [#19](https://github.com/Karun842002/job-agent/issues/19), AC1–2.
- **Issue reapproval:** Owner explicitly accepted the decision and corresponding issue changes on 2026-12-06.
- **Implementation PR:** [#52](https://github.com/Karun842002/job-agent/pull/52).
