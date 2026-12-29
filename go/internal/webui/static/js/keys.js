// The keys: Esc, and going through images and lists.

// Esc closes the first of these that is open, one at each press. A dialog or a menu goes before
// them by itself; a field that has a use of its own for Esc takes it first (preventDefault).
// A new panel needs only a line here.
var closable = [
  { open: function () { return stitching(); }, close: function () { setStitching(''); } },
  { open: function (e) { return e.target.closest('#newfolder'); }, close: function () { closeNewFolder(); } },
  { open: function () { return sideOpen(); }, close: function () { closeSide(); } },
  { open: function () { return newFromOpen(); }, close: function () { closeNewFrom(); } },
  { open: function (e) { return info && !e.target.closest('input:not([type=range]), textarea, select, [contenteditable]'); }, close: function () { closeInfo(); } },
  { open: function () { return peeking() && !big() && !covered(); }, close: function () { setPeek(false); } },
  { open: function () { return itemSelecting(); }, close: function () { setItemSelecting(false); } },
  { open: function () { return selecting() && !big(); }, close: function () { setSelecting(false); } },
  { open: function () { return revOpen(); }, close: function () { closeRev(); } },
  { open: function () { return againOpen(); }, close: function () { closeAgain(); } },
  { open: function () { return fullPage(); }, close: function () { setFullPage(false); } },
  { open: function () { return big(); }, close: function () { setBig(false); } }
];
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Escape' || e.defaultPrevented || e.isComposing || e.repeat || dialogOpen()) return;
  var top = closable.find(function (c) { return c.open(e); });
  if (top) { e.preventDefault(); top.close(); }
});

