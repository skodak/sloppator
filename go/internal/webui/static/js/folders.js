// The tree of folders: folding, and the width of its column.

// Folded folders (.folded on their rows) are kept per browser, by id; all others are open.
// The server sends all rows, so folding needs no request, and is put back after each refresh.
var folded = {}, foldPath = '';
try { (localStorage.getItem('mig.folded') || '').split(',').forEach(function (id) { if (id) folded[id] = true; }); } catch (_) {}
function foldRows() { return Array.prototype.slice.call(document.querySelectorAll('#folders .row')); }
function canFold(row) { return !!row && !!row.querySelector('[data-fold]'); }
// The folders above the open one, from the inside out.
function foldParents() {
  var rows = foldRows(), at = rows.find(function (r) { return r.classList.contains('on'); }), out = [];
  while (at) {
    var up = at.dataset.parent;
    at = rows.find(function (r) { return r.dataset.id === up; });
    if (at) out.push(at.dataset.id);
  }
  return out;
}
function syncFolded() {
  var rows = foldRows(), shut = {};
  if (!rows.length) return;
  // Opening a folder, or moving the open one, unfolds what it is in; after that the user may
  // fold it again.
  var on = rows.find(function (r) { return r.classList.contains('on'); }), up = foldParents();
  var path = on ? [on.dataset.id].concat(up).join() : '';
  if (path && path !== foldPath && up.some(function (id) { return folded[id]; })) {
    up.forEach(function (id) { delete folded[id]; });
    keepFolded();
  }
  if (path) foldPath = path;
  if (on) visited(on.dataset.id);
  rows.forEach(function (r) { // parents come before what is in them
    var id = r.dataset.id, b = r.querySelector('[data-fold]'), f = !!b && !!folded[id];
    r.hidden = !!shut[r.dataset.parent];
    if (f || r.hidden) shut[id] = true;
    r.classList.toggle('folded', f);
    if (!b) return;
    b.setAttribute('aria-expanded', String(!f));
    b.title = f ? 'Expand (→)' : 'Collapse (←)';
  });
  var n = newIsOpen() && rows.find(function (r) { return r.dataset.id === newFolder().elements.parent.value; });
  if (n && (n.hidden || n.classList.contains('folded'))) closeNewFolder(); // folded away
}
// The folders opened last, newest first, per browser: "New prompt from this" in the chats
// offers them (chats.js).
function visitedFolders() {
  try { return (localStorage.getItem('mig.visited') || '').split(',').filter(Boolean); } catch (_) { return []; }
}
function visited(id) {
  var was = visitedFolders();
  if (was[0] === id) return;
  try { localStorage.setItem('mig.visited', [id].concat(was.filter(function (x) { return x !== id; })).slice(0, 12).join()); } catch (_) {}
}
// The names from the top level down to a folder.
function folderNames(row) {
  var names = [], rows = foldRows(), at = function (id) { return rows.find(function (r) { return r.dataset.id === id; }); };
  for (; row; row = at(row.dataset.parent)) names.unshift(row.querySelector('.n').textContent);
  return names;
}
function keepFolded() {
  var ids = foldRows().filter(canFold).map(function (r) { return r.dataset.id; }).filter(function (id) { return folded[id]; });
  folded = {};
  ids.forEach(function (id) { folded[id] = true; });
  try { localStorage.setItem('mig.folded', ids.join()); } catch (_) {}
}
function setFolded(row, on) {
  if (!canFold(row)) return;
  if (on) folded[row.dataset.id] = true; else delete folded[row.dataset.id];
  keepFolded();
  syncFolded();
}
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-fold]'), all = e.target.closest('[data-foldall]');
  if (b) setFolded(b.closest('.row'), b.getAttribute('aria-expanded') === 'true');
  if (!all) return;
  folded = {};
  // All of them, also what the open one is in: who does this wants to go somewhere else.
  if (all.dataset.foldall === '1') foldRows().filter(canFold).forEach(function (r) { folded[r.dataset.id] = true; });
  keepFolded();
  syncFolded();
  showSelected();
});
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncFolded); });
// A name that is cut off shows whole when pointed at.
document.addEventListener('mouseover', function (e) {
  var n = e.target.closest && e.target.closest('#folders .n');
  if (n) n.title = n.scrollWidth > n.clientWidth ? n.textContent : '';
});

