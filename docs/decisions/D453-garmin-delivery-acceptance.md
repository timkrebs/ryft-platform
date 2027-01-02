## D453 — Gate unsigned Garmin deliveries at the edge and at ingest (2026-12-22)

The generic signed hook remains closed to Garmin. Ingest registers a delivery route only when
the provider is served, a secret segment is pinned, `CONNECT_GARMIN_PUSH_TYPES` lists the route
and D452 permits its kind. The list is plain ingest configuration. Refuse unknown or repeated
names and require a nonempty list with a segment. Any data route requires both link notices.

Start with `sleeps,hrv,deregistrations,permissions`. The PR publishing privacy 2026-12-23 adds
`dailies` and `activities` to the list. The deployment check rejects either with an earlier
policy, even while the receiver is dark. Unregistered paths return the same plain 404.

Cloud Armor allows individual delivery networks
on the delivery prefix across all hosts from priority 900 and denies the rest at 950.
**Amended 2027-01-02:** up to four networks share one rule (priorities 900–909 for the 40 allowed),
because Cloud Armor bills each rule and allows five subexpressions in one. The networks, the prefix
and the denial are unchanged.
The owner sets the required network list before merge. An empty list leaves only the denial.
These rules end evaluation before the preview WAF and throttle. Ingest independently checks
the trusted proxy hop at full address precision, HTTPS on Cloud Run, POST, both fixed-size segment
digests, the route, size, envelope and active owners. Every refusal has the same 404 response. Closed reasons stay in logs.

Only ingest can read the segment and network secrets. Pin versions by number. During rotation accept
the previous segment from a lower version of the same secret until the owner has changed every URL.
Log only the matching slot (`current` or `previous`) on the push line. Retire the old version after
24 hours without a previous match, or seven days if retries reuse the old URL. Check Cloud Trace
separately after the first delivery. Drop request URLs at the logging sink for both Cloud Run and
the load balancer. Redact even dark and refused paths in the access log. Sentry receives a blank
SDK URL and the route pattern only.
