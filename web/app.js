'use strict';
const $ = s => document.querySelector(s);
const $$ = s => document.querySelectorAll(s);
let state = null, tab = 'favorites', results = [], devices = null, devicesError = '';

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

let toastTimer;
function toast(text) {
  $('#toast').textContent = text;
  $('#toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { $('#toast').hidden = true; }, 5000);
}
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
  return el('div', { className: 'item' + (state.now.station?.stationuuid === st.stationuuid ? ' now' : '') }, open, side || heart(st));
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
  $('#meta').textContent = st ? line(st.country, st.language, tags(st).slice(0, 4).join(', '), sound(st)) : '';
  fillLogo($('#logo'), st);
  fillLogo($('#mini-logo'), st);
  $('#message').textContent = now.message;
  $('#message').hidden = !now.message;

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
  $('#popular').className = saved.allRadios ? '' : 'on';
  $('#all').className = saved.allRadios ? 'on' : '';
  drawDetails();

  list('favorites', saved.favorites, () => saved.favorites?.length ? saved.favorites.map(s => item(s, about(s)))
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
    : 'The station list is still loading.';
}

function drawSleep() {
  const at = state?.now.sleepAt;
  $('#sleep-text').textContent = at ? `Stops in ${Math.max(1, Math.ceil((new Date(at) - Date.now()) / 60000))} min` : 'Sleep timer';
}

function drawDetails() {
  const { station: st, live } = state.now;
  $('#details').hidden = !st;
  if (!st || !$('#details').open) return;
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
  $('#details dl').replaceChildren(...rows.flatMap(([k, v]) => [el('dt', { textContent: k }), el('dd', {}, v)]));
}
$('#details').ontoggle = () => state && drawDetails();

function drawResults() {
  const query = $('#query').value.trim();
  list('results', [query, results, state.saved.favorites, state.saved.blocked, !!state.stations], () =>
    !query ? [] : !state.stations ? [note('The station list is still loading.')]
      : results.length ? results.map(s => item(s, isBlocked(s.stationuuid) ? line('Blocked from random', s.country)
        : line(s.country, tags(s).slice(0, 2).join(', '), s.clickcount && s.clickcount.toLocaleString() + ' listens a day')))
        : [note('No station has this in its name.')]);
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
$('#popular').onclick = () => send('mode', { on: false });
$('#all').onclick = () => send('mode', { on: true });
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
$('#add form').onsubmit = async e => {
  e.preventDefault();
  if (!await send('custom', { name: $('#add-name').value, url: $('#add-url').value })) return;
  e.target.reset();
  $('#add').open = false;
  openTab('favorites');
};

// --- tabs and the small player ---

function openTab(name) {
  tab = name;
  for (const b of $$('nav button')) b.className = b.dataset.tab === tab ? 'on' : '';
  for (const s of $$('main > section')) s.hidden = s.id !== tab;
  if (tab === 'settings') loadDevices();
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
$('#speaker').onclick = () => openTab('settings');
openTab('favorites');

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
