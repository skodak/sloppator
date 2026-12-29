// The source media below the history (templates/sources.html). Dragging is in drag.js, choosing with "Add…" in upload.js.

// A mark: what the next results use a source as; a click on the one that is on takes it away.
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-use]');
  if (!b) return;
  e.preventDefault();
  e.stopImmediatePropagation(); // nor a click on the tile it is in, below
  post('/sources/' + b.dataset.id + '/use' + pageQuery(), { use: b.dataset.use, on: b.getAttribute('aria-checked') === 'true' ? '0' : '1' }).then(function () { fire('images'); });
}, true);
// The bar of an empty place has no details to show: it goes to the field with its name.
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-nameit]'), t = b && b.closest('.thumb');
  if (!t || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  if (!t.classList.contains('on')) { nameNext = { item: t.dataset.image }; return; } // archive.js does it when it is there
  var f = document.querySelector('#stage .itemname');
  if (f) { f.focus({ preventScroll: true }); f.select(); }
}, true);
// A click shows it on the stage, a click on the one that is there makes it big, as in the history.
document.addEventListener('click', function (e) {
  var a = e.target.closest && e.target.closest('#sources .thumb');
  if (!a || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || soundClick(e, a)) return;
  if (a.hasAttribute('data-empty') && a.classList.contains('on')) { e.preventDefault(); e.stopPropagation(); return; }
  if (a.classList.contains('on') && (big() || !covered())) {
    e.preventDefault();
    e.stopPropagation();
    if (e.detail < 2) setBig(!big());
    return;
  }
  toStage(a);
}, true);
// Delete takes the one on the stage away.
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Delete' && e.key !== 'Backspace' || e.repeat || e.metaKey || e.ctrlKey || e.altKey || dialogOpen() || selecting()) return;
  if (e.target.closest('input, textarea, select, [contenteditable]')) return;
  var b = document.querySelector('#stage [data-srcdelete]');
  if (!b) return;
  e.preventDefault();
  b.click();
});

// The divider sets the height of the tiles (--srch on <html>, kept per browser), at least one whole row (.srctiles).
var srcRow = 144;
function setSrch(px) {
  var root = document.documentElement;
  if (px === null) root.style.removeProperty('--srch');
  else root.style.setProperty('--srch', (px = Math.round(Math.max(srcRow, Math.min(innerHeight * 0.6, px)))) + 'px');
  try { if (px === null) localStorage.removeItem('mig.srch'); else localStorage.setItem('mig.srch', String(px)); } catch (_) {}
}
try { var srch0 = +localStorage.getItem('mig.srch'); if (srch0) document.documentElement.style.setProperty('--srch', Math.max(srcRow, srch0) + 'px'); } catch (_) {}
function srcHeight() { return document.querySelector('#sources .srctiles').offsetHeight; }
document.addEventListener('pointerdown', function (e) {
  var sp = e.target.closest && e.target.closest('[data-srcsplit]');
  if (!sp || e.button !== 0) return;
  e.preventDefault();
  var from = e.clientY, height = srcHeight();
  sp.classList.add('dragging');
  sp.setPointerCapture(e.pointerId);
  function move(ev) { setSrch(height + from - ev.clientY); }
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
document.addEventListener('dblclick', function (e) { if (e.target.closest && e.target.closest('[data-srcsplit]')) setSrch(null); });
document.addEventListener('keydown', function (e) {
  if (!e.target.matches || !e.target.matches('[data-srcsplit]') || e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
  e.preventDefault();
  setSrch(srcHeight() + (e.key === 'ArrowUp' ? 20 : -20));
});
// A refresh keeps the place in more rows than are seen; the one that comes to the stage is in view.
var srcTop = 0, srcOn = '';
function seeSource() {
  var on = document.querySelector('#sources .thumb.on'), id = on ? on.dataset.id : '';
  if (on && id !== srcOn) on.scrollIntoView({ block: 'nearest' });
  srcOn = id;
}
document.addEventListener('DOMContentLoaded', seeSource);
// What depends on the marks elsewhere: the hint in the empty editor, and the size of the next video, which goes
// along with the image it begins with until another one is chosen. And its length, that of the sound it is made to.
var srcFit = {};
function syncFit() {
  var s = document.querySelector('#sources[data-sources]'), ed = s && document.getElementById('editor-' + s.dataset.sources);
  if (!ed) return;
  ed.placeholder = s.dataset.hint;
  var fit = s.dataset.fit, was = srcFit.part === s.dataset.sources ? srcFit.size : '', size = document.querySelector('#runcfg .gsize');
  var secs = document.querySelector('#runcfg .gsecs'), long = s.dataset.fitsecs || '', other = srcFit.part === s.dataset.sources && srcFit.secs !== long;
  srcFit = { part: s.dataset.sources, size: fit, secs: long };
  if (other && long && secs) {
    secs.value = long;
    secs.dispatchEvent(new Event('input', { bubbles: true })); // kept, as if chosen
  }
  if (!fit || !was || fit === was || !size || size.value !== was || !size.querySelector('option[value="' + fit + '"]')) return;
  size.value = fit;
  size.dispatchEvent(new Event('change', { bubbles: true }));
}
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncFit); });
document.addEventListener('htmx:beforeSwap', function () { var l = document.querySelector('#sources .srctiles'); srcTop = l ? l.scrollTop : 0; });
document.addEventListener('htmx:afterSwap', function () { var l = document.querySelector('#sources .srctiles'); if (l) l.scrollTop = srcTop; seeSource(); });

// Files dropped from the computer: all of them, one after another, the first into the place it is dropped on.
function filesOver(e) {
  var s = !drag && e.target.closest && e.target.closest('#sources[data-sources]');
  return s && e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types, 'Files') >= 0 ? s : null;
}
function placeUnder(e) { var t = e.target.closest('#sources .thumb'); return t && inMiddle(e, t) ? t : null; }
document.addEventListener('dragover', function (e) {
  var s = filesOver(e);
  if (!s) return;
  e.preventDefault(); // else the browser would leave the page for the file
  clearDrop();
  (placeUnder(e) || s).classList.add('drop-into');
});
document.addEventListener('dragleave', function (e) {
  var s = filesOver(e);
  if (s && !s.contains(e.relatedTarget)) clearDrop();
});
document.addEventListener('drop', function (e) {
  var s = filesOver(e);
  if (!s) return;
  e.preventDefault();
  clearDrop();
  var place = placeUnder(e);
  var to = '/parts/' + s.dataset.sources + '/sources?stay=1', first = to;
  if (place) first = place.hasAttribute('data-empty') ? to + '&into=' + place.dataset.id : '/sources/' + place.dataset.id + '/replace' + pageQuery();
  if (!uploading) sendAll(Array.prototype.slice.call(e.dataTransfer.files), to, s, first);
});
