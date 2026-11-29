# web

[![Release](https://img.shields.io/github/v/release/fsiwh/web?label=Release)](https://github.com/fsiwh/web/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/fsiwh/web/main?label=Go)](https://github.com/fsiwh/web/blob/main/go.mod)
[![CI](https://img.shields.io/github/actions/workflow/status/fsiwh/web/ci.yaml?branch=main&label=CI)](https://github.com/fsiwh/web/actions/workflows/ci.yaml)

A portal for news, events and past exams.

```text
        controller
         /  |  \
        ▼   ▼   ▼
     model view storage
```

## Getting started

Requires [Nix](https://nixos.org/download/) with flakes and the `nix-command`
experimental feature enabled.

The server requires an existing S3-compatible bucket (for example, in Garage).
Set `S3_ENDPOINT` to the host with an optional port, and set `S3_BUCKET`,
`S3_ACCESS_KEY`, and `S3_SECRET_KEY`. `S3_REGION` defaults to `us-east-1`;
set `S3_USE_SSL=true` for HTTPS endpoints.

```sh
nix develop -c go run . -database sqlite.db
```

If upgrading from local object storage, stop the old application and its
background jobs before the final copy. Preserve existing object keys, including
objects referenced only by retained SQLite snapshots. Verify a download from the
new instance before reopening traffic. The `-blobs` flag has been removed.
SQLite migration and backup commands do not require S3.

To contribute, see the [contributing guide](.github/CONTRIBUTING.md) for setup,
development and checks.

## Security

[![Vulnerabilities](https://img.shields.io/badge/vulnerabilities-report-brightgreen)](https://github.com/fsiwh/web/releases/latest/download/vulnerabilities.json)
[![SBOM SPDX](https://img.shields.io/badge/SBOM-SPDX-blue)](https://github.com/fsiwh/web/releases/latest/download/web.sbom.spdx.json)

Report a security issue: [team@fsi-wh.de](mailto:team@fsi-wh.de).

SPDX-License-Identifier: MPL-2.0
