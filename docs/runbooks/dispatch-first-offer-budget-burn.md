# Dispatch: first offers are too slow

**Alert:** `DispatchFirstOfferBudgetBurn` · **Severity:** page or ticket · **Owner:** Logistics (the `dispatch` team)

## What it means

The company promises that for 99% of accepted orders, a nearby courier is asked within 30 seconds of
the shop accepting ([targets](../company/targets.md)). This alert says too many orders are missing
that promise, fast enough to use up the month's allowance (1 order in 100) early. How the page and
ticket severities differ is explained in [SLO error budget burn](slo-error-budget-burn.md).

An order counts as late when its first offer came after 30 seconds, **or when 30 seconds passed and it
has no offer yet**. So an order that finds no courier at all spends budget, the moment it is 30 s old.

## Is it real?

1. Open the [Dispatch dashboard](http://localhost:3000/d/recadia-dispatch): **First offer within
   30 s** and **Orders by first-offer result**.
2. In Grafana Explore:

    ```promql
    sum by (result) (rate(dispatch_first_offer_total{job="dispatch"}[5m]))
    ```

    `late` above a few percent of the total is real. No series at all means no orders are being
    accepted or `dispatch` is not reporting; that is a different problem (see `ServiceDown`, and check
    that `orders` still announces accepted orders: `OrdersOutboxOldestEntryTooOld`).

## Mitigate first

Late first offers have three causes. Check them in this order:

1. **No couriers nearby, or their positions are missing.** Follow the first two steps of
   [an accepted order has waited over 10 minutes](dispatch-unassigned-order-too-old.md): the same
   causes show up first as late first offers, then as old unassigned orders.
2. **Dispatch is slow or stuck.** Orders are accepted but offers come late. In the logs of `dispatch`
   look for `dispatch tick` errors and `order not offered, will retry`. Check MySQL (`/readyz` reports
   `mysql`) and `courier-location` latency, which every offer waits for. If it started with a deploy
   of `dispatch`, roll back.
3. **Accepted orders arrive late.** The 30 seconds count from the moment the shop accepted. If `orders`
   announces late, the first offer is late through no fault of dispatch: check
   `orders_outbox_oldest_pending_age_seconds` and NATS health.

## Find the cause

```sql
SELECT id, city, accepted_at, first_offer_at, TIMESTAMPDIFF(SECOND, accepted_at, first_offer_at) AS seconds
FROM dispatch_orders WHERE first_offer_outcome = 'late' ORDER BY accepted_at DESC LIMIT 20;
```

A `first_offer_at` of `NULL` is an order still waiting for its first offer. A large gap between
`accepted_at` and `first_offer_at` with couriers nearby points at dispatch (2) or at late events (3).

## Escalate

A page not mitigated within 30 minutes goes to the `dispatch` team lead.

## Afterwards

If the budget is spent, reliability work takes priority over features until it recovers.
