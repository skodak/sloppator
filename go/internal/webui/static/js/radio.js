// The radio (radio.html): alone in its window, none of the other scripts are here. It plays the new songs as they land,
// the oldest first, and old ones at random while there are none. Its stream stays open while the window is hidden.
var $ = function (id) { return document.getElementById(id); };
var song = $('song'), songs = [], now = null, before = [], passed = {}, wanted = {}, on = false, stale = false, waiting = 0, paused = false;

function post(url) {
  return fetch(url, { method: 'POST', credentials: 'same-origin', headers: { 'X-CSRF-Token': document.body.dataset.csrf } }).then(function (r) {
    return r.text().then(function (t) { if (!r.ok) throw new Error(t.trim() || 'Request failed'); return t; });
  });
}
var sayTimer = 0;
function say(text) {
  $('said').textContent = text;
  clearTimeout(sayTimer);
  sayTimer = setTimeout(sayWaiting, 5000);
}
function sayWaiting() {
  clearTimeout(sayTimer);
  sayTimer = 0;
  $('said').textContent = waiting ? waiting + (paused ? ' waiting, queue paused' : ' on the way') : '';
}
var asked = 0, latest = null;
function load() {
  var mine = ++asked;
  return latest = fetch('/radio/songs?folder=' + $('station').value + (album > 0 ? '&album=' + album : ''), { credentials: 'same-origin' }).then(function (r) {
    if (r.redirected || r.status === 401) { location.reload(); return; } // logged out
    if (!r.ok) throw new Error();
    return r.json().then(function (d) {
      if (mine !== asked) return latest; // asked again meanwhile
      songs = d.songs;
      waiting = d.waiting;
      paused = d.paused;
      var same = now && songs.find(function (x) { return x.id === now.id; });
      if (same) { now = same; show(); }
      if (!sayTimer) sayWaiting();
      if (d.failed && album > 0) { album = 0; inform(d.failed); show(); }
      arrived();
      if (on && !now) next(); // it had nothing to play
      else if (!now) show();
    });
  }).catch(function () { say('Sloppator is not reachable'); });
}
// pick: what comes after a song sent here, what "Sell the song to another group!" made, then other new songs, then any, but none of those just heard while there are others.
function pick() {
  var later = follow && songs.find(function (x) { return x.prompt === follow.prompt && x.id > follow.id; });
  if (later) return later;
  var fresh = songs.filter(function (x) { return x.fresh && !passed[x.id] && !(now && x.id === now.id); });
  var mine = fresh.find(function (x) { return wanted[x.rev]; });
  if (mine || fresh.length) return mine || fresh[0];
  var last = before.concat(now || []).slice(-Math.floor(songs.length / 2)).map(function (x) { return x.id; });
  var rest = songs.filter(function (x) { return !songs[1] || last.indexOf(x.id) < 0; });
  return rest[Math.floor(Math.random() * rest.length)] || null;
}
function start(x) {
  now = x;
  if (x && follow && x.prompt === follow.prompt) follow.id = Math.max(follow.id, x.id);
  if (x) play(x.uuid);
  else song.removeAttribute('src');
  show();
}
function play(uuid, at) {
  song.src = '/aud/' + uuid;
  var mine = song;
  if (at) mine.addEventListener('loadedmetadata', function () { if (mine.src.endsWith(uuid)) mine.currentTime = at; }, { once: true }); // set before, it can get lost
  song.play().catch(function (e) {
    if (e.name !== 'NotAllowedError' || mine !== song) return;
    function refused() { on = false; say('Press play'); show(); }
    var plays = null;
    try { plays = window.opener && window.opener.handRadio(uuid, at); } catch (_) {}
    if (!plays) refused();
    else plays.then(function () { if (mine === song && song.src.endsWith(uuid) && takePlayer()) { on = true; show(); } }, refused);
  });
}
function resume() {
  song.play().catch(function (e) { if (e.name === 'NotAllowedError' && now) play(now.uuid, song.currentTime); });
}
// Browsers refuse to play in a window that nobody has clicked in. The page that opened this one was clicked in, so a player that
// was started there (handRadio in sound.js) may play, and goes on when it moves over here.
function takePlayer() {
  try {
    var p = window.opener && window.opener.handed;
    if (!p) return false;
    window.opener.handed = null;
    var at = Math.max(p.currentTime, p.from || 0); // the browser loads it again here, from the start
    p.addEventListener('loadedmetadata', function () { p.currentTime = at; }, { once: true });
    p = document.adoptNode(p);
    if (p.readyState) p.currentTime = at;
    p.id = 'song';
    song.pause();
    song.replaceWith(p);
    song = p;
  } catch (_) { return false; }
  listen();
  setVolume();
  return true;
}
// playSent plays the song that the page sent here, and then those made later from its prompt, in their order (follow).
// With its uuid it begins before all else, as Safari lets it play only during the click in the page.
var album = 0; // the prompt of the one that is being made
var follow = null; // {prompt, id: the last one played}
function playSent(id, uuid, at) {
  function there(x) { return x.id === +id; }
  held = false;
  clearInterval(fading);
  setVolume();
  on = false; // until it is in the list, else that begins with another one
  var begun = !!uuid || taken;
  taken = false;
  if (uuid) play(uuid, at);
  load().then(function () {
    if (songs.some(there) || $('station').value === '0') return;
    $('station').value = '0'; // it is of another station
    return load();
  }).then(function () {
    var x = songs.find(there);
    if (!x) { say('That song is gone'); return; }
    follow = { prompt: x.prompt, id: x.id };
    if (now && now.id !== x.id) before.push(now);
    now = x;
    if (begun) on = !song.paused;
    else { on = true; play(x.uuid, at); }
    show();
  });
}
function next() {
  if (stale) { // Sloppator was started again
    try { sessionStorage.setItem('mig.radio', on ? '1' : ''); } catch (_) {}
    location.reload();
    return;
  }
  on = true;
  if (now) { passed[now.id] = true; before.push(now); }
  start(pick());
}
function back() {
  if (song.currentTime > 5 || !before.length) { song.currentTime = 0; return; }
  on = true;
  var x = before.pop();
  if (follow && x.prompt === follow.prompt) follow.id = x.id; // the ones after it come again
  start(x);
}
function toggle() {
  if (!now) { on = true; load(); return; }
  if (song.paused) { on = true; resume(); } else { on = false; song.pause(); }
}
function clock(s) { s = Math.floor(s || 0); return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0'); }
function show() {
  var playing = !!now && !song.paused;
  document.documentElement.classList.toggle('playing', playing);
  $('play').title = (playing ? 'Pause' : 'Play') + ' (Space)';
  $('play').setAttribute('aria-label', playing ? 'Pause' : 'Play');
  $('name').textContent = now ? now.name : !on ? 'Press play' : songs.length ? 'Tuning…' : waiting ? 'The band is warming up…' : 'No songs here yet';
  $('name').href = now ? now.url : '/';
  $('model').textContent = !now ? '' : now.line ? '“' + now.line + '”' : now.model;
  $('seed').textContent = now ? now.seed : '–';
  $('time').textContent = now ? clock(song.currentTime) + ' / ' + clock(now.seconds) : '';
  $('flag').setAttribute('aria-checked', String(!!now && !!now.flagged));
  $('flag').disabled = $('more').disabled = !now;
  if ($('album')) $('album').disabled = !now || !!album;
  document.title = (playing ? '▶ ' + now.name + ' - ' : '') + 'Sloppator Radio';
  document.querySelectorAll('#models li').forEach(function (li) {
    var is = !!now && li.dataset.model === now.model;
    li.classList.toggle('on', is);
    if (is) needle(li);
  });
}
// The needle stands at the model that sings.
function needle(li) {
  var r = li.getBoundingClientRect(), d = document.querySelector('.scale').getBoundingClientRect();
  $('needle').style.left = Math.max(1, Math.min(99, (r.left + r.width / 2 - d.left) / d.width * 100)) + '%';
}
addEventListener('resize', show);
// listen is for the player that is used now (takePlayer).
function listen() {
  function hear(type, f) { song.addEventListener(type, function () { if (this === song) f(); }); }
  hear('ended', function () {
    if (now) post('/radio/' + now.id + '/heard').catch(function () {});
    next();
  });
  hear('error', function () { // deleted meanwhile
    if (!now || !song.getAttribute('src')) return;
    var gone = now.id;
    now = null;
    songs = songs.filter(function (x) { return x.id !== gone; });
    if (on) setTimeout(function () { if (on && !now) start(pick()); }, 1000); else show();
  });
  hear('play', function () { held = false; if (page) page.postMessage('radio'); show(); });
  hear('pause', show);
  hear('timeupdate', function () { if (now) $('time').textContent = clock(song.currentTime) + ' / ' + clock(now.seconds); });
}

function flag() {
  var x = now;
  if (!x) return;
  post('/images/' + x.id + '/flag').then(function (t) { x.flagged = t === '1'; show(); say(x.flagged ? 'Flagged' : 'No longer flagged'); }, function (e) { say(e.message); });
}
$('play').addEventListener('click', toggle);
$('next').addEventListener('click', next);
$('back').addEventListener('click', back);
$('flag').addEventListener('click', flag);
$('more').addEventListener('click', function () {
  var x = now, b = $('more');
  if (!x) return;
  b.classList.add('lit');
  setTimeout(function () { b.classList.remove('lit'); }, 700);
  post('/radio/' + x.id + '/more').then(function (t) {
    wanted[x.rev] = true;
    sale = { rev: x.rev, after: songs.reduce(function (n, y) { return Math.max(n, y.id); }, 0) };
    say(t);
  }, function (e) { say(e.message); });
});
// A new album: once its first song is there, the radio goes over to it, and plays the others as they land (follow).
if ($('album')) $('album').addEventListener('click', function () {
  if (!now || album) return;
  album = -1; // asked for
  show();
  post('/radio/' + now.id + '/album').then(function (t) { var d = JSON.parse(t); album = d.prompt; say(d.say); load(); }, function (e) { album = 0; inform(e.message); show(); });
});
// inform says in the display what is too long for its last line, until something else is pressed.
function inform(text) { $('info').textContent = text || ''; $('info').hidden = !text; document.querySelector('.now').hidden = !!text; }
document.addEventListener('click', function (e) { if (!$('info').hidden && !e.target.closest('.dial')) inform(''); }, true);
// arrived: what was asked for is there, so the song that plays fades out for it. Where nothing plays, it is the next one.
var sale = null; // {rev, after: the newest song then} of the one sold to another group
function arrived() {
  var x = album > 0 && songs.find(function (x) { return x.prompt === album; });
  if (x) {
    album = 0;
    follow = { prompt: x.prompt, id: 0 };
    show();
  } else {
    x = sale && songs.find(function (x) { return x.rev === sale.rev && x.id > sale.after; });
    if (!x) return;
    sale = null;
  }
  fadeTo(x);
}
var fading = 0;
function fadeTo(x) {
  if (!now || song.paused) return;
  var was = now.id, left = 15, full = song.volume;
  clearInterval(fading);
  fading = setInterval(function () {
    if (!now || now.id !== was || song.paused) { clearInterval(fading); setVolume(); return; } // the user did something else
    song.volume = full * --left / 15;
    if (left > 0) return;
    clearInterval(fading);
    before.push(now);
    passed[was] = true;
    start(x);
    setVolume();
  }, 100);
}
// The prompt opens in the window that opened this one, while that is there.
$('name').addEventListener('click', function (e) {
  if (e.metaKey || e.ctrlKey || e.shiftKey || !now) { if (!now) e.preventDefault(); return; }
  e.preventDefault();
  try {
    if (window.opener && !window.opener.closed) { window.opener.location.assign(now.url); window.opener.focus(); return; }
  } catch (_) {}
  window.open(now.url, 'sloppator-main');
});
$('station').addEventListener('change', function () {
  try { localStorage.setItem('mig.station', this.value); } catch (_) {}
  var was = on;
  follow = null;
  if (now) before.push(now);
  now = null;
  song.pause();
  on = was;
  load();
});
// Skins: each a block of radio.css, kept per browser.
function setSkin(name) {
  var s = $('skin');
  if (name) s.value = name;
  if (!s.value) s.selectedIndex = 0;
  document.documentElement.dataset.skin = s.value;
  show(); // the needle, as the names on the dial have other widths
}
function nextSkin() {
  var s = $('skin');
  s.selectedIndex = (s.selectedIndex + 1) % s.options.length;
  s.dispatchEvent(new Event('change'));
}
$('skin').addEventListener('change', function () {
  setSkin();
  try { localStorage.setItem('mig.skin', this.value); } catch (_) {}
});
function setVolume() { song.volume = Math.pow($('volume').value / 100, 2); }
$('volume').addEventListener('input', function () {
  setVolume();
  try { localStorage.setItem('mig.volume', this.value); } catch (_) {}
});
document.addEventListener('keydown', function (e) {
  if (e.metaKey || e.ctrlKey || e.altKey || e.repeat || e.target.matches('select, input')) return;
  var f = { ' ': toggle, ArrowRight: next, ArrowLeft: back, f: flag, F: flag, s: nextSkin, S: nextSkin }[e.key];
  if (!f || e.key === ' ' && e.target.matches('button')) return;
  e.preventDefault();
  f();
});
// It waits while something plays in the page (sound.js).
var held = false, page = window.BroadcastChannel && new BroadcastChannel('sloppator-radio');
if (page) {
  page.onmessage = function (e) {
    if (e.data === 'wait' && !song.paused) { held = true; song.pause(); }
    else if (e.data === 'go on') goOn();
  };
}
function goOn() {
  if (!held) return;
  held = false;
  resume();
}
// The media keys of the keyboard.
if ('mediaSession' in navigator) {
  [['play', toggle], ['pause', toggle], ['nexttrack', next], ['previoustrack', back]].forEach(function (a) {
    try { navigator.mediaSession.setActionHandler(a[0], a[1]); } catch (_) {}
  });
}
if (!takePlayer()) listen();
var taken = !song.paused; // it brought the song that was sent
try { setSkin(localStorage.getItem('mig.skin')); } catch (_) { setSkin(); }
try {
  var station = localStorage.getItem('mig.station'), volume = localStorage.getItem('mig.volume');
  if (station && Array.prototype.some.call($('station').options, function (o) { return o.value === station; })) $('station').value = station;
  if (volume !== null) { $('volume').value = volume; setVolume(); }
  on = sessionStorage.getItem('mig.radio') !== ''; // opening it is asking for music
  sessionStorage.removeItem('mig.radio');
} catch (_) { on = true; }
var query = new URLSearchParams(location.search), sent = query.get('song');
if (sent) {
  history.replaceState(null, '', '/radio'); // not again after a reload
  playSent(sent, '', +query.get('at'));
} else load();
openStream(document.body.dataset.epoch, function (es, once) {
  ['images', 'queue', 'flags', 'prompts'].forEach(function (t) { es.addEventListener(t, load); });
  es.addEventListener('reload', function () { stale = true; if (!now || song.paused) next(); });
  if (!once) es.onopen = load;
  es.onerror = function () { if (es.readyState === EventSource.CLOSED) stale = true; };
});
