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
RELEASE_VERSION=
RELEASE_VERSION_EXPLICIT=0
RESOLVED_RELEASE_VERSION=
HEAD_SHA=unknown
EXPECTED_BUILD_VERSION=
DOCKER_CANDIDATE_IMAGE=
DOCKER_CANDIDATE_IMAGE_ID=
DOCKER_CANDIDATE_OWNED=0

usage() {
    cat <<'USAGE'
Usage: scripts/collect-release-evidence.sh [options]

Collect local release check logs under .release-artifacts/. Only a clean full
--all run can produce release evidence PASS.

Options:
  --artifact-root DIR  Write evidence under DIR instead of .release-artifacts
  --release-version VERSION
                       Embed VERSION in collected release artifacts
  --govulncheck       Also run govulncheck ./...
  --race              Also run go test -race ./...
  --docker            Also run scripts/docker-smoke.sh
  --browser           Also run node scripts/browser-smoke.mjs
  --backup            Also run Docker Compose SQLite backup/restore drill
  --all               Run all optional checks
  --syntax-only       Only collect environment and syntax-check logs; not release evidence
  --allow-dirty       Allow a dirty-worktree dry run; not release evidence
  --allow-no-commits  Allow a pre-commit dry run; not release evidence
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
        --release-version)
            if [ "$#" -lt 2 ]; then
                echo "--release-version requires a version" >&2
                exit 2
            fi
            RELEASE_VERSION=$2
            RELEASE_VERSION_EXPLICIT=1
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

MODE=full
if [ "$SYNTAX_ONLY" -eq 1 ]; then
    MODE=syntax-only
fi

RELEASE_EVIDENCE_CANDIDATE=1
if [ "$RUN_ALL" -eq 0 ] || [ "$SYNTAX_ONLY" -eq 1 ] || [ "$ALLOW_DIRTY" -eq 1 ] || [ "$ALLOW_NO_COMMITS" -eq 1 ]; then
    RELEASE_EVIDENCE_CANDIDATE=0
fi

record() {
    printf '%s\n' "$1" >>"$SUMMARY"
    case "$1" in
        *': FAIL'*) printf '%s\n' "$1" >&2 ;;
    esac
}

report_failed_check() {
    if [ "${GITHUB_ACTIONS:-}" = true ]; then
        # Public check annotations are readable even when the full job log requires sign-in.
        detail=$(tail -n 25 "$3" | sed -E 's/\?[^[:space:]]+/?[redacted]/g' | cut -c1-240 | tr '\r\n' '  ' | sed 's/%/%25/g')
        printf '::error title=Release evidence::%s failed (exit %s): %s\n' "$1" "$2" "$detail"
        printf '::group::%s.log\n' "$1"
        sed -E 's/\?[^[:space:]]+/?[redacted]/g' "$3"
        printf '\n::endgroup::\n'
    fi
}

cleanup_docker_candidate() {
    if [ "$DOCKER_CANDIDATE_OWNED" -ne 1 ] || [ -z "$DOCKER_CANDIDATE_IMAGE" ]; then
        return
    fi

    log="$ARTIFACT_DIR/docker-candidate-cleanup.log"
    current_image_id=$(docker image inspect --format '{{.Id}}' "$DOCKER_CANDIDATE_IMAGE" 2>/dev/null)
    if [ -z "$DOCKER_CANDIDATE_IMAGE_ID" ] || [ "$current_image_id" != "$DOCKER_CANDIDATE_IMAGE_ID" ]; then
        printf 'Temporary tag was not removed because its image ID could not be safely matched.\n' >"$log"
        record "docker candidate cleanup: WARNING preserved unmatched temporary tag $DOCKER_CANDIDATE_IMAGE ($log)"
        DOCKER_CANDIDATE_OWNED=0
        return
    fi
    if docker image rm "$DOCKER_CANDIDATE_IMAGE" >"$log" 2>&1; then
        record "docker candidate cleanup: removed temporary tag $DOCKER_CANDIDATE_IMAGE ($log)"
    else
        record "docker candidate cleanup: WARNING could not remove temporary tag $DOCKER_CANDIDATE_IMAGE ($log)"
    fi
    DOCKER_CANDIDATE_OWNED=0
}

trap cleanup_docker_candidate 0
trap 'exit 130' INT TERM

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
        report_failed_check "$name" "$status" "$log"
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

run_exact_output() {
    name=$1
    expected=$2
    shift 2
    log="$ARTIFACT_DIR/$name.log"

    record ""
    record "$*"
    printf 'Running %s\n' "$*"

    output=$("$@" 2>&1)
    status=$?
    printf '%s\n' "$output" >"$log"

    if [ "$status" -eq 0 ] && [ "$output" = "$expected" ]; then
        record "result: PASS exact output $expected ($log)"
    else
        record "result: FAIL status=$status expected=$expected ($log)"
        report_failed_check "$name" "$status" "$log"
        STATUS=1
    fi
}

