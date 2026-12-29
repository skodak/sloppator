// Reading and watching: the slideshow, the long strip, and the page of a collection.

// Slideshow: the strip's images one after another, starting with the one on
// the stage. It plays the way of the button that started it, left to newer images or
// right to older ones, as the arrow keys go everywhere; a collection and an archive only forward.
// The images of the history are numbered by age, 1 is the oldest. The strip is read anew at
// each step, so images that arrive meanwhile join in. The bar shows at the start, then
// when the pointer nears the bottom.
// The history of a video prompt plays as a film: its videos, from old to new.
var show = { id: null, timer: null, hide: null, dir: 1, film: null, next: null }; // dir: 1 right, -1 left; film, next: players
// Of a prompt with parts only the one that the image shown is in, or the stars of all.
function showList() {
  var on = starsOnly() ? null : document.querySelector('#strip .histpart .thumb.on'), part = starsOnly() ? null : on ? on.closest('.histpart') : document.querySelector('#strip .histpart.on');
  return thumbs().filter(function (t) { return !('start' in t.dataset || 'sound' in t.dataset) && (!part || part.contains(t)); });
}
function inArchive() { return !!document.querySelector('#strip[data-archive]'); }
function starsOnly() { return !!document.querySelector('#strip[data-stars]'); } // the starred ones of all parts, in their order
function forward() { return inArchive() || starsOnly(); } // else the newest is the first
// The way in which the videos there are one film: from old to new, or from part to part. 0: they are none.
function filmDir() { return inArchive() || !document.querySelector('#strip .thumb[data-film]') ? 0 : starsOnly() ? 1 : -1; }
function inHistory() { return !forward() && !!document.querySelector('#strip .thumb'); }
function showOn() { var d = document.getElementById('show'); return !!(d && d.open); }
function showEl(sel) { return document.querySelector('#show ' + sel); }
function showAt() { return showList().findIndex(function (t) { return t.dataset.image === show.id; }); }
function fullSrc(t) { return t.querySelector('img').getAttribute('src').replace(/\.thumb$/, ''); }
function showSecs() { return Math.max(1, Math.min(600, parseFloat(showEl('#showsecs').value) || 5)); }
function openShow(from, dir) {
  var all = showList(), d = document.getElementById('show');
  if (!all.length || d.open) return;
  var t = from || all.find(function (x) { return x.classList.contains('on'); }) || all[0];
  show.dir = dir || 1;
  show.play = !!dir;
  // Nothing left that way: from the other end.
  if (dir && t === (dir > 0 ? all[all.length - 1] : all[0])) t = dir > 0 ? all[0] : all[all.length - 1];
  try {
    showEl('#showauto').checked = localStorage.getItem('mig.showauto') === '1';
    showEl('#showsecs').value = +localStorage.getItem('mig.showsecs') || 5;
  } catch (_) {}
  if (dir) showEl('#showauto').checked = true; // a play button plays
  d.showModal();
  showEl('.showbox').focus();
  showImage(t);
  showBar(3000);
}
// showImage keeps the old picture until the new one has loaded; the time
// for auto-advance counts from then.
function showImage(t) {
  var all = showList(), i = all.indexOf(t), img = showEl('img'), src = fullSrc(t);
  show.id = t.dataset.image;
  clearTimeout(show.timer);
  showEl('.showcount').textContent = (inHistory() ? all.length - i : i + 1) + ' / ' + all.length;
  showButtons();
  var load = new Image(), id = show.id;
  load.onload = load.onerror = function () {
    if (!showOn() || show.id !== id) return;
    if (t.dataset.film) showFilm(t);
    else {
      stopFilm();
      img.src = src;
      img.hidden = false;
    }
    showArm();
    var next = showList()[showAt() + show.dir];
    if (next) new Image().src = fullSrc(next);
    // Looked at: no longer new. Asking for the stage is what marks it.
    var dot = t.querySelector('.slopdrip');
    if (dot) { dot.remove(); fetch(t.getAttribute('hx-get'), { credentials: 'same-origin', headers: { 'HX-Request': 'true' } }).catch(function () {}); }
  };
  load.src = src;
}
var TRIM = 3, LEAD = 2, FPS = 24; // frames left out at each side of a joint: models can begin and end a clip badly. LEAD: the next clip takes that long to show. All are made with 24 a second
function asFilm() { return !!filmDir() && show.dir === filmDir() && showEl('#showauto').checked; }
function newFilm(src, skip) { // skip: frames at its start
  var v = showEl('video').cloneNode(false);
  v.removeAttribute('poster');
  v.classList.remove('leaving');
  v.hidden = false;
  v.controls = false; // a new one shows them for a moment: see filmControls
  v.preload = 'auto';
  v.addEventListener(skip ? 'seeked' : 'loadeddata', function () { v.ready = true; }, { once: true });
  if (skip) v.addEventListener('loadedmetadata', function () { v.currentTime = (skip + 0.1) / FPS; }, { once: true });
  v.src = src;
  return v;
}
// A film takes the place of the one before when its first picture is there, and the next one is
// loaded ahead, so that nothing is seen between them.
function showFilm(t) {
  var old = showEl('video'), src = t.dataset.film, v = show.next && show.next.getAttribute('src') === src ? show.next : null;
  if (!v && old.getAttribute('src') === src && !old.hidden) { show.film = old; return; }
  v = show.film = v || newFilm(src, asFilm() && showList()[showAt() - filmDir()] ? TRIM : 0);
  show.next = null;
  function go() {
    if (!showOn() || show.film !== v || v.isConnected) return;
    v.volume = old.volume;
    v.muted = old.muted;
    var fade = asFilm() && !old.hidden && !old.paused; // its sound plays on for a moment
    if (!fade) old.pause();
    document.querySelectorAll('#show video.leaving').forEach(function (x) { x.remove(); });
    // The old one covers it until its first picture is on the screen, else there is a flicker.
    old.classList.add('leaving');
    old.before(v);
    var done = false, gone = function () {
      if (done) return;
      done = true;
      showEl('img').hidden = true;
      if (fade) fadeOut(old); else old.remove();
    };
    if (v.requestVideoFrameCallback) v.requestVideoFrameCallback(function () { requestAnimationFrame(gone); });
    setTimeout(gone, v.requestVideoFrameCallback ? 500 : 80);
    v.play().catch(function () {});
    showArm();
    var next = showList()[showAt() + show.dir];
    if (next && next.dataset.film) show.next = newFilm(next.dataset.film, asFilm() ? TRIM : 0);
    watchCut(v, t);
  }
  if (v.ready) go();
  else ['loadeddata', 'seeked', 'error'].forEach(function (type) { v.addEventListener(type, function (e) { if (v.ready || e.type === 'error') go(); }); });
}
// The sound of a film's part goes on for a moment over the next one, so that it is not cut off. The picture
// is cut: fading it over shows everything twice, which is seen more.
function fadeOut(v) {
  var ms = 120, t0 = performance.now(), loud = v.volume;
  v.style.visibility = 'hidden';
  (function step() {
    var p = (performance.now() - t0) / ms;
    if (p >= 1 || !v.isConnected) { v.remove(); return; }
    v.volume = loud * (1 - p);
    requestAnimationFrame(step);
  })();
}
// Before the next video this one ends a little earlier, and where that goes on from an earlier frame of it
// ("Continue this video"), there.
function watchCut(v, t) {
  var next = showList()[showAt() + filmDir()];
  if (!filmDir() || !next) return;
  var at = next.dataset.of === t.dataset.image && +next.dataset.at, end = (at || Math.round(v.duration * FPS)) - TRIM;
  (function look() {
    if (!v.isConnected || show.film !== v) return;
    if (v.currentTime >= (end - LEAD) / FPS && !v.paused && !v.seeking && asFilm()) { showStep(filmDir()); return; }
    requestAnimationFrame(look);
  })();
}
// The browser's controls are there while a video is paused, and at the bottom for the pointer.
function filmControls(low) {
  var v = showEl('video'), on = low || v.paused;
  if (v.controls !== on) v.controls = on;
}
['play', 'pause'].forEach(function (type) {
  document.addEventListener(type, function (e) { if (showOn() && e.target === showEl('video') && !e.target.ended) filmControls(false); }, true);
});
function stopFilm() {
  document.querySelectorAll('#show video.leaving').forEach(function (x) { x.remove(); });
  var v = showEl('video');
  show.film = show.next = null;
  v.hidden = true;
  if (!v.hasAttribute('src')) return;
  v.pause();
  v.removeAttribute('src');
  v.load();
}
document.addEventListener('ended', function (e) {
  if (e.target !== showEl('video') || !showOn() || !showEl('#showauto').checked || showList().length < 2) return;
  if ((filmDir() || forward()) && !repeats() && !showList()[showAt() + show.dir]) { filmControls(true); showBar(null); return; } // the end of the film
  showStep(show.dir);
}, true);
// At the ends there is no further step, except where auto-advance starts over.
function showButtons() {
  var i = showAt(), n = showList().length, auto = showEl('#showauto').checked, h = inHistory();
  var left = showEl('[data-showstep="-1"]'), right = showEl('[data-showstep="1"]'), d = showEl('[data-showdir]');
  left.disabled = i === 0 && !(auto && show.dir < 0);
  right.disabled = i === n - 1 && !(auto && show.dir > 0);
  left.title = h ? 'Newer (←)' : 'Previous (←)';
  right.title = h ? 'Older (→)' : 'Next (Space, →)';
  d.hidden = !h;
  d.textContent = show.dir < 0 ? '◀\uFE0E to newer' : 'to older ▶\uFE0E';
}
function showTurn() {
  if (!inHistory()) return;
  show.dir = -show.dir;
  showButtons();
  showArm();
}
function showArm() {
  clearTimeout(show.timer);
  var auto = showEl('#showauto').checked && showList().length > 1, v = showEl('video');
  v.loop = repeats() && !auto;
  if (!showOn() || !auto || !v.hidden) return; // a video: when it ends
  show.timer = setTimeout(function () {
    if (document.hidden) { showArm(); return; } // nobody is looking
    if (forward() && !repeats() && !showList()[showAt() + 1]) { showBar(null); return; } // the end
    showStep(show.dir);
  }, showSecs() * 1000);
}
// showStep stops at both ends, except that auto-advance starts over.
function showStep(delta) {
  var all = showList(), i = showAt() + delta;
  if (!all.length) { document.getElementById('show').close(); return; }
  if (delta === show.dir && showEl('#showauto').checked) i = (i + all.length) % all.length;
  if (i >= 0 && i < all.length) showImage(all[i]);
}
function showBar(ms) { // ms: how long; null = until told otherwise
  clearTimeout(show.hide);
  var box = showEl('.showbox');
  box.classList.remove('quiet');
  if (ms !== null) show.hide = setTimeout(function () { box.classList.add('quiet'); }, ms);
}
function showFull() {
  if (document.fullscreenElement) document.exitFullscreen();
  else showEl('.showbox').requestFullscreen().catch(function () {});
}
function showAutoChanged() {
  try { if (!show.play) localStorage.setItem('mig.showauto', showEl('#showauto').checked ? '1' : ''); localStorage.setItem('mig.showsecs', String(showSecs())); } catch (_) {}
  showButtons();
  showArm();
}
document.addEventListener('click', function (e) {
  var play = e.target.closest('[data-show]');
  if (play) { openShow(null, +play.dataset.show); return; }
  if (e.target.closest('[data-read]')) { readAs(''); openShow(showList()[0]); return; }
  if (e.target.closest('[data-scroll]')) { readAs('scroll'); openStrip(strip.from || showList()[0]); return; }
  var page = e.target.closest('#collection .ctile');
  if (page && !e.target.closest('.cbar')) { openPages(page); return; }
  if (!showOn() || !e.target.closest('#show')) return;
  var step = e.target.closest('[data-showstep]');
  if (step) showStep(+step.dataset.showstep);
  else if (e.target.closest('[data-showdir]')) showTurn();
  else if (e.target.closest('[data-showfull]')) showFull();
  else if (e.target.closest('[data-showclose]')) { document.getElementById('show').close(); return; }
  else if (e.target.closest('video')) { if (!e.target.controls) playFilm(e.target); return; } // else its own controls
  else if (!e.target.closest('.showbar')) { // the picture: its outer quarters step
    var x = e.clientX / window.innerWidth;
    if (x < 0.25) showStep(-1); else if (x > 0.75) showStep(1); else showBar(2500);
  }
  // Back to the picture, so that Space goes on again.
  if (!e.target.closest('label')) showEl('.showbox').focus();
});
document.addEventListener('change', function (e) {
  if (e.target.id !== 'showauto' && e.target.id !== 'showsecs') return;
  if (e.target.id === 'showsecs') e.target.value = showSecs();
  showAutoChanged();
  if (e.target.id === 'showauto') showEl('.showbox').focus();
});
document.addEventListener('pointermove', function (e) {
  if (!showOn()) return;
  var y = e.clientY / window.innerHeight; // the bar of a video is at the top
  if (!showEl('video').hidden) filmControls(y >= 0.85);
  if (showEl('video').hidden ? y >= 0.85 : y <= 0.15) showBar(null); else if (!showEl('.showbox').classList.contains('quiet')) showBar(1000);
});
// First in line (window, capture), and no key reaches the page underneath.
window.addEventListener('keydown', function (e) {
  if (!showOn()) return;
  e.stopPropagation();
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  var num = e.target.id === 'showsecs', act = null;
  if (num) { if (e.key === 'Enter') { e.target.blur(); showEl('.showbox').focus(); } return; }
  if (e.key === ' ' && e.target.closest('button, input')) return; // Space presses a focused control
  if (e.key === ' ') act = function () { if (showEl('video').hidden) showStep(show.dir); else playFilm(showEl('video')); };
  else if (e.key === 'ArrowRight' || e.key === 'ArrowDown' || e.key === 'PageDown') act = function () { showStep(1); };
  else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp' || e.key === 'PageUp') act = function () { showStep(-1); };
  else if (e.key === 'Home') act = function () { showImage(showList()[0]); };
  else if (e.key === 'End') act = function () { showImage(showList().pop()); };
  else if (e.key === 'f' || e.key === 'F') act = showFull;
  else if (e.key === 'd' || e.key === 'D') act = function () { showTurn(); showBar(1500); };
  else if (e.key === 'a' || e.key === 'A') act = function () { var c = showEl('#showauto'); c.checked = !c.checked; showAutoChanged(); showBar(1500); };
  if (act) { e.preventDefault(); act(); }
}, true);
// Closed: go on with the image it ended at.
document.addEventListener('close', function (e) {
  if (e.target.id !== 'show') return;
  clearTimeout(show.timer);
  clearTimeout(show.hide);
  if (document.fullscreenElement) document.exitFullscreen();
  showEl('img').removeAttribute('src');
  stopFilm();
  var t = showList()[showAt()];
  if (!t) return;
  if (t.matches('.ctile')) t.focus({ preventScroll: true });
  else if (!t.classList.contains('on')) t.click();
  t.scrollIntoView({ block: 'nearest' });
}, true);

