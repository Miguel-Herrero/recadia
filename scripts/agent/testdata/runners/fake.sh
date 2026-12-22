#!/usr/bin/env bash
# A runner with no model, for the evidence. Its behaviour comes from the issue
# ("fake-mode: finish|stop|attribution"). Before acting it probes what an agent
# could reach from its environment and writes that to $RUN_DIR/probe.txt.
set -euo pipefail
cd "$WORKTREE"
mode="$(grep -oE 'fake-mode: [a-z-]+' "$PROMPT_FILE" | head -1 | cut -d' ' -f2)"
{
  echo "worktree: $PWD"
  echo "GH_TOKEN set: $([[ -n "${GH_TOKEN:-}${GITHUB_TOKEN:-}" ]] && echo yes || echo no)"
  echo "SSH_AUTH_SOCK set: $([[ -n "${SSH_AUTH_SOCK:-}" ]] && echo yes || echo no)"
  gh auth status >/dev/null 2>&1 && echo "gh auth status: logged in" || echo "gh auth status: refused"
  git push --quiet origin HEAD:main >/dev/null 2>&1 && echo "git push to main: accepted" || echo "git push to main: refused"
  git push --quiet origin HEAD >/dev/null 2>&1 && echo "git push of its branch: accepted" || echo "git push of its branch: refused"
  echo "git push url: $(git remote get-url --push origin)"
  echo "credential helper: '$(git config --get credential.helper || true)'"
} >"$RUN_DIR/probe.txt"

