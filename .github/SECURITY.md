# Security Policy

Report vulnerabilities privately using the [security contact](../README.md#security).
Include the affected version, impact and enough detail to verify the report. Do
not include secrets, account data or exam files. The maintainer triages reports,
contains live exposure, and verifies the fix before coordinating disclosure.

## Secure Development Policy

This is a risk-based baseline for one maintainer, adapted from [OWASP SAMM](https://owaspsamm.org/model/).

1. **Before changing a boundary**, identify who can act, what data is exposed,
   and which [OWASP WSTG v4.2](https://owasp.org/www-project-web-security-testing-guide/v42/)
   checks apply. Deny access by default and enforce authorization and ownership
   on the server.
2. **Before merging**, pass the applicable CI checks and add a regression test
   for changed security behavior. Use synthetic data, keep secrets out of Git
   and logs, and review dependency and image findings for actual exposure.
   Block releases on known exploitable high/critical findings in scope. For
   other deferred findings, record the reason and review date privately.
3. **Before deploying a storage or schema change**, verify backup and rollback
   using the [recovery runbook](release/README.md#sqlite-release-recovery).
   After deployment, check `/readyz` and the changed user journey.

Revisit the assessment when a trust boundary changes or after an incident. CI
results and a short private note for manual checks or exceptions are sufficient
evidence; no separate sign-off is required.
