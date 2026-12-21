# Reads a Claude Code stream-json transcript (slurped) and prints the message
# that becomes the pull request description: the result, unless it is neither a
# description nor a stop and an earlier assistant message was a description.
# Then that earlier message, so a short closing note does not replace it.
([.[] | select(.type == "result")] | last | .result // "") as $result
| ([.[] | select(.type == "assistant") | .message.content[]? | select(.type == "text") | .text
    | select(test("^## What and why"))] | last) as $description
| if ($result | test("^## What and why|^STOPPED:")) or $description == null then $result else $description end
