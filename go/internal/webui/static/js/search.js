// Search (search.go): the field is hx-preserve'd, so it keeps what is being typed over
// every swap; it shows the search of the page whenever it is not in use. / goes to it,
// Esc leaves the results, arrow down goes from it into them, and up and down through them.
function searchSync() {
  var f = document.getElementById('searchq');
  if (!f || f === document.activeElement) return;
  var q = new URLSearchParams(location.search);
  f.value = q.has('search') ? q.get('search') : '';
}
document.addEventListener('htmx:afterSettle', searchSync);
document.addEventListener('htmx:historyRestore', searchSync);
window.addEventListener('popstate', function () { setTimeout(searchSync, 0); });
// The field is over the folders, so they come back for it.
function goSearch() {
  var f = document.getElementById('searchq');
  if (!f.offsetParent) showFolders(true);
  f.focus();
  f.select();
}
document.addEventListener('click', function (e) { if (e.target.closest('[data-gosearch]')) goSearch(); });
document.addEventListener('keydown', function (e) {
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  var f = document.getElementById('searchq');
  if (!f) return;
  var rows = function () {
    return Array.prototype.filter.call(document.querySelectorAll('#srchpage :is(a.srow, summary)'), function (n) { return n.offsetParent; });
  };
  if (e.target === f) {
    if (e.key === 'Escape') {
      e.preventDefault();
      f.value = '';
      f.blur();
      if (document.getElementById('srchpage')) history.back();
    } else if (e.key === 'ArrowDown' && rows().length) {
      e.preventDefault();
      rows()[0].focus();
    }
    return;
  }
  if (e.key === '/' && !e.target.closest('input, textarea, select, [contenteditable]') && !dialogOpen()) {
    e.preventDefault();
    goSearch();
    return;
  }
  var row = e.target.closest && e.target.closest('#srchpage :is(a.srow, summary)');
  if (row && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
    e.preventDefault();
    e.stopImmediatePropagation();
    var all = rows(), at = all.indexOf(row) + (e.key === 'ArrowDown' ? 1 : -1);
    if (at < 0) f.focus();
    else if (all[at]) all[at].focus();
  } else if (row && e.key === 'Escape') {
    e.preventDefault();
    f.focus();
  }
}, true);
// The revisions shown under a result stay shown when the page refreshes itself.
var searchOpen = {};
document.addEventListener('toggle', function (e) {
  var hit = e.target.closest && e.target.matches('details.smore') && e.target.closest('[data-pid]');
  if (hit) searchOpen[hit.dataset.pid] = e.target.open;
}, true);
document.addEventListener('htmx:afterSwap', function () {
  document.querySelectorAll('#srchpage [data-pid] > details.smore').forEach(function (d) {
    if (searchOpen[d.parentNode.dataset.pid]) d.open = true;
  });
});
document.addEventListener('htmx:pushedIntoHistory', function () { searchOpen = {}; });