// The long strip: a collection's images under each other, all of one width, to
// scroll through. A tile opens in this or in the slideshow, whichever was used last.
var strip = { id: null, top: 0, last: null, from: null, hide: null, watch: null };
function readAs(how) { try { localStorage.setItem('mig.read', how); } catch (_) {} }
function openPages(from) {
  var how = '';
  try { how = localStorage.getItem('mig.read'); } catch (_) {}
  (how === 'scroll' && !from.dataset.film ? openStrip : openShow)(from);
}
function stripOn() { var d = document.getElementById('scroll'); return !!(d && d.open); }
function stripEl(sel) { return document.querySelector('#scroll ' + sel); }
function openStrip(from) {
  var all = thumbs(), d = document.getElementById('scroll'), box = stripEl('.scroller'), col = stripEl('.longstrip');
  if (!all.length || d.open) return;
  var at = Math.max(0, all.indexOf(from));
  col.replaceChildren.apply(col, all.map(function (t) {
    var img = new Image(), tile = t.querySelector('img');
    ['width', 'height'].forEach(function (a) { if (tile.hasAttribute(a)) img.setAttribute(a, tile.getAttribute(a)); });
    img.alt = t.getAttribute('aria-label');
    img.draggable = false;
    img.dataset.image = t.dataset.image;
    img.dataset.full = fullSrc(t);
    img.src = img.dataset.full + '.thumb';
    return img;
  }));
  d.showModal();
  box.focus();
  box.scrollTop = col.children[at].offsetTop;
  strip.id = all[at].dataset.image;
  strip.top = box.scrollTop;
  // The thumbnail holds the place until the image comes within two screens.
  strip.watch = new IntersectionObserver(function (seen) {
    seen.forEach(function (s) {
      if (!s.isIntersecting) return;
      strip.watch.unobserve(s.target);
      var load = new Image();
      load.onload = function () { s.target.src = load.src; };
      load.src = s.target.dataset.full;
    });
  }, { root: box, rootMargin: '200% 0px' });
  Array.prototype.forEach.call(col.children, function (i) { strip.watch.observe(i); });
  stripCount();
  stripBar(3000);
}
// stripAt is the image in the middle of the screen; the last one at the end, as
// a low one never gets there, and the first one shown until something moves.
function stripAt() {
  var box = stripEl('.scroller'), all = Array.prototype.slice.call(stripEl('.longstrip').children), i = 0;
  if (Math.abs(box.scrollTop - strip.top) < 2) i = all.findIndex(function (x) { return x.dataset.image === strip.id; });
  else if (box.scrollTop + box.clientHeight >= box.scrollHeight - 2) i = all.length - 1;
  else while (i < all.length - 1 && all[i + 1].offsetTop <= box.scrollTop + box.clientHeight / 2) i++;
  return all[i];
}
function stripCount() { // notes the image in view too: closed, they have no size any more
  var all = stripEl('.longstrip').children, img = stripAt();
  strip.last = img.dataset.image;
  stripEl('.showcount').textContent = (Array.prototype.indexOf.call(all, img) + 1) + ' / ' + all.length;
}
function setStrip(px) {
  document.documentElement.style.setProperty('--strip', px + 'px');
}
try { var strip0 = +localStorage.getItem('mig.strip'); if (strip0) setStrip(strip0); } catch (_) {}
// stripWidth keeps the same spot of the same image in the middle of the screen.
function stripWidth(dir) {
  var box = stripEl('.scroller'), img = stripAt(), mid = box.clientHeight / 2, still = Math.abs(box.scrollTop - strip.top) < 2;
  var part = still ? 0 : (box.scrollTop + mid - img.offsetTop) / img.offsetHeight;
  var px = Math.max(320, Math.min(box.clientWidth, stripEl('.longstrip').offsetWidth + dir * 80));
  setStrip(px);
  try { localStorage.setItem('mig.strip', String(px)); } catch (_) {}
  box.scrollTop = img.offsetTop + part * img.offsetHeight - (still ? 0 : mid);
  if (still) strip.top = box.scrollTop;
  stripCount();
  stripBar(1500);
}
function stripBar(ms) { // as showBar
  clearTimeout(strip.hide);
  var box = stripEl('.showbox');
  box.classList.remove('quiet');
  if (ms !== null) strip.hide = setTimeout(function () { box.classList.add('quiet'); }, ms);
}
function stripFull() {
  if (document.fullscreenElement) document.exitFullscreen();
  else stripEl('.showbox').requestFullscreen().catch(function () {});
}
// The marked tile loses the focus to the button: remember it before.
document.addEventListener('pointerdown', function (e) {
  if (e.target.closest('[data-scroll]')) strip.from = document.activeElement.closest('#collection .ctile');
}, true);
document.addEventListener('click', function (e) {
  if (!stripOn() || !e.target.closest('#scroll')) return;
  var w = e.target.closest('[data-stripw]');
  if (w) stripWidth(+w.dataset.stripw);
  else if (e.target.closest('[data-stripfull]')) stripFull();
  else if (e.target.closest('[data-stripclose]')) { document.getElementById('scroll').close(); return; }
  else if (!e.target.closest('.showbar')) stripBar(2500);
  stripEl('.scroller').focus({ preventScroll: true }); // so that Space scrolls again
});
document.addEventListener('scroll', function (e) {
  if (stripOn() && e.target === stripEl('.scroller')) stripCount();
}, true);
document.addEventListener('pointermove', function (e) {
  if (!stripOn() || stripEl('.scroller').classList.contains('held')) return;
  if (e.clientY >= window.innerHeight * 0.85) stripBar(null); else if (!stripEl('.showbox').classList.contains('quiet')) stripBar(1000);
});
// Pull the strip with the mouse, as a wheel can be poor over a remote desktop.
// A finger does so by itself.
document.addEventListener('pointerdown', function (e) {
  var box = e.target.closest && e.target.closest('#scroll .scroller');
  if (!box || e.button !== 0 || e.pointerType === 'touch' || e.clientX >= box.getBoundingClientRect().left + box.clientWidth) return; // its scrollbar
  var y = e.clientY;
  function move(ev) {
    if (ev.pointerId !== e.pointerId) return;
    box.scrollTop += y - ev.clientY;
    y = ev.clientY;
  }
  function up(ev) {
    if (ev.pointerId !== e.pointerId) return;
    box.classList.remove('held');
    box.removeEventListener('pointermove', move);
    box.removeEventListener('lostpointercapture', up);
  }
  box.setPointerCapture(e.pointerId);
  box.classList.add('held');
  box.addEventListener('pointermove', move);
  box.addEventListener('lostpointercapture', up); // released, cancelled or closed
});
// No key reaches the page underneath; the browser itself scrolls with Space,
// the arrows, Page Up and Down, Home and End.
window.addEventListener('keydown', function (e) {
  if (!stripOn()) return;
  e.stopPropagation();
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === '+' || e.key === '=') stripWidth(1);
  else if (e.key === '-') stripWidth(-1);
  else if (e.key === 'f' || e.key === 'F') stripFull();
  else return;
  e.preventDefault();
}, true);
// Closed: go on with the image it ended at.
function stripLeave() {
  strip.watch.disconnect();
  clearTimeout(strip.hide);
  strip.from = null;
  if (document.fullscreenElement) document.exitFullscreen();
  stripEl('.longstrip').replaceChildren();
  var t = thumbs().find(function (x) { return x.dataset.image === strip.last; });
  if (t) { t.focus({ preventScroll: true }); t.scrollIntoView({ block: 'nearest' }); }
}
document.addEventListener('close', function (e) { if (e.target.id === 'scroll') stripLeave(); }, true);

