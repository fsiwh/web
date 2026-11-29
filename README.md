# web

[![Release](https://img.shields.io/github/v/release/fsiwh/web?label=Release)](https://github.com/fsiwh/web/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/fsiwh/web/main?label=Go)](https://github.com/fsiwh/web/blob/main/go.mod)
[![CI](https://img.shields.io/github/actions/workflow/status/fsiwh/web/ci.yaml?branch=main&label=CI)](https://github.com/fsiwh/web/actions/workflows/ci.yaml)

## Getting started

Requires [Nix](https://nixos.org/download/) with flakes and the `nix-command`
experimental feature enabled.

Start Garage for local development with the config and credentials from the [Garage quick start](https://garagehq.deuxfleurs.fr/documentation/quick-start/):

```sh
docker run -d -p 127.0.0.1:3900:3900 \
  -v "$PWD/garage.toml:/etc/garage.toml:ro" \
  -e GARAGE_DEFAULT_BUCKET -e GARAGE_DEFAULT_ACCESS_KEY -e GARAGE_DEFAULT_SECRET_KEY \
  dxflrs/garage:v2.6.0 /garage server --single-node --default-bucket
```

```sh
nix develop -c go run . -database sqlite.db
```

To contribute, see the [contributing guide](.github/CONTRIBUTING.md) for setup,
development and checks.

## Security

[![Vulnerabilities](https://img.shields.io/badge/vulnerabilities-report-brightgreen)](https://github.com/fsiwh/web/releases/latest/download/vulnerabilities.json)
[![SBOM SPDX](https://img.shields.io/badge/SBOM-SPDX-blue)](https://github.com/fsiwh/web/releases/latest/download/web.sbom.spdx.json)

If you believe you’ve found a security issue, please contact us at
[infrastruktur@fachschaftinformatik.de](mailto:infrastruktur@fachschaftinformatik.de)
or [vorstand@fachschaftinformatik.de](mailto:vorstand@fachschaftinformatik.de).

SPDX-License-Identifier: MPL-2.0
