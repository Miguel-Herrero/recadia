# 0016. The city-sim service: a seeded plan, played against the real APIs

**Context.** Every check so far used hand-written requests. Evidence and evals need traffic that
looks like an evening in a city (customers, shops, couriers) and needs to be replayable, or two
results cannot be compared ([evidence](../playbook/evidence.md), [evals](../playbook/ai-sdlc.md#evals)).

**Decision.**

- **A plan, then a play.** A scenario file (`services/city-sim/scenarios/<name>.json`: city, seed,
  duration, scale, speed, demand curve, optional checks) is turned into a *plan* before any call is
  made: the couriers and where they start, every order with its time, shop, places, how long the
  shop takes to accept and prepare, and how a courier answers each of the first eight offers. One
  seeded generator makes every choice in a fixed order and nothing reads the clock, so the plan is a
  function of the scenario. `city-sim plan` prints it, and its digest is printed by every run.
  Determinism is claimed for the plan, never for timings: how the services answer is theirs.
- **Demand is a Poisson process shaped by the curve.** Arrivals are drawn at the peak rate and kept
  with probability `level(t) / peak` (thinning). The peak rate and the fleet are the company-scale
  figures of [targets](../company/targets.md) for one of eight cities (50 orders a minute, 1,125
  couriers), multiplied by the scale: 1/20 gives about 2.5 orders a minute and 56 couriers.
- **Speed shortens simulated time, not the services' clocks.** Ride times, shop delays and
  preparation are simulated durations divided by the speed; a courier's reaction to an offer and
  how often phones report stay in real time, because offers expire (20 s) and positions go stale
  (30 s) in real time.
- **Couriers ride in straight lines** at 18 to 29 km/h from where they are to the shop and then to
  the customer, and report where they are every 4 s: the simulator is courier-location's client,
  not a shortcut around it. A courier answers an offer as the plan says (accept 70%, reject 15%, let
  it expire 15%), through dispatch's own API.
- **The first-offer time is read on the bus**, from the moment the accept request leaves to the
  moment the offer announcement reaches the simulator: what a courier's phone would see, outbox and
  bus included. Starting the clock before the request is stricter than after it, and an offer
  cannot seem to come before the accept. A scenario may declare the target and a minimum number of
  orders; the validator refuses a minimum too small to tell the share apart (one late order out of
  100 is already 1%), the flaw found in the evidence of dispatch.
- **A service, not a script.** `city-sim serve` runs in the lite profile like every other service
  (health, readiness, OpenTelemetry, listed in `ServiceDown`'s expected services) and plays a
  scenario on `POST /v1/runs`, one at a time; `make sim SCENARIO=<name>` starts one and waits for
  its verdict. `city-sim run` does the same once, from a shell. A run counts what it does in
  `city_sim_orders_total{stage}`, `city_sim_first_offer_total{result}` and the like, labelled with
  the scenario and a run id, so a counter that restarts with the next run is never mistaken for
  the last.
- **Dependencies:** nothing new beyond what the other services use (NATS client, OpenTelemetry).
  Scenarios are JSON, so no YAML library; unknown fields are an error.

**Consequences.**

- A run is only as good as the fleet it can see: if dispatch finds no courier nearby, the offer is
  late and the run says so. That is the point of the first-offer check, but it also means a run
  against a stack still holding earlier orders can fail for reasons of that state. `make reset`
  starts clean.
- Orders are created for real. The service has no authentication and must stay on the internal
  network of a lite or ephemeral environment; it is not deployed anywhere else.
- The courier's reaction depends on the plan, not on what was offered: it cannot decline because the
  ride is too far. Realism that depends on the order is for a later scenario.
- Out of scope here and recorded for later: complaints (M5), the business calendar and weather
  (E1), k6 peaks and faults in the fakes. A scenario file has no fault schedule yet; the playbook's
  wording ("fixed seed, duration and fault schedule") is for the scenarios that add one.