require_tool() {
    tool=$1
    reason=$2
    if command -v "$tool" >/dev/null 2>&1; then
        return 0
    fi
    log="$ARTIFACT_DIR/$tool-required.log"
    printf '%s is required by %s but is not available\n' "$tool" "$reason" >"$log"
    record "$tool: FAIL missing ($log)"
    printf 'Cannot complete %s; %s is not available\n' "$reason" "$tool" >&2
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
        HEAD_SHA=$(git rev-parse HEAD)
        record "git commit: $HEAD_SHA"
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

resolve_release_identity() {
    if [ "$RELEASE_VERSION_EXPLICIT" -eq 1 ] && [ -n "$RELEASE_VERSION" ]; then
        RESOLVED_RELEASE_VERSION=$RELEASE_VERSION
        version_source=explicit
    elif [ "$HEAD_SHA" != unknown ]; then
        short_sha=$(git rev-parse --short=12 HEAD)
        RESOLVED_RELEASE_VERSION="development-$short_sha"
        version_source="derived non-release"
    else
        RESOLVED_RELEASE_VERSION=development-no-commit
        version_source="derived non-release"
    fi

    case "$RESOLVED_RELEASE_VERSION" in
        *[!A-Za-z0-9._+-]*)
            record "release version: FAIL invalid characters in $RESOLVED_RELEASE_VERSION"
            record "release version requirement: use only letters, numbers, dot, underscore, plus, and hyphen"
            STATUS=1
            ;;
    esac

    if [ "$RELEASE_EVIDENCE_CANDIDATE" -eq 1 ]; then
        if [ "$RELEASE_VERSION_EXPLICIT" -ne 1 ] || [ -z "$RELEASE_VERSION" ]; then
            record "release version: FAIL clean full --all requires --release-version VERSION"
            STATUS=1
        else
            normalized_release_version=$(printf '%s' "$RELEASE_VERSION" | tr '[:upper:]' '[:lower:]')
            case "$normalized_release_version" in
                development*)
                    record "release version: FAIL clean full --all requires a non-development version"
                    STATUS=1
                    ;;
            esac
        fi
    fi

    EXPECTED_BUILD_VERSION="$RESOLVED_RELEASE_VERSION ($HEAD_SHA)"
    record "release version: $RESOLVED_RELEASE_VERSION ($version_source)"
    record "artifact commit: $HEAD_SHA"
    record "expected version output: $EXPECTED_BUILD_VERSION"
}

record_local_binary_checksum() {
    binary=$1
    binary_name=$(basename "$binary")
    checksum_file="$binary.sha256"
    log="$ARTIFACT_DIR/local-release-sha256.log"

    if (cd "$ARTIFACT_DIR" && sha256sum "$binary_name") >"$checksum_file" 2>"$log"; then
        if (cd "$ARTIFACT_DIR" && sha256sum -c "$binary_name.sha256") >>"$log" 2>&1; then
            IFS=' ' read -r hash checksum_name <"$checksum_file"
            record "local release binary: $binary"
            record "local release binary SHA-256: $hash ($checksum_file)"
            record "local release checksum: PASS ($log)"
            return
        fi
    fi

    record "local release checksum: FAIL ($log)"
    STATUS=1
}

collect_local_release_artifact() {
    arch=$(go env GOARCH 2>/dev/null)
    if [ -z "$arch" ]; then
        arch=unknown
    fi
    binary="$ARTIFACT_DIR/gomeet-linux-$arch"
    ldflags="-s -w -X main.version=$RESOLVED_RELEASE_VERSION -X main.commit=$HEAD_SHA"

    run_command local-release-build env CGO_ENABLED=1 GOOS=linux go build -trimpath -ldflags="$ldflags" -o "$binary" ./cmd/gomeet
    if [ ! -x "$binary" ]; then
        record "local release artifact verification: FAIL binary was not built"
        STATUS=1
        return
    fi

    run_exact_output local-release-version "$EXPECTED_BUILD_VERSION" "$binary" version
    record_local_binary_checksum "$binary"
}

