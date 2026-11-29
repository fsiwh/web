# Web Application Security Testing

## Security Assessment

**Scope:** The FSI web app, its account and administrative workflows, exam and
document handling, SQLite, object storage, and the app's HTTPS and mail interfaces.
Main trust boundaries: browser → HTTP handler, handler → SQLite/object storage,
and mail worker → SMTP. Priority is based on impact to this app.

| Priority | Risk | Evidence and limits |
| --- | --- | --- |
| High | Account takeover or access to another person's records, drafts, or exam files | Go tests cover login, single-use reset, session revocation, role checks, and protected downloads. Production cookie and HTTPS behavior needs a deployment check. |
| High | Stored script execution or unsafe file handling | Go tests cover post rendering, upload validation, and failed-upload behavior. This does not establish malware detection or coverage of every editor path. |
| High | Data loss or database/object mismatch after a failed upgrade | Go tests cover SQLite WAL snapshots and retained objects. The full off-node restore and authenticated download need separate evidence. |
| Medium | Unsafe dependency, image or runtime configuration | CI checks Go and release-tool dependencies and scans the built image. Live configuration is verified separately. |

This is a source-and-test assessment, not a penetration-test result or a claim
of OWASP compliance.

## Testing Matrix

IDs and scenario names come from the [OWASP Web Security Testing Guide v4.2](https://owasp.org/www-project-web-security-testing-guide/v42/4-Web_Application_Security_Testing/).
The app checks below are the selected scope, not full coverage of each scenario.

| WSTG identifier and scenario | Required app check | When |
| --- | --- | --- |
| `WSTG-v42-IDNT-02` Test User Registration Process; `WSTG-v42-ATHN-09` Testing for Weak Password Change or Reset Functionalities | Allowed registration, verification, single-use reset, and session revocation after password change. | PR: Go |
| `WSTG-v42-ATHZ-03` Testing for Privilege Escalation; `WSTG-v42-ATHZ-04` Testing for Insecure Direct Object References | Compare allowed and denied access for anonymous, owner, non-owner, editor and admin as applicable. Include draft and exam downloads. | PR: `httptest` and SQLite |
| `WSTG-v42-SESS-02` Testing for Cookies Attributes; `WSTG-v42-SESS-05` Testing for Cross Site Request Forgery; `WSTG-v42-SESS-07` Testing Session Timeout | Assert session expiry and rejection of missing or invalid CSRF tokens. Verify `Secure`, `HttpOnly`, and intended `SameSite` on the HTTPS deployment. | PR: Go; deploy: after session or edge changes |
| `WSTG-v42-INPV-02` Testing for Stored Cross Site Scripting; `WSTG-v42-INPV-05` Testing for SQL Injection | Verify rendered user content stays inert and untrusted SQL inputs cannot read or change unrelated records. | PR: Go with rendering and SQLite tests |
| `WSTG-v42-BUSL-08` Test Upload of Unexpected File Types | Reject unsupported or oversized uploads without storing an object; verify an authorized download still works after a failed replacement. | PR: Go with temporary storage |
| `WSTG-v42-ATHN-01` Testing for Credentials Transported over an Encrypted Channel | Verify the canonical login URL uses trusted HTTPS and HTTP redirects before any credentials are entered. | Deploy: after hostname, TLS, or edge changes |
| **Project-specific: recovery** | Restore a verified snapshot to a fresh volume; check SQLite integrity and foreign keys, then download a retained object as an authorized user. | PR: SQLite recovery tests; before schema/storage changes: isolated restore drill |

### Keep the suite small

- Use [table-driven Go tests](https://go.dev/wiki/TableDrivenTests) for input
  cases. Test the decision at the lowest meaningful layer; use `httptest` for
  HTTP policy and real SQLite for transactions or migrations. Keep both layers
  only when they catch different failures.
- Skip duplicate assertions, exact HTML or CSS snapshots, and tests of
  standard-library or vendor internals. Keep a representative check for each
  distinct access rule or user-visible contract. Retired pages need a regression
  only if their absence is itself a security or compatibility contract.
- No routine live attacks or full-browser matrix on PRs. OAuth, WebSockets,
  GraphQL and NoSQL testing do not apply to this app. Verify real mail and
  storage integration only when the affected boundary changes, with test data.
- Optimize CI before deleting distinct checks: measure cache transfer and the
  [Go race detector](https://go.dev/doc/articles/race_detector). If a faster PR
  gate is needed, keep `go test ./...` there, with full `-race` on protected
  branch or scheduled runs and targeted race checks for concurrency changes.
