#!/bin/sh
# DVA command tracker adapter (dva.tracker/v1) for bd (beads).
# Usage: bd.sh check|find|create [priority]|comment|reopen|status   (request JSON on stdin)
# Requires bd and jq on PATH. Runs in the config root, and bd picks its database from there.
#
# An item is a bd issue that carries the request label (dva-fp-<fingerprint>).
set -u

protocol=dva.tracker/v1
operation=${1:-}
priority=${2:-2}

fail() { # kind, message without quotes, backslashes or control characters
  printf '{"protocol":"%s","error":{"kind":"%s","message":"%s"}}\n' "$protocol" "$1" "$2"
  exit 1
}

command -v jq >/dev/null 2>&1 || fail unavailable "jq not found on PATH"
command -v bd >/dev/null 2>&1 || fail unavailable "bd not found on PATH"

request=$(cat) || fail protocol "cannot read the request"
field() { printf '%s' "$request" | jq -er ".$1 | strings"; }

fingerprint=$(field fingerprint) || fail protocol "request has no fingerprint"
label=$(field label) || fail protocol "request has no label"

# An array of bd issues to a response. A custom status is an error, not a guess.
respond() {
  jq -ce --arg protocol "$protocol" --arg fingerprint "$fingerprint" '
    def state:
      {open: "open", in_progress: "open", blocked: "open", deferred: "open",
       pinned: "open", hooked: "open", closed: "closed"}[.]
      // error("unknown bd status");
    {protocol: $protocol,
     items: [.[]
       | {id, state: (.status | state), fingerprint: $fingerprint, created_at, updated_at}
       | with_entries(select(.value != null))]}'
}

# Sets id to the requested id and issues to that one issue, which must carry the label.
show_issue() {
  id=$(field id) || fail protocol "request has no id"
  if ! shown=$(bd show "$id" --json); then
    printf '%s' "$shown" | jq -e '.error | test("no issues found")' >/dev/null 2>&1 &&
      fail not_found "bd has no issue with this id"
    fail unavailable "bd show failed"
  fi
  # bd also resolves partial ids, so compare the whole id.
  issues=$(printf '%s' "$shown" | jq -ce --arg id "$id" --arg label "$label" \
    '[.[] | select(.id == $id and ((.labels // []) | index($label) != null))]
     | if length == 1 then . else empty end') ||
    fail not_found "no bd issue has this id and label"
}

reply_issues() { printf '%s' "$issues" | respond || fail protocol "unexpected bd output or status"; }

case $operation in
  check)
    bd where --json >/dev/null || fail unavailable "no bd database for the config root"
    listed=$(bd list --limit 1 --json) || fail unavailable "bd list failed"
    printf '%s' "$listed" | jq -e 'type == "array"' >/dev/null || fail protocol "bd list returned no array"
    printf '{"protocol":"%s","items":[],"check":{"find_states":"all","find_consistency":"immediate"}}\n' "$protocol"
    ;;
  find)
    # --all includes closed issues. --limit 0 removes the default limit of 50.
    issues=$(bd list --all --label "$label" --limit 0 --json) || fail unavailable "bd list failed"
    reply_issues
    ;;
  create)
    # bd takes the title only as an argument. The body goes through stdin.
    title=$(field title) || fail protocol "request has no title"
    body=$(field body) || fail protocol "request has no body"
    labels=$(printf '%s' "$request" | jq -er '.labels | join(",")') || fail protocol "request has no labels"
    created=$(printf '%s\n' "$body" | bd create --title "$title" --body-file - \
      --labels "$labels" --type bug --priority "$priority" --json) || fail unavailable "bd create failed"
    id=$(printf '%s' "$created" | jq -er '.id | strings') || fail protocol "bd create returned no id"
    # Without the label, no later find would see the issue and each run would create one more.
    listed=$(bd list --all --label "$label" --limit 0 --json) || fail unavailable "bd list failed"
    issues=$(printf '%s' "$listed" | jq -ce --arg id "$id" '[.[] | select(.id == $id)]') ||
      fail protocol "bd list returned no list"
    if [ "$issues" = "[]" ]; then
      # The message goes into JSON as it is, so only plain characters of the id are kept.
      plain=$(printf '%s' "$id" | LC_ALL=C tr -cd 'A-Za-z0-9._-')
      fail invalid "the new bd issue $plain does not have the fingerprint label"
    fi
    reply_issues
    ;;
  comment)
    show_issue
    text=$(field body) || fail protocol "request has no body"
    printf '%s\n' "$text" | bd comment "$id" --stdin --json >/dev/null || fail unavailable "bd comment failed"
    reply_issues
    ;;
  reopen)
    show_issue
    bd reopen "$id" --json >/dev/null || fail unavailable "bd reopen failed"
    show_issue
    reply_issues
    ;;
  status)
    show_issue
    reply_issues
    ;;
  *)
    fail invalid "unknown operation"
    ;;
esac
