#!/usr/bin/env bash
# A fake cloud's hooks, for deploy/lib's tests (the contract is in
# deploy/README.md). The tests copy this directory to deploy/fake in a temp
# tree. Each hook logs its call to $FAKE_LOG, beside the fake CLIs' calls, so
# the tests see the order; the value hooks print fixed YAML. FAKE_HOOK_FAIL
# names a hook that fails instead.

_fake_hook() {
  echo "hook $*" >>"$FAKE_LOG"
  if [ "${FAKE_HOOK_FAIL:-}" = "$1" ]; then
    echo "$1 failed" >&2
    return 1
  fi
}

cloud_tenant_values() {
  _fake_hook cloud_tenant_values "$1" || return 1
  printf 'workspace:\n  cloudIdentity:\n    fake:\n      id: "id-%s"\n' "$1"
}

cloud_kms_values() {
  _fake_hook cloud_kms_values "$1" || return 1
  printf 'poppy:\n  account:\n    encryption:\n      vaultURL: https://kms.example.com/\n'
}

cloud_memory_values() {
  _fake_hook cloud_memory_values "$1" || return 1
  printf 'memory:\n  blob:\n    accountURL: https://docs.example.com\n    container: %s-documents\n' "$1"
}

cloud_before_chart() { _fake_hook cloud_before_chart "$1"; }

cloud_after_chart() { _fake_hook cloud_after_chart "$1"; }
