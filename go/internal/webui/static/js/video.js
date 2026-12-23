// The player on the stage. Its file is asked for in parts, so it plays before all of it is there.

function film() { return document.querySelector('#stage .film'); }
// Space plays and pauses it, also from the history (stage.js).
function playFilm(f) {
  f = f || film();
  if (f.paused) f.play().catch(function () {}); else f.pause();
}
// A stage drawn anew keeps the element (hx-preserve), but some browsers pause what they move.
var filmOn = null;
document.addEventListener('htmx:beforeSwap', function () { var f = film(); filmOn = f && !f.paused ? f : null; });
document.addEventListener('htmx:afterSwap', function () {
  if (filmOn && filmOn === film() && filmOn.paused) playFilm();
  filmOn = null;
});
// Repeat, for all videos and kept per browser; off until switched on.
function repeats() { try { return localStorage.getItem('mig.repeat') === '1'; } catch (_) { return false; } }
function syncRepeat() {
  var f = film(), b = document.querySelector('[data-repeat]');
  if (f) f.loop = repeats();
  if (b) b.setAttribute('aria-pressed', String(repeats()));
}
document.addEventListener('click', function (e) {
  if (!e.target.closest('[data-repeat]')) return;
  try { localStorage.setItem('mig.repeat', repeats() ? '' : '1'); } catch (_) {}
  syncRepeat();
});
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncRepeat); });
// A start image of a video: the next ones begin or end with it, or both, or not.
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-use]');
  if (!b) return;
  e.preventDefault();
  e.stopPropagation();
  var id = b.dataset.id || b.closest('[data-image]').dataset.image;
  post('/images/' + id + '/use', { use: b.dataset.use, on: b.getAttribute('aria-checked') === 'true' ? '0' : '1' }).then(function () { fire('images'); });
}, true);
