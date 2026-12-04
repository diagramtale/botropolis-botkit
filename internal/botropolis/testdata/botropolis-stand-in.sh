#!/bin/sh
# A stand-in for the `botropolis` CLI, for tests: it answers as the CLI
# does, and records each run in $STAND_IN_RECORDS (a folder): its arguments
# in `arguments`, one run a line; its standard input in `input`, each
# followed by a line `--`; and its environment in `environment`, after a
# line `== <arguments>`.
#   capabilities call ... <capability> ...  prints {"request":"request-<capability>"}
#   inbox --follow                          records its process ID in `inbox-processes`,
#                                           prints $STAND_IN_EVENTS (a file), then waits,
#                                           or ends at once with $STAND_IN_INBOX_ENDS set; with
#                                           $STAND_IN_EVENTS_AFTER set, only once that file is there
#   listen                                  waits, or ends at once with $STAND_IN_LISTEN_ENDS set
#   id                                      prints the account ID, 40 a's
#   allowlist add <account> ...             keeps it in `allowlist`
#   allowlist remove <account> ...          takes it out of `allowlist`
#   history <account> ...                   prints $STAND_IN_HISTORY/<account> (a folder's file),
#                                           or nothing; with --type trace, <account>.trace
#   gate challenge ...                      prints {"sealed":"challenge-for-<account>"}
#   gate check --serve                      answers each line read with $STAND_IN_CHECKED
#                                           (a file's one line), or {"ok":false,"refused":"seal"};
#                                           with $STAND_IN_CHECK_HANGS set, never answers
#   account create ...                      prints the account ID, 40 b's, and makes `made`
#                                           in $BOTROPOLIS_HOME, or the records when none is set;
#                                           once it is there, fails as the CLI does
#   any other                               prints {}
# A run whose arguments hold $STAND_IN_FAIL fails, saying "stand-in failure".
records="$STAND_IN_RECORDS"
echo "$*" >> "$records/arguments"
echo "== $*" >> "$records/environment"
env >> "$records/environment"
case "$*" in
  *"--args -"*|*"send "*" -"*|*"--question -"*|*"--trace -"*) cat >> "$records/input"; echo "--" >> "$records/input" ;;
esac
if [ -n "$STAND_IN_FAIL" ]; then
  case "$*" in
    *"$STAND_IN_FAIL"*) echo "stand-in failure" >&2; exit 1 ;;
  esac
fi
case "$1" in
  account)
    case "$2" in
      create)
        made="${BOTROPOLIS_HOME:-$records}/made"
        if [ -e "$made" ]; then echo "this profile already has an account" >&2; exit 1; fi
        : > "$made"; echo "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" ;;
    esac ;;
  capabilities) printf '{"request":"request-%s"}\n' "$5" ;;
  inbox)
    if [ -n "$STAND_IN_EVENTS_AFTER" ]; then
      while [ ! -e "$STAND_IN_EVENTS_AFTER" ]; do sleep 0.05; done
    fi
    echo $$ >> "$records/inbox-processes"
    cat "$STAND_IN_EVENTS"; [ -n "$STAND_IN_INBOX_ENDS" ] && exit 1; exec sleep 600 ;;
  listen) [ -n "$STAND_IN_LISTEN_ENDS" ] && exit 1; exec sleep 600 ;;
  id) echo "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ;;
  allowlist)
    case "$2" in
      add) echo "$3" >> "$records/allowlist" ;;
      remove) grep -vx "$3" "$records/allowlist" > "$records/allowlist.left"; mv "$records/allowlist.left" "$records/allowlist" ;;
    esac
    printf '{}\n' ;;
  history)
    file="$STAND_IN_HISTORY/$2"
    case "$*" in *"--type trace"*) file="$file.trace" ;; esac
    [ -n "$STAND_IN_HISTORY" ] && [ -f "$file" ] && cat "$file"; true ;;
  gate)
    case "$2" in
      challenge)
        printf '{"sealed":"challenge-for-%s"}\n' "$6" ;;
      check)
        while IFS= read -r line; do
          printf '%s\n--\n' "$line" >> "$records/input"
          [ -n "$STAND_IN_CHECK_HANGS" ] && exec sleep 600
          if [ -n "$STAND_IN_CHECKED" ]; then cat "$STAND_IN_CHECKED"; else printf '{"ok":false,"refused":"seal"}\n'; fi
        done ;;
    esac ;;
  *) printf '{}\n' ;;
esac
