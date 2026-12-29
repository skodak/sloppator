// The history: selecting, flags, scrolling, and showing an image from it.

// Selecting (.selecting on <html>, the button in the heading of the history): a click on
// a thumbnail picks it, for the actions in the row that opens there, instead of showing
// it. The picks live here, by image id in the order of the clicks, which a collection
// keeps, and are put back on the strip after each refresh (new images arriving redraw it).
var picking = { ids: [], last: null, before: [], page: '' };
function selecting() { return document.documentElement.classList.contains('selecting'); }
function promptNow() { return new URLSearchParams(location.search).get('prompt') || ''; }
// Where the picks belong: a prompt, or an archive.
function pickPage() { return promptNow() || 'a' + (new URLSearchParams(location.search).get('archive') || ''); }
function setSelecting(on) {
  if (on && !document.querySelector('#strip .thumb')) return;
  if (on) setStitching('');
  document.documentElement.classList.toggle('selecting', on);
  picking.page = pickPage();
  clearPicks();
}
// The images that All, Invert and a revision's heading pick, oldest first, as a story
// is made, or all items of an archive in their order.
function pickable(within) {
  if (forward()) return thumbs().map(function (t) { return t.dataset.image; });
  // Of a prompt with parts only the active one: nothing of the others goes by accident.
  return Array.prototype.slice.call((within || document.querySelector('#strip .histpart.on') || document.getElementById('strip')).querySelectorAll('.thumb')).map(function (t) { return t.dataset.image; }).reverse();
}
function syncPicking() {
  var strip = document.getElementById('strip');
  if (selecting() && (!strip || !strip.querySelector('.thumb') || picking.page && picking.page !== pickPage())) { setSelecting(false); return; }
  if (!strip) return;
  picking.page = picking.page || pickPage();
  var on = selecting(), all = {}, n;
  strip.querySelectorAll('.thumb').forEach(function (t) { all[t.dataset.image] = t; });
  picking.ids = picking.ids.filter(function (id) { return all[id]; }); // forget images that went
  Object.keys(all).forEach(function (id) {
    var i = picking.ids.indexOf(id);
    all[id].classList.toggle('picked', i >= 0);
    all[id].dataset.n = i < 0 ? '' : i + 1;
  });
  strip.querySelectorAll('.rev').forEach(function (v) {
    if (v.dataset.title === undefined) v.dataset.title = v.title;
    v.title = !on ? v.dataset.title : 'Pick all images of this revision';
  });
  var b = strip.querySelector('[data-select]');
  if (!b) return;
  b.setAttribute('aria-pressed', String(on));
  b.title = on ? 'Stop selecting (Esc)' : inArchive() ? 'Select items, to copy or delete many at once, or to make a video from them' : 'Select images, to delete, flag or collect many at once, or to make a video from them';
  n = picking.ids.length;
  strip.querySelector('.seln b').textContent = n;
  strip.querySelectorAll('.selacts button').forEach(function (x) { x.disabled = !n; });
  var film = strip.querySelector('[data-selvideo]'), flag = strip.querySelector('[data-selflag]'), image = strip.querySelector('[data-selimage]');
  if (film) film.disabled = !picking.ids.some(function (id) { return !all[id].dataset.film && !('sound' in all[id].dataset); }); // the others are left out
  if (image) image.disabled = !picking.ids.some(function (id) { return !('sound' in all[id].dataset); });
  if (flag) flag.setAttribute('aria-pressed', String(n > 0 && picking.ids.every(function (id) { return all[id].querySelector('.flag.on'); })));
}
function clearPicks() { picking.ids = []; picking.last = null; syncPicking(); }
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, function () { if (selecting()) syncPicking(); }); });
document.addEventListener('htmx:afterSettle', function (e) {
  if (e.detail.target && e.detail.target.id === 'strip') syncPicking();
});
// A refreshed strip stays scrolled where it was.
var stripTop = 0;
document.addEventListener('htmx:beforeSwap', function (e) {
  if (e.detail.target && e.detail.target.id === 'strip') stripTop = e.detail.target.scrollTop;
});
document.addEventListener('htmx:afterSwap', function (e) {
  if (!e.detail.target || e.detail.target.id !== 'strip') return;
  syncPicking();
  syncSizes();
  document.getElementById('strip').scrollTop = stripTop;
});
// A newly chosen image is scrolled into view in the history: a prompt's tile opens its
// oldest new image, which may be far down. Its own refresh, or a click in it, moves nothing.
var thumbWas = null;
function onThumb() { var on = document.querySelector('#strip .thumb.on'); return on && on.dataset.image; }
function showThumb() {
  var on = document.querySelector('#strip .thumb.on');
  if (on && on.dataset.image !== thumbWas) on.scrollIntoView({ block: 'center' });
}
document.addEventListener('htmx:beforeSwap', function () { thumbWas = onThumb(); });
document.addEventListener('htmx:afterSettle', function (e) {
  if (!e.detail.target || e.detail.target.id !== 'strip') showThumb();
});
document.addEventListener('DOMContentLoaded', showThumb);
document.addEventListener('htmx:historyRestore', function () { thumbWas = null; showThumb(); });
// The folders and prompts too, also when a click replaces the whole page. A new
// selection is scrolled into view; a mere refresh moves nothing.
var colWas = {}, colAt = {}; // colAt: where each column was left, for Back, which brings a new one
function eachCol(f) {
  ['folders', 'prompts'].forEach(function (id) {
    var c = document.getElementById(id);
    if (c) f(id, c, c.querySelector('.row.on, .pitem.on'));
  });
}
function colName(c) { return c.id + ((c.querySelector('.pitem') || c).dataset.folder || ''); }
document.addEventListener('scroll', function (e) {
  if (e.target.id === 'prompts' || e.target.id === 'folders') colAt[colName(e.target)] = e.target.scrollTop;
}, true);
function showSelected() {
  eachCol(function (id, c, on) { c.scrollTop = colAt[colName(c)] || c.scrollTop; if (on) on.scrollIntoView({ block: 'nearest' }); });
  showFresh();
}
// A folder opened without a prompt shows its first one with fresh drips.
function showFresh() {
  var c = document.getElementById('prompts'), s = c && !c.querySelector('.pitem.on') && c.querySelector('.ptile .splash');
  if (!s) return;
  var item = s.closest('.pitem');
  if (item.getBoundingClientRect().bottom > c.getBoundingClientRect().bottom || item.offsetTop < c.scrollTop) item.scrollIntoView({ block: 'center' });
}
// It is held there while tiles above it still get their size, until the user does something: Safari
// has no scroll anchoring.
var colHeld = [];
function holdCols() {
  colHeld.forEach(function (h) {
    var first = h.col.querySelector('.row, .pitem'), fade = 44; // --fade of app.css
    h.col.scrollTop = h.on.getBoundingClientRect().top - first.getBoundingClientRect().top - fade;
  });
}
['wheel', 'touchstart', 'pointerdown', 'keydown', 'htmx:beforeSwap'].forEach(function (type) {
  document.addEventListener(type, function () { colHeld = []; }, { capture: true, passive: true });
});
document.addEventListener('htmx:beforeSwap', function () {
  colWas = { folders: null, prompts: null }; // null: not on the page, or hidden. afterSwap comes once for each new element, so later ones find nothing
  eachCol(function (id, c, on) {
    if (c.clientHeight) colWas[id] = { col: c, top: c.scrollTop, on: on && on.dataset.kind + on.dataset.id, folder: (c.querySelector('.pitem') || c).dataset.folder };
  });
});
document.addEventListener('htmx:afterSwap', function (e) {
  eachCol(function (id, c, on) {
    var was = colWas[id];
    // From a page without this column, as all of a folder: to the top, just below the fade.
    if (was === null && on) { colHeld.push({ col: c, on: on }); holdCols(); }
    if (!was || was.col === c) return;
    var item = c.querySelector('.pitem');
    // Prompts of another folder start at the top.
    if (!item || item.dataset.folder === was.folder) c.scrollTop = was.top;
    if (on && on.dataset.kind + on.dataset.id !== was.on) on.scrollIntoView({ block: 'nearest' });
  });
  colWas = {};
  if (e.detail.target === document.body) showFresh();
});
document.addEventListener('DOMContentLoaded', showSelected);
document.addEventListener('htmx:historyRestore', showSelected);
// The halves of a collection's page stay where they were, also when the whole page
// comes anew with another prompt beside it.
var paneWas = {}, paneShow = null; // paneShow: the image just added to the collection, to scroll to
function eachPane(f) {
  ['collection', 'source'].forEach(function (id) {
    var c = document.getElementById(id);
    if (c) f(id, c, c.dataset.collection || c.dataset.from);
  });
  var page = document.getElementById('folderpage'); // all of a folder
  if (page) f('folderpage', page.querySelector('.plist'), page.dataset.folder);
}
document.addEventListener('htmx:beforeSwap', function () {
  paneWas = {};
  eachPane(function (id, c, what) { paneWas[id] = { el: c, what: what, top: c.scrollTop }; });
});
document.addEventListener('htmx:afterSwap', function () {
  eachPane(function (id, c, what) {
    var was = paneWas[id];
    if (was && was.el !== c && was.what === what) c.scrollTop = was.top;
  });
  paneWas = {};
  var added = paneShow && document.getElementById('page-' + paneShow);
  if (added) { added.scrollIntoView({ block: 'nearest' }); paneShow = null; }
});
// A column fades out at the ends where it goes on (app.css): fully once a fade's height is hidden there.
var COLS = '.col.folders, .col.prompts, .col.strip';
function fadeCol(c) {
  var part = function (px) { return String(Math.max(0, Math.min(1, px / 44)).toFixed(2)); };
  c.style.setProperty('--up', part(c.scrollTop));
  c.style.setProperty('--down', part(c.scrollHeight - c.clientHeight - c.scrollTop - 1));
}
// Also when what is in it grows, folds or is replaced: told before that is drawn.
function fadeCols() { document.querySelectorAll(COLS).forEach(fadeCol); }
var colSize = new ResizeObserver(function () { holdCols(); fadeCols(); });
function watchCols() {
  colSize.disconnect();
  document.querySelectorAll(COLS).forEach(function (c) {
    colSize.observe(c);
    Array.prototype.forEach.call(c.children, function (x) { colSize.observe(x); });
  });
}
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:oobAfterSwap', 'htmx:historyRestore'].forEach(function (t) { document.addEventListener(t, watchCols); });
document.addEventListener('htmx:afterSettle', fadeCols); // which has just put back the style as it came
document.addEventListener('scroll', function (e) { if (e.target.matches && e.target.matches(COLS)) fadeCol(e.target); }, { capture: true, passive: true });
// The height of the strip's heading: what sticks below it needs to know.
var headSize = new ResizeObserver(function (es) {
  document.documentElement.style.setProperty('--striph', es[es.length - 1].target.offsetHeight + 'px');
});
// And what sticks over the history: the running image and the cancel buttons.
var topSize = new ResizeObserver(function (es) {
  document.documentElement.style.setProperty('--pjtoph', es[es.length - 1].target.offsetHeight + 'px');
});
function watchHead() {
  var h = document.querySelector('#strip .striphead'), t = document.querySelector('#strip .pjtop');
  headSize.disconnect();
  topSize.disconnect();
  if (h) headSize.observe(h);
  if (t) topSize.observe(t);
}

