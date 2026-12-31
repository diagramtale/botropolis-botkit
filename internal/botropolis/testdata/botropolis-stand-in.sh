#!/bin/sh
# A stand-in for the `botropolis` CLI, for tests: it answers as the CLI
# does, and records each run in $STAND_IN_RECORDS (a folder): its arguments
# in `arguments`, one run a line; its standard input in `input`, each
# followed by a line `--`; and its environment in `environment`, after a
# line `== <arguments>`.
#   capabilities call ... <capability> ...  prints {"request":"request-<capability>"}; a
#                                           messages_* prints {"result":{"capability":"<capability>"}},
#                                           or, with $STAND_IN_MESSAGES_REFUSED set, fails as the CLI
#                                           does, `botropolis: <that code>: <words>`; a desktop_*
#                                           prints {"result":{"capability":"<capability>"}}, or,
#                                           with $STAND_IN_DESKTOP_REFUSED set, fails the same way
#   capabilities <account>                  prints $STAND_IN_CAPABILITIES (a file), or nothing
#   cancel <request>                        prints {"request":"<request>"}
#   inbox --follow                          records its process ID in `inbox-processes`,
#                                           prints $STAND_IN_EVENTS (a file), then waits,
#                                           or ends at once with $STAND_IN_INBOX_ENDS set; with
#                                           $STAND_IN_EVENTS_AFTER set, only once that file is there
#   listen                                  records its process ID in `listen-processes`, then
#                                           waits, or ends at once with $STAND_IN_LISTEN_ENDS set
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
#   account password                        records in `overlaps` each `listen` or `inbox --follow`
#                                           still running, and a slow run not yet ended; fails
#                                           unless its password or the new one opens the keys,
#                                           the one in `keys-under` (any, before the first
#                                           change), then writes the new one there, as the CLI
#                                           locks the keys under it; after the write, with
#                                           $STAND_IN_KEYCHAIN_REFUSES set, fails every run, as
#                                           the CLI does when the Keychain refuses; with
#                                           $STAND_IN_TIMES_OUT_ONCE set, fails its first run,
#                                           as one whose time ran out
# A run whose arguments hold $STAND_IN_FAIL fails, saying "stand-in failure".
# A run whose arguments hold $STAND_IN_SLOW takes 0.3 seconds, marked
# running by `slow-running` meanwhile.
records="$STAND_IN_RECORDS"
echo "$*" >> "$records/arguments"
# the environment in one write, so runs at once do not interleave theirs
{ echo "== $*"; env; } > "$records/environment.$$"
cat "$records/environment.$$" >> "$records/environment"; rm "$records/environment.$$"
case "$*" in
  *"--args -"*|*"send "*" -"*|*"--question -"*|*"--trace -"*) cat >> "$records/input"; echo "--" >> "$records/input" ;;
esac
if [ -n "$STAND_IN_FAIL" ]; then
  case "$*" in
    *"$STAND_IN_FAIL"*) echo "stand-in failure" >&2; exit 1 ;;
  esac
fi
if [ -n "$STAND_IN_SLOW" ]; then
  case "$*" in
    *"$STAND_IN_SLOW"*) : > "$records/slow-running"; sleep 0.3; rm "$records/slow-running" ;;
  esac
fi
case "$1" in
  account)
    case "$2" in
      password)
        for process in $(cat "$records/listen-processes" "$records/inbox-processes" 2>/dev/null); do
          kill -0 "$process" 2>/dev/null && echo "running $process" >> "$records/overlaps"
        done
        [ -e "$records/slow-running" ] && echo "slow" >> "$records/overlaps"
        if [ -e "$records/keys-under" ] && [ "$BOTROPOLIS_NEW_PASSWORD" != "$(cat "$records/keys-under")" ] \
          && [ "$BOTROPOLIS_PASSWORD" != "$(cat "$records/keys-under")" ]; then
          echo "wrong password" >&2; exit 1
        fi
        printf '%s' "$BOTROPOLIS_NEW_PASSWORD" > "$records/keys-under"
        if [ -n "$STAND_IN_KEYCHAIN_REFUSES" ]; then
          echo "the Keychain refused" >&2; exit 1
        fi
        if [ -n "$STAND_IN_TIMES_OUT_ONCE" ] && [ ! -e "$records/timed-out" ]; then
          : > "$records/timed-out"; echo "timed out" >&2; exit 1
        fi
        printf '{}\n' ;;
      create)
        made="${BOTROPOLIS_HOME:-$records}/made"
        if [ -e "$made" ]; then echo "this profile already has an account" >&2; exit 1; fi
        : > "$made"; echo "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" ;;
    esac ;;
  capabilities)
    if [ "$2" != call ]; then
      [ -n "$STAND_IN_CAPABILITIES" ] && cat "$STAND_IN_CAPABILITIES"; exit 0
    fi
    case "$5" in
      messages_*)
        if [ -n "$STAND_IN_MESSAGES_REFUSED" ]; then
          echo "botropolis: $STAND_IN_MESSAGES_REFUSED: private refusal words" >&2; exit 1
        fi
        printf '{"result":{"capability":"%s"}}\n' "$5" ;;
      desktop_*)
        if [ -n "$STAND_IN_DESKTOP_REFUSED" ]; then
          echo "botropolis: $STAND_IN_DESKTOP_REFUSED: typed private words" >&2; exit 1
        fi
        printf '{"result":{"capability":"%s"}}\n' "$5" ;;
      *) printf '{"request":"request-%s"}\n' "$5" ;;
    esac ;;
  cancel) printf '{"request":"%s"}\n' "$2" ;;
  inbox)
    if [ -n "$STAND_IN_EVENTS_AFTER" ]; then
      while [ ! -e "$STAND_IN_EVENTS_AFTER" ]; do sleep 0.05; done
    fi
    echo $$ >> "$records/inbox-processes"
    cat "$STAND_IN_EVENTS"; [ -n "$STAND_IN_INBOX_ENDS" ] && exit 1; exec sleep 600 ;;
  listen) echo $$ >> "$records/listen-processes"; [ -n "$STAND_IN_LISTEN_ENDS" ] && exit 1; exec sleep 600 ;;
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
