#!/usr/bin/env bash
# Compares a Compose project in the checked-out revision with a base revision.
# Findings never change the exit code. Only a usage or setup error does.
set -euo pipefail

fail() {
  printf '::error::%s\n' "$1"
  exit 1
}

cd "$GITHUB_WORKSPACE"

overrides=()
while IFS= read -r line; do
  [[ -z "$line" ]] || overrides+=("$line")
done <<<"$OVERRIDE_FILES_INPUT"

for path in "$COMPOSE_FILE_INPUT" ${overrides[@]+"${overrides[@]}"} "$CONTEXT_FILE_INPUT"; do
  case "/$path/" in
    //*/* | */../*) fail 'File inputs must be paths inside the repository.' ;;
  esac
done

base_commit="$(git rev-parse --verify --quiet --end-of-options "$BASE_REF_INPUT^{commit}")" ||
  fail 'The base revision is not available. Check out the repository with fetch-depth: 2 or more.'

work="$(mktemp -d "$RUNNER_TEMP/exposuremap.XXXXXX")"
trap 'git worktree remove --force "$work/base" 2>/dev/null || true' EXIT
git -c core.hooksPath=/dev/null worktree add --quiet --detach "$work/base" "$base_commit"

(cd "$GITHUB_ACTION_PATH" && GOWORK=off CGO_ENABLED=0 go build -buildvcs=false -o "$work/exposuremap" ./cmd/exposuremap)

base_file="$work/base/$COMPOSE_FILE_INPUT"
head_file="$COMPOSE_FILE_INPUT"
base_args=(--base-root "$work/base")
head_args=(--head-root .)
if [[ ! -e "$base_file" && ! -L "$base_file" ]]; then
  [[ -e "$head_file" || -L "$head_file" ]] || fail 'The Compose file exists in neither revision.'
  # A new project is compared with one that has no services.
  base_file="$work/empty.yaml"
  printf 'services: {}\n' >"$base_file"
  base_args=()
else
  for path in ${overrides[@]+"${overrides[@]}"}; do
    # An override that the change adds did not apply to the base.
    if [[ -e "$work/base/$path" || -L "$work/base/$path" ]]; then
      base_args+=(--base-override "$work/base/$path")
    fi
  done
fi
if [[ ! -e "$head_file" && ! -L "$head_file" ]]; then
  printf 'The Compose file was removed, so there is nothing left to expose.\n' >>"$GITHUB_STEP_SUMMARY"
  printf 'complete=false\n' >>"$GITHUB_OUTPUT"
  exit 0
fi
for path in ${overrides[@]+"${overrides[@]}"}; do
  head_args+=(--head-override "$path")
done
context_args=()
[[ -z "$CONTEXT_FILE_INPUT" ]] || context_args=(--context "$CONTEXT_FILE_INPUT")

compare() {
  "$work/exposuremap" diff --base "$base_file" ${base_args[@]+"${base_args[@]}"} \
    --head "$head_file" "${head_args[@]}" ${context_args[@]+"${context_args[@]}"} --format "$1"
}
compare markdown >"$work/report.md"
compare sarif >"$work/report.sarif"
compare json >"$work/report.json"

# The step summary is limited to 1 MiB.
if (($(wc -c <"$work/report.md") < 1000000)); then
  cat "$work/report.md" >>"$GITHUB_STEP_SUMMARY"
else
  printf 'The ExposureMap report is too large for a step summary. Use the markdown-file output.\n' >>"$GITHUB_STEP_SUMMARY"
fi

complete=true
if grep -q '^  "complete": false,$' "$work/report.json"; then
  complete=false
  printf '::warning::ExposureMap could not fully analyze this change. The report lists the reason.\n'
fi
{
  printf 'complete=%s\n' "$complete"
  printf 'markdown-file=%s\n' "$work/report.md"
  printf 'sarif-file=%s\n' "$work/report.sarif"
} >>"$GITHUB_OUTPUT"
