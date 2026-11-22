#!/usr/bin/env bash

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
current_dir="${CLAIRVEIL_PRIVACY_ZK_ARTIFACT_DIR:-}"
previous_dir="${CLAIRVEIL_PRIVACY_PREVIOUS_ZK_ARTIFACT_DIR:-}"
work_dir="$(mktemp -d)"

cleanup() {
	rm -rf "$work_dir"
}
trap cleanup EXIT

fail() {
	echo "JoinSplit artifact rotation validation failed: $*" >&2
	exit 1
}

if [[ -z "$current_dir" || -z "$previous_dir" ]]; then
	fail "legacy NoteV1 rotation validation requires both CLAIRVEIL_PRIVACY_ZK_ARTIFACT_DIR and CLAIRVEIL_PRIVACY_PREVIOUS_ZK_ARTIFACT_DIR; for current V2 artifacts use clairveil-setup --out <new-directory> --development and the operations guide"
fi
[[ -d "$current_dir" ]] || fail "current artifact directory does not exist: $current_dir"
[[ -d "$previous_dir" ]] || fail "previous artifact directory does not exist: $previous_dir"

current_dir="$(cd "$current_dir" && pwd -P)"
previous_dir="$(cd "$previous_dir" && pwd -P)"
[[ "$current_dir" != "$previous_dir" ]] || fail "current and previous artifact directories must differ"

for artifact_dir in "$current_dir" "$previous_dir"; do
	for filename in \
		privacy_zk_manifest.json \
		privacy_joinsplit_r1cs.bin \
		privacy_joinsplit_pk.bin \
		privacy_joinsplit_vk.bin; do
		[[ -f "$artifact_dir/$filename" ]] || fail "missing artifact input: $artifact_dir/$filename"
	done
done

export CLAIRVEIL_PRIVACY_ZK_ARTIFACT_DIR="$current_dir"
export CLAIRVEIL_PRIVACY_PREVIOUS_ZK_ARTIFACT_DIR="$previous_dir"

# This evidence predates the uint128 Deposit/Spend schemas and gnark v0.16.
# Use its registry, solver and genesis implementation for the supplied pair.
verifier_commit=15031b7a51de1bead673117594a05e07d5af14ca
verifier_dir="$work_dir/verifier"
history_repo="${CLAIRVEIL_JOINSPLIT_HISTORY_REPO:-$repo_root}"
mkdir "$verifier_dir"
git -C "$history_repo" archive "$verifier_commit" | tar -x -C "$verifier_dir" || \
	fail "set CLAIRVEIL_JOINSPLIT_HISTORY_REPO to a local Git repository containing $verifier_commit"
export GOWORK=off

run_exact_test() {
	local source_dir="$1"
	local package="$2"
	local test_name="$3"
	local gate_env="${4:-}"
	local list_output="$work_dir/${test_name}.list"
	local test_output="$work_dir/${test_name}.test"

	(
		cd "$source_dir"
		go test "$package" -list "^${test_name}$" >"$list_output"
	) || fail "could not list $package/$test_name"
	[[ "$(grep -Fxc "$test_name" "$list_output" || true)" == "1" ]] || fail "exact test is missing or ambiguous: $package/$test_name"

	local -a test_command=(go test "$package" -run "^${test_name}$" -count=1 -p=1 -v)
	if [[ -n "$gate_env" ]]; then
		test_command=(env "$gate_env=1" "${test_command[@]}")
	fi
	if ! (
		cd "$source_dir"
		"${test_command[@]}" 2>&1 | tee "$test_output"
	); then
		fail "go test failed: $package/$test_name"
	fi

	grep -Fxq "=== RUN   $test_name" "$test_output" || fail "test did not run: $package/$test_name"
	grep -Eq "^--- PASS: ${test_name} \\(.*\\)$" "$test_output" || fail "exact test did not pass: $package/$test_name"
	if grep -Eq '^--- SKIP:|\[no tests to run\]|warning: no tests to run' "$test_output"; then
		fail "skip or empty test selection detected: $package/$test_name"
	fi
}

run_exact_test \
	"$repo_root" \
	./x/privacy/zk \
	TestJoinSplitArtifactRotationSnapshotValidation

run_exact_test \
	"$repo_root" \
	./x/privacy/circuit \
	TestJoinSplitCircuitEnforcesDisclosureBlindingSeparationV1

run_exact_test \
	"$verifier_dir" \
	./x/privacy/zk \
	TestJoinSplitDevelopmentArtifactRotationGate \
	CLAIRVEIL_RUN_JOINSPLIT_ARTIFACT_ROTATION_GATE
run_exact_test \
	"$verifier_dir" \
	./x/privacy/circuit \
	TestJoinSplitOldAndNewProofIdentitiesAreMutuallyExclusive \
	CLAIRVEIL_RUN_JOINSPLIT_ARTIFACT_PROOF_ROTATION_GATE
run_exact_test \
	"$verifier_dir" \
	./x/privacy \
	TestFreshGenesisUsesRotatedJoinSplitIdentity \
	CLAIRVEIL_RUN_JOINSPLIT_FRESH_GENESIS_GATE

echo "Verified checkout snapshot and circuit regressions, historical NoteV1 readiness, source-bound R1CS, proof/VK rotation and fresh genesis"
