// The live view of the city. Data reaches this page by one Server-Sent Events stream and by
// nothing else: /events first sends the whole state ("snapshot"), then every change. The state
// is held in two maps and drawn from them, so a reconnect only has to replace them.
(function () {
  'use strict';

  const couriers = new Map(); // id -> {id, lat, lng}
  const orders = new Map(); // id -> {id, shop, state, pickup, dropoff, courier}

  // What the evidence reads: counts of what was streamed to this page, by event type, and what
  // is drawn now.
  const view = (window.__view = {
    counts: {},
    snapshots: 0,
    moves: 0, // position updates that changed where a courier is
    opened: 0,
    appeared: 0, // distinct orders that showed up, by an event or inside a snapshot after a reconnect
    removed: 0, // distinct orders that left, by an event or by being absent from a later snapshot
    assigned: 0,
    closed: 0,
    maxLines: 0,
    connected: false,
    sseState: 'connecting', // the EventSource's own state, for the evidence when the page is not live
    errors: 0, // stream errors seen
    mapError: null, // the map library's last error, as text
    mapReady: false,
    drawn: { couriers: 0, orders: 0, lines: 0 },
  });

  const el = (id) => document.getElementById(id);
  let delivered = 0;
  const everSeen = new Set();
  const everGone = new Set();

  function appear(id) {
    everSeen.add(id);
    view.appeared = everSeen.size;
  }

  function vanish(id) {
    everGone.add(id);
    view.removed = everGone.size;
  }

  function count(type) {
    view.counts[type] = (view.counts[type] || 0) + 1;
  }

  function replaceState(snap) {
    const now = new Set((snap.orders || []).map((o) => o.id));
    for (const id of orders.keys()) if (!now.has(id)) vanish(id); // closed while the stream was down
    couriers.clear();
    orders.clear();
    for (const c of snap.couriers || []) couriers.set(c.id, c);
    for (const o of snap.orders || []) {
      orders.set(o.id, o);
      appear(o.id);
    }
  }

  const handlers = {
    // How to draw the map: the first thing the stream says, so that the page needs no other request.
    config(d) {
      if (!map) startMap(d);
    },
    snapshot(d) {
      view.snapshots++;
      replaceState(d);
    },
    position(d) {
      const c = d.courier;
      const before = couriers.get(c.id);
      if (!before || before.lat !== c.lat || before.lng !== c.lng) view.moves++;
      couriers.set(c.id, c);
    },
    courier_gone(d) {
      couriers.delete(d.id);
    },
    order_opened(d) {
      view.opened++;
      orders.set(d.order.id, d.order);
      appear(d.order.id);
    },
    order_updated(d) {
      orders.set(d.order.id, d.order);
    },
    assigned(d) {
      view.assigned++;
      orders.set(d.order.id, d.order);
    },
    order_closed(d) {
      view.closed++;
      vanish(d.id);
      if (orders.delete(d.id) && d.state === 'delivered') delivered++;
    },
  };

  let source = null;

  function connect() {
    source = new EventSource('events');
    view.sseState = 'connecting';
    source.onopen = () => {
      view.sseState = 'open';
      setStatus('live', 'live');
    };
    source.onerror = () => {
      // While the connection is merely interrupted the browser retries by itself, after the delay
      // the server asked for, and is given the whole state again. When the server answered with an
      // error (it is starting, or full) the browser gives up for good: open a new one.
      view.errors++;
      view.sseState = source.readyState === 2 ? 'closed' : 'reconnecting';
      setStatus('reconnecting', 'reconnecting…');
      if (source.readyState === 2) {
        source.close();
        setTimeout(connect, 2000);
      }
    };
    for (const type of Object.keys(handlers)) {
      source.addEventListener(type, (ev) => {
        let data;
        try {
          data = JSON.parse(ev.data);
        } catch (e) {
          return;
        }
        count(type);
        handlers[type](data);
        scheduleRender();
      });
    }
  }

  function setStatus(state, text) {
    view.connected = state === 'live';
    const s = el('status');
    s.dataset.state = state;
    s.textContent = text;
  }

  // ---- drawing ----

  let map = null;
  let pending = false;
  let fitted = false;

  function scheduleRender() {
    if (pending) return;
    pending = true;
    requestAnimationFrame(render);
  }

  function features() {
    const cs = [];
    for (const c of couriers.values()) {
      cs.push({ type: 'Feature', properties: { id: c.id }, geometry: { type: 'Point', coordinates: [c.lng, c.lat] } });
    }
    const os = [];
    const ls = [];
    for (const o of orders.values()) {
      os.push({
        type: 'Feature',
        properties: { id: o.id, state: o.state, carried: o.state === 'picked_up' ? 1 : 0 },
        geometry: { type: 'Point', coordinates: [o.pickup.lng, o.pickup.lat] },
      });
      const c = o.courier && couriers.get(o.courier);
      if (c) {
        const target = o.state === 'picked_up' && o.dropoff ? o.dropoff : o.pickup;
        ls.push({
          type: 'Feature',
          properties: { order: o.id, courier: c.id },
          geometry: { type: 'LineString', coordinates: [[c.lng, c.lat], [target.lng, target.lat]] },
        });
      }
    }
    return { cs, os, ls };
  }

  function render() {
    pending = false;
    const { cs, os, ls } = features();
    view.drawn = { couriers: cs.length, orders: os.length, lines: ls.length };
    view.maxLines = Math.max(view.maxLines, ls.length);
    el('n-couriers').textContent = cs.length;
    el('n-orders').textContent = os.length;
    el('n-lines').textContent = ls.length;
    el('n-delivered').textContent = delivered;
    if (!map || !view.mapReady) return;
    map.getSource('couriers').setData({ type: 'FeatureCollection', features: cs });
    map.getSource('orders').setData({ type: 'FeatureCollection', features: os });
    map.getSource('links').setData({ type: 'FeatureCollection', features: ls });
    if (!fitted && cs.length + os.length > 0) {
      fitted = true;
      const b = new maplibregl.LngLatBounds();
      for (const f of cs.concat(os)) b.extend(f.geometry.coordinates);
      map.fitBounds(b, { padding: 80, maxZoom: 15, duration: 0 });
    }
  }

  function startMap(cfg) {
    if (typeof maplibregl === 'undefined') {
      setStatus('connecting', 'the map library did not load; counts still update');
      return;
    }
    try {
      createMap(cfg);
    } catch (e) {
      // Typically no WebGL. The counts and the state still follow the stream.
      map = null;
      view.mapError = String(e && e.message).slice(0, 300);
      setStatus(view.connected ? 'live' : 'connecting', view.connected ? 'live (no map: ' + view.mapError + ')' : 'no map');
    }
  }

  function createMap(cfg) {
    map = new maplibregl.Map({
      container: 'map',
      center: [cfg.center[1], cfg.center[0]],
      zoom: cfg.zoom,
      maxZoom: cfg.max_zoom,
      // The attribution the tile provider's policy asks for is part of the map, always visible.
      attributionControl: { compact: false, customAttribution: cfg.attribution },
      style: {
        version: 8,
        sources: {
          tiles: { type: 'raster', tiles: [cfg.tile_url], tileSize: 256, maxzoom: cfg.max_zoom },
        },
        layers: [{ id: 'tiles', type: 'raster', source: 'tiles' }],
      },
    });
    // A failed tile or a missing WebGL context is not fatal to the counts; keep what it said.
    map.on('error', (e) => {
      view.mapError = String((e && e.error && e.error.message) || e).slice(0, 300);
    });
    map.on('load', () => {
      const empty = { type: 'FeatureCollection', features: [] };
      for (const id of ['links', 'orders', 'couriers']) map.addSource(id, { type: 'geojson', data: empty });
      map.addLayer({ id: 'links', type: 'line', source: 'links', paint: { 'line-color': '#1b1f24', 'line-width': 2, 'line-opacity': 0.7 } });
      map.addLayer({
        id: 'orders', type: 'circle', source: 'orders',
        paint: {
          'circle-radius': 8,
          'circle-color': ['case', ['==', ['get', 'carried'], 1], '#0969da', '#bf8700'],
          'circle-stroke-color': '#fff', 'circle-stroke-width': 2,
        },
      });
      map.addLayer({
        id: 'couriers', type: 'circle', source: 'couriers',
        paint: { 'circle-radius': 5, 'circle-color': '#d1242f', 'circle-stroke-color': '#fff', 'circle-stroke-width': 1.5 },
      });
      view.mapReady = true;
      scheduleRender();
    });
  }

  // The stream does not wait for the map: counts and state are right even if tiles are slow.
  connect();
})();
