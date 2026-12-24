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

// "Continue this video": the browser takes its last frame, as Sloppator cannot read videos, shows it in
// the panel and sends it. A second player of its own, so that the one on the stage stays as it is.
function lastFrame(src) { // a canvas with it
  return new Promise(function (ok, fail) {
    var v = document.createElement('video'), late = setTimeout(fail, 20000);
    v.muted = true;
    v.playsInline = true;
    v.preload = 'auto';
    v.addEventListener('error', fail);
    v.addEventListener('loadeddata', function () { v.currentTime = Math.max(0, v.duration - 0.02); }, { once: true });
    v.addEventListener('seeked', function () {
      var c = document.createElement('canvas');
      c.width = v.videoWidth;
      c.height = v.videoHeight;
      c.getContext('2d').drawImage(v, 0, 0);
      clearTimeout(late);
      ok(c);
    }, { once: true });
    v.src = src;
    v.load();
  });
}
document.addEventListener('htmx:afterSwap', function (e) {
  var box = e.target.id === 'side' && e.target.querySelector('[data-lastframe]'), f = film();
  if (!box) return;
  if (f) f.pause();
  lastFrame(box.dataset.lastframe).then(function (c) {
    box.replaceChildren(c);
    box.parentNode.querySelectorAll('[data-continue]').forEach(function (b) { b.disabled = false; });
    var first = box.parentNode.querySelector('.nfrow');
    if (first && box.isConnected) first.focus({ preventScroll: true });
  }, function () { box.textContent = 'This browser could not read the last frame.'; });
});
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-continue]');
  if (!b || b.disabled) return;
  var panel = b.closest('.contframe'), all = panel.querySelectorAll('[data-continue]'), here = 'here' in b.dataset;
  function again(text) { all.forEach(function (x) { x.disabled = false; }); toast(text); }
  all.forEach(function (x) { x.disabled = true; });
  panel.querySelector('canvas').toBlob(function (frame) {
    if (!frame) { again('This browser could not read the last frame.'); return; }
    var fd = new FormData();
    fd.append('file', new File([frame], 'frame.png', { type: 'image/png' }));
    if (here) fd.append('here', '1');
    fetch('/images/' + b.dataset.continue + '/continue', {
      method: 'POST', body: fd, credentials: 'same-origin',
      headers: { 'X-CSRF-Token': document.body.dataset.csrf, 'HX-Request': 'true' }
    }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { again(t.trim() || 'Request failed'); });
      try { sessionStorage.setItem('mig.say', (here ? 'The next video of this prompt' : 'This new prompt') + ' begins with the last frame. Change the moves in the text to what happens next.'); } catch (_) {}
      location.assign(r.headers.get('HX-Redirect'));
    }, function () { again('sloppator is not reachable.'); });
  }, 'image/png');
});
