#!/bin/sh
# DVA command tracker adapter (dva.tracker/v1) for the CE task board.
# Usage: ce.sh check|find|create [severity]|comment|status   (request JSON on stdin)
# Requires ce and jq on PATH. Runs in the config root, which holds the board in ./tasks.
#
# An item is an issue card whose origin-key starts with "<fingerprint>:".
# ce has no comment command, so comment appends a section to the card file.
set -u

protocol=dva.tracker/v1
tab=$(printf '\t')
operation=${1:-}
severity=${2:-medium}

fail() { # kind, fixed message without quotes
  printf '{"protocol":"%s","error":{"kind":"%s","message":"%s"}}\n' "$protocol" "$1" "$2"
  exit 1
}

command -v jq >/dev/null 2>&1 || fail unavailable "jq not found on PATH"
command -v ce >/dev/null 2>&1 || fail unavailable "ce not found on PATH"

request=$(cat) || fail protocol "cannot read the request"
field() { printf '%s' "$request" | jq -er ".$1 | strings"; }

fingerprint=$(field fingerprint) || fail protocol "request has no fingerprint"
case $fingerprint in
  *[!A-Za-z0-9-]* | '') fail protocol "unexpected fingerprint" ;;
esac

[ -d tasks ] || fail unavailable "no task board in the config root"
# ce reads the board of the whole repository, so its paths would not match ./tasks here.
[ -z "$(git rev-parse --show-prefix 2>/dev/null)" ] ||
  fail unavailable "the config root is not the root of its git repository"

temporary=
trap '[ -z "$temporary" ] || rm -f "$temporary"' EXIT
trap 'exit 1' HUP INT TERM

# The request body as a block quote, without what ce task new refuses in a body.
body_text() {
  printf '%s' "$request" | jq -er '
    .body | strings
    | gsub("\r\n?"; "\n")
    | explode | map(select(. == 9 or . == 10 or (. >= 32 and . < 127) or . > 159)) | implode
    | gsub("<!--"; "<! --")
    | gsub("\\|(?<rest>\\s*verify)"; "¦" + .rest; "i")
    | split("\n") | map("> " + .) | join("\n")'
}

# Live cards with the zone and state CE derives for them.
list_live() { ce task list --json; }

# "path<TAB>id<TAB>origin-key" of every card with an origin-key, archived ones included.
scan() {
  find -H tasks -type f -name '*.md' -exec awk '
    function value(line) {
      sub(/^[^:]*:[ \t]*/, "", line)
      sub(/[ \t\r]+$/, "", line)
      gsub(/^["\047]|["\047]$/, "", line)
      return line
    }
    function flush() {
      if (key != "") print path "\t" (id == "" ? "-" : id) "\t" key
      id = ""
      key = ""
    }
    FNR == 1 { flush(); path = FILENAME; inside = ($0 ~ /^---[ \t\r]*$/); next }
    inside && /^---[ \t\r]*$/ { inside = 0 }
    inside && /^id:/ { id = value($0) }
    inside && /^origin-key:/ { key = value($0) }
    END { flush() }
  ' {} +
}

