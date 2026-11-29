# Test Suite Assessment

Keep a test when it protects a distinct behavior users or operators depend on.
Test it at the lowest layer that can catch the failure. Add a second layer only
when it verifies a different boundary, such as routing versus database atomicity.

## Test matrix

| Area | Keep | Consolidate or move |
| --- | --- | --- |
| Startup and HTTP (`main_test.go`, `controller`) | Readiness versus liveness; storage preflight before migration; login, logout, recovery, role/ownership and CSRF checks; representative publication and download journeys. | Keep one shared HTTP policy matrix with explicit routes for distinct rules. Account preview tests should check the rendered form and endpoint only; token rules belong in `model/users`. Use `httptest.ResponseRecorder` unless the scenario needs cookies, redirects, or a real connection. |
| Application rules (`model`) | Privacy and publication rules; stale or concurrent reviews; failed writes and replacements; retained object references; retry and recipient eligibility for notifications. | Combine equivalent filter, paging, and ordering cases into tables. Test the result set in the model; test parameter propagation in the controller only where it has separate logic. |
| SQLite and internal helpers (`internal`) | Supported upgrade paths, identity preservation, WAL snapshot/restore, rollback on failure, and genuine contention; input validation, escaping, SMTP/TLS and audit secrecy. | Use table tests for pure input cases. Fold `TestDatabaseRejectsCorruptAndMissingFiles` and migration integrity checks into a common fixture only if each entry point still verifies its own failure contract. Revisit historical migration tests only when the minimum supported upgrade source changes. |
| Storage (`storage`, S3 adapter and model integration) | Object key confinement, credentials and TLS boundaries, cancellation, atomic replacement, and read-after-rollback. | Keep protocol cases where our adapter decides what to accept or retry. Keep image size/format and rejection checks; use small synthetic images for equivalent cases. Run the optional media snapshot check only for an import or migration with an approved read-only mirror. |
| Templates, assets and browser (`view`, controller, Nix) | Cheap page/fragment contracts, output escaping, accessible landmarks, asset delivery/cache behavior, and at least one check of each critical form action. | Combine `TestPostTextEscapesSourceHTML` and `TestPostLiteralTextEscaping` into a full-template case that keeps both link-scheme and comment checks. Trim repeated markup, copy, and navigation assertions once the underlying contract is covered. Check actual browser behavior for changes to HTMX, the editor, or keyboard flows. |
| Deployment and dependencies (GitHub Actions, manifests) | Render and validate on manifest changes; build and scan the release image; review changed dependencies and use reachable Go findings; preserve coverage as diagnostic data. | Keep the release-tool audit for changes to that toolchain and periodic runs. Keep CodeQL scheduled. Verify live HTTPS, cookie flags, one authenticated download, SMTP, and off-node restore only at the relevant boundary, using test data. |

## Custom test helpers

Keep `internal/testdb.Path`: it is one small helper that migrates the real
schema once per test process and copies it into each test's `t.TempDir()`.
Use it for ordinary SQLite tests; migration and recovery tests need their own
explicit setup to exercise the real upgrade or restore path. Keep fixtures
small and package-local. Use the cookie-jar helper only for multi-step HTTP
journeys. Prefer checking SMTP output over maintaining the optional HTML
preview exporter unless maintainers use it. Keep the import-graph check only
for layer boundaries the project intentionally enforces.

## Priorities

1. **Maintain current contracts.** The old fixture-only search tests and the
   exhaustive retired-route list were dropped. Keep SQLite-backed search and
   live HTTP behavior, plus representative denials for retired sensitive routes.
   Next, consolidate the overlapping post escaping tests.
2. **Use the normal Go suite as the PR baseline.** Keep `go test ./...` and
   `go vet ./...` blocking. Run `-race` on `main` before publishing a release
   and on the scheduled workflow; run it on PRs that change concurrent code.
   Retain release coverage reporting, without a percentage gate. Benchmark the
   revised PR job before making further cuts.
3. **Close the gaps that unit tests cannot cover.** For changes to identity or
   routing, use the OWASP test matrix and confirm the relevant behavior over
   deployed HTTPS. For changes to schema or storage, record an isolated restore
   and authenticated download. Ensure `gitops:validate` passes on manifest PRs:
   it runs on relevant changes but is not a required check on `main`.

Routine PR runs should not depend on production accounts or data, an external
SMTP or object store, a full-browser matrix, load testing, or testing the Go
standard library. Add a live or browser check only for a boundary the suite
cannot represent reliably.

**Baseline:** 275 top-level Go tests in 130 files at `2c41de9`. A local run with
build artifacts already present and test results disabled (`go test -count=1
./...`) took about 8 seconds. The measured Linux CI race/coverage step took
81 seconds. These are different environments, so use them to choose what to
measure next, not to predict a speedup.