// Image navigation: ← newer, → older (the strip's order, newest first), ↑/↓ the revision
// above or below, and a horizontal swipe on the large image (below). Keys are ignored
// while typing or with a dialog open.
function stepImage(delta) {
  var thumbs = Array.prototype.slice.call(document.querySelectorAll('#strip .thumb'));
  if (!thumbs.length) return false;
  var i = thumbs.findIndex(function (t) { return t.classList.contains('on'); });
  // With only the stars there, another image can be shown: from there to that of its part.
  var next = i < 0 && document.querySelector('#strip[data-stars] .histpart.on .thumb') || thumbs[Math.max(0, Math.min(thumbs.length - 1, (i < 0 ? 0 : i + delta)))];
  if (!next || next.classList.contains('on')) return false;
  next.click();
  // Focus follows the selection: a clicked thumbnail keeps focus, and its
  // focus ring would stay behind as a second highlight.
  if (document.activeElement && document.activeElement.closest && document.activeElement.closest('#strip')) next.focus({ preventScroll: true });
  next.scrollIntoView({ block: 'nearest' });
  return true;
}
// Up and down: to the image at the same place in the newer or older revision (the last
// one where it has fewer); with no image chosen, as left and right.
function stepRevision(delta) {
  var on = document.querySelector('#strip .thumb.on');
  if (!on) return stepImage(delta);
  if (inArchive()) { // no revisions: the row above or below
    var row = rowStep(Array.prototype.slice.call(document.querySelectorAll('#strip .thumb')), on, delta > 0);
    if (!row) return false;
    row.click();
    if (document.activeElement && document.activeElement.closest && document.activeElement.closest('#strip')) row.focus({ preventScroll: true });
    row.scrollIntoView({ block: 'nearest' });
    return true;
  }
  var groups = Array.prototype.slice.call(document.querySelectorAll('#strip .shots:has(.thumb)')); // not those only waiting
  var g = groups.indexOf(on.parentNode), to = groups[g + delta];
  if (g < 0 || !to) return false;
  var thumbs = to.querySelectorAll('.thumb');
  var next = thumbs[Math.min(thumbs.length - 1, Array.prototype.indexOf.call(on.parentNode.querySelectorAll('.thumb'), on))];
  if (!next) return false;
  next.click();
  if (document.activeElement && document.activeElement.closest && document.activeElement.closest('#strip')) next.focus({ preventScroll: true });
  next.scrollIntoView({ block: 'nearest' });
  return true;
}
document.addEventListener('keydown', function (e) {
  if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
  var t = e.target;
  if (t.closest && t.closest('input, textarea, select, [contenteditable], [data-split], [data-chatsplit], [data-srcsplit], [data-hsplit], [data-fsplit]')) return;
  var d = document.getElementById('dlg');
  if (d && d.open) return;
  var delta = { ArrowLeft: -1, ArrowRight: 1 }[e.key], rev = { ArrowUp: -1, ArrowDown: 1 }[e.key];
  if (rev && (revOpen() || againOpen())) return; // they scroll its text
  if (delta && stepImage(delta) || rev && stepRevision(rev)) e.preventDefault();
  // Delete (Backspace is the Mac's Delete key) asks about the marked image;
  // the stage can still be a moment behind it.
  var on = document.querySelector('#strip .thumb.on');
  if ((e.key !== 'Delete' && e.key !== 'Backspace') || e.repeat || e.defaultPrevented || showOn() || !on) return;
  e.preventDefault();
  htmx.ajax('GET', inArchive() ? '/dlg/archive-file/' + on.dataset.id + '/delete' + location.search : '/dlg/images/delete' + (location.search ? location.search + '&' : '?') + 'id=' + on.dataset.image,
    { target: '#dlgbody', swap: 'innerHTML' });
});
// Up and down belong to the column whose item was clicked (or reached with Tab) last: in
// the folders and in the list beside them they go through its items, and left and right
// do nothing. Any other click, also elsewhere in those columns, gives them back to the
// images, above. An item opens when the keys rest on it: one only passed is not opened,
// as that would count its image as seen.
var keyCol = '', keyTo = null, keyTimer = 0;
function keyArea(e) {
  var t = e.target.closest ? e.target : document.body;
  if (t.closest('#menu, dialog')) return; // they belong to the column they came from
  var item = !t.closest('a:is(.own, .total)') && t.closest('.row, .pitem, .setitem'); // the number of new images leads to one
  keyCol = !item ? '' : item.closest('.left') ? '.left' : item.closest('.mid') ? '.mid' : '';
  keyStop();
}
function keyStop() {
  clearTimeout(keyTimer);
  keyTo = null;
  document.querySelectorAll('.keyat').forEach(function (n) { n.classList.remove('keyat'); });
}
document.addEventListener('pointerdown', keyArea, true);
document.addEventListener('keyup', function (e) { if (e.key === 'Tab') keyArea(e); }, true);
document.addEventListener('keydown', function (e) {
  if (!keyCol || !/^Arrow/.test(e.key) || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
  if (big() || covered() || dialogOpen()) return;
  if (e.target.closest('input, textarea, select, [contenteditable], [data-split], [data-chatsplit], [data-srcsplit], [data-hsplit], [data-fsplit]')) return;
  var all = Array.prototype.slice.call(document.querySelectorAll(keyCol + ' :is(.row, .pitem, .setitem)')).filter(function (n) { return !n.hidden; });
  // Left and right fold and unfold a folder, and do not go through the images either: the
  // keys are the column's.
  if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
    e.stopImmediatePropagation();
    if (keyCol === '.left') setFolded(all.find(function (n) { return n.classList.contains(keyTo ? 'keyat' : 'on'); }), e.key === 'ArrowLeft');
    return;
  }
  if (!all.length || !all[0].offsetWidth) return; // nothing there, or a hidden column
  e.preventDefault();
  e.stopImmediatePropagation();
  function link(n) { return n.matches('a') ? n : n.querySelector('a'); }
  var on = all.findIndex(function (n) { return n.classList.contains('on'); });
  // By address: the column may have been refreshed meanwhile.
  var at = keyTo ? all.findIndex(function (n) { return link(n).href === keyTo; }) : on;
  var next = Math.max(0, Math.min(all.length - 1, at < 0 ? 0 : at + (e.key === 'ArrowDown' ? 1 : -1)));
  keyStop();
  all[next].scrollIntoView({ block: 'nearest' });
  if (next === on) return;
  all[next].classList.add('keyat');
  keyTo = link(all[next]).href;
  keyTimer = setTimeout(function () {
    var n = Array.prototype.find.call(document.querySelectorAll(keyCol + ' :is(.row a, a.pitem, a.setitem)'), function (a) { return a.href === keyTo; });
    if (n) n.click();
    else keyStop();
  }, 250);
}, true);
// The marked one is open now, or the page is another.
document.addEventListener('htmx:pushedIntoHistory', keyStop);
// A swipe is a burst of horizontal wheel events followed by momentum events
// that keep coming, slowing down, for a second or more. One swipe = one
// step; after a step the rest of the gesture is ignored until a new one
// starts: after a pause, a change of direction, or when the recent deltas
// are clearly bigger than the ones before (momentum only decays; averaging
// 8 events keeps its jitter from looking like a new swipe). Steps are at
// least 300 ms apart. The selection follows the finger: swipe left goes to
// the image on the left in the strip (newer), right to the older one. A collection and an archive go
// forward, so there the page follows the finger, as in a book: swipe left goes on.
// The pointer position is checked, not the event target: the image under
// the pointer is replaced by each step.
var swipe = { acc: 0, locked: false, last: 0, stepAt: 0, dir: 0, buf: [] };
function mean(a) { return a.reduce(function (s, x) { return s + x; }, 0) / a.length; }
window.addEventListener('wheel', function (e) {
  var st = showOn() ? document.getElementById('show') : document.querySelector('#stage .stage');
  if (!st) return;
  var r = st.getBoundingClientRect();
  if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) return;
  var dx = e.deltaX * (e.deltaMode === 1 ? 16 : 1);
  if (big() && zoom.by > 1 && !showOn() && !e.ctrlKey && !e.target.closest('#imginfo')) { // zoomed in it moves the picture
    e.preventDefault();
    setZoom(zoom.by, zoom.x - dx, zoom.y - e.deltaY * (e.deltaMode === 1 ? 16 : 1));
    return;
  }
  if (Math.abs(dx) <= Math.abs(e.deltaY) || dx === 0) return;
  e.preventDefault(); // no browser back/forward swipe over the image
  var now = performance.now(), dir = dx > 0 ? 1 : -1;
  if (now - swipe.last > 150) { swipe.buf = []; swipe.locked = false; swipe.acc = 0; }
  swipe.last = now;
  swipe.buf.push(Math.abs(dx));
  if (swipe.buf.length > 16) swipe.buf.shift();
  if (swipe.locked && now - swipe.stepAt > 300) {
    var b = swipe.buf;
    if (dir !== swipe.dir || (b.length === 16 && mean(b.slice(8)) > mean(b.slice(0, 8)) * 1.3)) {
      swipe.locked = false;
      swipe.acc = 0;
      swipe.buf = [];
    }
  }
  if (swipe.locked) return;
  if (swipe.acc !== 0 && (swipe.acc > 0) !== (dx > 0)) swipe.acc = 0;
  swipe.acc += dx;
  if (Math.abs(swipe.acc) > 60) {
    swipe.locked = true;
    swipe.stepAt = now;
    swipe.dir = swipe.acc > 0 ? 1 : -1;
    var step = swipe.acc > 0 ? -1 : 1;
    if (document.getElementById('collection') || inArchive()) step = -step;
    (showOn() ? showStep : stepImage)(step);
  }
}, { passive: false, capture: true });