document.addEventListener('DOMContentLoaded', watchHead);
document.addEventListener('htmx:afterSwap', function (e) {
  if (e.detail.target && e.detail.target.contains && (e.detail.target.id === 'strip' || !e.detail.target.isConnected || e.detail.target.querySelector('#strip'))) watchHead();
});
document.addEventListener('mig:seldone', clearPicks);
// Capture phase: a click that picks must not reach htmx, which would show the image. One
// made by the arrow keys does: they show the images also while selecting.
document.addEventListener('click', function (e) {
  if (!selecting() || !e.isTrusted || !e.target.closest) return;
  var a = e.target.closest('#strip .thumb'), v = e.target.closest('#strip .revwrap .rev');
  if (!a && !v || e.target.closest('[data-flag], [data-info]')) return; // nor the flag nor the bar is a pick
  e.preventDefault();
  e.stopPropagation();
  if (e.detail === 1) picking.before = picking.ids.slice();
  if (a) pick(a, e.shiftKey);
  else pickRevision(v.closest('.revwrap'));
}, true);
// All images of a revision, or none of them when all are picked.
function pickRevision(w) {
  var shots = w.nextElementSibling;
  if (!shots || !shots.matches('.shots')) return;
  var ids = pickable(shots), had = ids.every(function (id) { return picking.ids.indexOf(id) >= 0; });
  picking.ids = picking.ids.filter(function (id) { return !had || ids.indexOf(id) < 0; });
  if (!had) ids.forEach(function (id) { if (picking.ids.indexOf(id) < 0) picking.ids.push(id); });
  syncPicking();
}
// pick toggles one image; with range, everything from the last one picked.
function pick(a, range) {
  var id = a.dataset.image, i = picking.ids.indexOf(id);
  var all = thumbs().map(function (t) { return t.dataset.image; });
  var from = range ? all.indexOf(picking.last) : -1;
  if (from >= 0) {
    var to = all.indexOf(id);
    // Numbered from the one clicked before to this one, so backwards is a countdown.
    var some = all.slice(Math.min(from, to), Math.max(from, to) + 1);
    (to < from ? some.reverse() : some).forEach(function (x) {
      if (picking.ids.indexOf(x) < 0) picking.ids.push(x);
    });
  } else if (i >= 0) picking.ids.splice(i, 1);
  else picking.ids.push(id);
  picking.last = id;
  syncPicking();
}
// The images of the history, the items of an archive, or the images of the collection shown instead.
function thumbs() { return Array.prototype.slice.call(document.querySelectorAll('#strip .thumb, #collection .ctile, #flagged .ctile')); }
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-select], [data-seldone], [data-selall], [data-selinvert], .selacts button');
  if (!b) return;
  if (b.matches('[data-select]')) setSelecting(!selecting());
  else if (b.matches('[data-seldone]')) setSelecting(false);
  else if (b.matches('[data-selall]')) { picking.ids = pickable(); syncPicking(); }
  else if (b.matches('[data-selinvert]')) {
    picking.ids = pickable().filter(function (id) { return picking.ids.indexOf(id) < 0; });
    syncPicking();
  } else if (!picking.ids.length) return;
  else if (b.matches('[data-selflag]')) flagPicks(b.getAttribute('aria-pressed') !== 'true');
  else htmx.ajax('GET', b.dataset.selact + (location.search ? location.search + '&' : '?') + picking.ids.map(function (id) { return id[0] === 'a' ? 'file=' + id.slice(1) : 'id=' + id; }).join('&'),
    { target: b.matches('[data-seldelete]') ? '#dlgbody' : '#side', swap: 'innerHTML' });
});
// Flags all picks in their order, or takes the flags off when all have one.
function flagPicks(on) {
  var ids = picking.ids.filter(function (id) { return document.querySelector('#strip [data-flag="' + id + '"]'); });
  fetch('/flags/set', {
    method: 'POST', credentials: 'same-origin',
    headers: { 'X-CSRF-Token': document.body.dataset.csrf },
    body: new URLSearchParams(ids.map(function (id) { return ['id', id]; }).concat([['on', on ? '1' : '0']]))
  }).then(function (r) {
    return r.text().then(function (t) {
      toast(t.trim() || 'Marking failed');
      if (!r.ok) return;
      ids.forEach(function (id) { showFlag(id, on); });
      clearPicks();
    });
  }, function () { toast('sloppator is not reachable.'); });
}
// Space picks the image shown, also while it is big; Delete is for the picks, if there are any.
document.addEventListener('keydown', function (e) {
  if (!selecting() || e.metaKey || e.ctrlKey || e.altKey || dialogOpen()) return;
  if (e.target.closest('input, textarea, select, button, [contenteditable]')) return;
  if (e.key === ' ') {
    var on = document.querySelector('#strip .thumb.on');
    e.preventDefault();
    if (on && !e.repeat) pick(on, e.shiftKey);
  } else if ((e.key === 'Delete' || e.key === 'Backspace') && picking.ids.length) {
    e.preventDefault();
    if (!e.repeat) document.querySelector('#strip [data-seldelete]').click();
  }
});
// + and - change the size of the thumbnails, where nothing is typed; while the picture is
// big they zoom it, and 0 fits it.
document.addEventListener('keydown', function (e) {
  if (e.key !== '+' && e.key !== '=' && e.key !== '-' && !(e.key === '0' && big()) || e.metaKey || e.ctrlKey || e.altKey) return;
  if (!document.querySelector('#strip .thumb') || dialogOpen()) return;
  if (e.target.closest('input, textarea, select, [contenteditable]')) return;
  e.preventDefault();
  if (big()) stepZoom(e.key === '0' ? 'fit' : e.key === '-' ? 'out' : 'in');
  else stepTiles(e.key === '-' ? -1 : 1);
});

