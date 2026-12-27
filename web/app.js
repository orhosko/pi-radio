'use strict';
const $ = s => document.querySelector(s);
const $$ = s => document.querySelectorAll(s);
let state = null, tab = 'favorites', results = [], popular = null, popularOf = '', devices = null, devicesError = '';

// Text from stations is only ever set as text, never as HTML.
function el(tag, props = {}, ...children) {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...children);
  return e;
}
function icon(name) {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg'), use = document.createElementNS(ns, 'use');
  use.setAttribute('href', '#i-' + name);
  svg.append(use);
  return svg;
}
const isWeb = u => /^https?:\/\//i.test(u || '');

let toastTimer, messageNo; // the last message of the radio that was shown
function toast(text) {
  $('#toast').textContent = text;
  $('#toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { $('#toast').hidden = true; }, 6000);
}
$('#toast').onclick = () => { $('#toast').hidden = true; };
async function request(path, body) {
  let res;
  try {
    res = await fetch('api/' + path, body && { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  } catch { throw new Error('The Pi does not answer.'); }
  const data = await res.json().catch(() => ({ error: 'The Pi sent an unreadable answer.' }));
  if (!res.ok) throw new Error(data.error);
  return data;
}
const send = (path, body = {}) => request(path, body).then(() => true, e => { toast(e.message); return false; });

// --- view transitions ---

// transition runs update and lets the browser animate from the old look to the
// new one. style.css has the animations for every kind. Without support, or
// when the phone asks for less motion, the page just changes.
const root = document.documentElement;
const lessMotion = matchMedia('(prefers-reduced-motion: reduce)');
let running = null, waiting = false, missed = false; // missed: news came in while waiting
function transition(kind, update) {
  if (!document.startViewTransition || lessMotion.matches || document.hidden || sorting) {
    waiting = false;
    return update();
  }
  root.classList.remove('vt-new');
  root.dataset.vt = kind;
  if (kind === 'list') nameRows();
  waiting = true;
  const t = running = document.startViewTransition(() => {
    waiting = false;
    root.classList.add('vt-new');
    update();
    if (missed) draw();
    missed = false;
    if (kind === 'list') nameRows();
  });
  t.ready.catch(() => {}); // skipped, for example by the next one
  t.finished.catch(() => {}).then(() => {
    if (running !== t) return;
    running = null;
    delete root.dataset.vt;
    root.classList.remove('vt-new');
    for (const r of $$('.item')) r.style.viewTransitionName = '';
  });
}
// Every row on screen gets a name of its own, so that it moves by itself.
function nameRows() {
  const used = new Set();
  for (const r of $$('.item')) {
    const b = r.getBoundingClientRect(), name = 'row-' + (r.dataset.id || '').replace(/[^\w-]/g, '');
    const show = b.height && b.bottom > 0 && b.top < innerHeight && r.dataset.id && !used.has(name);
    if (show) used.add(name);
    r.style.viewTransitionName = show ? name : '';
  }
}
// What kind of change is it from one state to the next, if any worth showing?
function kindOfChange(old, next) {
  const inSettings = !$('#settings').hidden, ids = list => (list || []).map(x => (x.station || x).stationuuid).join();
  const id = next.now.station?.stationuuid;
  if (!inSettings && id && id !== cardId && !browsed) {
    const from = flying && flying.id === id && flying.logo;
    flying = null;
    const b = from && from.isConnected && from.getBoundingClientRect();
    if (!b || b.bottom < 0 || b.top > innerHeight) return 'deal';
    from.style.viewTransitionName = 'art';
    return 'fly';
  }
  const list = inSettings ? 'blocked' : { favorites: 'favorites', recent: 'history' }[tab];
  return list && ids(old.saved[list]) !== ids(next.saved[list]) ? 'list' : '';
}
let cardId; // the station whose logo the player shows
let flying = null; // the logo of the station that was tapped last

// --- parts ---

function fillLogo(box, st) {
  const key = st ? st.stationuuid + (st.favicon || '') : '';
  if (box.dataset.key === key) return; // keep the loaded image
  box.dataset.key = key;
  const letters = !st ? '♪' : /^\S{2,4}(\s|$)/.test(st.name) ? st.name.split(/\s/)[0].toUpperCase()
    : st.name.split(/\s+/).map(w => [...w][0]).join('').slice(0, 3).toUpperCase();
  box.replaceChildren(letters);
  if (st && isWeb(st.favicon)) {
    const img = el('img', { alt: '', loading: box.id ? 'eager' : 'lazy', referrerPolicy: 'no-referrer' });
    img.onerror = () => img.remove();
    img.onload = () => { img.style.opacity = 1; }; // the letters show until then
    img.src = st.favicon;
    box.append(img);
  }
}
const tags = st => (st.tags || '').split(',').map(t => t.trim()).filter(Boolean);
const sound = st => [st.codec !== 'UNKNOWN' && st.codec, st.bitrate && st.bitrate + 'k'].filter(Boolean).join(' ');
const line = (...parts) => parts.filter(Boolean).join(' · ');
const isFav = id => state.saved.favorites?.some(s => s.stationuuid === id);
const isBlocked = id => state.saved.blocked?.some(s => s.stationuuid === id);

function item(st, note, side) {
  const logo = el('span', { className: 'logo' });
  fillLogo(logo, st);
  const open = el('button', { className: 'plain' }, logo, el('span', { className: 'grow' }, el('b', { textContent: st.name }), el('small', { textContent: note })));
  open.onclick = () => { flying = { id: st.stationuuid, logo }; send('play', { id: st.stationuuid }); };
  const row = el('div', { className: 'item' + (state.now.station?.stationuuid === st.stationuuid ? ' now' : '') }, open, side || heart(st));
  row.dataset.id = st.stationuuid;
  return row;
}
function heart(st) {
  const on = isFav(st.stationuuid);
  const b = el('button', { className: 'heart' + (on ? ' on' : ''), ariaLabel: (on ? 'Remove from' : 'Add to') + ' favorites' }, icon('heart'));
  b.onclick = () => send('favorite', { id: st.stationuuid, on: !on });
  return b;
}
const about = st => line(st.country, tags(st).slice(0, 2).join(', '), sound(st));
const note = textContent => el('p', { className: 'note', textContent });

// Lists are rebuilt only when what they show has changed.
const shown = {};
function list(id, data, build) {
  const key = JSON.stringify([data, state.now.station?.stationuuid]);
  if (shown[id] === key) return;
  shown[id] = key;
  $('#' + id).replaceChildren(...build());
}
function when(iso) {
  const d = new Date(iso), today = new Date();
  const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  return d.toDateString() === today.toDateString() ? time : d.toLocaleDateString([], { day: 'numeric', month: 'short' }) + ', ' + time;
}

// --- drawing ---

const active = () => ['connecting', 'loading', 'playing'].includes(state.now.status);

function draw() {
  if (!state) return;
  const { now, saved } = state, st = now.station;
  const seen = browsed || st; // the station in the middle of the row
  const name = seen ? seen.name : 'Nothing picked yet';
  const song = browsed && browsed.stationuuid !== st?.stationuuid ? 'Stop here to play' : { connecting: 'Connecting to the speaker…', loading: 'Starting…', playing: now.live?.song || 'Playing', error: 'Not playing', stopped: st ? 'Not playing' : 'Pick a station' }[now.status];
  $('#name').textContent = $('#mini-name').textContent = name;
  $('#song').textContent = $('#mini-song').textContent = song;
  $('#meta span').textContent = seen && line(seen.country, seen.language, tags(seen).slice(0, 4).join(', '), sound(seen)) || 'Details';
  $('#meta').hidden = !seen;
  $('#player').classList.toggle('browsing', !!browsed);
  if (!browsed) cardId = st?.stationuuid;
  fillLogo($('#mini-logo'), st);
  drawStrip();
  if (now.message && messageNo !== undefined && now.messageNo !== messageNo) toast(now.message);
  messageNo = now.messageNo;

  $('#dot').className = now.speakerOn && saved.speaker ? 'on' : '';
  $('#speaker-name').textContent = !saved.speaker ? 'Choose a speaker' : now.speakerOn ? saved.speaker.name : saved.speaker.name + ', off';
  drawSleep();

  const label = active() ? 'Stop' : now.status === 'error' ? 'Retry' : 'Play';
  for (const b of $$('.toggle')) {
    if (b.dataset.label === label) continue;
    b.dataset.label = label;
    b.ariaLabel = label;
    b.replaceChildren(icon(active() ? 'stop' : 'play'), ...(b.classList.contains('round') ? [] : [label]));
  }
  $('#fav').disabled = $('#block').disabled = !seen;
  $('#fav').className = 'soft' + (seen && isFav(seen.stationuuid) ? ' on' : '');
  $('#fav').ariaPressed = !!(seen && isFav(seen.stationuuid));
  const blocked = seen && isBlocked(seen.stationuuid);
  $('#block').className = blocked ? 'soft blocked' : 'soft';
  $('#block').ariaLabel = $('#block span').textContent = blocked ? 'Unblock' : 'Don’t recommend';
  if (!dragging) showVolume(saved.volume);
  drawFilter();
  drawDetails();

  if (!sorting) list('favorites', saved.favorites, () => saved.favorites?.length ? saved.favorites.map(sortable)
    : [note('No favorites yet. Press the heart on a station you like.')]);
  const recent = (saved.history || []).filter(p => !isBlocked(p.station.stationuuid));
  list('recent', [recent, saved.favorites], () => recent.length
    ? recent.map(p => item(p.station, line(when(p.at), p.station.country, tags(p.station)[0])))
    : [note('Stations you play show up here.')]);
  list('blocked', saved.blocked, () => saved.blocked?.length ? saved.blocked.map(s => {
    const b = el('button', { className: 'side', textContent: 'Unblock' });
    b.onclick = () => send('block', { id: s.stationuuid, on: false });
    return item(s, about(s), b);
  }) : [note('Nothing is blocked.')]);
  drawResults();
  drawDevices();
  $('#list-info').textContent = state.stations
    ? `${state.stations.toLocaleString()} stations from Radio Browser, updated ${when(state.updated)}.`
    : ''; // the results say that it is loading
}

function drawSleep() {
  const at = state?.now.sleepAt;
  $('#sleep-text').textContent = at ? Math.max(1, Math.ceil((new Date(at) - Date.now()) / 60000)) + ' min' : 'Sleep timer';
}

function drawDetails() {
  const { station: st, live } = state.now;
  const open = !!st && $('#meta').ariaExpanded === 'true';
  $('#details').hidden = !open;
  if (!open) return;
  const link = u => isWeb(u) ? el('a', { href: u, target: '_blank', rel: 'noopener noreferrer', textContent: u }) : u;
  const date = d => d && !d.startsWith('0001') ? new Date(d).toLocaleString() : '';
  const number = n => n?.toLocaleString();
  const rows = [
    ['Country', line(st.country, st.countrycode)], ['Region', st.state], ['Language', st.language], ['Tags', tags(st).join(', ')],
    ['Codec', st.codec], ['Bitrate', st.bitrate && st.bitrate + ' kbit/s'], ['HLS stream', st.hls ? 'Yes' : ''],
    ['Votes', number(st.votes)], ['Listens a day', number(st.clickcount)], ['Trend', st.clicktrend && (st.clicktrend > 0 ? '+' : '') + st.clicktrend],
    ['Homepage', link(st.homepage)], ['Stream address', link(st.url)], ['Resolved address', link(st.url_resolved)], ['Logo address', link(st.favicon)],
    ['Position', st.geo_lat != null && st.geo_long != null ? `${st.geo_lat}, ${st.geo_long}` : ''],
    ['Last seen working', date(st.lastcheckoktime_iso8601)], ['Last edited', date(st.lastchangetime_iso8601)], ['Station ID', st.stationuuid],
    ...Object.entries(live || {}).filter(([k]) => k !== 'song').sort(([a], [b]) => a < b ? -1 : 1).map(([k, v]) => [k[0].toUpperCase() + k.slice(1), v]),
  ].filter(([, v]) => v);
  const key = JSON.stringify([st, live]);
  if (shown.details === key) return;
  shown.details = key;
  $('#details').replaceChildren(...rows.flatMap(([k, v]) => [el('dt', { textContent: k }), el('dd', {}, v)]));
}
$('#meta').onclick = () => {
  transition('details', () => {
    $('#meta').ariaExpanded = $('#meta').ariaExpanded !== 'true';
    drawDetails();
  });
};

function drawResults() {
  const query = $('#query').value.trim();
  const row = s => item(s, isBlocked(s.stationuuid) ? line('Blocked from random', s.country)
    : line(s.country, tags(s).slice(0, 2).join(', '), s.clickcount && s.clickcount.toLocaleString() + ' listens a day'));
  const group = (title, stations) => stations.length ? [el('h2', { textContent: title }), ...stations.map(row)] : [];
  loadPopular();
  list('results', [query, query ? results : popular, state.saved.favorites, state.saved.blocked, !!state.stations], () =>
    !state.stations ? [note('The station list is still loading.')]
      : !query ? popular ? [...group('Popular in Turkey', popular.turkey), ...group('Popular in the world', popular.world)] : []
        : results.length ? results.map(row) : [note('No station has this in its name.')]);
}
// Fetched once for every new version of the station list, and before Search is
// opened, so that the list is there when the page slides in.
async function loadPopular() {
  if (!state.stations || popularOf === state.updated) return;
  popularOf = state.updated;
  try { popular = await request('popular'); } catch (e) { popularOf = ''; toast(e.message); return; }
  await running?.finished.catch(() => {}); // never change a list while it moves
  drawResults();
}

function drawDevices() {
  const mine = state.saved.speaker?.mac;
  list('devices', [devices, devicesError, mine, state.now.speakerOn], () => {
    if (devicesError) return [note(devicesError)];
    if (!devices) return [note('Looking for paired devices…')];
    if (!devices.length) return [note('No device is paired with the Pi yet. The README shows how to pair your speaker.')];
    return devices.map(d => {
      const used = d.mac === mine, on = used ? state.now.speakerOn : d.connected;
      const logo = el('span', { className: 'logo', textContent: '♪' });
      const b = el('button', { className: 'plain' }, logo, el('span', { className: 'grow' }, el('b', { textContent: d.name }), el('small', { textContent: on ? 'Connected' : 'Paired, not connected' })), el('span', { className: 'side', textContent: used ? 'In use' : 'Use' }));
      b.onclick = () => used || send('speaker', { mac: d.mac });
      return el('div', { className: 'item' }, b);
    });
  });
}
async function loadDevices() {
  try { devices = await request('devices'); devicesError = ''; } catch (e) { devicesError = e.message; }
  if (state) drawDevices();
}

// --- the row of logos ---

// The station in the middle plays. While you scroll, the texts below follow
// the logo in the middle, and the station you stop on is sent to the Pi.
const strip = $('#strip'), slot = 90; // same as .card in style.css
let browsed = null; // the station in the middle while it is not the one that plays
let touching = false, settling = null, askedMore = 0;
// True while someone scrolls. The row snaps to the logos only then: the browser
// would else move it by itself whenever the logos in it change.
let byHand = false;
function setByHand(on) {
  byHand = on;
  strip.classList.toggle('snap', on);
}
const cards = () => [...strip.children].filter(c => !c.classList.contains('gone'));

function card(st) {
  const logo = el('span', { className: 'logo big' });
  fillLogo(logo, st);
  const b = el('button', { className: 'plain card', ariaLabel: st.name, tabIndex: -1 }, logo);
  b.station = st;
  b.onclick = () => glide(cards().indexOf(b));
  return b;
}
function glide(i) {
  setByHand(true);
  strip.scrollTo({ left: i * slot, behavior: lessMotion.matches ? 'auto' : 'smooth' });
}
function drawStrip() {
  const row = state.row || [], id = state.now.station?.stationuuid, old = cards();
  if (browsed || touching) {
    // Never move the row under the finger; only what comes at its end is safe.
    if (old.every((c, i) => c.station.stationuuid === row[i]?.stationuuid)) strip.append(...row.slice(old.length).map(card));
    return;
  }
  setByHand(false);
  const have = new Map(old.map(c => [c.station.stationuuid, c]));
  const next = row.map(st => have.get(st.stationuuid) || card(st));
  if (next.length !== old.length || next.some((c, i) => c !== old[i])) strip.replaceChildren(...next);
  askedMore = 0;
  for (const c of next) c.classList.toggle('now', c.station.stationuuid === id);
  centerStrip();
}
// Puts the playing station in the middle, without any movement.
function centerStrip() {
  const i = cards().findIndex(c => c.classList.contains('now'));
  if (i < 0 || !strip.clientWidth || browsed || touching) return;
  setByHand(false);
  strip.scrollTo({ left: i * slot, behavior: 'instant' });
  shapeStrip();
}
// When the playing station changes by itself, such as after a new filter, the
// row rolls on to it: logos that stay slide to their new place, those that left
// the row drop away, and new ones come in from the right, one after another.
// Only moving, scaling and fading, which phones do smoothly.
const canRoll = () => tab === 'favorites' && !document.body.classList.contains('mini') && strip.clientWidth > 0 && !touching
  && !document.hidden && !lessMotion.matches && !running && !sorting;
function roll() {
  const before = new Map(cards().map(c => [c, { x: c.getBoundingClientRect().left, transform: c.firstChild.style.transform, opacity: c.firstChild.style.opacity }]));
  draw();
  const all = cards(), middle = all.findIndex(c => c.classList.contains('now'));
  const box = strip.getBoundingClientRect(), move = { duration: 520, easing: 'cubic-bezier(.3, .7, .2, 1)', fill: 'backwards' };
  const seen = x => x > box.left - 130 && x < box.right + 40;
  all.forEach((c, i) => {
    const x = c.getBoundingClientRect().left, was = before.get(c), logo = c.firstChild;
    if (!was) {
      if (seen(x)) c.animate({ transform: [`translateX(${box.width * .7}px)`, 'none'], opacity: [0, 1] }, { ...move, delay: Math.max(0, i - middle) * 70 });
    } else if (was.x !== x && (seen(x) || seen(was.x))) {
      c.animate({ transform: [`translateX(${was.x - x}px)`, 'none'] }, move);
      if (was.transform && logo.style.transform) logo.animate({ transform: [was.transform, logo.style.transform], opacity: [was.opacity, logo.style.opacity] }, move);
    }
  });
  for (const [c, was] of before) {
    if (c.isConnected || !seen(was.x)) continue;
    c.classList.remove('now');
    c.classList.add('gone');
    c.style.left = was.x - box.left + strip.scrollLeft + 'px';
    strip.append(c);
    c.animate({ transform: ['none', 'translateY(26px) scale(.8)'], opacity: [1, 0] }, { duration: 240, easing: 'ease-in', fill: 'forwards' }).finished.catch(() => {}).then(() => c.remove());
  }
  for (const e of [$('#name'), $('#song'), $('#meta')]) e.animate({ transform: ['translateY(10px)', 'none'], opacity: [0, 1] }, { ...move, duration: 380, delay: 100 });
}
// The logo in the middle is large, the others are small and make room for it.
function shapeStrip() {
  const middle = strip.scrollLeft / slot;
  cards().forEach((c, i) => {
    const d = i - middle, near = Math.min(1, Math.abs(d));
    if (Math.abs(d) > 8) return;
    c.firstChild.style.transform = `translateX(${Math.sign(d) * near * 26}px) scale(${1 - .4 * near})`;
    c.firstChild.style.opacity = 1 - .35 * near - .2 * Math.max(0, Math.min(1, Math.abs(d) - 1));
  });
}
strip.addEventListener('scroll', () => {
  if (!state || !strip.clientWidth) return;
  if (!byHand) {
    const i = cards().findIndex(c => c.classList.contains('now'));
    if (Math.abs(strip.scrollLeft - i * slot) > 1) centerStrip();
    return;
  }
  shapeStrip();
  const all = cards(), i = Math.max(0, Math.min(all.length - 1, Math.round(strip.scrollLeft / slot)));
  const st = all[i]?.station;
  if (!st) return;
  if (st !== browsed) { browsed = st; draw(); }
  if (i > all.length - 7 && askedMore !== all.length) { askedMore = all.length; send('more'); }
  settle();
}, { passive: true });
function settle() {
  clearTimeout(settling);
  if (!touching && !browsed && state) draw(); // what arrived under the finger
  settling = touching || !browsed ? null : setTimeout(async () => {
    settling = null;
    const st = browsed, id = st.stationuuid;
    if (id !== state.now.station?.stationuuid) {
      cardId = id;
      await send('row', { id });
      await new Promise(done => setTimeout(done, 300)); // the news arrives apart from the answer
    }
    if (browsed !== st || settling || touching) return; // scrolled on
    browsed = null;
    draw();
  }, 450);
}
for (const e of ['pointerdown', 'wheel']) strip.addEventListener(e, () => setByHand(true), { passive: true });
strip.addEventListener('touchstart', () => { touching = true; setByHand(true); clearTimeout(settling); }, { passive: true });
for (const e of ['touchend', 'touchcancel']) strip.addEventListener(e, m => { touching = m.touches.length > 0; settle(); }, { passive: true });
strip.onkeydown = e => {
  const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
  if (!step) return;
  e.preventDefault();
  glide(Math.round(strip.scrollLeft / slot) + step);
};

// --- controls ---

for (const b of $$('.toggle')) b.onclick = () => state && send(active() ? 'stop' : 'resume');
$('#fav').onclick = () => { const id = (browsed || state.now.station).stationuuid; send('favorite', { id, on: !isFav(id) }); };
$('#block').onclick = () => { const id = (browsed || state.now.station).stationuuid; send('block', { id, on: !isBlocked(id) }); };

// The filter is sent when its sheet closes, so that changing both parts of it
// starts one new station, not two.
let filter = null; // what is chosen while the sheet is open
function drawFilter() {
  const { where, all } = filter || { where: state.saved.where, all: state.saved.allRadios };
  for (const b of $$('[data-where]')) {
    b.className = b.dataset.where === where ? 'on' : '';
    b.ariaPressed = b.dataset.where === where;
  }
  for (const [id, on] of [['#popular', !all], ['#all', all]]) {
    $(id).className = on ? 'plain on' : 'plain';
    $(id).ariaPressed = on;
  }
  $('#mode-open').ariaLabel = `New stations from: ${{ turkey: 'Turkey', world: 'World', both: 'Turkey and the world' }[where]}, ${all ? 'all radios' : 'popular'}`;
}
$('#mode-open').onclick = () => {
  if (!state) return;
  filter = { where: state.saved.where, all: state.saved.allRadios };
  drawFilter();
  $('#mode').showModal();
};
$('#mode').onclick = e => { if (e.target === e.currentTarget) e.target.close(); }; // a tap beside the sheet
$('#mode-done').onclick = () => $('#mode').close();
$('#mode').onclose = () => {
  const { where, all } = filter;
  filter = null;
  if (where !== state.saved.where || all !== state.saved.allRadios) send('filter', { where, all });
};
$('#popular').onclick = () => { filter.all = false; drawFilter(); };
$('#all').onclick = () => { filter.all = true; drawFilter(); };
for (const b of $$('[data-where]')) b.onclick = () => { filter.where = b.dataset.where; drawFilter(); };
$('#sleep-pick').onchange = e => { if (e.target.value !== '') send('sleep', { minutes: +e.target.value }); e.target.value = ''; };
setInterval(drawSleep, 10000);

let dragging = false, volumeTimer, releaseTimer;
function showVolume(v) {
  for (const i of $$('.volume input')) i.value = v;
  for (const o of $$('.volume output')) o.textContent = v;
}
for (const i of $$('.volume input')) i.oninput = () => {
  dragging = true;
  showVolume(+i.value);
  // At most one message per 100 ms while the finger moves.
  volumeTimer ??= setTimeout(() => { volumeTimer = null; send('volume', { volume: +i.value }); }, 100);
  clearTimeout(releaseTimer);
  releaseTimer = setTimeout(() => { dragging = false; }, 800);
};

let searchTimer, searchNo = 0;
$('#query').oninput = () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(async () => {
    const no = ++searchNo;
    try {
      const found = await request('search?q=' + encodeURIComponent($('#query').value));
      if (no === searchNo) results = found;
    } catch (e) { toast(e.message); }
    if (state) drawResults();
  }, 250);
};
function openAdd(open) {
  $('#add').hidden = !open;
  $('#add-open').ariaExpanded = open;
  if (open) $('#add-name').focus();
}
$('#add-open').onclick = () => openAdd($('#add').hidden);
$('#add').onsubmit = async e => {
  e.preventDefault();
  if (!await send('custom', { name: $('#add-name').value, url: $('#add-url').value })) return;
  e.target.reset();
  openAdd(false);
  goToTab('favorites');
};

// --- ordering favorites ---

let sorting = false;
function sortable(st) {
  const row = item(st, about(st));
  const grip = el('button', { className: 'grip', ariaLabel: 'Move ' + st.name + ', with the arrow keys' }, icon('grip'));
  row.prepend(grip);
  grip.onpointerdown = e => { if (e.button === 0 && !sorting) drag(e, row, grip); };
  grip.onkeydown = e => {
    const step = { ArrowUp: -1, ArrowDown: 1 }[e.key];
    if (!step) return;
    e.preventDefault();
    const rows = [...$('#favorites').children], from = rows.indexOf(row), to = from + step;
    if (to < 0 || to >= rows.length) return;
    moveFavorite(rows, from, to, () => transition('list', () => {
      draw();
      $(`#favorites [data-id="${CSS.escape(st.stationuuid)}"] .grip`)?.focus();
    }));
  };
  return row;
}

async function moveFavorite(rows, from, to, show = draw) {
  const ids = rows.map(r => r.dataset.id), before = state.saved.favorites;
  ids.splice(to, 0, ...ids.splice(from, 1));
  const place = s => { const i = ids.indexOf(s.stationuuid); return i < 0 ? ids.length : i; };
  state.saved.favorites = [...before].sort((a, b) => place(a) - place(b));
  show();
  if (!await send('order', { ids })) {
    state.saved.favorites = before;
    draw();
  }
}

function drag(e, row, grip) {
  const box = $('#favorites'), rows = [...box.children], from = rows.indexOf(row);
  const height = row.offsetHeight, startY = e.clientY + scrollY;
  let y = e.clientY, to = from, frame;
  e.preventDefault();
  sorting = true;
  grip.setPointerCapture(e.pointerId);
  box.classList.add('sorting');
  row.classList.add('held');

  const step = () => {
    // Near an edge the page scrolls along; the small player covers the top.
    const top = $('#mini').hidden ? 50 : 150, bottom = innerHeight - 60;
    if (y < top) scrollBy(0, -Math.min(14, (top - y) / 5));
    else if (y > bottom) scrollBy(0, Math.min(14, (y - bottom) / 5));
    const dy = Math.max(-from * height, Math.min((rows.length - 1 - from) * height, y + scrollY - startY));
    row.style.transform = `translateY(${dy}px)`;
    to = from + Math.round(dy / height);
    rows.forEach((r, i) => {
      if (r !== row) r.style.transform = i > from && i <= to ? `translateY(${-height}px)` : i < from && i >= to ? `translateY(${height}px)` : '';
    });
    frame = requestAnimationFrame(step);
  };
  const end = drop => {
    cancelAnimationFrame(frame);
    grip.onpointermove = grip.onpointerup = grip.onpointercancel = null;
    box.classList.remove('sorting');
    row.classList.remove('held');
    for (const r of rows) r.style.transform = '';
    sorting = false;
    if (drop && to !== from) moveFavorite(rows, from, to);
    else draw(); // shows what arrived in the meantime
  };
  grip.onpointermove = m => { y = m.clientY; };
  grip.onpointerup = m => { y = m.clientY; end(true); };
  grip.onpointercancel = () => end(false);
  frame = requestAnimationFrame(step);
}

// --- tabs and the small player ---

const tabs = [...$$('nav button')].map(b => b.dataset.tab);
function goToTab(name) {
  if (name === tab) return scrollTo({ top: 0, behavior: 'smooth' });
  root.dataset.dir = tabs.indexOf(name) < tabs.indexOf(tab) ? 'back' : 'forward';
  const before = places();
  transition('tab', () => {
    openTab(name);
    const after = places();
    for (const part in after) {
      const a = before[part], b = after[part];
      root.style.setProperty(`--${part}-x`, a.x - b.x + 'px');
      root.style.setProperty(`--${part}-y`, a.y - b.y + 'px');
      root.style.setProperty(`--${part}-size`, a.width / b.width);
    }
  });
}
// Where the parts are that move when the tab changes. style.css moves them from
// the old place to the new one by itself: the browser would also animate their
// width and height, which is too much work for a phone.
function places() {
  const small = document.body.classList.contains('mini');
  const at = s => $(s).getBoundingClientRect();
  return { art: at(small ? '#mini-logo' : $('#strip .now') ? '#strip .now .logo' : '#strip'), volume: at((small ? '#mini' : '#player') + ' .volume'), lower: at('nav'), ink: at('#ink') };
}
function openTab(name) {
  tab = name;
  $('nav').style.setProperty('--tab', tabs.indexOf(tab));
  for (const b of $$('nav button')) b.className = b.dataset.tab === tab ? 'on' : '';
  for (const s of $$('main > section')) s.hidden = s.id !== tab;
  if (tab === 'search' && state) drawResults();
  $('#player').hidden = tab !== 'favorites';
  centerStrip(); // a hidden row forgets its place
  scrollTo(0, 0);
  layout();
}
function layout() {
  // On Favorites the small player lies over the page once the big one has
  // scrolled away; elsewhere it takes the place of the big one.
  const away = tab === 'favorites' && $('#player').getBoundingClientRect().bottom < 120;
  document.body.classList.toggle('compact', tab !== 'favorites');
  $('#mini').hidden = tab === 'favorites' && !away;
  document.body.classList.toggle('mini', !$('#mini').hidden);
}
addEventListener('scroll', layout, { passive: true });
for (const b of $$('nav button')) b.onclick = () => goToTab(b.dataset.tab);
$('#mini-open').onclick = () => goToTab('favorites');

// Settings is a page of its own, with an address, so that the back button of
// the phone closes it.
let settingsOpened = false, scrollBefore = 0;
function showSettings() {
  const open = location.hash === '#/settings';
  if (open === !$('#settings').hidden) return;
  if (open) { scrollBefore = scrollY; loadDevices(); }
  const show = () => {
    $('#settings').hidden = !open;
    document.body.classList.toggle('settings', open);
    scrollTo(0, open ? 0 : scrollBefore);
    centerStrip();
    layout();
  };
  if (swiped) show(); // the browser has already slid the page itself
  else transition(open ? 'open' : 'close', show);
  swiped = false;
}
let swiped = false;
addEventListener('popstate', e => { swiped = !!e.hasUAVisualTransition; });
$('#settings-open').onclick = $('#speaker').onclick = () => { settingsOpened = true; location.hash = '/settings'; };
$('#settings-close').onclick = () => {
  if (settingsOpened) history.back();
  else location.replace('#/'); // the page was opened right on Settings
};
addEventListener('hashchange', showSettings);
openTab('favorites');
showSettings();

// --- live state ---

const events = new EventSource('api/events');
events.onmessage = e => {
  if (state === null || $('#toast').textContent === lost) $('#toast').hidden = true;
  const old = state;
  state = JSON.parse(e.data);
  if (waiting) { missed = true; return; } // the transition about to start draws it
  const kind = old && !sorting && kindOfChange(old, state);
  if (kind === 'deal' && canRoll()) roll();
  else if (kind) transition(kind, draw);
  else draw();
};
const lost = 'No connection to the Pi. Trying again…';
events.onerror = () => {
  toast(lost);
  clearTimeout(toastTimer); // stays until the connection is back
  if (events.readyState === EventSource.CLOSED) setTimeout(() => location.reload(), 5000);
};
