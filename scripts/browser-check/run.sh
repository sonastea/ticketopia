#!/usr/bin/env bash
# make browser-check: the browser suites in Chromium and WebKit. Chromium runs on
# this host, as the suites were written and validated (PLAYWRIGHT_MODULE, see
# docs/testing.md). WebKit runs in Playwright's Linux image: Playwright's macOS
# WebKit delivers pointer input at wrong coordinates. Fixture suites use
# scripts/css-preview; MariaDB journeys run through their Go harnesses (for WebKit,
# with shim/node as the harness's `node`). Journeys need MARIADB_TEST_ADDR
# (default 127.0.0.1:3307, as `make review-server`).
#
#   BROWSER_CHECK_SUITES   fixture, mariadb, or both (default: both)
#   BROWSER_CHECK_ENGINES  chromium and/or webkit (default: both)
#   BROWSER_CHECK_ONLY     run only suites whose name matches this regex
#   PROPERTY_SEED          seed for preview-scroll-properties (default: 20261203)
#
# Logs: .local/browser-check/<suite>.log. Exits non-zero if any suite fails.
set -uo pipefail
repo=$(cd "$(dirname "$0")/../.." && pwd)
cd "$repo"
version=${PLAYWRIGHT_VERSION:-1.65.1}
export BROWSER_CHECK_IMAGE=ticketopia-browser-check:$version
suites=${BROWSER_CHECK_SUITES:-fixture mariadb}
engines=${BROWSER_CHECK_ENGINES:-chromium webkit}
only=${BROWSER_CHECK_ONLY:-}
seed=${PROPERTY_SEED:-20261203}
export MARIADB_TEST_ADDR=${MARIADB_TEST_ADDR:-127.0.0.1:3307}
logs=.local/browser-check
mkdir -p "$logs"
summary=()
failed=0
preview=

cleanup() {
  docker ps -q --filter label=ticketopia.browser-check | xargs docker rm -f >/dev/null 2>&1
  if [ -n "$preview" ]; then kill "$preview" 2>/dev/null; fi
}
trap cleanup EXIT
note() { summary+=("$1"); echo "$1"; }
has() { case " $1 " in *" $2 "*) return 0 ;; esac; return 1; }

# Runs one suite: name, then the command. Its output goes to the log.
run() {
  local name=$1 started=$SECONDS
  shift
  if [ -n "$only" ] && ! [[ $name =~ $only ]]; then return; fi
  if "$@" >"$logs/$name.log" 2>&1; then
    note "pass  $name ($((SECONDS - started))s)"
  else
    note "FAIL  $name ($((SECONDS - started))s) → $logs/$name.log"
    failed=1
  fi
  # A Go timeout kills shim/node without stopping its container.
  docker ps -q --filter label=ticketopia.browser-check | xargs docker rm -f >/dev/null 2>&1
}

