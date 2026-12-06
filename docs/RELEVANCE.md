# Deterministic relevance intake

The initial relevance reader uses the application PostgreSQL evidence database
intended for resume curation. `career_evidence` stores versioned candidate facts
with a source reference and verification status. Only the newest version of
each fact is considered, and it must be verified. The initial structured kinds
are experience, preferred location, target title and skill; they are not the
complete resume evidence model planned for Phase 4.

Source reliability is an explicit `source_reliability` assessment. It is
independent of the source policy that permits discovery: permission alone does
not make a source reliable. A missing assessment is unknown.

The current evaluator compares normalized case-insensitive whole values for
location, title and skills. It does not infer unknown values or synonyms. A
proposal requires a location match, verified career evidence, a reliable
source, and a title or skills match. It checks source permission and the current
`tier_proposal` mode in the transaction that creates the prompt. OFF creates
no prompt; AUDIT writes an isolated preview. Company and role identity
constraints prevent duplicate prompts.

After successful LIVE board validation, a source with an explicit reliable
assessment and a sufficiently populated verified evidence database can supply
a bounded initial listing observation. The minimal title/location observations
are stored once per board identity and reused for subsequent relevance checks.
The initial read is skipped when the proposal mode is OFF. AUDIT can inspect
and preview without storing an observation or proposal. Pending prompts use a
far-future expiry until a review deadline is configured; this does not promise
automatic deletion. Unmatched exact titles become provisional unassigned role
families; case and whitespace variants share a prompt.

The current provider reader extracts titles and locations only, so it does not
yet provide skills from posting content. Skills-only production detection is
incomplete and must not be reported as passing. The evidence schema and
evaluation path currently have synthetic candidate fixture coverage only.
There is no candidate evidence ingestion or verification UI in this phase.
Before using real candidate data, provide the encryption, access controls and
explicit fact-verification workflow required by the product specification.
