# Dispatch: an accepted order has waited over 10 minutes for a courier

**Alert:** `DispatchUnassignedOrderTooOld` · **Severity:** page · **Owner:** the team that owns `dispatch` (Logistics)

## What it means

In one city, a shop accepted an order at least ten minutes ago (twelve by the time this fires) and no
courier has taken it. The shop has food or goods waiting and a customer is expecting a delivery. One
order is enough to fire it. The alert names the city (`city` label); other cities may be fine.

"Waiting" counts every order that is not assigned yet, including one that is offered to a courier
who has not answered.

## Is it real?

1. Open the [Dispatch dashboard](http://localhost:3000/d/recadia-dispatch): **Oldest unassigned
   order** shows the age per city. A line climbing steadily is real; one that fell back to 0 is an
   order that has just been taken.
2. In Grafana Explore:

    ```promql
    dispatch_unassigned_order_oldest_age_seconds{job="dispatch"}
    ```

3. If `dispatch` reports nothing, this alert stays quiet and `ServiceDown` fires instead.

## Mitigate first

Find out which of the four causes it is, in this order:

1. **Nobody is nearby.** The log line `no free courier for order` (level debug; set `LOG_LEVEL=debug`)
   says how many couriers were found. Zero couriers is a supply problem, not a fault: check whether
   it is a quiet hour or a city with no riders on shift, and tell operations so they can add
   couriers or cancel the order. If couriers should be there, go to 2.
2. **Courier positions are missing.** Check `courier-location`: its `/readyz`, and
   `courier_location_position_age_seconds`. Without fresh positions (under 30 s old) dispatch finds
   nobody. The `dispatch` log says `find couriers near order ... error` when it cannot reach it.
   Restore `courier-location` first; waiting orders are tried again every 2 seconds by themselves.
3. **Every nearby courier was already asked.** A courier is never offered the same order twice, so
   when all couriers within the search radius (`SEARCH_RADIUS_M`, 3 km) rejected it or let it expire,
   the order waits for a courier who arrives. Operations can hand it to someone by phone, or raise
   `SEARCH_RADIUS_M` and restart `dispatch`: the waiting order is searched again with the larger radius.
4. **An offer is stuck open.** Orders with an open offer count as waiting. Offers expire after
   `OFFER_TTL` (20 s) on their own. If `status = 'open'` offers are older than that, the dispatch
   loop is not running: look for `dispatch tick` errors in the logs and restart the pods. Restarting
   is safe: the state is in MySQL.

## Find the cause

- Waiting orders and what happened to them, from the database:

    ```sql
    SELECT o.id, o.city, o.state, o.accepted_at,
           (SELECT COUNT(*) FROM offers f WHERE f.order_id = o.id) AS couriers_asked
    FROM dispatch_orders o WHERE o.state IN ('waiting', 'offered') ORDER BY o.accepted_at LIMIT 20;
    ```

- Couriers that hold an order and may never have been released:

    ```sql
    SELECT h.courier_id, h.order_id, o.state FROM courier_holds h
    JOIN dispatch_orders o ON o.id = h.order_id WHERE o.state = 'closed';
    ```

    A row here is a courier stuck as busy for an order that is over; it should not happen (delivered
    and cancelled orders release their courier). Report it to the `dispatch` team with the rows.

- The order was cancelled or delivered but dispatch never heard: check `consumer failures` for the
  `dispatch-orders` consumer, and the [consumer failures runbook](consumer-failures.md).

## Escalate

If the order is still unassigned 15 minutes after you started and couriers are online nearby, call the
`dispatch` team. A shop with food waiting needs a person to call the customer and the shop; tell
operations.

## Afterwards

Open an incident issue if a customer was affected. If the cause was supply (no couriers), the alert did
its job; if you think it is too noisy for a quiet city, change the alert, not this page.
