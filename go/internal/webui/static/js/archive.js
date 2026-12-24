// The name of the archive item on the stage: a field that is always there (fields.js: Enter saves, Esc puts back).
// Tab saves and goes on to the next one, Shift+Tab to the one before, to name many in a row.
// Saved only once the next one is there: saving refreshes the items, which would still have the address of the old one.
var nameNext = null; // { id: the item whose name is wanted, save: [the one left, its name] }
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Tab' || e.isComposing || !e.target.matches || !e.target.matches('.itemname')) return;
  var all = thumbs(), next = all[all.findIndex(function (t) { return t.dataset.id === e.target.dataset.item; }) + (e.shiftKey ? -1 : 1)];
  if (!next) return; // as Tab goes
  e.preventDefault();
  var f = e.target, name = f.value.trim();
  nameNext = { id: next.dataset.id, save: name && name !== f.dataset.was ? [f.dataset.item, name] : null };
  f.value = f.dataset.was;
  f.blur();
  next.click();
  next.scrollIntoView({ block: 'nearest' });
});
document.addEventListener('htmx:afterSettle', function () {
  var f = nameNext && document.getElementById('itemname-' + nameNext.id), save = nameNext && nameNext.save;
  if (!f) return;
  nameNext = null;
  if (save) post('/archive-files/' + save[0] + '/rename', { name: save[1] });
  f.focus({ preventScroll: true });
  f.select();
});
// An emptied name is the old one again.
document.addEventListener('change', function (e) {
  if (!e.target.matches('.itemname') || e.target.value.trim()) return;
  e.stopPropagation();
  e.target.value = e.target.dataset.was || '';
}, true);
