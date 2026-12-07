# Public board snapshots

The `greenhouse.json` and `ashby.json` fixtures were captured once on 2026-12-06 from the
provider-owned public Greenhouse and Ashby boards under the owner's explicit
approval and temporary source policies. Each snapshot contains at most ten
jobs that were not explicitly marked unlisted, projected to title and
location only. The capture did not retain listing-status fields, so an absent
status cannot be distinguished from a listed job. These two files contain no job
descriptions, candidate data or credentials.

Snapshots are historical examples, not current listings or a complete board.
Tests must read them locally and must not make network requests. Refreshing or
adding a live source requires the applicable source permission and review.

The `*-descriptions.json` files contain three actual public posting descriptions
per provider from the separately authorized additional bounded read on
2026-12-06. They were projected to title, location, and description; contact
details, links, and identified personal names were redacted. Long descriptions
are truncated at 14,000 Unicode characters. The text is untrusted historical
fixture data and must never be treated as instructions.
