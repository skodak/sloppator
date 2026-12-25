// The picture: full page, dividers, the big view and its zoom.

// The text with all that belongs to it over everything but the history (.fullpage on
// <html>). Only the CSS moves it, so its undo stack stays.
function fullPage() { return document.documentElement.classList.contains('fullpage'); }
// covered: the stage is under something.
function covered() { return revOpen() || againOpen() || fullPage(); }
function setFullPage(on) {
  if (on === fullPage()) return;
  if (on && info && info.on === 'stage') closeInfo();
  document.documentElement.classList.toggle('fullpage', on);
  syncStripw();
  syncEdTools();
  syncGenRev();
}
function syncEdTools() {
  if (fullPage() && !document.getElementById('genctl')) { setFullPage(false); return; }
  var f = document.querySelector('[data-fullpage]');
  if (!f) return;
  f.setAttribute('aria-pressed', String(fullPage()));
  f.textContent = fullPage() ? 'Back' : 'Full page';
}
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncEdTools); });
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-fullpage]')) {
    setFullPage(!fullPage());
    if (editor()) editor().focus({ preventScroll: true });
  }
});
// The divider between the image and the editor sets the editor height
// (--edh on <html>, so it outlives swaps; kept per browser). The CSS caps
// it so the image keeps some room whatever the window size.
function setEdh(px) {
  var root = document.documentElement;
  if (px == null) { root.style.removeProperty('--edh'); try { localStorage.removeItem('mig.edh'); } catch (_) {} return; }
  px = Math.max(260, Math.round(px));
  root.style.setProperty('--edh', px + 'px');
  try { localStorage.setItem('mig.edh', String(px)); } catch (_) {}
}
try { var edh0 = +localStorage.getItem('mig.edh'); if (edh0) document.documentElement.style.setProperty('--edh', edh0 + 'px'); } catch (_) {}
document.addEventListener('pointerdown', function (e) {
  var sp = e.target.closest && e.target.closest('[data-split]');
  if (!sp || e.button !== 0) return;
  e.preventDefault();
  var main = document.getElementById('main');
  var ed = main.querySelector('.editor');
  var bottom = main.getBoundingClientRect().bottom;
  var max = main.clientHeight - 220;
  var off = e.clientY - ed.getBoundingClientRect().top; // where on the divider it was grabbed
  sp.classList.add('dragging');
  sp.setPointerCapture(e.pointerId);
  function move(ev) { setEdh(Math.min(max, bottom - ev.clientY + off)); }
  function up() {
    sp.classList.remove('dragging');
    sp.removeEventListener('pointermove', move);
    sp.removeEventListener('pointerup', up);
    sp.removeEventListener('pointercancel', up);
  }
  sp.addEventListener('pointermove', move);
  sp.addEventListener('pointerup', up);
  sp.addEventListener('pointercancel', up);
});
// The divider between the prompt and the history sets the width of the history, as a
// share of the window (--histw, kept per browser), so that it fits another monitor.
function setHistw(px) {
  var root = document.documentElement, all = document.querySelector('.app').clientWidth;
  if (px == null) {
    root.style.removeProperty('--histw');
    try { localStorage.removeItem('mig.histw'); } catch (_) {}
  } else {
    var most = all - 360 - document.getElementById('main').offsetLeft; // as in the CSS
    var pct = Math.max(236, Math.min(most, px)) / all * 100;
    root.style.setProperty('--histw', pct.toFixed(2) + '%');
    try { localStorage.setItem('mig.histw', pct.toFixed(2)); } catch (_) {}
  }
  syncStripw();
  widthChanged();
}
try { var histw0 = +localStorage.getItem('mig.histw'); if (histw0) document.documentElement.style.setProperty('--histw', histw0 + '%'); } catch (_) {}
document.addEventListener('pointerdown', function (e) {
  var sp = e.target.closest && e.target.closest('[data-hsplit]');
  if (!sp || e.button !== 0) return;
  e.preventDefault();
  var right = document.querySelector('.app').getBoundingClientRect().right;
  var off = e.clientX - document.getElementById('strip').getBoundingClientRect().left, from = e.clientX, moved = false;
  sp.classList.add('dragging');
  sp.setPointerCapture(e.pointerId);
  function move(ev) {
    if (!moved && Math.abs(ev.clientX - from) < 3) return; // a click, or half of a double one
    moved = true;
    setHistw(right - ev.clientX + off);
  }
  function up() {
    sp.classList.remove('dragging');
    sp.removeEventListener('pointermove', move);
    sp.removeEventListener('pointerup', up);
    sp.removeEventListener('pointercancel', up);
  }
  sp.addEventListener('pointermove', move);
  sp.addEventListener('pointerup', up);
  sp.addEventListener('pointercancel', up);
});
document.addEventListener('dblclick', function (e) {
  if (e.target.closest && e.target.closest('[data-hsplit]')) setHistw(null);
});
document.addEventListener('keydown', function (e) {
  if (!e.target.matches || !e.target.matches('[data-hsplit]')) return;
  if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
  e.preventDefault();
  setHistw(document.getElementById('strip').offsetWidth + (e.key === 'ArrowLeft' ? 40 : -40));
});
// The big image: the stage covers everything but the history (.big on <html>),
// which goes on working: clicks, arrows and swipes change the image. A click on
// the picture opens it; a click anywhere on it, Esc or Space closes it. What it covers is
// hidden, so no key gets there.
function big() { return document.documentElement.classList.contains('big'); }
// What lies over everything but the history leaves it its width.
function syncStripw() {
  var strip = document.getElementById('strip');
  if (strip && (big() || fullPage())) document.documentElement.style.setProperty('--stripw', strip.offsetWidth + 'px');
}
function onStage() { return !!document.querySelector('#stage .stage :is(a, .film)'); }
document.addEventListener('click', function (e) { if (e.target.closest && e.target.closest('[data-bigclose]')) setBig(false); });
function setBig(on) {
  var strip = document.getElementById('strip');
  if (on === big() || on && !strip) return;
  document.documentElement.classList.toggle('big', on);
  syncStripw();
  setZoom(1, 0, 0);
  if (on) seeShown();
}
// An image that came to the stage only as the newest is still new. Who makes it big, or
// clicks on it in the history, looks at it: then it is shown as by a click on another one.
function seeShown() {
  var dot = document.querySelector('#strip .thumb.on .slopdrip');
  if (dot) dot.closest('.thumb').click();
}
window.addEventListener('resize', function () {
  syncStripw();
});
// Zoom of the big picture: 1 fits it. It and the place stay when another image comes, to
// compare the same detail. The middle of the view stays in the middle.
var zoom = { by: 1, x: 0, y: 0 };
var zoomMost = 8;
function setZoom(by, x, y) {
  var root = document.documentElement, st = document.querySelector('#stage .stage'), i = st && st.querySelector('img.full');
  zoom.by = Math.max(1, Math.min(zoomMost, by));
  // No further than to the edges of the picture.
  var k = i && i.naturalWidth ? Math.min(st.clientWidth / i.naturalWidth, st.clientHeight / i.naturalHeight) * zoom.by : 0;
  var mx = k ? Math.max(0, i.naturalWidth * k - st.clientWidth) / 2 : 0, my = k ? Math.max(0, i.naturalHeight * k - st.clientHeight) / 2 : 0;
  zoom.x = Math.max(-mx, Math.min(mx, x));
  zoom.y = Math.max(-my, Math.min(my, y));
  root.style.setProperty('--zoom', zoom.by);
  root.style.setProperty('--zx', zoom.x + 'px');
  root.style.setProperty('--zy', zoom.y + 'px');
  document.querySelectorAll('.zoombar button').forEach(function (b) { b.disabled = b.dataset.zoom === 'in' ? zoom.by >= zoomMost : zoom.by <= 1; });
}
function stepZoom(how) {
  var by = how === 'fit' ? 1 : Math.max(1, Math.min(zoomMost, zoom.by * (how === 'in' ? Math.SQRT2 : Math.SQRT1_2)));
  if (by < 1.01) by = 1; // rounding
  setZoom(by, zoom.x * by / zoom.by, zoom.y * by / zoom.by);
}
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-zoom]');
  if (b) stepZoom(b.dataset.zoom);
});
// The focus stays where it was: Space and the arrows are for the images.
document.addEventListener('mousedown', function (e) { if (e.target.closest && e.target.closest('.zoombar')) e.preventDefault(); });
window.addEventListener('resize', function () { if (big()) setZoom(zoom.by, zoom.x, zoom.y); });
// Another picture can have another shape.
document.addEventListener('load', function (e) {
  if (big() && e.target.matches && e.target.matches('#stage img.full')) setZoom(zoom.by, zoom.x, zoom.y);
}, true);
document.addEventListener('pointerdown', function (e) {
  if (!big() || zoom.by <= 1 || e.button !== 0 || !stageLink(e)) return;
  var root = document.documentElement, x = zoom.x, y = zoom.y;
  function move(ev) {
    if (ev.pointerId !== e.pointerId) return;
    if (!sized) {
      if (Math.hypot(ev.clientX - e.clientX, ev.clientY - e.clientY) < 6) return;
      sized = true;
      root.setPointerCapture(e.pointerId);
      root.classList.add('panning');
    }
    setZoom(zoom.by, x + ev.clientX - e.clientX, y + ev.clientY - e.clientY);
  }
  function up(ev) {
    if (ev.pointerId !== e.pointerId) return;
    root.classList.remove('panning');
    root.removeEventListener('pointermove', move);
    root.removeEventListener('pointerup', up);
    root.removeEventListener('pointercancel', up);
  }
  sized = false;
  root.addEventListener('pointermove', move);
  root.addEventListener('pointerup', up);
  root.addEventListener('pointercancel', up);
});
var bigClick = -1e9; // when a click opened or closed it: the rest of a double click does nothing
window.addEventListener('click', function (e) {
  if (e.detail > 1 && e.timeStamp - bigClick < 600) ; // nothing
  else if (big() && sized && e.detail) sized = false; // the end of a drag
  else if (big() && stageLink(e)) { setBig(false); bigClick = e.timeStamp; }
  else return;
  e.preventDefault();
  e.stopPropagation();
}, true);
document.addEventListener('keydown', function (e) {
  if (dialogOpen()) return;
  // Space does both, or plays a video, where it neither types nor presses something.
  if (selecting() || e.key !== ' ' || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
  if (e.target.closest('input, textarea, select, button, [contenteditable]')) return;
  if (!big() && (!onStage() || covered())) return;
  e.preventDefault(); // no scrolling
  if (e.repeat) return;
  if (film()) playFilm(); else setBig(!big());
});
// The last image is gone, or a panel opened over it.
['htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, function () {
    if (big() && (!onStage() || covered())) setBig(false);
  });
});
// Dragging the image itself resizes it, as the divider does: down is bigger, up smaller. A
// press that hardly moves stays a click, which makes it big.
// <html> takes the pointer, as the stage can be replaced meanwhile.
// The link fills the stage; the white beside the picture is no part of it.
var sized = false; // the click at the end of such a drag does nothing
function stageLink(e) { return e.target.closest && e.target.closest('#stage .stage a'); }
function onPicture(a, e) {
  var i = a.querySelector('img.full'), r = i.getBoundingClientRect();
  if (!i.naturalWidth) return true;
  var k = Math.min(r.width / i.naturalWidth, r.height / i.naturalHeight) / 2;
  return Math.abs(e.clientX - r.left - r.width / 2) <= i.naturalWidth * k && Math.abs(e.clientY - r.top - r.height / 2) <= i.naturalHeight * k;
}
document.addEventListener('pointermove', function (e) {
  var a = stageLink(e);
  if (!a) return;
  var on = big() || onPicture(a, e);
  a.classList.toggle('beside', !on);
  a.title = big() ? '' : !on ? '' : document.querySelector('#main .editor') ? 'Click: full view. Drag down or up: bigger or smaller.' : 'Click: full view.';
});
['click', 'auxclick'].forEach(function (type) { // aux: the middle button opens too
  document.addEventListener(type, function (e) {
    var a = stageLink(e);
    if (!a) return;
    if (e.detail && !onPicture(a, e)) { e.preventDefault(); return; } // detail 0: from the keyboard
    // With a modifier or the middle button it is a link to the image.
    if (type !== 'click' || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    setBig(true);
    bigClick = e.timeStamp;
  });
});
document.addEventListener('pointerdown', function (e) {
  sized = false;
  if (big() || !document.querySelector('#main .editor') || e.button !== 0 || e.pointerType === 'touch' || !stageLink(e) || !onPicture(stageLink(e), e)) return;
  var root = document.documentElement, main = document.getElementById('main');
  var from = e.clientY, height = main.querySelector('.editor').getBoundingClientRect().height;
  function move(ev) {
    if (ev.pointerId !== e.pointerId) return;
    if (!sized) {
      if (Math.abs(ev.clientY - from) < 6) return;
      sized = true;
      root.setPointerCapture(e.pointerId);
      root.classList.add('sizing');
    }
    setEdh(Math.min(main.clientHeight - 220, height + from - ev.clientY));
  }
  function up(ev) {
    if (ev.pointerId !== e.pointerId) return;
    root.classList.remove('sizing');
    root.removeEventListener('pointermove', move);
    root.removeEventListener('pointerup', up);
    root.removeEventListener('pointercancel', up);
  }
  root.addEventListener('pointermove', move);
  root.addEventListener('pointerup', up);
  root.addEventListener('pointercancel', up);
});
document.addEventListener('click', function (e) {
  if (!sized || !e.detail) return; // detail 0: from the keyboard
  sized = false;
  e.preventDefault();
  e.stopImmediatePropagation();
}, true);
document.addEventListener('dragstart', function (e) {
  if (e.target.closest && e.target.closest('#stage .stage')) e.preventDefault();
});
document.addEventListener('dblclick', function (e) {
  if (e.target.closest && e.target.closest('[data-split]')) setEdh(null);
});
document.addEventListener('keydown', function (e) {
  if (!e.target.matches || !e.target.matches('[data-split]')) return;
  if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
  e.preventDefault();
  var ed = document.querySelector('#main .editor');
  var main = document.getElementById('main');
  setEdh(Math.min(main.clientHeight - 220, ed.getBoundingClientRect().height + (e.key === 'ArrowUp' ? 40 : -40)));
});

// The column of the × is as wide as the icons beside the picture, which take more columns
// as the height shrinks: the picture stays in the middle.
// Measured by the icons themselves: the box of a grid that flows into columns can be wider.
var toolsSeen = null, toolsObs = window.ResizeObserver ? new ResizeObserver(function () {
  var t = document.querySelector('#stage .stagetools');
  if (!t) return;
  var left = t.getBoundingClientRect().left, w = 44;
  Array.prototype.forEach.call(t.children, function (c) { if (c.offsetWidth) w = Math.max(w, c.getBoundingClientRect().right - left); });
  document.documentElement.style.setProperty('--toolw', Math.round(w) + 'px');
}) : null;
function watchTools() {
  var t = document.querySelector('#stage .stagearea');
  if (!toolsObs || t === toolsSeen) return;
  if (toolsSeen) toolsObs.unobserve(toolsSeen);
  toolsSeen = t;
  if (t) toolsObs.observe(t);
}
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, watchTools); });
