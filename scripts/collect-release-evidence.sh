#!/bin/sh
set -u

ARTIFACT_ROOT=${GOMEET_RELEASE_ARTIFACT_ROOT:-.release-artifacts}
RUN_GOVULNCHECK=0
RUN_RACE=0
RUN_DOCKER=0
RUN_BROWSER=0
RUN_BACKUP=0
RUN_ALL=0
SYNTAX_ONLY=0
ALLOW_DIRTY=0
ALLOW_NO_COMMITS=0

usage() {
    cat <<'USAGE'
Usage: scripts/collect-release-evidence.sh [options]

Collect local release evidence logs under .release-artifacts/.

Options:
  --artifact-root DIR  Write evidence under DIR instead of .release-artifacts
  --govulncheck       Also run govulncheck ./...
  --race              Also run go test -race ./...
  --docker            Also run scripts/docker-smoke.sh
  --browser           Also run node scripts/browser-smoke.mjs
  --backup            Also run Docker Compose SQLite backup/restore drill
  --all               Run all optional checks
  --syntax-only       Only collect environment and syntax-check logs
  --allow-dirty       Allow collecting evidence from a dirty worktree
  --allow-no-commits  Allow collecting evidence before the first commit
  -h, --help          Show this help
USAGE
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --artifact-root)
            if [ "$#" -lt 2 ]; then
                echo "--artifact-root requires a directory" >&2
                exit 2
            fi
            ARTIFACT_ROOT=$2
            shift 2
            ;;
        --govulncheck)
            RUN_GOVULNCHECK=1
            shift
            ;;
        --race)
            RUN_RACE=1
            shift
            ;;
        --docker)
            RUN_DOCKER=1
            shift
            ;;
        --browser)
            RUN_BROWSER=1
            shift
            ;;
        --backup)
            RUN_BACKUP=1
            shift
            ;;
        --all)
            RUN_GOVULNCHECK=1
            RUN_RACE=1
            RUN_DOCKER=1
            RUN_BROWSER=1
            RUN_BACKUP=1
            RUN_ALL=1
            shift
            ;;
        --syntax-only)
            SYNTAX_ONLY=1
            shift
            ;;
        --allow-dirty)
            ALLOW_DIRTY=1
            shift
            ;;
        --allow-no-commits)
            ALLOW_NO_COMMITS=1
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "unknown option: $1" >&2
            usage >&2
            exit 2
            ;;
    esac
done

timestamp=$(date -u +%Y%m%d-%H%M%S)
ARTIFACT_DIR="$ARTIFACT_ROOT/release-evidence-$timestamp"
SUMMARY="$ARTIFACT_DIR/summary.txt"

mkdir -p "$ARTIFACT_DIR" || exit 1

STATUS=0

record() {
    printf '%s\n' "$1" >>"$SUMMARY"
}

run_command() {
    name=$1
    shift
    log="$ARTIFACT_DIR/$name.log"

    record ""
    record "$*"
    printf 'Running %s\n' "$*"

    "$@" >"$log" 2>&1
    status=$?

    if [ "$status" -eq 0 ]; then
        record "result: PASS ($log)"
    else
        record "result: FAIL status=$status ($log)"
        STATUS=1
    fi
}

run_optional_command() {
    tool=$1
    name=$2
    shift 2

    if ! command -v "$tool" >/dev/null 2>&1; then
        log="$ARTIFACT_DIR/$name.log"
        printf '%s is not available; skipped %s\n' "$tool" "$*" >"$log"
        record ""
        record "$*"
        record "result: SKIP missing $tool ($log)"
        printf 'Skipping %s; %s is not available\n' "$*" "$tool"
        return 0
    fi

    run_command "$name" "$@"
}

require_tool() {
    tool=$1
    if command -v "$tool" >/dev/null 2>&1; then
        return 0
    fi
    log="$ARTIFACT_DIR/$tool-required.log"
    printf '%s is required by --all but is not available\n' "$tool" >"$log"
    record "$tool: FAIL missing ($log)"
    printf 'Cannot complete --all; %s is not available\n' "$tool" >&2
    STATUS=1
}

