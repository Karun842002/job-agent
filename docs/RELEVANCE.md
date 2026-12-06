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
location and title. Skills are matched as exact one-to-four-word phrases from
public posting titles and descriptions; terms of two characters or fewer
retain case to reduce false positives such as the ordinary word “go”. A single
lowercase short skill remains unknown. It does not infer unknown values or
synonyms. A
proposal requires a location match, verified career evidence, a reliable
source, and a title or skills match. It checks source permission and the current
`tier_proposal` mode in the transaction that creates the prompt. OFF creates
no prompt; AUDIT writes an isolated preview. Company and role identity
constraints prevent duplicate prompts.

Board validation must be invoked after discovery; discovery does not schedule
it. After successful LIVE board validation, a source with an explicit reliable
assessment and a sufficiently populated verified evidence database can supply
a bounded initial listing observation. Titles, locations, and deterministic
SHA-256 fingerprints of one-to-four-word public posting phrases are stored
once per board identity and reused for subsequent relevance checks. Raw
descriptions and candidate skills are not saved in this cache. The hashes are
an index of public text, not encryption; guessed phrases can be tested against
them. Versioned verified facts are checked at proposal time, so a newly verified
skill can match the cached index. Legacy captures without a skill index fail
closed and require a reviewed recapture, never an automatic extra read.
The initial read is skipped when the proposal mode is OFF. AUDIT can inspect
and preview without storing an observation or proposal. Pending prompts use a
far-future expiry until a review deadline is configured; this does not promise
automatic deletion. Unmatched exact titles become provisional unassigned role
families; case and whitespace variants share a prompt. An existing family's
name is compared exactly after that normalization; broader criteria-based
family grouping is not performed by this initial implementation.

The matching rule is literal, bounded and may miss synonyms or skills expressed
in more than four words; ordinary nontechnical phrases can also match a skill
term. The evidence schema and evaluation path currently have synthetic
candidate fixture coverage only.
There is no candidate evidence ingestion or verification UI in this phase.
Before using real candidate data, provide the encryption, access controls and
explicit fact-verification workflow required by the product specification.