// A click on an image shows it; one more, slow or fast, on the image shown makes the stage
// big (below), or small again. A double click on it counts as one, and does not go there
// and back. Only clicks close together are one: the browser goes on counting them (e.detail)
// for as long as the system's double click takes, or longer with every impatient click. An image that is hidden, or behind a panel, is not shown yet.
// While selecting a click picks, so there a double click does it, and leaves the picks as they were.
var wasShown = false; // before the first click
var tapped = -1e9; // when that was
document.addEventListener('click', function (e) {
  var t = e.target.closest && e.target.closest('#strip .thumb');
  if (!t || !e.isTrusted || !e.detail || e.target.closest('[data-flag], [data-info]')) return;
  if (!selecting() && !stitching() && soundClick(e, t)) return;
  var fresh = e.detail === 1 || e.timeStamp - tapped >= 600; // not the rest of a double click
  if (fresh) {
    tapped = e.timeStamp;
    wasShown = t.classList.contains('on') && (big() || !covered());
  }
  if (selecting() || stitching() || !wasShown || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  e.stopPropagation();
  if (!fresh) return;
  seeShown();
  setBig(!big());
}, true);
document.addEventListener('dblclick', function (e) {
  var t = e.target.closest('#strip .thumb');
  if (!t || stitching() || e.target.closest('[data-flag], [data-info]')) return;
  if (selecting()) {
    picking.ids = picking.before;
    syncPicking();
    t.click();
    setBig(!(big() && wasShown));
  } else if (!wasShown && !('sound' in t.dataset)) setBig(true);
});

// The image above or below t: the nearest column in the next row that way.
function rowStep(all, t, down) {
  var r = t.getBoundingClientRect(), best = null, row = null;
  (down ? all.slice(all.indexOf(t) + 1) : all.slice(0, all.indexOf(t)).reverse()).some(function (x) {
    var q = x.getBoundingClientRect();
    if (Math.abs(q.top - r.top) < 2) return false;
    if (row === null) row = q.top;
    if (Math.abs(q.top - row) > 2) return true;
    if (!best || Math.abs(q.left - r.left) < Math.abs(best.getBoundingClientRect().left - r.left)) best = x;
    return false;
  });
  return best;
}
// toStage marks the tile whose image comes to the stage, of the history or of the source media.
function toStage(a) {
  document.querySelectorAll(':is(.strip, .sources) .thumb.on').forEach(function (x) { x.classList.remove('on'); });
  a.classList.add('on');
  setFullPage(false);
  closeAgain();
  closeSide();
  // ...so the page of a revision over it closes; the link's URL already leaves it out.
  if (revOpen()) { document.getElementById('diff').innerHTML = ''; syncRev(); }
}
// Film strip: an image click swaps only the stage, so mark it here. Showing
// the image marks it seen on the server, so its "new" dot goes too.
document.addEventListener('click', function (e) {
  var a = e.target.closest('.strip .thumb');
  if (!a) return;
  toStage(a);
  var dot = a.querySelector('.slopdrip');
  if (dot) dot.remove();
});

// Generate (and "Request edit") shows its result by itself, as a click on it in the history would,
// when it was the only image in the queue and the user has done nothing since.
// Any input ends the waiting; moving the mouse, or a modifier key alone
// (switching windows), does not.
var acts = 0, actsAtGo = 0, awaited = null; // {job, image}
['pointerdown', 'keydown', 'wheel', 'input', 'paste', 'drop'].forEach(function (type) {
  document.addEventListener(type, function (e) {
    if (!e.isTrusted || /^(Shift|Control|Alt|Meta)$/.test(e.key || '')) return;
    acts++;
    awaited = null;
  }, { capture: true, passive: true });
});
document.addEventListener('htmx:beforeRequest', function (e) {
  if (e.detail.elt.id === 'genbtn') { actsAtGo = acts; awaited = null; }
});
document.addEventListener('mig:await', function (e) {
  if (acts !== actsAtGo) return;
  awaited = { job: e.detail.job, image: null };
  askAwaited();
});
document.addEventListener('mig:queue', askAwaited, true); // it does not bubble
function askAwaited() {
  var a = awaited;
  if (!a || a.image) return;
  fetch('/jobs/' + a.job + '/result', { credentials: 'same-origin' }).then(function (r) {
    if (r.status === 202 || a !== awaited) return;
    if (r.status !== 200) { awaited = null; return; }
    return r.text().then(function (id) {
      if (a === awaited) { a.image = id; showAwaited(); }
    });
  }).catch(function () {}); // the next queue event asks again
}
// The history must have the image and not be about to be replaced.
function showAwaited() {
  if (!awaited || !awaited.image || loading.strip || loading.stage) return;
  var t = document.querySelector('#strip .thumb[data-image="' + awaited.image + '"]');
  if (!t) return;
  awaited = null;
  if (filmPlays()) return; // who listens or watches is doing something
  t.click();
}
document.addEventListener('htmx:afterSettle', function () { setTimeout(showAwaited, 0); });

// The flag in the top right corner of an image (or F on the selected one) puts it on
// the Flagged page, or takes it off. It acts before the image's own click, which would
// open it.
function showFlag(id, on) {
  document.querySelectorAll('[data-flag="' + id + '"]').forEach(function (x) {
    x.classList.toggle('on', on);
    x.setAttribute('aria-checked', String(on));
    var drip = on && x.closest('.thumb') && x.closest('.thumb').querySelector('.slopdrip');
    if (drip) drip.remove(); // flagging it is looking at it
  });
}
function toggleFlag(m) {
  var id = m.dataset.flag;
  fetch('/images/' + id + '/flag', {
    method: 'POST', credentials: 'same-origin',
    headers: { 'X-CSRF-Token': document.body.dataset.csrf }
  }).then(function (r) {
    return r.text().then(function (t) {
      if (!r.ok) { toast(t.trim() || 'Marking failed'); return; }
      showFlag(id, t === '1');
      if (selecting()) syncPicking();
    });
  }, function () { toast('sloppator is not reachable.'); });
}
document.addEventListener('click', function (e) {
  var m = e.target.closest && e.target.closest('[data-flag]');
  if (!m) return;
  e.preventDefault();
  e.stopPropagation();
  toggleFlag(m);
}, true);
document.addEventListener('keydown', function (e) {
  if (e.key !== 'f' && e.key !== 'F' || e.metaKey || e.ctrlKey || e.altKey || e.repeat) return;
  var t = e.target;
  if (t.closest && t.closest('input, textarea, select, [contenteditable]')) return;
  var d = document.getElementById('dlg');
  if (d && d.open) return;
  var cur = document.querySelector('#strip .thumb.on');
  var m = cur && cur.querySelector('[data-flag]');
  if (m) { e.preventDefault(); toggleFlag(m); }
});
