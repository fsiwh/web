#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

catalog=b50f3fbc45169a14b6d2d3f767b32fd96ef4a3fa
validate() {
  kubeconform -strict -summary \
    -kubernetes-version 1.36.0 \
    -schema-location default \
    -schema-location "https://raw.githubusercontent.com/datreeio/CRDs-catalog/$catalog/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json" "$@"
}
for path in apps/web infrastructure; do
  printf 'Validating %s\n' "$path"
  kubectl kustomize "$path" | validate
done
printf 'Validating %s\n' clusters/production
if [[ -f clusters/production/kustomization.yaml ]]; then
  kubectl kustomize clusters/production | validate
else
  validate clusters/production
fi
