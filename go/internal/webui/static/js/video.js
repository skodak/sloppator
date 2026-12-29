// The player on the stage. Its file is asked for in parts, so it plays before all of it is there.

function film() { return document.querySelector('#stage .film'); }
// Space plays and pauses it, also from the history (stage.js).
function playFilm(f) {
  f = f || film();
  if (f.paused) f.play().catch(function () {}); else f.pause();
}
// A stage drawn anew keeps the element (hx-preserve), but some browsers pause what they move, or begin it anew. So
// one that plays is left alone when the stage only refreshes itself, and else it goes on where it was.
var filmWas = null; // {film, at, on}
document.addEventListener('htmx:beforeSwap', function (e) {
  var f = film(), from = e.detail.requestConfig && e.detail.requestConfig.elt;
  filmWas = f && { film: f, at: f.currentTime, on: filmPlays() };
  if (!filmPlays() || !from || from.id !== 'stage' || e.detail.target !== from || e.detail.serverResponse.indexOf('id="' + f.id + '"') < 0) return;
  e.detail.shouldSwap = false;
  setTimeout(function () { regionDone('stage'); }, 0); // no swap follows
});
document.addEventListener('htmx:afterSwap', function () {
  var w = filmWas;
  filmWas = null;
  if (!w || w.film !== film()) return;
  if (w.at && w.film.currentTime < w.at) w.film.currentTime = w.at;
  if (w.on && w.film.paused) playFilm();
});
// What plays is not replaced by the next one that lands. Shown only as the newest, it is chosen from now on, as by a
// click: the address names it (hx-get of the regions).
function filmPlays() { var f = film(); return !!f && !f.paused && !f.ended; }
document.addEventListener('play', function (e) {
  var u = new URL(location), t = document.querySelector(':is(#strip, #sources) .thumb.on');
  if (e.target !== film() || !t || inArchive() || ['image', 'source', 'item'].some(function (k) { return u.searchParams.has(k); })) return;
  if (t.querySelector('img').getAttribute('src').indexOf(e.target.id.slice(5)) < 0) return;
  var id = t.dataset.image;
  u.searchParams.set(id.charAt(0) === 's' ? 'source' : 'image', id.replace('s', ''));
  history.replaceState(history.state, '', u);
}, true);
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
// Going on from a video of a chat: the browser reads its frames, as Sloppator cannot, shows the one
// chosen with the slider, and chats.js sends it.
document.addEventListener('htmx:afterSwap', function (e) {
  var box = e.target.id === 'nfframe' && e.target.querySelector('[data-lastframe]');
  if (!box) return;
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
    c.dataset.frame = drawn = asked;
    asked = 0;
    if (drawn !== chosen()) seek();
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

// A video among the source media is used as a picture of one of its frames (store.Source). The browser makes that
// picture, with a player of its own: for one just copied (data-needframe), and when another one is chosen.
var frameJobs = {}; // by source and part: what is wanted; working
function saveFrame(id, src, fps, n) {
  var part = pageQuery(), key = id + ' ' + partNow(); // another part can be opened meanwhile
  var j = frameJobs[key] || (frameJobs[key] = {});
  j.want = n;
  if (j.busy) return;
  j.busy = true;
  var v = document.createElement('video'), late = setTimeout(function () { failed(); }, 20000);
  function end() { clearTimeout(late); v.removeAttribute('src'); v.load(); delete frameJobs[key]; }
  function failed() { if (frameJobs[key] !== j) return; end(); toast('This browser could not read the frame of the video.'); }
  function next() {
    var n = j.want;
    seekFrame(v, n, fps, function () {
      var c = document.createElement('canvas'), fd = new FormData();
      c.width = v.videoWidth;
      c.height = v.videoHeight;
      c.getContext('2d').drawImage(v, 0, 0);
      c.toBlob(function (b) {
        if (!b) { failed(); return; }
        fd.append('file', new File([b], 'frame.png', { type: 'image/png' }));
        fd.append('frame', n);
        fetch('/sources/' + id + '/frame' + part, {
          method: 'POST', body: fd, credentials: 'same-origin', headers: { 'X-CSRF-Token': document.body.dataset.csrf, 'HX-Request': 'true' }
        }).then(function (r) {
          if (j.want !== n) { next(); return; }
          end();
          if (r.ok) fire('images'); else r.text().then(function (t) { toast(t.trim() || 'Request failed'); });
        }, function () { end(); toast('sloppator is not reachable.'); });
      }, 'image/png');
    });
  }
  v.addEventListener('error', function () { if (v.getAttribute('src')) failed(); });
  v.addEventListener('loadeddata', next, { once: true });
  v.muted = v.playsInline = true;
  v.preload = 'auto';
  v.src = src;
  v.load();
}
function needFrames() {
  document.querySelectorAll('#sources [data-needframe]').forEach(function (t) {
    if (!frameJobs[t.dataset.id]) saveFrame(t.dataset.id, t.dataset.clip, +t.dataset.fps, +t.dataset.needframe);
  });
}
// The slider under a video of the source media glides over its frames and chooses the one that is used, and so does a pause.
// Elsewhere a video has only the player of the browser: two sliders were too many.
function srcFilm() { return document.querySelector('#stage .film[data-fps]'); }
function setSrcFilm(v) {
  if (v.pickOn) return;
  v.pickOn = true;
  var fps = +v.dataset.fps, frames = +v.dataset.frames, n = +v.dataset.frame, saved = n, seeking = 0, shown = 0, timer = 0;
  function pick() { return document.querySelector('#stage .srcpick input'); }
  function tell(k) { var o = document.querySelector('#stage .srcpick output'); if (o) o.textContent = 'Frame ' + k + ' of ' + frames + ', ' + (k / fps).toFixed(1) + ' s'; }
  function show() {
    tell(n);
    if (seeking || shown === n) return;
    seeking = n;
    seekFrame(v, n, fps, function () { shown = seeking; seeking = 0; if (v.paused && shown !== n) show(); });
  }
  function choose(k) {
    n = Math.max(1, Math.min(frames, k));
    clearTimeout(timer);
    timer = setTimeout(function () { if (n !== saved) saveFrame(v.dataset.id, v.getAttribute('src'), fps, saved = n); }, 400);
  }
  function now() { return Math.max(1, Math.min(frames, Math.floor(v.currentTime * fps + 0.05) + 1)); }
  v.picked = function () { // the slider was moved
    if (!v.paused) { v.sliding = true; v.pause(); }
    choose(Math.round(pick().value));
    show();
  };
  v.addEventListener('play', function () {
    shown = 0;
    (function follow() {
      if (v.paused) return;
      if (pick()) { pick().value = now(); tell(now()); }
      requestAnimationFrame(follow);
    })();
  });
  v.addEventListener('pause', function () {
    if (v.sliding) { v.sliding = false; return; }
    if (!v.paused || !v.isConnected || v.ended) return; // moved by a refresh, and going on
    choose(now());
    pick().value = n;
    show();
  });
  v.addEventListener('ended', function () { pick().value = n; show(); }); // watched to its end: that chooses nothing
  pickKeys(pick(), fps, v.picked);
  if (v.readyState >= 2) show(); else { tell(n); v.addEventListener('loadeddata', show, { once: true }); }
}
document.addEventListener('input', function (e) { if (e.target.matches && e.target.matches('.srcpick input') && srcFilm()) srcFilm().picked(); });
document.addEventListener('click', function (e) {
  var v = e.target.closest && e.target.closest('[data-clipplay], .srcfilm') && srcFilm();
  if (v) playFilm(v);
});
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, function () { needFrames(); if (srcFilm()) setSrcFilm(srcFilm()); });
});