// Moving by keys: what the mouse shows by hovering goes until it moves again, so that only
// the image the keys are on shows its flag.
document.addEventListener('keydown', function (e) {
  if (/^Arrow|^Page|^Home$|^End$/.test(e.key)) document.documentElement.classList.add('bykeys');
}, true);
document.addEventListener('mousemove', function () { document.documentElement.classList.remove('bykeys'); }, { passive: true });

// For those whose fingers type this by themselves. A secret only says something, it never does anything.
var secrets = { ':q': 'Nobody leaves the swamp.', ':wq': 'Already saved. Sloppator never forgets.', ':q!': 'Swearing won\u2019t help.' };
var keysTyped = '', typedAt = 0;
document.addEventListener('keydown', function (e) {
  if (e.key === 'Shift') return;
  var idle = e.timeStamp - typedAt > 4000;
  typedAt = e.timeStamp;
  if (e.metaKey || e.ctrlKey || e.altKey || dialogOpen() || e.target.closest && e.target.closest('input:not([type=range]), textarea, select, [contenteditable]')) { keysTyped = ''; return; }
  if (e.key === 'Enter' && !idle && secrets.hasOwnProperty(keysTyped)) {
    e.preventDefault(); // not a click on what has the focus
    e.stopPropagation();
    toast(secrets[keysTyped], 4000);
  }
  if (e.key === ':') keysTyped = ':';
  else keysTyped = keysTyped && !idle && e.key.length === 1 && keysTyped.length < 4 ? keysTyped + e.key : '';
}, true);
