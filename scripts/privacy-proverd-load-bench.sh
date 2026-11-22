#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

proverd_url="${PROVERD_URL:-}"
proverd_urls="${PROVERD_URLS:-}"
if [[ -z "$proverd_url" && -z "$proverd_urls" ]]; then
  echo "PROVERD_URL or PROVERD_URLS is required, for example PROVERD_URL=http://127.0.0.1:9090 or PROVERD_URLS=http://127.0.0.1:9090,http://127.0.0.1:9091" >&2
  exit 1
fi

bench_out_dir="${BENCH_OUT_DIR:-benchmarks/privacy-proverd-load}"
result_family="${RESULT_FAMILY:-privacy-proverd-load}"
profile="${PROVERLOAD_PROFILE:-audit_field_only}"
concurrency="${PROVERLOAD_CONCURRENCY:-1,2}"
duration="${PROVERLOAD_DURATION:-30s}"
warmup="${PROVERLOAD_WARMUP:-5s}"
timeout="${PROVERLOAD_TIMEOUT:-2m}"
telemetry_interval="${PROVERLOAD_TELEMETRY_INTERVAL:-1s}"
allow_unhealthy_endpoints="${PROVERLOAD_ALLOW_UNHEALTHY_ENDPOINTS:-0}"
fixture_bundle="${PROVERLOAD_FIXTURE_BUNDLE:-}"
transfer_request="${PROVERLOAD_TRANSFER_REQUEST:-}"
withdraw_request="${PROVERLOAD_WITHDRAW_REQUEST:-}"
audit_request="${PROVERLOAD_AUDIT_REQUEST:-}"
bearer_token="${PROVERD_BEARER_TOKEN:-${CLAIRVEIL_PROVERD_BEARER_TOKEN:-${CLAIRVEIL_PRIVACY_PROVER_BEARER_TOKEN:-}}}"
run_profile="${RUN_PROFILE:-smoke}"
claim_types="${CLAIM_TYPES:-prover_rps}"
machine_profile="${MACHINE_PROFILE:-}"
cpu_governor="${CPU_GOVERNOR:-}"
memory_gib="${MEMORY_GIB:-}"
claim_steady_state_seconds="${CLAIM_STEADY_STATE_SECONDS:-0}"
claim_load_profile="${CLAIM_LOAD_PROFILE:-}"
claim_preflight_mode="${CLAIM_PREFLIGHT_MODE:-}"
claim_auth_enabled="${CLAIM_AUTH_ENABLED:-}"
claim_instance_profile="${CLAIM_INSTANCE_PROFILE:-}"
claim_prover_config_file="${CLAIM_PROVER_CONFIG_FILE:-}"
claim_prover_config_sha256="${CLAIM_PROVER_CONFIG_SHA256:-}"
claim_latency_p99_slo_ms="${CLAIM_LATENCY_P99_SLO_MS:-}"
claim_rss_stable="${CLAIM_RSS_STABLE:-}"
claim_saturation_profile="${CLAIM_SATURATION_PROFILE:-}"
claim_saturation_profile_file="${CLAIM_SATURATION_PROFILE_FILE:-}"
claim_saturation_profile_sha256="${CLAIM_SATURATION_PROFILE_SHA256:-}"

source_commit="$(git rev-parse HEAD 2>/dev/null || true)"
source_dirty="false"
source_status="$(git status --short --untracked-files=all -- . 2>/dev/null || true)"
if [[ -n "$(printf '%s\n' "$source_status" | awk 'NF { status=substr($0,1,2); path=substr($0,4); if (status=="??" && path ~ /^benchmarks\/(privacy-circuits|privacy-proverd|privacy-localnet|privacy-transfer-batch-localnet|privacy-proverd-load|privacy-proverd-scale|privacy-localnet-tps|privacy-user-latency|privacy-bulk-transfer|privacy-bulk-readiness|public-capacity)\//) next; if (status=="??" && path ~ /^(clairveild|clairveil-setup|clairveil-verify|clairveil-proverd|clairveil-benchreport|clairveil-proverload|clairveil-localnetload|clairveil-userlatency|clairveil-bulktransferbench)$/) next; print }')" ]]; then
  source_dirty="true"
fi

mkdir -p "$bench_out_dir"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
summary_file="$bench_out_dir/load-summary-$stamp.json"
run_started_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

load_args=(
  run ./cmd/clairveil-proverload
  -profile "$profile"
  -concurrency "$concurrency"
  -duration "$duration"
  -warmup "$warmup"
  -timeout "$timeout"
  -telemetry-interval "$telemetry_interval"
  -out "$summary_file"
)
if [[ -n "$proverd_urls" ]]; then
  load_args+=(-base-urls "$proverd_urls")
