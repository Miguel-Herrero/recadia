## How it was verified
- `make evidence AC=x`: PASS.

**Not verified:**
- A kill between publishing and marking cannot be hit on demand; a test simulates it. → accepted
- Exactly once only within the 24-hour window. → ADR 0013
- Reads have no ownership check yet,
  because there is no login. → #35
- Limits are in → docs/services/orders.md

## Post-deploy prediction
No runtime change.
