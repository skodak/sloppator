// The page of a folder: selecting (.itemselect on <html>), to move or delete many items at once.
// A click on a tile picks it then, instead of going inside it. The picks live here, as "kind:id",
// and are put back after each refresh. Another page or folder ends it.
var itemPicks = { on: [], last: null, folder: '' };
function itemSelecting() { return document.documentElement.classList.contains('itemselect'); }
function itemTiles() { return Array.prototype.slice.call(document.querySelectorAll('#folderpage .pitem')); }
function itemKey(t) { return t.dataset.kind + ':' + t.dataset.id; }
function setItemSelecting(on) {
  var page = document.getElementById('folderpage');
  document.documentElement.classList.toggle('itemselect', on && !!page);
  itemPicks = { on: [], last: null, folder: page ? page.dataset.folder : '' };
  syncItems();
}
function syncItems() {
  var page = document.getElementById('folderpage'), tiles = itemTiles(), on = itemSelecting();
  if (on && (!tiles.length || page.dataset.folder !== itemPicks.folder)) { setItemSelecting(false); return; }
  var keys = tiles.map(itemKey);
  itemPicks.on = itemPicks.on.filter(function (k) { return keys.indexOf(k) >= 0; }); // forget what went
  tiles.forEach(function (t, i) { t.classList.toggle('picked', itemPicks.on.indexOf(keys[i]) >= 0); });
  var b = page && page.querySelector('[data-itemselect]');
  if (!b) return;
  b.setAttribute('aria-pressed', String(on));
  page.querySelector('.itembar b').textContent = itemPicks.on.length;
  page.querySelectorAll('[data-itemact]').forEach(function (x) { x.disabled = !itemPicks.on.length; });
}
// pickItem toggles one; with range, it picks everything from the last one on.
function pickItem(t, range) {
  var k = itemKey(t), keys = itemTiles().map(itemKey), from = range ? keys.indexOf(itemPicks.last) : -1, to = keys.indexOf(k);
  if (from >= 0) {
    keys.slice(Math.min(from, to), Math.max(from, to) + 1).forEach(function (x) { if (itemPicks.on.indexOf(x) < 0) itemPicks.on.push(x); });
  } else if (itemPicks.on.indexOf(k) >= 0) itemPicks.on.splice(itemPicks.on.indexOf(k), 1);
  else itemPicks.on.push(k);
  itemPicks.last = k;
  syncItems();
}
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncItems); });
// Capture phase: a click that picks must not reach htmx, which would go inside the item.
document.addEventListener('click', function (e) {
  var t = itemSelecting() && e.target.closest && e.target.closest('#folderpage .pitem');
  if (!t) return;
  e.preventDefault();
  e.stopPropagation();
  pickItem(t, e.shiftKey);
}, true);
// Nor must one that slips drag the tile away.
document.addEventListener('dragstart', function (e) {
  if (!itemSelecting() || !e.target.closest || !e.target.closest('#folderpage .pitem')) return;
  e.preventDefault();
  e.stopPropagation();
}, true);
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-itemselect], [data-itemdone], [data-itemall], [data-iteminvert], [data-itemact]');
  if (!b) return;
  if (b.matches('[data-itemselect]')) setItemSelecting(!itemSelecting());
  else if (b.matches('[data-itemdone]')) setItemSelecting(false);
  else if (b.matches('[data-itemact]')) itemAction(b);
  else {
    var was = b.matches('[data-iteminvert]') ? itemPicks.on : [];
    itemPicks.on = itemTiles().map(itemKey).filter(function (k) { return was.indexOf(k) < 0; });
    syncItems();
  }
});
function itemAction(b) {
  var url = b.dataset.itemact;
  htmx.ajax('GET', url + '?from=' + itemPicks.folder + itemPicks.on.map(function (k) { return '&' + k.replace(':', 's='); }).join(''),
    { source: b, target: url.indexOf('/dlg/') === 0 ? '#dlgbody' : '#side', swap: 'innerHTML' });
}
document.addEventListener('keydown', function (e) {
  if (!itemSelecting() || !itemPicks.on.length || e.key !== 'Delete' && e.key !== 'Backspace') return;
  if (e.repeat || e.metaKey || e.ctrlKey || e.altKey || dialogOpen() || sideOpen() || e.target.closest('input:not([type=range]), textarea, select, [contenteditable]')) return;
  e.preventDefault();
  document.querySelector('#folderpage [data-itemact^="/dlg/"]').click();
});
