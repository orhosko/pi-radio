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

// --- parts ---

function fillLogo(box, st) {
  const key = st ? st.stationuuid + (st.favicon || '') : '';
  if (box.dataset.key === key) return; // keep the loaded image
  box.dataset.key = key;
  const letters = !st ? '♪' : /^\S{2,4}(\s|$)/.test(st.name) ? st.name.split(/\s/)[0].toUpperCase()
    : st.name.split(/\s+/).map(w => [...w][0]).join('').slice(0, 3).toUpperCase();
  box.replaceChildren(letters);
  if (st && isWeb(st.favicon)) {
    const img = el('img', { alt: '', loading: 'lazy', referrerPolicy: 'no-referrer' });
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
  open.onclick = () => send('play', { id: st.stationuuid });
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
  const place = now.origin === 'turkey' ? 'Turkey' : 'the world';
  const name = st ? st.name : now.origin ? 'Random from ' + place : 'Nothing picked yet';
  const song = { connecting: 'Connecting to the speaker…', loading: 'Starting…', playing: now.live?.song || 'Playing', error: 'Not playing', stopped: st ? 'Not playing' : 'Pick a station or press a random button' }[now.status];
  $('#name').textContent = $('#mini-name').textContent = name;
  $('#song').textContent = $('#mini-song').textContent = song;
  $('#meta span').textContent = st && line(st.country, st.language, tags(st).slice(0, 4).join(', '), sound(st)) || 'Details';
  $('#meta').hidden = !st;
  fillLogo($('#logo'), st);
  fillLogo($('#mini-logo'), st);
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
  $('#fav').disabled = $('#block').disabled = !st;
  $('#fav').className = 'soft' + (st && isFav(st.stationuuid) ? ' on' : '');
  $('#fav').ariaPressed = !!(st && isFav(st.stationuuid));
  $('#block span').textContent = st && isBlocked(st.stationuuid) ? 'Unblock' : 'Don’t recommend';
  if (!dragging) showVolume(saved.volume);
  for (const [id, on] of [['#popular', !saved.allRadios], ['#all', saved.allRadios]]) {
    $(id).className = on ? 'plain on' : 'plain';
    $(id).ariaPressed = on;
  }
  $('#mode-open').className = saved.allRadios ? 'on' : '';
  $('#mode-open').ariaLabel = 'Random picks from: ' + (saved.allRadios ? 'All radios' : 'Popular');
  drawDetails();

  if (!sorting) list('favorites', saved.favorites, () => saved.favorites?.length ? saved.favorites.map(sortable)
    : [note('No favorites yet. Press the heart on a station you like.')]);
  list('recent', [saved.history, saved.favorites], () => saved.history?.length
    ? saved.history.map(p => item(p.station, line(when(p.at), p.station.country, tags(p.station)[0])))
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
  $('#meta').ariaExpanded = $('#meta').ariaExpanded !== 'true';
  drawDetails();
};

function drawResults() {
  const query = $('#query').value.trim();
  const row = s => item(s, isBlocked(s.stationuuid) ? line('Blocked from random', s.country)
    : line(s.country, tags(s).slice(0, 2).join(', '), s.clickcount && s.clickcount.toLocaleString() + ' listens a day'));
  const group = (title, stations) => stations.length ? [el('h2', { textContent: title }), ...stations.map(row)] : [];
  if (!query && tab === 'search') loadPopular();
  list('results', [query, query ? results : popular, state.saved.favorites, state.saved.blocked, !!state.stations], () =>
    !state.stations ? [note('The station list is still loading.')]
      : !query ? popular ? [...group('Popular in Turkey', popular.turkey), ...group('Popular in the world', popular.world)] : []
        : results.length ? results.map(row) : [note('No station has this in its name.')]);
}
// Fetched once for every new version of the station list.
async function loadPopular() {
  if (!state.stations || popularOf === state.updated) return;
  popularOf = state.updated;
  try { popular = await request('popular'); } catch (e) { popularOf = ''; toast(e.message); return; }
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

// --- controls ---

for (const b of $$('.toggle')) b.onclick = () => state && send(active() ? 'stop' : 'resume');
$('#fav').onclick = () => { const id = state.now.station.stationuuid; send('favorite', { id, on: !isFav(id) }); };
$('#block').onclick = () => { const id = state.now.station.stationuuid; send('block', { id, on: !isBlocked(id) }); };
$('#mode-open').onclick = () => $('#mode').showModal();
$('#mode').onclick = e => { if (e.target === e.currentTarget) e.target.close(); }; // a tap beside the sheet
$('#popular').onclick = () => { send('mode', { on: false }); $('#mode').close(); };
$('#all').onclick = () => { send('mode', { on: true }); $('#mode').close(); };
for (const b of $$('[data-where]')) b.onclick = () => send('random', { where: b.dataset.where });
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
  openTab('favorites');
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
    moveFavorite(rows, from, to);
    $(`#favorites [data-id="${CSS.escape(st.stationuuid)}"] .grip`)?.focus();
  };
  return row;
}

async function moveFavorite(rows, from, to) {
  const ids = rows.map(r => r.dataset.id), before = state.saved.favorites;
  ids.splice(to, 0, ...ids.splice(from, 1));
  const place = s => { const i = ids.indexOf(s.stationuuid); return i < 0 ? ids.length : i; };
  state.saved.favorites = [...before].sort((a, b) => place(a) - place(b));
  draw();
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

function openTab(name) {
  tab = name;
  for (const b of $$('nav button')) b.className = b.dataset.tab === tab ? 'on' : '';
  for (const s of $$('main > section')) s.hidden = s.id !== tab;
  if (tab === 'search' && state) drawResults();
  $('#player').hidden = tab !== 'favorites';
  scrollTo(0, 0);
  layout();
}
function layout() {
  // On Favorites the small player lies over the page once the big one has
  // scrolled away; elsewhere it takes the place of the big one.
  const away = tab === 'favorites' && $('#player').getBoundingClientRect().bottom < 120;
  document.body.classList.toggle('compact', tab !== 'favorites');
  $('#mini').hidden = tab === 'favorites' && !away;
}
addEventListener('scroll', layout, { passive: true });
for (const b of $$('nav button')) b.onclick = () => openTab(b.dataset.tab);
$('#mini-open').onclick = () => openTab('favorites');

// Settings is a page of its own, with an address, so that the back button of
// the phone closes it.
let settingsOpened = false, scrollBefore = 0;
function showSettings() {
  const open = location.hash === '#/settings';
  if (open === !$('#settings').hidden) return;
  if (open) { scrollBefore = scrollY; loadDevices(); }
  $('#settings').hidden = !open;
  document.body.classList.toggle('settings', open);
  scrollTo(0, open ? 0 : scrollBefore);
  layout();
}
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
  state = JSON.parse(e.data);
  draw();
};
const lost = 'No connection to the Pi. Trying again…';
events.onerror = () => {
  toast(lost);
  clearTimeout(toastTimer); // stays until the connection is back
  if (events.readyState === EventSource.CLOSED) setTimeout(() => location.reload(), 5000);
};
