#!/bin/bash
# Lint: nothing personal in this public repo. Fails on private and Tailscale addresses, home-folder
# paths and real email addresses in tracked files (new, not yet added files too).
#
# Machine and person names can't be listed here without publishing them. They come from a list outside
# the repo, one extended regex per line, matched without case: $PERSONAL_DETAILS_LIST, else
# ~/.dotfiles/shared/references/personal-details.txt. With the list present, the messages, authors and
# committers of every commit in HEAD are checked too, so scrubbed history can't be merged back.
#
# Use instead: 192.0.2.x addresses, /home/user, name@example.com, and laptop, server or desktop.
set -u
cd "$(git rev-parse --show-toplevel)" || exit 2
list="${PERSONAL_DETAILS_LIST:-$HOME/.dotfiles/shared/references/personal-details.txt}"
failed=0

octet='[0-9]{1,3}'
private="(100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])|192\.168|10\.$octet|172\.(1[6-9]|2[0-9]|3[01]))\.$octet\.$octet"
address="(^|[^0-9.])$private($|[^0-9.]|\.($|[^0-9]))|[a-z0-9-]+\.ts\.net"
# The ranges themselves (100.64.0.0/10) are public knowledge.
address_ok='(^|[^0-9.])(100\.64|10\.0|192\.168|172\.16)\.0\.0($|[^0-9])'
home='/(Users|home)/[A-Za-z0-9._-]+'
home_ok='/(Users|home)/(user|x|you|me|runner|revisions)([^A-Za-z0-9._-]|$)'
email='[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}'
email_ok='@(([a-z0-9-]+\.)*example\.(com|org|net)|users\.noreply\.github\.com|[a-z0-9.-]+\.(invalid|example|test))$|@[1-4]x\.[a-z]+$|^(noreply@(anthropic|github)\.com|git@github\.com)$'

report() { # what, matches ("file:line:text")
  [ -z "$2" ] && return
  failed=1
  printf '%s:\n%s\n\n' "$1" "$2" | cut -c1-220
}
# One thread: Apple's git garbles -E matches when it greps with several.
files() { git -c grep.threads=1 grep --untracked -InE "$@"; }

report "Private or Tailscale address" "$(files -io "$address" | grep -vE "$address_ok")"
report "Home-folder path" "$(files -o "$home([^A-Za-z0-9._-]|\$)" | grep -vE "$home_ok")"
report "Email address" "$(files -o "$email" | while IFS= read -r hit; do
  printf '%s\n' "${hit#*:*:}" | grep -qiE "$email_ok" || printf '%s\n' "$hit"
done)"

if [ -r "$list" ]; then
  names="$(mktemp)"; trap 'rm -f "$names"' EXIT
  grep -vE '^[[:space:]]*(#|$)' "$list" > "$names"
  if [ -s "$names" ]; then
    # LICENSE names the copyright holder on purpose.
    report "Name from the private list" "$(files -i -f "$names" -- . ':!LICENSE')"
    report "Name from the private list, in a commit" \
      "$(git log --format='%h %ae %ce %B' HEAD | grep -niE -f "$names")"
  fi
else
  echo "lint-personal-details: no names list on this machine; checked addresses, paths and emails only"
fi

[ "$failed" = 0 ] && echo "lint-personal-details: ok"
exit "$failed"