if has "$engines" chromium; then
  if [ -z "${PLAYWRIGHT_MODULE:-}" ] || ! node -e "require(process.env.PLAYWRIGHT_MODULE)" 2>/dev/null; then
    note "FAIL  chromium: set PLAYWRIGHT_MODULE to a Playwright $version install (docs/testing.md)"
    failed=1
    engines=${engines//chromium/}
  else
    # Full Chrome for Testing, as the suites expect, unless one is given.
    : "${CHROMIUM_EXECUTABLE:=$(node -e "console.log(require(process.env.PLAYWRIGHT_MODULE).chromium.executablePath())")}"
    export CHROMIUM_EXECUTABLE
  fi
fi
if has "$engines" webkit; then
  echo "Building ${BROWSER_CHECK_IMAGE}…"
  docker build -q --build-arg "PLAYWRIGHT_VERSION=$version" -t "$BROWSER_CHECK_IMAGE" scripts/browser-check >/dev/null || exit 1
fi

# A fixture suite: script, engine variable, engine, extra env (NAME=value).
fixture() {
  local script=$1 variable=$2 engine=$3
  shift 3
  if [ "$engine" = chromium ]; then
    env CSS_BASE_URL=http://127.0.0.1:18088 "$variable=$engine" "$@" node "scripts/$script"
    return
  fi
  local extra=()
  for pair in "$@"; do extra+=(-e "$pair"); done
  docker run --rm --label ticketopia.browser-check --ipc=host \
    --add-host=host.docker.internal:host-gateway \
    -v "$repo:$repo:ro" --tmpfs "$repo/.impeccable/review" -w "$repo" \
    -e CSS_BASE_URL=http://127.0.0.1:18088 -e "$variable=$engine" ${extra[@]+"${extra[@]}"} "$BROWSER_CHECK_IMAGE" \
    bash -c 'node /opt/browser-check/forward.js 18088 & sleep 1; exec node "$0"' "scripts/$script"
}

if has "$suites" fixture; then
  if (exec 3<>/dev/tcp/127.0.0.1/18088) 2>/dev/null; then
    echo "Using the css-preview fixtures already on :18088."
  else
    go build -o "$logs/css-preview" ./scripts/css-preview || exit 1
    "$logs/css-preview" >"$logs/css-preview.log" 2>&1 &
    preview=$!
    for _ in $(seq 60); do (exec 3<>/dev/tcp/127.0.0.1/18088) 2>/dev/null && break; sleep 1; done
  fi
  for engine in $engines; do
    run "css-browser-$engine" fixture css-browser.cjs CSS_BROWSER "$engine"
    run "event-context-$engine" fixture event-context-browser.cjs BROWSER_ENGINE "$engine"
    run "preview-scroll-properties-$engine" fixture preview-scroll-properties.cjs BROWSER_ENGINE "$engine" "PROPERTY_SEED=$seed"
  done
fi

# A MariaDB journey: engine, Go test pattern, script variable, script, extra env.
journey() {
  local engine=$1 test=$2 variable=$3 script=$4 path=$PATH
  shift 4
  [ "$engine" = webkit ] && path="$repo/scripts/browser-check/shim:$PATH"
  env PATH="$path" "$variable=$repo/scripts/$script" "$@" \
    go test -count=1 -timeout 10m -run "$test" -v ./internal/persistence
}

if has "$suites" mariadb; then
  if ! (exec 3<>"/dev/tcp/${MARIADB_TEST_ADDR%:*}/${MARIADB_TEST_ADDR##*:}") 2>/dev/null; then
    note "FAIL  mariadb journeys: nothing listens on $MARIADB_TEST_ADDR (docs/testing.md)"
    failed=1
  else
    # Four journeys take an engine (two through Go subtests); the rest are
    # Chromium-only by design.
    for engine in $engines; do
      run "conversation-ergonomics-$engine" journey "$engine" '^TestMariaDBDiscussionBrowserReview$' DISCUSSION_BROWSER_SCRIPT conversation-ergonomics-browser.cjs "CONVERSATION_BROWSER_ENGINE=$engine"
      run "drilldown-return-$engine" journey "$engine" '^TestMariaDBDiscussionBrowserReview$' DISCUSSION_BROWSER_SCRIPT drilldown-return-browser.cjs "DRILLDOWN_BROWSER_ENGINE=$engine"
      run "action-feedback-$engine" journey "$engine" "^TestMariaDBActionFeedbackBrowserReview\$/^$engine\$" ACTION_FEEDBACK_BROWSER_SCRIPT action-feedback-browser.cjs
      run "sign-in-continuity-$engine" journey "$engine" "^TestMariaDBSignInContinuityBrowserReview\$/^$engine\$" SIGN_IN_BROWSER_SCRIPT sign-in-continuity-browser.cjs
    done
    if has "$engines" chromium; then
      c=chromium
      run account-navigation journey $c '^TestMariaDBAccountBrowserReview$' ACCOUNT_BROWSER_SCRIPT account-navigation-browser.cjs
      run saved journey $c '^TestMariaDBSavedBrowserReview$' SAVED_BROWSER_SCRIPT saved-browser.cjs
      run saved-updates journey $c '^TestMariaDBSavedUpdates$' SAVED_UPDATES_BROWSER_SCRIPT saved-updates-browser.cjs
      run interests journey $c '^TestMariaDBInterestBrowserReview$' INTEREST_BROWSER_SCRIPT interests-browser.cjs
      run same-night journey $c '^TestMariaDBSameNightBrowserReview$' SAME_NIGHT_BROWSER_SCRIPT same-night-browser.cjs
      run recommendations journey $c '^TestMariaDBRecommendationBrowserReview$' RECOMMENDATION_BROWSER_SCRIPT recommendations-browser.cjs
      run discussions journey $c '^TestMariaDBDiscussionBrowserReview$' DISCUSSION_BROWSER_SCRIPT discussions-browser.cjs DISCUSSION_SKIP_CAPTURES=true
      run discussion-follows journey $c '^TestMariaDBDiscussionBrowserReview$' DISCUSSION_BROWSER_SCRIPT discussion-follows-browser.cjs
      run responsive journey $c '^TestMariaDBDiscussionBrowserReview$' DISCUSSION_BROWSER_SCRIPT responsive-browser.cjs
      run moderation journey $c '^TestMariaDBModerationBrowserReview$' MODERATION_BROWSER_SCRIPT moderation-browser.cjs
      run follows journey $c '^TestMariaDBFollowsBrowserReview$' FOLLOWS_BROWSER_SCRIPT follows-browser.cjs
      run radar journey $c '^TestMariaDBRadarBrowserReview$' RADAR_BROWSER_SCRIPT radar-browser.cjs
      run reminders journey $c '^TestMariaDBOnSaleReminderBrowserReview$' REMINDER_BROWSER_SCRIPT reminders-browser.cjs
      run history journey $c '^TestMariaDBHistoryBrowserReview$' HISTORY_BROWSER_SCRIPT history-browser.cjs
      for script in live-activity live-activity-entities live-activity-connections live-activity-filters; do
        run "$script" journey $c '^TestMariaDBLiveActivityBrowser$' LIVE_ACTIVITY_BROWSER_SCRIPT "$script-browser.cjs"
      done
    fi
  fi
fi

echo
echo "browser-check summary:"
printf '  %s\n' "${summary[@]}"
exit $failed