else
  load_args+=(-base-url "$proverd_url")
fi
if [[ "$allow_unhealthy_endpoints" == "1" ]]; then
  load_args+=(-allow-unhealthy-endpoints)
fi
if [[ -n "$fixture_bundle" ]]; then
  load_args+=(-fixture-bundle "$fixture_bundle")
fi
if [[ -n "$transfer_request" ]]; then
  load_args+=(-transfer-request "$transfer_request")
fi
if [[ -n "$withdraw_request" ]]; then
  load_args+=(-withdraw-request "$withdraw_request")
fi
if [[ -n "$audit_request" ]]; then
  load_args+=(-audit-request "$audit_request")
fi

echo "running external clairveil-proverd load benchmark"
if [[ -n "$proverd_urls" ]]; then
  echo "  PROVERD_URLS=$proverd_urls"
else
  echo "  PROVERD_URL=$proverd_url"
fi
echo "  PROVERLOAD_PROFILE=$profile"
echo "  PROVERLOAD_CONCURRENCY=$concurrency"
echo "  PROVERLOAD_DURATION=$duration"
echo "  PROVERLOAD_TELEMETRY_INTERVAL=$telemetry_interval"
echo "  PROVERLOAD_ALLOW_UNHEALTHY_ENDPOINTS=$allow_unhealthy_endpoints"
if [[ -n "$fixture_bundle" ]]; then
  echo "  PROVERLOAD_FIXTURE_BUNDLE=$fixture_bundle"
elif [[ "$profile" == "audit_field_only" ]]; then
  echo "  PROVERLOAD_AUDIT_REQUEST=${audit_request:+<provided>}"
else
  echo "  PROVERLOAD_FIXTURE_BUNDLE=<generated prover-valid requests>"
fi
CLAIRVEIL_PROVERD_BEARER_TOKEN="$bearer_token" go "${load_args[@]}"
run_ended_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
cp "$summary_file" "$bench_out_dir/latest-load-summary.json"

report_args=(
  run ./cmd/clairveil-benchreport
  -benchmark-summaries "$summary_file"
  -out "$bench_out_dir"
  -commit "$source_commit"
  -dirty "$source_dirty"
  -result-family "$result_family"
  -source-files "$summary_file"
  -run-started-at "$run_started_at"
  -run-ended-at "$run_ended_at"
  -run-profile "$run_profile"
  -claim-steady-state-seconds "$claim_steady_state_seconds"
)
if [[ "$profile" == "audit_field_only" ]]; then
  report_args+=(-active-set-id "privacy-note-v1-u128-audit-field-v2")
fi
if [[ -n "$claim_types" ]]; then
  report_args+=(-claim-types "$claim_types")
fi
if [[ -n "$machine_profile" ]]; then
  report_args+=(-machine-profile "$machine_profile")
fi
if [[ -n "$cpu_governor" ]]; then
  report_args+=(-cpu-governor "$cpu_governor")
fi
if [[ -n "$memory_gib" ]]; then
  report_args+=(-memory-gib "$memory_gib")
fi
if [[ -n "$claim_load_profile" ]]; then
  report_args+=(-claim-load-profile "$claim_load_profile")
fi
if [[ -n "$claim_preflight_mode" ]]; then
  report_args+=(-claim-preflight-mode "$claim_preflight_mode")
fi
if [[ -n "$claim_auth_enabled" ]]; then
  report_args+=(-claim-auth-enabled "$claim_auth_enabled")
fi
if [[ -n "$claim_instance_profile" ]]; then
  report_args+=(-claim-instance-profile "$claim_instance_profile")
fi
if [[ -n "$claim_prover_config_file" ]]; then
  report_args+=(-claim-prover-config-file "$claim_prover_config_file")
fi
if [[ -n "$claim_prover_config_sha256" ]]; then
  report_args+=(-claim-prover-config-sha256 "$claim_prover_config_sha256")
fi
if [[ -n "$claim_latency_p99_slo_ms" ]]; then
  report_args+=(-claim-latency-p99-slo-ms "$claim_latency_p99_slo_ms")
fi
if [[ -n "$claim_rss_stable" ]]; then
  report_args+=(-claim-rss-stable "$claim_rss_stable")
fi
if [[ -n "$claim_saturation_profile" ]]; then
  report_args+=(-claim-saturation-profile "$claim_saturation_profile")
fi
if [[ -n "$claim_saturation_profile_file" ]]; then
  report_args+=(-claim-saturation-profile-file "$claim_saturation_profile_file")
fi
if [[ -n "$claim_saturation_profile_sha256" ]]; then
  report_args+=(-claim-saturation-profile-sha256 "$claim_saturation_profile_sha256")
fi

go "${report_args[@]}"