collect_docker_candidate_identity() {
    short_sha=$(printf '%s' "$HEAD_SHA" | cut -c1-12)
    if [ -z "$short_sha" ] || [ "$HEAD_SHA" = unknown ]; then
        short_sha=unknown
    fi
    DOCKER_CANDIDATE_IMAGE="gomeet:release-candidate-$short_sha-$timestamp-$$"
    iid_file="$ARTIFACT_DIR/docker-candidate.iid"
    identity_file="$ARTIFACT_DIR/docker-candidate-identity.txt"

    if docker image inspect "$DOCKER_CANDIDATE_IMAGE" >/dev/null 2>&1; then
        record "docker candidate: FAIL temporary tag already exists: $DOCKER_CANDIDATE_IMAGE"
        STATUS=1
        return
    fi

    run_command docker-candidate-build docker build --iidfile "$iid_file" --build-arg "VERSION=$RESOLVED_RELEASE_VERSION" --build-arg "COMMIT=$HEAD_SHA" -t "$DOCKER_CANDIDATE_IMAGE" .
    if ! docker image inspect "$DOCKER_CANDIDATE_IMAGE" >/dev/null 2>&1; then
        record "docker candidate identity: FAIL image was not built"
        STATUS=1
        return
    fi
    DOCKER_CANDIDATE_OWNED=1

    run_exact_output docker-candidate-version "$EXPECTED_BUILD_VERSION" docker run --rm "$DOCKER_CANDIDATE_IMAGE" version

    image_id=$(docker image inspect --format '{{.Id}}' "$DOCKER_CANDIDATE_IMAGE" 2>/dev/null)
    repo_digests=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$DOCKER_CANDIDATE_IMAGE" 2>/dev/null)
    built_iid=
    if [ -f "$iid_file" ]; then
        IFS= read -r built_iid <"$iid_file" || true
    fi
    {
        printf 'temporary candidate tag: %s\n' "$DOCKER_CANDIDATE_IMAGE"
        printf 'version output: %s\n' "$EXPECTED_BUILD_VERSION"
        printf 'image ID: %s\n' "$image_id"
        if [ -n "$repo_digests" ]; then
            printf 'repo digests:\n%s\n' "$repo_digests"
        else
            printf 'repo digests: unavailable for local-only image\n'
        fi
    } >"$identity_file"

    if [ -z "$image_id" ]; then
        record "docker candidate identity: FAIL missing image ID ($identity_file)"
        STATUS=1
        return
    fi
    if [ "$built_iid" != "$image_id" ]; then
        record "docker candidate identity: FAIL build image ID does not match inspected image ID ($identity_file)"
        STATUS=1
        return
    fi
    DOCKER_CANDIDATE_IMAGE_ID=$image_id
    record "docker candidate tag: $DOCKER_CANDIDATE_IMAGE (temporary)"
    record "docker candidate image ID: $image_id ($identity_file)"
    if [ -n "$repo_digests" ]; then
        record "docker candidate repo digest: available ($identity_file)"
    else
        record "docker candidate repo digest: unavailable for local-only image ($identity_file)"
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
record "selected mode: $MODE"
record "selected flags: all=$RUN_ALL govulncheck=$RUN_GOVULNCHECK race=$RUN_RACE docker=$RUN_DOCKER browser=$RUN_BROWSER backup=$RUN_BACKUP syntax-only=$SYNTAX_ONLY allow-dirty=$ALLOW_DIRTY allow-no-commits=$ALLOW_NO_COMMITS release-version-explicit=$RELEASE_VERSION_EXPLICIT"
if [ "$RELEASE_EVIDENCE_CANDIDATE" -eq 1 ]; then
    record "classification: release evidence candidate (clean full --all run)"
else
    record "classification: NOT RELEASE EVIDENCE"
    if [ "$RUN_ALL" -eq 0 ]; then
        record "classification reason: full --all was not selected"
    fi
    if [ "$SYNTAX_ONLY" -eq 1 ]; then
        record "classification reason: syntax-only mode"
    fi
    if [ "$ALLOW_DIRTY" -eq 1 ]; then
        record "classification reason: --allow-dirty was selected"
    fi
    if [ "$ALLOW_NO_COMMITS" -eq 1 ]; then
        record "classification reason: --allow-no-commits was selected"
    fi
fi

record_git_preflight
resolve_release_identity

if [ "$RUN_ALL" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    require_tool govulncheck "--all"
    require_tool node "--all"
fi
if [ "$SYNTAX_ONLY" -eq 0 ]; then
    require_tool go "release artifact collection"
    require_tool sha256sum "release artifact collection"
fi
if { [ "$RUN_DOCKER" -eq 1 ] || [ "$RUN_BACKUP" -eq 1 ]; } && [ "$SYNTAX_ONLY" -eq 0 ]; then
    require_tool docker "selected Docker checks"
fi

if [ "$STATUS" -ne 0 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    record "preflight: FAIL"
    record "overall: FAIL"
    if [ "$RELEASE_EVIDENCE_CANDIDATE" -eq 1 ]; then
        record "release evidence: FAIL"
    else
        record "release evidence: NOT RELEASE EVIDENCE"
    fi
    printf 'Release evidence artifacts: %s\n' "$ARTIFACT_DIR"
    printf 'Summary: %s\n' "$SUMMARY"
    exit "$STATUS"
fi

run_command shell-syntax sh -n scripts/docker-smoke.sh
run_command backup-script-syntax sh -n scripts/backup-compose.sh
run_optional_command node browser-syntax node --check scripts/browser-smoke.mjs
run_command evidence-script-syntax sh -n scripts/collect-release-evidence.sh

if [ "$SYNTAX_ONLY" -eq 0 ]; then
    collect_local_release_artifact
    run_command templ-generated go run github.com/a-h/templ/cmd/templ@v0.3.1020 generate -check
    run_command go-test go test ./...
    run_command http-e2e go test ./internal/e2e -run TestPackage2HTTPSmoke -count=1
fi

if [ "$RUN_GOVULNCHECK" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    run_optional_command govulncheck govulncheck govulncheck ./...
fi

if [ "$RUN_RACE" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    run_command race-tests go test -race ./...
fi

if { [ "$RUN_DOCKER" -eq 1 ] || [ "$RUN_BACKUP" -eq 1 ]; } && [ "$SYNTAX_ONLY" -eq 0 ]; then
    if command -v docker >/dev/null 2>&1; then
        collect_docker_candidate_identity
        run_command caddy-compose-config env \
            GOMEET_DOMAIN=release.invalid \
            ACME_EMAIL=release@example.com \
            GOMEET_IMAGE="$DOCKER_CANDIDATE_IMAGE" \
            docker compose -f compose.yaml -f compose.caddy.yaml config --quiet
        run_command caddy-config docker run --rm --network none \
            -e GOMEET_DOMAIN=release.invalid \
            -e ACME_EMAIL=release@example.com \
            -v "$(pwd)/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" \
            caddy:2.10.2-alpine@sha256:4c6e91c6ed0e2fa03efd5b44747b625fec79bc9cd06ac5235a779726618e530d \
            caddy validate --config /etc/caddy/Caddyfile
    fi
    if [ -z "$DOCKER_CANDIDATE_IMAGE_ID" ]; then
        record "selected Docker checks: FAIL candidate image identity is unavailable; no fallback build was run"
        STATUS=1
    fi
fi

if [ "$RUN_DOCKER" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ] && [ -n "$DOCKER_CANDIDATE_IMAGE_ID" ]; then
    record "docker application smoke image: $DOCKER_CANDIDATE_IMAGE ($DOCKER_CANDIDATE_IMAGE_ID)"
    run_optional_command docker docker-smoke env \
        GOMEET_SMOKE_PREBUILT_IMAGE=1 \
        GOMEET_IMAGE="$DOCKER_CANDIDATE_IMAGE" \
        GOMEET_SMOKE_EXPECTED_IMAGE_ID="$DOCKER_CANDIDATE_IMAGE_ID" \
        scripts/docker-smoke.sh
fi

if [ "$RUN_BROWSER" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ]; then
    run_optional_command node browser-smoke env GOMEET_BROWSER_SMOKE_BINARY="$binary" node scripts/browser-smoke.mjs
fi

if [ "$RUN_BACKUP" -eq 1 ] && [ "$SYNTAX_ONLY" -eq 0 ] && [ -n "$DOCKER_CANDIDATE_IMAGE_ID" ]; then
    record "docker backup/restore smoke image: $DOCKER_CANDIDATE_IMAGE ($DOCKER_CANDIDATE_IMAGE_ID)"
    run_optional_command docker docker-backup-restore env \
        GOMEET_SMOKE_PREBUILT_IMAGE=1 \
        GOMEET_IMAGE="$DOCKER_CANDIDATE_IMAGE" \
        GOMEET_SMOKE_EXPECTED_IMAGE_ID="$DOCKER_CANDIDATE_IMAGE_ID" \
        GOMEET_SMOKE_ARTIFACT_DIR="$ARTIFACT_DIR" \
        scripts/docker-smoke.sh --backup-restore
fi

# Retain a second local tag only after every check passed on a clean commit.
# Publication is a separate step, with no registry credentials in this script.
if [ "$STATUS" -eq 0 ] && [ "$RELEASE_EVIDENCE_CANDIDATE" -eq 1 ] && [ -n "${GOMEET_RELEASE_IMAGE:-}" ]; then
    run_command docker-release-tag docker tag "$DOCKER_CANDIDATE_IMAGE_ID" "$GOMEET_RELEASE_IMAGE"
fi

cleanup_docker_candidate

record ""
if [ "$STATUS" -eq 0 ]; then
    record "overall: PASS"
else
    record "overall: FAIL"
fi
if [ "$RELEASE_EVIDENCE_CANDIDATE" -eq 1 ]; then
    if [ "$STATUS" -eq 0 ]; then
        record "release evidence: PASS"
    else
        record "release evidence: FAIL"
    fi
else
    record "release evidence: NOT RELEASE EVIDENCE"
fi

printf 'Release evidence artifacts: %s\n' "$ARTIFACT_DIR"
printf 'Summary: %s\n' "$SUMMARY"
exit "$STATUS"