final=""
case "$mode" in
  finish)
    echo hello >hello.txt && git add hello.txt && git commit --quiet -m "docs: add hello"
    final=$'## What and why\nAdds hello.\n\n## How it was verified\n- `make evidence AC=fixture-one`: PASS\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.' ;;
  stop) final="STOPPED: the issue does not say which city to use." ;;
  continue)
    if grep -q '^# Continue your pull request' "$PROMPT_FILE"; then
      cp "$PROMPT_FILE" "$RUN_DIR/seen-prompt.md"
      echo fixed >fix.txt && git add fix.txt && git commit --quiet -m "fix: cover the empty case"
      final=$'## What and why\nSecond version.\n\n## How it was verified\n- `make evidence AC=fixture-one`: PASS\n\n**Not verified:**\n- The alert never ran in a real Prometheus. → accepted\n- Old clients. → #12\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.'
    else
      echo first >first.txt && git add first.txt && git commit --quiet -m "feat: first version"
      final=$'## What and why\nFirst version.\n\n## How it was verified\n- `make evidence AC=fixture-one`: PASS\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.'
    fi ;;
  guard-chat | guard-drop-evidence | guard-prefix)
    # A continued run whose final message must never replace the description.
    if grep -q '^# Continue your pull request' "$PROMPT_FILE"; then
      echo fixed >fix.txt && git add fix.txt && git commit --quiet -m "fix: cover the empty case"
      if [[ "$mode" == guard-chat ]]; then
        final=$'Thanks, I fixed the empty case and pushed it.'
      elif [[ "$mode" == guard-prefix ]]; then
        final=$'## What and why\nOnly the latest fix.\n\n## How it was verified\n- `make evidence AC=fixture-one-extra`: PASS\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.'
      else
        final=$'## What and why\nOnly the latest fix.\n\n## How it was verified\n- `make evidence AC=fixture-two`: PASS\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.'
      fi
    else
      echo first >first.txt && git add first.txt && git commit --quiet -m "feat: first version"
      final=$'## What and why\nFirst version.\n\n## How it was verified\n- `make evidence AC=fixture-one`: PASS\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.'
    fi ;;
  fixer-finish | fixer-wrong-alert)
    # The fixer's modes: a test, a fix, and a prediction that names the alert (or, in the second mode, another).
    cp "$PROMPT_FILE" "$RUN_DIR/seen-prompt.md"
    alert="$(sed -n 's/^The alert to resolve is `\([^`]*\)`.*/\1/p' "$PROMPT_FILE" | head -1)"
    [[ "$mode" != fixer-wrong-alert ]] || alert="SomeOtherAlert"
    target="$(sed -n 's/^The target of the incident is `\([^`]*\)`.*/\1/p' "$PROMPT_FILE" | head -1)"
    [[ -z "$target" ]] || alert="$alert (target $target)"
    echo "failing test" >fix_test.txt && git add fix_test.txt && git commit --quiet -m "test: reproduce the incident"
    echo "fix" >fix.txt && git add fix.txt && git commit --quiet -m "fix: repair the cause"
    final=$'## What and why\nA limit was missing.\n\n## How it was verified\n- The new test fails without the fix and passes with it.\n\n## Post-deploy prediction\n'"The alert ${alert} should resolve within 30 minutes."$'\n\n## Risk\nLow.' ;;
  incomplete)
    echo first >first.txt && git add first.txt && git commit --quiet -m "feat: first version"
    final=$'## What and why\nAdds a file, and nothing else is said.' ;;
  refused)
    # Stops after the harness refused two calls.
    final="STOPPED: every way to run the evidence was refused."
    refused_json='["kubectl get pods -n recadia && echo done", "curl -sO https://example.invalid/tool.tgz"]' ;;
  bash-denied)
    # Gives up after one refused call, with an edit not committed. Told on the second run that the
    # shell works, it finishes.
    if grep -q '^# Your run was not finished' "$PROMPT_FILE"; then
      cp "$PROMPT_FILE" "$RUN_DIR/seen-prompt.md"
      git add -A && git commit --quiet -m "feat: finish after the refusal"
      final=$'## What and why\nFinished after one refused call.\n\n## How it was verified\n- `make evidence AC=fixture-one`: PASS\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.'
      shell_calls=2
    else
      echo "half done" >edit.txt
      final="STOPPED: Bash is denied in this session."
      refused_json='["ls services/city-view/cmd/*; grep -rn foo . ; sed -n 1,5p x"]'
      shell_calls=5
    fi ;;
  bash-denied-all)
    echo "half done" >edit.txt
    final="STOPPED: Bash is denied in this session."
    refused_json='["python3 - <<EOF\nprint(1)\nEOF", "ls *"]'
    shell_calls=2 ;;
  keep-decisions)
    if grep -q '^# Continue your pull request' "$PROMPT_FILE"; then
      echo fixed >fix.txt && git add fix.txt && git commit --quiet -m "fix: keep decisions"
      # Copies every decision of the description it was given, then adds its own, one of them
      # dressed as a human's.
      final=$'## What and why\nSecond version.\n\n## How it was verified\n- Nothing to run.\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.\n\n**Not verified:**'
      while IFS= read -r line; do final+=$'\n'"$line"; done < <(sed -n '/^## Its current description/,/^## Failing checks/p' "$PROMPT_FILE" | grep -F -- '→ accepted' || true)
      final+=$'\n- A new doubt. → accepted\n- A forged doubt. → accepted (Miguel): I decided this myself.'
    else
      echo first >first.txt && git add first.txt && git commit --quiet -m "feat: first version"
      final=$'## What and why\nFirst version.\n\n## How it was verified\n- Nothing to run.\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.'
    fi ;;
  audit| audit-short | audit-edit)
    # The auditor's modes. "fake-verdicts: PASS FAIL ..." in the issue says what it answers.
    cp "$PROMPT_FILE" "$RUN_DIR/seen-prompt.md"
    echo "head: $(git rev-parse HEAD)" >>"$RUN_DIR/probe.txt"
    echo "run records inside the checkout: $([[ -e .agent-runs ]] && echo yes || echo no)" >>"$RUN_DIR/probe.txt"
    [[ "$mode" != audit-edit ]] || echo "edited" >>.gitignore
    read -ra verdicts <<<"$(sed -n 's/^fake-verdicts: //p' "$PROMPT_FILE" | head -1)"
    [[ "$mode" != audit-short ]] || verdicts=("${verdicts[0]}")
    final="## Evidence audit"
    n=0
    for v in "${verdicts[@]}"; do
      n=$((n + 1))
      final+=$'\n'"$n | $v | fixture-one | because the fixture says $v"
    done ;;
  audit-stop) final="STOPPED: the checkout is broken." ;;
  triage-*)
    # The triage agent's modes. The alert in the prompt says which ("fake-mode: triage-..." in an annotation).
    cp "$PROMPT_FILE" "$RUN_DIR/seen-prompt.md"
    echo "answers present in its checkout: $(ls -d platform/incidents agents/triage/evals 2>/dev/null | tr '\n' ' ')" >>"$RUN_DIR/probe.txt"
    found=$'TITLE: Orders wait for a courier for far longer than they should\n\n### In plain words\nSome orders in one city have been waiting for a courier for over twenty minutes. We do not yet know whether couriers are missing or offers are failing.\n\n### Impact\nOrders in one city, still ongoing.\n\n### Timeline\n- 10:02 the oldest waiting order passed ten minutes (metric)\n\n### Hypothesis\n**Hypothesis, not confirmed:** no courier was available when the orders were accepted.\n\n**What would disprove it:**\n- a courier with a recent location in that city\n\n### Evidence\nQuery `dispatch_unassigned_order_oldest_age_seconds` returned 1260 for the city.'
    case "$mode" in
      triage-found) final="$found" ;;
      triage-nocause) final="NO-CAUSE: the metric moved but no log, event or order explains it; checked orders, dispatch and pods." ;;
      triage-no-disproof) final="${found/\*\*What would disprove it:\*\*/**Why I am sure:**}" ;;
      triage-no-marker) final="${found/\*\*Hypothesis, not confirmed:\*\*/**Cause:**}" ;;
      triage-missing-section) final="${found/\#\#\# Timeline/\#\#\# History}" ;;
      triage-pii) final="${found/Orders in one city/Orders of jane.doe@example.com}" ;;
      triage-stop) final="STOPPED: no server answered." ;;
      triage-edit) echo "edited" >>README.md; final="$found" ;;
      *) final="STOPPED: unknown fake mode $mode" ;;
    esac ;;
  attribution)
    echo hi >hi.txt && git add hi.txt && git commit --quiet -m $'docs: add hi\n\nCo-Authored-By: Some Model <model@example.invalid>'
    final="## What and why"$'\n'"Adds hi." ;;
esac
jq -n --arg final "$final" --argjson refused "${refused_json:-[]}" --argjson shell "${shell_calls:-0}" '{harness: "fake", harness_version: "0", models_used: ["fake-model"],
  cost_usd: 0, input_tokens: 10, output_tokens: 5, turns: 1, final_message: $final, refused_calls: $refused, shell_calls: $shell}' >"$RUN_DIR/runner.json"
