# Targets, scale and calendar

All figures are **invented** to be plausible for a mid-size delivery marketplace. They give "high
volume" a meaning, size `city-sim` and k6, and set the SLOs alerts are built on.

## Footprint

| | Value |
|---|---|
| Countries | 3 (each with its own currency, tax authority, time zone and public holidays) |
| Cities | 8 |
| Active merchants | 12,000 |
| Couriers online at peak | 9,000 |
| Orders per day (normal weekday) | 180,000 |

## Peak load (company scale)

| Flow | Peak | Notes |
|---|---|---|
| Orders created | 400 / min | Dinner peak, about 3× the daily average rate |
| Catalog reads | 6,000 req/s | Browsing is about 50× ordering |
| Courier positions | 2,250 msg/s | 9,000 couriers, one position every 4 s |
| Dispatch offers | 1,200 / min | About 3 offers per order on average |
| Tracking connections | 60,000 concurrent | Customers watching an order |
| Payment authorisations | 420 / min | Including retries |
| Invoices issued | 200,000 / day | One per order + payouts |

**Simulated scale.** A laptop runs `city-sim` at a configurable fraction (default **1/20**). Dashboards
show both the simulated value and the company-scale equivalent, and load tests can push one city at
full scale.

## SLOs

| Journey | SLI | Objective |
|---|---|---|
| Checkout | Successful order creation (excluding user errors) | 99.9% over 28 days |
| Checkout | p95 latency | < 400 ms |
| Payments | Authorisation success, excluding issuer declines | 99.5% |
| Dispatch | First offer sent within 30 s of merchant acceptance | 99% |
| Position ingestion | Event visible to dispatch | p99 < 2 s |
| Tracking | Position update reaches the customer | p95 < 5 s |
| Invoicing | Accepted by the tax authority within the legal deadline (fictional: 24 h) | 99.99% |
| Payouts | Paid on the scheduled local date | 100%; any miss is an incident |

## Business calendar

Volume is not flat, and alerts must know it. A machine-readable calendar in `platform/calendar/`
feeds both `city-sim` and the alert rules.

- **Daily shape:** lunch peak 13:00–15:00, dinner peak 20:00–22:30 (local time); near zero 03:00–07:00.
- **Weekly shape:** Friday and Saturday dinner about 1.4× a weekday; Monday lunch weakest.
- **Weather:** rain adds 30–60% within 20 minutes and reduces available couriers.
- **Events:** a big football match empties orders during the game and spikes them at half-time and after.
- **Public holidays:** national and **regional** ones differ per country and city. Christmas Eve
  dinner collapses, New Year's Day lunch spikes, and some regional holidays move volume between
  cities on the same day.
- **Daylight saving time:** two days a year are 23 h and 25 h long locally, and the countries switch
  on different dates.
- **Promotions:** a marketing campaign can triple orders in one city with a few hours' notice.

Rule for alerts on business volume: compare against the **calendar-adjusted** expectation, never
against "same time last week" alone, and annotate known events in Grafana. See the calendar
incidents in the [incident catalog](../reference/incident-catalog.md#calendar-and-seasonality).
