### In plain words
Every proof script in the repository should follow the same few conventions, and a check should say so when one does not.

### Acceptance criteria
- [ ] Every evidence script has a valid id as its name, is executable, and says what it proves in a `# AC:` comment; the check fails on a script that breaks a rule and names the script and the rule.
      Evidence: `make evidence AC=m1-evidence-conventions`
