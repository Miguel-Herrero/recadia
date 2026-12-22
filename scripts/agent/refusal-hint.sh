#!/usr/bin/env bash
# Says, for each shell call the harness refused, which call it was, why it was refused and what
# to do instead. Reads the refused commands as a JSON array of strings on stdin.
# Used by run.sh to tell an agent that stopped on a refusal that its shell still works.
set -euo pipefail

redirect='(^|[^-=2])>>?[[:space:]]*[^&[:space:]]'
why() { # why <command>: the likeliest reason, in words
  local c="$1"
  if [[ "$c" == *'<<'* || "$c" =~ $redirect ]]; then
    echo "it writes to a file through the shell (redirection or a heredoc); create the file with the Write or Edit tool instead"
  elif [[ "$c" == *'&&'* || "$c" == *';'* || "$c" == *'|'* || "$c" == *'$('* || "$c" == *'`'* ]]; then
    echo "it chains several commands (&&, ;, |, \$(...)); the parts may each be allowed alone, so send them one per call"
  elif [[ "$c" =~ [\*\?\[] ]]; then
    echo "it uses a glob (*, ? or [...]); list files with find or ls and name them one by one"
  else
    echo "its command is not on the allow list; use an allowed command that does the same thing (make help lists the make targets)"
  fi
}

jq -c '.[]' | while IFS= read -r item; do
  call="$(jq -r . <<<"$item")"
  [[ -n "$call" ]] || continue
  printf -- '- Refused call:\n\n  ~~~~\n  %s\n  ~~~~\n\n  Why: %s.\n\n' "${call//$'\n'/$'\n  '}" "$(why "$call")"
done
printf 'The shell itself is still available: only the calls above were refused. Send one command per call.\n'
