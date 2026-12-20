## How it was verified
- `make evidence AC=x`: PASS.

### Not verified
- A replayed key does not compare bodies. → needs a decision
- Reads have no ownership check yet. → #35
- The final make check was not re-run.

## Risk
Low.
