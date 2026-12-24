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

// seekFrame shows frame n (from 1) and calls done when it can be drawn. "seeked" alone is not enough: a busy
// browser says it before the new picture is there, and draws the one before.
function seekFrame(v, n, fps, done) {
  var over = false, there = !v.requestVideoFrameCallback, seeked = false;
  function end() {
    if (over || !there || !seeked) return;
    over = true;
    done();
  }
  function look(now, frame) {
    if (over) return;
    if (Math.round(frame.mediaTime * fps) + 1 === n) { there = true; end(); } else v.requestVideoFrameCallback(look);
  }
  if (!there) v.requestVideoFrameCallback(look);
  v.addEventListener('seeked', function () {
    seeked = true;
    end();
    setTimeout(function () { there = true; end(); }, 400); // it was there already, or no word comes
  }, { once: true });
  v.currentTime = (n - 0.9) / fps; // just after its start: from the middle on Chromium shows the next one
}
// The keys of a slider that glides over frames (.framepick): the arrows go one frame, Page Up and Down a second.
function pickKeys(pick, fps, changed) {
  pick.addEventListener('keydown', function (e) {
    if (e.key === 'Escape' || e.metaKey || e.ctrlKey || e.altKey) return;
    e.stopPropagation(); // not for the images
    var d = { ArrowLeft: -1, ArrowDown: -1, ArrowRight: 1, ArrowUp: 1, PageDown: -fps, PageUp: fps }[e.key];
    if (!d) return;
    e.preventDefault();
    pick.value = Math.round(pick.value) + d;
    changed();
  });
}
// frameOf gives the frame shown in a panel as a file, null when it cannot be read.
function frameOf(panel, done) {
  var pick = panel.querySelector('.framepick input'), until = Date.now() + 20000;
  (function look() { // the slider may be ahead of the picture
    var c = panel.querySelector('canvas');
    if (pick && c && +c.dataset.frame === Math.round(pick.value)) {
      c.toBlob(function (b) { done(b && new File([b], 'frame.png', { type: 'image/png' })); }, 'image/png');
    } else if (Date.now() > until || !panel.isConnected) done(null);
    else setTimeout(look, 30);
  })();
}
// "Continue this video": the browser reads its frames, as Sloppator cannot, shows the last one or the one
// chosen with the slider, and sends it. A second player of its own, so that the one on the stage stays as it is.
document.addEventListener('htmx:afterSwap', function (e) {
  var box = /^(side|nfframe)$/.test(e.target.id) && e.target.querySelector('[data-lastframe]'), f = film();
  if (!box) return;
  if (f) f.pause();
  var panel = box.parentNode, pick = panel.querySelector('.framepick input'), out = panel.querySelector('.framepick output');
  var v = document.createElement('video'), c = document.createElement('canvas'), fps = +pick.dataset.fps, drawn = 0, asked = 0;
  function failed() { if (!drawn) box.textContent = 'This browser could not read the frames.'; }
  var late = setTimeout(failed, 20000);
  function chosen() { return Math.round(pick.value); } // the slider glides, the frames do not
  function seek() { // one at a time: the next when this one is drawn
    var n = chosen();
    out.textContent = 'Frame ' + n + ' of ' + pick.max + ', ' + (n / fps).toFixed(1) + ' s';
    if (asked || n === drawn) return;
    asked = n;
    seekFrame(v, asked, fps, draw);
  }
  function draw() {
    c.width = v.videoWidth;
    c.height = v.videoHeight;
    c.getContext('2d').drawImage(v, 0, 0);
    if (!drawn) {
      clearTimeout(late);
      box.replaceChildren(c);
      pick.disabled = false;
    }
    var first = !drawn;
    c.dataset.frame = drawn = asked;
    asked = 0;
    if (drawn !== chosen()) { seek(); return; }
    if (!first) return;
    panel.querySelectorAll('[data-continue]').forEach(function (b) { b.disabled = false; });
    if (box.isConnected && e.target.id === 'side') panel.querySelector('.nfrow').focus({ preventScroll: true });
  }
  v.addEventListener('error', failed);
  v.addEventListener('loadeddata', seek, { once: true });
  pick.addEventListener('input', seek);
  pickKeys(pick, fps, seek);
  v.muted = true;
  v.playsInline = true;
  v.preload = 'auto';
  v.src = box.dataset.lastframe;
  v.load();
});
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-continue]');
  if (!b || b.disabled) return;
  var panel = b.closest('.contframe'), all = panel.querySelectorAll('[data-continue]'), here = 'here' in b.dataset, pick = panel.querySelector('.framepick input');
  function again(text) { all.forEach(function (x) { x.disabled = false; }); pick.disabled = false; toast(text); }
  all.forEach(function (x) { x.disabled = true; });
  pick.disabled = true;
  frameOf(panel, function (frame) {
    if (!frame) { again('This browser could not read the frame.'); return; }
    var fd = new FormData();
    fd.append('file', frame);
    fd.append('frame', Math.round(pick.value));
    if (here) fd.append('here', '1');
    fetch('/images/' + b.dataset.continue + '/continue', {
      method: 'POST', body: fd, credentials: 'same-origin',
      headers: { 'X-CSRF-Token': document.body.dataset.csrf, 'HX-Request': 'true' }
    }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { again(t.trim() || 'Request failed'); });
      try { sessionStorage.setItem('mig.say', (here ? 'The next video of this prompt' : 'This new prompt') + ' begins with that frame. Change the moves in the text to what happens next.'); } catch (_) {}
      location.assign(r.headers.get('HX-Redirect'));
    }, function () { again('sloppator is not reachable.'); });
  });
});