// The page of a collection: arrows move between its images, Space or Enter reads
// from the one marked, Delete takes it out.
function syncPages() {
  var page = document.getElementById('collection');
  if (!page) return;
  rootClass.remove('selecting', 'big'); // left over from a prompt, by Back
  syncSliders();
  var t = tilesOf(document.querySelector('.tilesize'));
  if (t && t.width * (window.devicePixelRatio || 1) > 280) {
    document.querySelectorAll('.ctile>img[src$=".thumb"], .stile>img[src$=".thumb"]').forEach(function (i) { i.src = i.getAttribute('src').slice(0, -6); });
  }
}
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, syncPages);
});
document.addEventListener('keydown', function (e) {
  if (!document.querySelector('.ctile, .stile') || e.metaKey || e.ctrlKey || e.altKey) return;
  if (dialogOpen() || e.target.closest('input, textarea, select, button, a')) return;
  var all = thumbs(), t = e.target.closest('.ctile'), next = null;
  if ((e.key === ' ' || e.key === 'Enter') && document.getElementById('flagged')) { if (t) t.querySelector('.cbar a').click(); }
  else if (e.key === ' ' || e.key === 'Enter' && t) openPages(t || all[0]);
  else if (e.key === '+' || e.key === '=' || e.key === '-') stepTiles(e.key === '-' ? -1 : 1);
  else if ((e.key === 'Delete' || e.key === 'Backspace') && t) {
    if (e.repeat) return;
    next = all[all.indexOf(t) + 1] || all[all.indexOf(t) - 1];
    t.querySelector('.cdel').click();
  } else if (e.key === 'ArrowLeft') next = t ? all[all.indexOf(t) - 1] : all[0];
  else if (e.key === 'ArrowRight') next = t ? all[all.indexOf(t) + 1] : all[0];
  else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') next = t ? rowStep(all, t, e.key === 'ArrowDown') : all[0];
  else return;
  e.preventDefault();
  if (next) { next.focus({ preventScroll: true }); next.scrollIntoView({ block: 'nearest' }); }
});
