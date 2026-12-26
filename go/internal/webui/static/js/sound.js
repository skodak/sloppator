// Sounds on the stage: the picture of how loud one is shows where it plays, and a click there goes on from that place. All
// else (Space, repeat) is the same as for a video (video.js).

function sound() { return document.querySelector('#stage .film.sound'); }
function showPos() {
  var f = sound(), at = document.querySelector('#stage .wavepos');
  if (f && at) at.style.left = (f.duration ? Math.min(1, f.currentTime / f.duration) * 100 : 0) + '%';
}
function soundOf(tile) { return tile.querySelector('img').getAttribute('src').replace(/^.*\/|\.thumb$/g, ''); }
// The first click on a tile shows a sound and plays it (below), the next ones stop it and go on: there is nothing to see closer.
// True for one of those.
function soundClick(e, tile) {
  if (!('sound' in tile.dataset) || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return false;
  if (!tile.classList.contains('on') || !big() && covered()) return false;
  e.preventDefault();
  e.stopPropagation();
  var f = sound();
  if (f && f.id === 'film-' + soundOf(tile)) playFilm(f);
  return true;
}
// Media events do not bubble.
document.addEventListener('play', function (e) {
  if (e.target !== sound()) return;
  (function follow() {
    showPos();
    if (e.target === sound() && !e.target.paused) requestAnimationFrame(follow);
  })();
}, true);
['seeked', 'ended', 'loadedmetadata'].forEach(function (type) { document.addEventListener(type, function (e) { if (e.target === sound()) showPos(); }, true); });

// While one plays its tile has the sign and the pointer to stop it (.sounding).
function syncSounding() {
  var f = sound();
  document.documentElement.classList.toggle('sounding', !!f && !f.paused && !f.ended);
}
['play', 'pause', 'ended', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncSounding, true); });

document.addEventListener('pointerdown', function (e) {
  var w = e.target.closest && e.target.closest('.wave'), f = sound();
  if (!w || !f || e.button !== 0 || !f.duration) return;
  e.preventDefault();
  var on = !f.paused;
  f.pause();
  w.setPointerCapture(e.pointerId);
  function go(ev) {
    var r = w.getBoundingClientRect();
    f.currentTime = Math.max(0, Math.min(0.999, (ev.clientX - r.left) / r.width)) * f.duration;
    showPos();
  }
  function up(ev) {
    w.removeEventListener('pointermove', go);
    w.removeEventListener('pointerup', up);
    w.removeEventListener('pointercancel', up);
    if (ev.type === 'pointerup' || on) playFilm(f);
  }
  go(e);
  w.addEventListener('pointermove', go);
  w.addEventListener('pointerup', up);
  w.addEventListener('pointercancel', up);
});

// A sound chosen by hand or with the keys plays at once, as there is nothing to see. One that comes to the stage by itself does not.
var soundWanted = '', keyAt = 0;
document.addEventListener('keydown', function () { keyAt = Date.now(); }, true);
document.addEventListener('click', function (e) {
  var t = e.target.closest && e.target.closest('#strip .thumb[data-sound], #sources .thumb[data-sound], .newtile[data-sound]');
  if (e.defaultPrevented) return;
  var was = soundWanted;
  soundWanted = '';
  if (!t || e.target.closest('[data-flag], [data-info], [data-use]') || e.metaKey || e.ctrlKey || e.shiftKey || selecting()) return;
  if (e.isTrusted && t.closest('#sources') && t.classList.contains('on') && (big() || !covered())) return; // soundClick, in sources.js
  var id = soundOf(t);
  if (e.isTrusted || id === was || Date.now() - keyAt < 700) soundWanted = id; // was: the slop pit clicks on the one in the history
}, true);
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, function () {
    showPos();
    var f = sound();
    if (!f || !soundWanted || f.id !== 'film-' + soundWanted) return;
    soundWanted = '';
    f.currentTime = 0;
    f.play().catch(function () {}); // some browsers want a click on it first
  });
});

// The radio (radio.js) has a window of its own, so that it plays on whatever happens here. Pressed again, it only comes to the front.
// What plays here stops then. The icon beside a song plays that one there, from the place where it was here.
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-radio]'), id = b && b.dataset.radio;
  if (!b) return;
  var w = window.open('', 'sloppator-radio', 'popup,width=980,height=600'), there = false;
  if (!w) { toast('The browser did not let the radio open its window.'); return; }
  try { there = w.location.pathname === '/radio' && !!w.playSent; } catch (_) {}
  var f = film(), at = 0, uuid = id && f ? f.id.replace('film-', '') : '';
  if (filmPlays()) {
    if (id) at = f.currentTime;
    f.pause();
  }
  // At once, in this click: later Safari does not let it play.
  if (!there) {
    handRadio(uuid, at);
    w.location.replace('/radio' + (id ? '?song=' + id + '&at=' + at.toFixed(1) : ''));
  } else if (id) w.playSent(id, uuid, at);
  else w.goOn();
  w.focus();
});
// A new window may not play before a click in it. A player that this click has started may, also when it moves into another window:
// so the song goes on here until the radio is there and takes it. It also asks for one when it is refused later (takePlayer in radio.js).
var handed = null;
function handRadio(uuid, at) {
  var mine = handed = new Audio(), plays = null;
  if (uuid) {
    mine.src = '/aud/' + uuid;
    mine.from = at; // for takePlayer
    mine.addEventListener('loadedmetadata', function () { if (handed === mine) mine.currentTime = at; });
    plays = mine.play();
    plays.catch(function () {});
  } else mine.load();
  setTimeout(function () { if (handed === mine) { mine.pause(); handed = null; } }, 8000); // nobody came for it
  return plays;
}
// It waits while something plays here, and what plays here stops when the radio is switched on.
var toRadio = window.BroadcastChannel && new BroadcastChannel('sloppator-radio'), toldRadio = false;
function tellRadio() {
  var is = filmPlays();
  if (is !== toldRadio) toRadio.postMessage((toldRadio = is) ? 'wait' : 'go on');
}
if (toRadio) {
  ['play', 'pause', 'ended', 'htmx:afterSettle'].forEach(function (type) { document.addEventListener(type, tellRadio, true); });
  window.addEventListener('pagehide', function () { if (toldRadio) toRadio.postMessage('go on'); toldRadio = false; });
  toRadio.onmessage = function (e) { if (e.data === 'radio' && filmPlays()) film().pause(); };
}