record_git_preflight() {
    log="$ARTIFACT_DIR/git-preflight.log"

    {
        printf 'Git preflight collected at %s UTC\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        printf '\nRepository:\n'
        git rev-parse --show-toplevel 2>&1 || true
        printf '\nHEAD:\n'
        if git rev-parse --verify HEAD >/dev/null 2>&1; then
            git rev-parse HEAD 2>&1 || true
            git log -1 --format='%h %ci %s' 2>&1 || true
        else
            printf 'NO COMMITS\n'
        fi
        printf '\nBranch:\n'
        git branch --show-current 2>&1 || true
        printf '\nWorking tree porcelain status:\n'
        git status --porcelain --untracked-files=all 2>&1 || true
        printf '\nWorking tree human status:\n'
        git status --short --branch 2>&1 || true
        printf '\nRecent commits:\n'
        git log --oneline -10 2>&1 || true
    } >"$log"

    record "git preflight: $log"

    if ! git rev-parse --verify HEAD >/dev/null 2>&1; then
        if [ "$ALLOW_NO_COMMITS" -eq 1 ]; then
            record "git commits: ALLOWED no commits"
            printf 'Warning: collecting evidence before the first commit because --allow-no-commits was set\n' >&2
        else
            record "git commits: FAIL no commits; rerun with --allow-no-commits to override"
            printf 'Refusing release evidence: repository has no commits. Rerun with --allow-no-commits to override.\n' >&2
            STATUS=1
        fi
    else
        record "git commit: $(git rev-parse HEAD)"
    fi

    if [ -n "$(git status --porcelain --untracked-files=all 2>/dev/null)" ]; then
        if [ "$ALLOW_DIRTY" -eq 1 ]; then
            record "worktree: ALLOWED dirty"
            printf 'Warning: collecting evidence from a dirty worktree because --allow-dirty was set\n' >&2
        else
            record "worktree: FAIL dirty; rerun with --allow-dirty to override"
            printf 'Refusing release evidence: working tree is dirty. Rerun with --allow-dirty to override.\n' >&2
            STATUS=1
        fi
    else
        record "worktree: clean"
    fi
}

{
    printf 'Release evidence collected at %s UTC\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    printf 'Artifact directory: %s\n' "$ARTIFACT_DIR"
    printf 'Commit:\n'
    git rev-parse HEAD 2>&1 || true
    printf '\nBranch:\n'
    git branch --show-current 2>&1 || true
    printf '\nWorking tree status:\n'
    git status --short --branch 2>&1 || true
    printf '\nRecent commits:\n'
    git log --oneline -10 2>&1 || true
    printf '\nEnvironment:\n'
    go version 2>&1 || true
    node --version 2>&1 || true
    docker version 2>&1 || true
    govulncheck -version 2>&1 || true
    uname -a 2>&1 || true
} >"$ARTIFACT_DIR/environment.txt"

record "Release evidence summary"
record "artifact directory: $ARTIFACT_DIR"
record "environment: $ARTIFACT_DIR/environment.txt"

record_git_preflight

if [ "$RUN_ALL" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    require_tool govulncheck
    require_tool docker
    require_tool node
fi

if [ "$STATUS" -ne 0 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    record "preflight: FAIL"
    record "overall: FAIL"
    printf 'Release evidence artifacts: %s\n' "$ARTIFACT_DIR"
    printf 'Summary: %s\n' "$SUMMARY"
    exit "$STATUS"
fi

run_command shell-syntax sh -n scripts/docker-smoke.sh
run_optional_command node browser-syntax node --check scripts/browser-smoke.mjs
run_command evidence-script-syntax sh -n scripts/collect-release-evidence.sh

if [ "$SYNTAX_ONLY" -eq 0 ]; then
    run_command go-test go test ./...
    run_command http-e2e go test ./internal/e2e -run TestPackage2HTTPSmoke -count=1
fi

if [ "$RUN_GOVULNCHECK" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    run_optional_command govulncheck govulncheck govulncheck ./...
fi

if [ "$RUN_RACE" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    run_command race-tests go test -race ./...
fi

if [ "$RUN_DOCKER" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    run_optional_command docker docker-smoke scripts/docker-smoke.sh
fi

if [ "$RUN_BROWSER" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    run_optional_command node browser-smoke node scripts/browser-smoke.mjs
fi

if [ "$RUN_BACKUP" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    GOMEET_SMOKE_ARTIFACT_DIR="$ARTIFACT_DIR" run_optional_command docker docker-backup-restore scripts/docker-smoke.sh --backup-restore
fi

record ""
if [ "$STATUS" -eq 0 ]; then
    record "overall: PASS"
else
    record "overall: FAIL"
fi

printf 'Release evidence artifacts: %s\n' "$ARTIFACT_DIR"
printf 'Summary: %s\n' "$SUMMARY"
exit "$STATUS"