// The divider at the right of the column (--foldw on <html>, kept per browser). The CSS of
// .app keeps the least widths.
function setFoldw(px) {
  var root = document.documentElement, mid = document.querySelector('.mid');
  var most = document.querySelector('.app').clientWidth - 596 - (mid ? mid.offsetWidth : 0); // as in the CSS
  px = px == null ? 200 : Math.round(Math.max(200, Math.min(most, px)));
  if (px === 200) root.style.removeProperty('--foldw');
  else root.style.setProperty('--foldw', px + 'px');
  try { if (px === 200) localStorage.removeItem('mig.foldw'); else localStorage.setItem('mig.foldw', String(px)); } catch (_) {}
  syncStripw();
  widthChanged();
}
try { var foldw0 = +localStorage.getItem('mig.foldw'); if (foldw0) document.documentElement.style.setProperty('--foldw', foldw0 + 'px'); } catch (_) {}
document.addEventListener('pointerdown', function (e) {
  var sp = e.target.closest && e.target.closest('[data-fsplit]');
  if (!sp || e.button !== 0) return;
  e.preventDefault();
  var off = document.querySelector('.left').offsetWidth - e.clientX, from = e.clientX, moved = false;
  sp.classList.add('dragging');
  sp.setPointerCapture(e.pointerId);
  function move(ev) {
    if (!moved && Math.abs(ev.clientX - from) < 3) return; // a click, or half of a double one
    moved = true;
    setFoldw(ev.clientX + off);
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
document.addEventListener('dblclick', function (e) { if (e.target.closest && e.target.closest('[data-fsplit]')) setFoldw(null); });
document.addEventListener('keydown', function (e) {
  if (!e.target.matches || !e.target.matches('[data-fsplit]') || e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
  e.preventDefault();
  setFoldw(document.querySelector('.left').offsetWidth + (e.key === 'ArrowRight' ? 40 : -40));
});

// "Add folder" on the page of all folders opens a field where the new one will be: after the last
// one, or after the last one in the folder whose ⋮ menu it was. As it is among the folders then,
// they are not refreshed until it is closed: that would take away what is typed.
var newShow = null; // the folder just added, to scroll to
function newFolder() { return document.getElementById('newfolder'); }
function newIsOpen() { var f = newFolder(); return !!f && !f.hidden; }
function closeNewFolder() {
  var f = newFolder(), had = f.contains(document.activeElement);
  f.hidden = true;
  f.reset();
  document.getElementById('newfoldererr').textContent = '';
  document.getElementById('folders').before(f);
  regionDone('folders');
  if (had) document.querySelector('#treepage .top [data-addfolder]').focus({ preventScroll: true });
}
document.addEventListener('htmx:beforeRequest', function (e) {
  if (e.detail.elt.id !== 'folders' || !newIsOpen()) return;
  e.preventDefault();
  missed.folders = true;
});
document.addEventListener('htmx:beforeSwap', function (e) { // asked for before it was opened
  if (e.detail.target.id !== 'folders' || !newIsOpen()) return;
  e.detail.shouldSwap = false;
  missed.folders = true;
});
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-addfolder]');
  if (e.target.closest('[data-newcancel]')) closeNewFolder();
  if (b) openNewFolder(b.dataset.addfolder);
});
function openNewFolder(id) {
  var f = newFolder(), rows = foldRows(), row = rows.find(function (r) { return r.dataset.id === id; }), last = row, inside = {};
  if (row) {
    setFolded(row, false);
    inside[id] = true;
    rows.forEach(function (r) { if (inside[r.dataset.parent]) { inside[r.dataset.id] = true; last = r; } }); // parents come first
  }
  f.elements.parent.value = id;
  f.className = row ? 'd' + Math.min(8, +/\bd(\d+)/.exec(row.className)[1] + 1) : '';
  f.hidden = false;
  if (last) last.after(f); else document.getElementById('folders').append(f);
  setTimeout(function () { // the menu gives the focus back first
    f.elements.name.focus({ preventScroll: true });
    f.scrollIntoView({ block: 'nearest' });
  });
}
// Added: what it is in unfolds, and it shows for a moment which one it is.
document.addEventListener('mig:newfolder', function (e) {
  closeNewFolder();
  delete folded[e.detail.parent];
  keepFolded();
  newShow = e.detail.id;
  showNewFolder(); // the refresh can have been faster
});
function showNewFolder() {
  var row = newShow && foldRows().find(function (r) { return r.dataset.id === newShow; });
  if (!row) return;
  newShow = null;
  syncFolded();
  row.classList.add('justadded');
  row.scrollIntoView({ block: 'nearest' });
}
document.addEventListener('htmx:afterSettle', showNewFolder);
// Nothing typed and gone elsewhere: the button is back.
document.addEventListener('focusout', function (e) {
  var f = e.target.closest && e.target.closest('#newfolder');
  if (f && e.relatedTarget && !f.contains(e.relatedTarget) && !f.elements.name.value) closeNewFolder();
});
document.addEventListener('input', function (e) { if (e.target.id === 'newfoldername') document.getElementById('newfoldererr').textContent = ''; });