# open or closed for a card path. Fails on a state this adapter does not know.
card_state() {
  case /$1 in
    */_archive/* | */archive/*)
      echo closed
      return 0
      ;;
  esac
  printf '%s' "$listing" | jq -er --arg path "$1" '
    [.tasks[] | select(.path == $path)]
    | if length != 1 then empty
      else .[0]
        | if .zone == "issue" then
            {open: "open", blocked: "open", promoted: "open", resolved: "closed"}[.state // ""]
          else
            {todo: "open", doing: "open", review: "open", blocked: "open", done: "closed"}[.zone // ""]
          end // empty
      end'
}

item() { # id, state
  jq -cn --arg id "$1" --arg state "$2" --arg fingerprint "$fingerprint" \
    '{id: $id, state: $state, fingerprint: $fingerprint}'
}

reply() { # zero or more items, one JSON object per line
  printf '%s\n' "$1" | jq -cs --arg protocol "$protocol" '{protocol: $protocol, items: .}'
}

# Sets card to the path of the card with the requested id and this fingerprint.
find_card() {
  wanted=$(field id) || fail protocol "request has no id"
  cards=$(scan) || fail unavailable "cannot read the task board"
  card=
  while IFS=$tab read -r path id key; do
    [ "$id" = "$wanted" ] || continue
    case $key in "$fingerprint":*) ;; *) continue ;; esac
    [ -z "$card" ] || fail protocol "two cards have this id"
    card=$path
  done <<EOF
$cards
EOF
  [ -n "$card" ] || fail not_found "no card has this id and fingerprint"
}

case $operation in
  check)
    listing=$(list_live) || fail unavailable "ce task list failed"
    printf '%s' "$listing" | jq -e '.tasks | type == "array"' >/dev/null ||
      fail protocol "ce task list returned no task array"
    printf '{"protocol":"%s","items":[],"check":{"find_states":"all","find_consistency":"immediate"}}\n' "$protocol"
    ;;
  find)
    listing=$(list_live) || fail unavailable "ce task list failed"
    cards=$(scan) || fail unavailable "cannot read the task board"
    items=
    while IFS=$tab read -r path id key; do
      case $key in "$fingerprint":*) ;; *) continue ;; esac
      [ "$id" != - ] || fail protocol "a matching card has no id"
      state=$(card_state "$path") || fail protocol "a matching card has a state this adapter does not know"
      line=$(item "$id" "$state") || fail unavailable "jq failed"
      items="$items$line
"
    done <<EOF
$cards
EOF
    reply "$items"
    ;;
  create)
    key=$(field idempotency_key) || fail protocol "request has no idempotency key"
    # ce takes the title only as an argument. The body goes through stdin.
    title=$(field title) || fail protocol "request has no title"
    body=$(body_text) || fail protocol "request has no body"
    # ce does not say whether it refused the card or failed after writing it. unavailable makes
    # DVA look for the card again.
    # severity and discovered-in are required on every call, replays included.
    created=$(printf '%s\n' "$body" | ce task new issue \
      --title "$title" --slug "dva-$fingerprint" \
      --severity "$severity" --discovered-in "dva tracker" \
      --origin-key "$key" --body-file - --json) || fail unavailable "ce task new failed"
    path=$(printf '%s' "$created" | jq -er '.path | strings') || fail protocol "ce task new returned no path"
    listing=$(list_live) || fail unavailable "ce task list failed"
    state=$(card_state "$path") || fail protocol "the card has a state this adapter does not know"
    printf '%s' "$created" | jq -ce \
      --arg protocol "$protocol" --arg state "$state" --arg fingerprint "$fingerprint" \
      '{protocol: $protocol,
        items: [{id: .id, state: $state, fingerprint: $fingerprint, existing: (.existing == true)}]}'
    ;;
  comment)
    find_card
    case /$card in */_archive/* | */archive/*) fail invalid "the card is archived" ;; esac
    listing=$(list_live) || fail unavailable "ce task list failed"
    state=$(card_state "$card") || fail protocol "the card has a state this adapter does not know"
    text=$(body_text) || fail protocol "request has no body"
    # Replace the file in one rename. The temporary name does not end in .md.
    temporary=$(mktemp "$card.XXXXXX") || fail unavailable "cannot write to the task board"
    line=$(item "$wanted" "$state") || fail unavailable "jq failed"
    { cp -p "$card" "$temporary" &&
      printf '\n## Tracker comment\n\n%s\n' "$text" >>"$temporary" &&
      mv "$temporary" "$card"; } || fail unavailable "cannot write to the task board"
    reply "$line"
    ;;
  status)
    find_card
    listing=$(list_live) || fail unavailable "ce task list failed"
    state=$(card_state "$card") || fail protocol "the card has a state this adapter does not know"
    line=$(item "$wanted" "$state") || fail unavailable "jq failed"
    reply "$line"
    ;;
  *)
    fail invalid "unknown operation"
    ;;
esac
