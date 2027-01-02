#!/usr/bin/env bash
# Compares a Compose project in the checked-out revision with a base revision.
# Findings never change the exit code. Only a usage or setup error does.
set -euo pipefail

fail() {
  printf '::error::%s\n' "$1"
  exit 1
}

cd "$GITHUB_WORKSPACE"

# canonical prints a path the way git writes it, without empty and dot parts.
canonical() {
  local path="/$1/"
  while [[ "$path" == *//* || "$path" == */./* ]]; do
    path="${path//\/\///}"
    path="${path//\/.\///}"
  done
  path="${path#/}"
  printf '%s' "${path%/}"
}

overrides=()
while IFS= read -r line; do
  # Trailing spaces and the line endings of Windows are not part of a name.
  line="${line%"${line##*[![:space:]]}"}"
  [[ -z "$line" ]] || overrides+=("$line")
done <<<"$OVERRIDE_FILES_INPUT"

[[ -n "$COMPOSE_FILE_INPUT" ]] || fail 'The compose-file input is empty.'
for path in "$COMPOSE_FILE_INPUT" ${overrides[@]+"${overrides[@]}"} "$CONTEXT_FILE_INPUT"; do
  case "/$path/" in
    //*/* | */../*) fail 'File inputs must be paths inside the repository.' ;;
  esac
done

COMPOSE_FILE_INPUT="$(canonical "$COMPOSE_FILE_INPUT")"
[[ -n "$COMPOSE_FILE_INPUT" ]] || fail 'The compose-file input names the repository itself.'
CONTEXT_FILE_INPUT="$(canonical "$CONTEXT_FILE_INPUT")"
for index in ${overrides[@]+"${!overrides[@]}"}; do
  overrides[index]="$(canonical "${overrides[index]}")"
done

base_commit="$(git rev-parse --verify --quiet --end-of-options "$BASE_REF_INPUT^{commit}")" || {
  [[ "$(git rev-parse --is-shallow-repository)" == true ]] ||
    fail 'The base revision does not exist. The first commit of a repository has no base.'
  fail 'The base revision is not available. Check out the repository with fetch-depth: 2 or more.'
}

inputs=("$COMPOSE_FILE_INPUT" ${overrides[@]+"${overrides[@]}"})
[[ -z "$CONTEXT_FILE_INPUT" ]] || inputs+=("$CONTEXT_FILE_INPUT")
untracked="$(git --literal-pathspecs ls-files --others -- "${inputs[@]}")"
{ [[ -z "$untracked" ]] && git --literal-pathspecs diff --quiet --no-ext-diff --no-textconv HEAD -- "${inputs[@]}"; } ||
  printf '::warning::A file input differs from the checked-out commit. The report covers the file in the working directory.\n'

# base_path prints where the base has the file: at the same path, or at the path
# that the change moved it from.
base_path() {
  local from to
  if [[ ! -e "$work/base/$1" && ! -L "$work/base/$1" ]]; then
    while IFS= read -r -d '' _ && IFS= read -r -d '' from && IFS= read -r -d '' to; do
      if [[ "$to" == "$1" ]]; then
        printf '%s' "$from"
        return
      fi
    done <"$work/moved"
  fi
  printf '%s' "$1"
}

# in_submodule reports whether the base has a submodule where the path leads.
in_submodule() {
  local directory="$1"
  while [[ "$directory" == */* ]]; do
    directory="${directory%/*}"
    [[ "$(git --literal-pathspecs ls-tree "$base_commit" -- "$directory")" != 160000* ]] || return 0
  done
  return 1
}

work="$(mktemp -d "$RUNNER_TEMP/exposuremap.XXXXXX")"
trap 'git worktree remove --force "$work/base" 2>/dev/null || true' EXIT
git -c core.hooksPath=/dev/null worktree add --quiet --detach "$work/base" "$base_commit"

(cd "$GITHUB_ACTION_PATH" && GOWORK=off CGO_ENABLED=0 go build -buildvcs=false -o "$work/exposuremap" ./cmd/exposuremap)

git diff-tree -r -z --find-renames --diff-filter=R --name-status "$base_commit" HEAD >"$work/moved"
base_name="$(base_path "$COMPOSE_FILE_INPUT")"
[[ "$base_name" == "$COMPOSE_FILE_INPUT" ]] ||
  printf '::notice::The change moves the Compose file. The report compares it with the file at the old path.\n'
base_file="$work/base/$base_name"
head_file="$COMPOSE_FILE_INPUT"
base_args=(--base-root "$work/base")
head_args=(--head-root .)
if [[ ! -e "$base_file" && ! -L "$base_file" ]]; then
  if in_submodule "$COMPOSE_FILE_INPUT"; then
    printf '::warning::The Compose file is in a submodule, so its base revision is not available.\n'
    printf 'The Compose file is in a submodule, which this action cannot compare.\n' >>"$GITHUB_STEP_SUMMARY"
    printf 'complete=false\n' >>"$GITHUB_OUTPUT"
    exit 0
  fi
  [[ -e "$head_file" || -L "$head_file" ]] || fail 'The Compose file exists in neither revision.'
  printf '::notice::The Compose file is new, so the report compares it with a project without services.\n'
  # A new project is compared with one that has no services.
  base_file="$work/empty.yaml"
  printf 'services: {}\n' >"$base_file"
  base_args=()
else
  for path in ${overrides[@]+"${overrides[@]}"}; do
    # An override that the change adds did not apply to the base.
    path="$(base_path "$path")"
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
  # An override that the change deletes no longer applies to the head.
  if [[ ! -e "$path" && ! -L "$path" && -e "$work/base/$path" ]]; then
    printf '::notice::The change deletes an override file, so it counts only for the base.\n'
    continue
  fi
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
