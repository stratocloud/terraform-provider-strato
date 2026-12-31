#!/usr/bin/env bash
# Check that Terraform accepts the examples in the documentation.
set -euo pipefail
cd "$(dirname "$0")/.."
work="$(mktemp -d)"

mkdir "$work/bin" "$work/resources" "$work/data-sources"
go build -o "$work/bin/terraform-provider-strato" .
cat >"$work/terraformrc" <<EOF
provider_installation {
  dev_overrides { "stratocloud/strato" = "$work/bin" }
  direct {}
}
EOF
cat examples/provider/provider.tf examples/resources/*/resource.tf >"$work/resources/main.tf"
cat examples/provider/provider.tf examples/data-sources/*/data-source.tf >"$work/data-sources/main.tf"

export TF_CLI_CONFIG_FILE="$work/terraformrc"
terraform -chdir="$work/resources" validate
terraform -chdir="$work/data-sources" validate
