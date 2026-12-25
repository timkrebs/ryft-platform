## D460 — Loops sends list mail from mail.ryftlab.de: six record sets in infra/gcp (2026-12-22)

**What.** The owner will send list mail (the beta launch note, product updates) through Loops, from
the subdomain `mail.ryftlab.de`. Loops showed DMARC for that name as confirmed already: the
organisational `_dmarc.ryftlab.de` (D214) covers it. Six record sets were missing. They go into the
existing Cloud DNS zone as `infra/gcp/loops_dns.tf`, the file prepared on 22 December, unchanged:

- three DKIM CNAMEs, `<token>._domainkey.mail.ryftlab.de.` → `<token>.dkim.amazonses.com.`, for the tokens
  `74764f3nflomcga2dkrbdcdpz5wqtucb`, `hwjk4q5js4wwgbyua4vztlg7vzqwyrjp` and `nxhrnn7wlmemwh43jgbhwsiag2m63x7g`;
- the TXT `_loops-verification.mail.ryftlab.de.`, its value from the variable `loops_domain_verification`;
- for the bounce domain `envelope.mail.ryftlab.de.`: MX `10 feedback-smtp.us-east-1.amazonses.com.` and the
  TXT `v=spf1 include:amazonses.com ~all`.

All with a TTL of 300. No name and type collides with a record set the root already holds (`dns.tf`,
`site.tf`, the edge's `_acme-challenge` CNAMEs); `tests/dns.tftest.hcl` (`no_record_set_twice`) checks it.

**What does not change.** The apex (its MX, its TXT set and CAA), Microsoft 365's records (`mx`,
`apex_txt`, `mail_cname`, `mail_srv`), `_dmarc`, the site's records (`site.tf`) and the edge. No sending is
set up here: no Loops key and no code.

**The verification value is a variable without a default, and sensitive.** It is the owner's rule that
nothing a partner issued stands in the repository. The cost: from the merge on, every plan of
`ryft-gcp` fails until `loops_domain_verification` is set in the workspace (org `ryft-lab`, workspace
`ryft-gcp`, a Terraform variable, HCL off, Sensitive on, the value without outer quotes). The validation
allows 6 to 255 of `A–Z a–z 0–9 . _ = : + / -`, so a quoted value or one with a space is refused at plan.

**Applying it.** Only with `-target` on the file's four resources (`loops_dkim` has three instances):
6 to add, 0 to change, 0 to destroy. Never a full plan of this workspace, which destroys the nutrition
job (OPERATIONS → Mail for ryftlab.de → Loops).

**Privacy.** Loops delivers through Amazon SES in `us-east-1`. Loops and SES receive each recipient's
address and the mail's content: a recipient and a transfer to a third country that the privacy text has
to name before a first send. That text and its version are the owner's, in their own PR.

**Rollback.** Revert the PR, then a targeted plan on the same four addresses destroys the six sets
(0 to add, 0 to change, 6 to destroy). Loops then shows the domain unverified and sends nothing from it.
