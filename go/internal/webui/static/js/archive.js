// The name of the archive item or source on the stage: a field that is always there (fields.js: Enter saves, Esc puts back).
// Tab saves and goes on to the next one, Shift+Tab to the one before, to name many in a row.
// Saved only once the next one is there: saving refreshes the items, which would still have the address of the old one.
var nameNext = null; // { item: whose name is wanted, as in data-image, save: [the one left, its name] }
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Tab' || e.isComposing || !e.target.matches || !e.target.matches('.itemname')) return;
  var all = Array.prototype.slice.call(document.querySelectorAll(':is(#strip, #sources) .thumb[data-image^="' + e.target.dataset.item.charAt(0) + '"]'));
  var next = all[all.findIndex(function (t) { return t.dataset.image === e.target.dataset.item; }) + (e.shiftKey ? -1 : 1)];
  if (!next) return; // as Tab goes
  e.preventDefault();
  var f = e.target, name = f.value.trim();
  nameNext = { item: next.dataset.image, save: (name || 'mayempty' in f.dataset) && name !== f.dataset.was ? [f.dataset.item, name] : null };
  f.value = f.dataset.was;
  f.blur();
  if (!next.classList.contains('on')) next.click();
  next.scrollIntoView({ block: 'nearest' });
});
document.addEventListener('htmx:afterSettle', function () {
  var f = nameNext && document.querySelector('.itemname[data-item="' + nameNext.item + '"]'), save = nameNext && nameNext.save;
  if (!f) return;
  nameNext = null;
  if (save) post((save[0].charAt(0) === 's' ? '/sources/' : '/archive-files/') + save[0].slice(1) + '/rename', { name: save[1] });
  f.focus({ preventScroll: true });
  f.select();
});
// An emptied name is the old one again.
document.addEventListener('change', function (e) {
  if (!e.target.matches('.itemname:not([data-mayempty])') || e.target.value.trim()) return;
  e.stopPropagation();
  e.target.value = e.target.dataset.was || '';
}, true);
