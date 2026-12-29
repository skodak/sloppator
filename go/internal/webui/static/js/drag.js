// Drag and drop. Folders: drop on a folder's top or bottom quarter to put it
// before or after, on the middle to move it inside; on the Folders heading
// for the top level. Prompts and collections: drop on another to reorder, on a
// folder to move it there. The images of a collection (cimage): on each other;
// those of the prompt beside it (simage): among them. The pictures of an archive
// (aimage), at the right: on each other. The source media of a prompt (source): on each other, and the images of
// its history and of the slop pit (himage) among them, as copies, or on the middle of one, to replace it, or to fill an empty place.
// A part (part) goes by its handle, among the parts.
// The server is told the new parent and the index among the
// new siblings; the event stream refreshes the columns.
var drag = null;
function post(url, values) {
  var body = new URLSearchParams(values);
  return fetch(url, {
    method: 'POST', body: body, credentials: 'same-origin',
    headers: { 'X-CSRF-Token': document.body.dataset.csrf }
  }).then(function (r) {
    if (!r.ok) return r.text().then(function (t) { toast(t.trim() || 'Move failed'); });
  }, function () { toast('sloppator is not reachable.'); });
}
function clearDrop() {
  document.querySelectorAll('.drop-before,.drop-after,.drop-into,.drop-v').forEach(function (x) {
    x.classList.remove('drop-before', 'drop-after', 'drop-into', 'drop-v');
  });
}
// zone is where on target the pointer is: before | after | into.
function isPage(kind) { return kind === 'cimage' || kind === 'simage' || kind === 'fimage' || kind === 'aimage' || toSources(kind); }
function toSources(kind) { return kind === 'source' || kind === 'himage'; }
// The tiles the dragged one is dropped among: the flagged images, the archive, or the collection.
function pageBoxID() { return !drag ? 'collection' : drag.kind === 'fimage' ? 'flagged' : drag.kind === 'aimage' ? 'strip' : toSources(drag.kind) ? 'sources' : 'collection'; }
function pageTiles(box) { return Array.prototype.slice.call(box.querySelectorAll('.ctile, .thumb')); }
function pageBox() { return document.getElementById(pageBoxID()); }
function isItem(kind) { return kind === 'prompt' || kind === 'collection' || kind === 'archive'; }
// inMiddle: what is dropped there goes into the place of a source. An empty one is hit easier, as it waits for that.
function inMiddle(e, t) {
  var r = t.getBoundingClientRect();
  return e.clientY >= r.top && e.clientY <= r.bottom && Math.abs(e.clientX - r.left - r.width / 2) < r.width * (t.hasAttribute('data-empty') ? 0.35 : 0.25);
}
function zone(e, target, kind) {
  var r = target.getBoundingClientRect(), y = (e.clientY - r.top) / r.height;
  if (kind === 'part') return y < 0.5 ? 'before' : 'after';
  if (target.id === 'collection' || target.id === 'sources') return 'into'; // the first one
  if (kind === 'himage' && inMiddle(e, target)) return 'into'; // the word on it says what happens (.drop-into)
  if (isPage(kind) && oneColumn()) return y < 0.5 ? 'before' : 'after';
  if (isPage(kind)) return e.clientX < r.left + r.width / 2 || e.clientY < r.top ? 'before' : 'after';
  if (target.dataset.drop === 'top') return 'into';
  if (isItem(target.dataset.kind) && target.closest('#folderpage')) return e.clientX < r.left + r.width / 2 ? 'before' : 'after';
  if (isItem(target.dataset.kind)) return y < 0.5 ? 'before' : 'after';
  if (isItem(kind)) return 'into'; // onto a folder
  return y < 0.25 ? 'before' : y > 0.75 ? 'after' : 'into';
}
function dropTarget(e) {
  if (!drag) return null;
  if (isPage(drag.kind)) return pageTarget(e);
  if (drag.kind === 'part') return partTarget(e);
  var t = e.target.closest('[data-kind], [data-drop]'), page = !t && isItem(drag.kind) && e.target.closest('#folderpage .plist');
  if (page) t = nearest(Array.prototype.slice.call(page.querySelectorAll('.pitem')), e);
  if (!t || t === drag.el) return null;
  if (drag.kind === 'folder' && t.closest('.shelf')) t = t.closest('.row');
  if (t === drag.el || drag.kind === 'folder' && isItem(t.dataset.kind)) return null;
  if (isPage(t.dataset.kind)) return null;
  if (isItem(drag.kind) && t.closest('.shelf')) t = t.closest('.row'); // into that folder
  if (isItem(drag.kind) && t.dataset.drop === 'top') return null;
  return t;
}
// partTarget: the part under the pointer, below them the last. The dragged one is known by its id, as the history may be new meanwhile.
function partTarget(e) {
  if (!e.target.closest('#strip')) return null;
  var t = nearest(Array.prototype.slice.call(document.querySelectorAll('#strip .histpart')), e);
  return !t || t.dataset.part === drag.id ? null : t;
}
// oneColumn: the images of the collection are under each other, so they are dropped
// above or below one, not beside it.
function oneColumn() {
  var box = pageBox(), all = box ? pageTiles(box) : [];
  return all.length > 0 && all.every(function (x) { return x.offsetLeft === all[0].offsetLeft; }) &&
    all[0].offsetWidth * 2 > (box.classList.contains('ctiles') ? box : box.querySelector('.ctiles, .shots')).clientWidth;
}
// pageTarget: the image of the collection under the pointer, or beside a gap the
// nearest one; below them all the last. An empty collection itself.
function pageTarget(e) {
  var c = e.target.closest('#' + pageBoxID());
  if (!c || drag.kind !== 'fimage' && !c.dataset.collection && !c.dataset.archive && !c.dataset.sources) return null;
  var all = pageTiles(c);
  if (!all.length) return c;
  var t = e.target.closest('.ctile, .thumb') || nearest(all, e);
  return t === drag.el ? null : t;
}
// nearest: beside a gap the tile next to it, below them all the last.
function nearest(all, e) {
  var t = null, best = Infinity;
  if (all.every(function (x) { return x.getBoundingClientRect().bottom < e.clientY; })) return all[all.length - 1];
  all.forEach(function (x) {
    var r = x.getBoundingClientRect();
    var d = Math.hypot(Math.max(r.left - e.clientX, 0, e.clientX - r.right), Math.max(r.top - e.clientY, 0, e.clientY - r.bottom));
    if (d < best) { best = d; t = x; }
  });
  return t;
}
// While selecting the mouse picks images: a click that slips must not
// drag the picture or its link away.
document.addEventListener('dragstart', function (e) {
  if (selecting() && e.target.closest && e.target.closest('#strip .thumb')) e.preventDefault();
});
document.addEventListener('dragstart', function (e) {
  if (e.defaultPrevented) return;
  var el = e.target.closest && e.target.closest('[draggable="true"][data-kind]'), to = document.querySelector('#sources[data-sources]');
  var pic = !el && e.target.closest && e.target.closest('#strip .thumb[data-image], #sloppit .newtile');
  if (pic && to) el = pic;
  else if (pic && pic.matches('.newtile')) e.preventDefault(); // a click that slips
  var grip = e.target.closest && e.target.closest('[data-partgrip]');
  if (grip) {
    el = grip.closest('.histpart');
    var head = el.querySelector('.parthead'), hr = head.getBoundingClientRect();
    e.dataTransfer.setDragImage(head, e.clientX - hr.left, e.clientY - hr.top);
  }
  if (!el) return;
  if (grip) drag = { el: el, kind: 'part', id: el.dataset.part };
  else if (el === pic) drag = { el: el, kind: 'himage', id: el.dataset.image || el.dataset.new };
  else drag = { el: el, kind: el.dataset.kind, id: el.dataset.id };
  e.dataTransfer.effectAllowed = drag.kind === 'simage' || drag.kind === 'himage' ? 'copy' : 'move';
  e.dataTransfer.setData('text/plain', drag.kind + ':' + drag.id);
  el.classList.add('dragging');
});
document.addEventListener('dragend', function () {
  if (drag) drag.el.classList.remove('dragging');
  if (drag && drag.opened) showFolders(false);
  drag = null;
  clearDrop();
});
document.addEventListener('dragover', function (e) {
  // Tiles move aside for it (app.css): so where it goes is found while they are there, and nothing is done when that is the same.
  var t = dropTarget(e), c = t && 'drop-' + zone(e, t, drag.kind);
  if (t) e.preventDefault();
  if (t && t.classList.contains(c)) return;
  clearDrop();
  if (!t) return;
  t.classList.add(c);
  if (isPage(drag.kind) && oneColumn()) t.classList.add('drop-v');
});
// siblingIndex: where among the rows matching sel (minus the dragged one)
// the target sits.
function siblingIndex(sel, target) {
  var rows = Array.prototype.filter.call(document.querySelectorAll(sel), function (x) { return x !== drag.el; });
  return rows.indexOf(target);
}
document.addEventListener('drop', function (e) {
  var t = dropTarget(e), z = t && zone(e, t, drag.kind), d = drag; // before they move back: it goes where it was shown
  clearDrop();
  if (!t) return;
  e.preventDefault();
  if (d.kind === 'folder') {
    var parent, index;
    if (t.dataset.drop === 'top') { parent = 0; index = 1e6; }
    else if (z === 'into') { parent = t.dataset.id; index = 1e6; }
    else {
      parent = t.dataset.parent;
      index = siblingIndex('.folders [data-kind="folder"][data-parent="' + parent + '"]', t) + (z === 'after' ? 1 : 0);
    }
    if (String(parent) === d.id) return;
    post('/folders/' + d.id + '/move', { parent: parent, index: index });
  } else if (d.kind === 'part') {
    var ids = Array.prototype.map.call(document.querySelectorAll('#strip .histpart'), function (x) { return x.dataset.part; }), was = ids.indexOf(d.id);
    ids = ids.filter(function (x) { return x !== d.id; });
    var to = ids.indexOf(t.dataset.part) + (z === 'after' ? 1 : 0);
    if (to !== was) post('/parts/' + d.id + '/move', { index: to });
  } else if (d.kind === 'fimage') {
    post('/flags/move', { image: d.id, index: siblingIndex('#flagged .ctile', t) + (z === 'after' ? 1 : 0) });
  } else if (d.kind === 'aimage') {
    post('/archive-files/' + d.id + '/move', { index: siblingIndex('#strip .thumb', t) + (z === 'after' ? 1 : 0) });
  } else if (toSources(d.kind)) {
    var n = z === 'into' ? 0 : siblingIndex('#sources .thumb', t) + (z === 'after' ? 1 : 0), fill = z === 'into' && t.hasAttribute('data-empty');
    var over = z === 'into' && !fill && t.matches('.thumb');
    if (d.kind === 'source') post('/sources/' + d.id + '/move', { index: n });
    else if (over) htmx.ajax('POST', '/sources/' + t.dataset.id + '/replace' + pageQuery(), { target: '#toast', swap: 'innerHTML', values: { image: d.id } });
    else post('/parts/' + document.getElementById('sources').dataset.sources + '/sources', fill ? { image: d.id, into: t.dataset.id, stay: 1 } : { image: d.id, index: n, stay: 1 });
  } else if (isPage(d.kind)) {
    post('/collections/' + document.getElementById('collection').dataset.collection + (d.kind === 'simage' ? '/images/put' : '/images/move'),
      { image: d.id, index: z === 'into' ? 0 : siblingIndex('#collection .ctile', t) + (z === 'after' ? 1 : 0) });
  } else if (t.dataset.kind === 'folder') {
    post('/' + d.kind + 's/' + d.id + '/move', { folder: t.dataset.id, index: 1e6 });
  } else if (isItem(t.dataset.kind)) {
    var i = siblingIndex('.prompts .pitem', t) + (z === 'after' ? 1 : 0);
    post('/' + d.kind + 's/' + d.id + '/move', { folder: t.dataset.folder, index: i });
  }
});
// A double click on an image beside the collection adds it at the end.
document.addEventListener('dblclick', function (e) {
  var t = e.target.closest && e.target.closest('.stile[data-id]'), c = document.getElementById('collection');
  if (!t || !c) return;
  paneShow = t.dataset.id;
  post('/collections/' + c.dataset.collection + '/images/put', { image: t.dataset.id, index: 1e6 });
});
