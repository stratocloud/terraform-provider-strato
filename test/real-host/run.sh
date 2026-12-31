#!/usr/bin/env bash
# Try the provider on a Strato with a real host. See README.md in this folder.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
: "${STRATO_ENDPOINT:?is not set}" "${STRATO_TOKEN_COMMAND:?is not set}"
work="${WORK:-$HOME/strato-tf-test}"
export TF_VAR_name="${TF_VAR_name:-tf-provider-test}"
export TF_IN_AUTOMATION=1 TF_CLI_CONFIG_FILE="$work/terraformrc"

# The token may last only minutes, so each command gets a new one.
tf() {
  STRATO_TOKEN="$(bash -c "$STRATO_TOKEN_COMMAND")" terraform -chdir="$work" "$@"
}

# expect ACTIONS [ARGUMENTS] makes a plan and fails unless it does exactly
# ACTIONS, such as "strato_vm.v=update". It changes nothing.
expect() {
  local want="$1" got
  shift
  if ! tf plan -no-color -input=false -out=plan "$@" >"$work/plan.txt" 2>&1; then
    cat "$work/plan.txt"
    return 1
  fi
  got="$(terraform -chdir="$work" show -json plan | jq -r '
    [.resource_changes[]? | .change.actions as $do | select($do != ["no-op"] and $do != ["read"])
      | .address + "=" + ($do | join("+"))] | sort | join(" ")')"
  if [ "$got" != "$want" ]; then
    cat "$work/plan.txt"
    echo "FAILED: the plan does '$got', not '$want'"
    return 1
  fi
  echo "ok: the plan does ${got:-nothing}"
}

# change does what expect allows, and then expects nothing more to do.
change() {
  expect "$@"
  tf apply -no-color -input=false plan
  shift
  expect "" "$@"
}

case "${1:-}" in
  prepare)
    mkdir -p "$work/bin"
    (cd "$here/../.." && go build -o "$work/bin/terraform-provider-strato" .)
    cp "$here/main.tf" "$work/main.tf"
    printf 'provider_installation {\n  dev_overrides { "stratocloud/strato" = "%s" }\n  direct {}\n}\n' \
      "$work/bin" >"$TF_CLI_CONFIG_FILE"
    ;;
  create)
    tf apply -no-color -input=false -auto-approve
    expect ""
    ;;
  grow) change "strato_vm.v=update" -var cpu=2 ;;
  stop) change "strato_vm.v=update" -var cpu=2 -var running=false ;;
  start) change "strato_vm.v=update" -var cpu=2 ;;
  import)
    # Forget the VM and find it again by its ID. If that fails, the old state
    # comes back, so that destroy still knows the VM.
    id="$(terraform -chdir="$work" output -raw vm_id)"
    cp "$work/terraform.tfstate" "$work/before-import.tfstate"
    tf state rm strato_vm.v
    if ! tf import -no-color -input=false -var cpu=2 strato_vm.v "$id"; then
      cp "$work/before-import.tfstate" "$work/terraform.tfstate"
      exit 1
    fi
    # Strato doesn't return user data, so the first apply notes it down.
    change "strato_vm.v=update" -var cpu=2
    ;;
  destroy)
    # Terraform first plans as if nothing were destroyed, and going back to one
    # vCPU would need a stop.
    tf destroy -no-color -input=false -auto-approve -var cpu=2
    if [ -n "$(terraform -chdir="$work" state list)" ]; then
      echo "FAILED: the state still has resources"
      exit 1
    fi
    echo "ok: everything is gone"
    ;;
  *)
    echo "usage: run.sh prepare | create | grow | stop | start | import | destroy" >&2
    exit 2
    ;;
esac
