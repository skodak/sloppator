// The name of an archive item: a click on it makes it a field in its place. Enter saves, Esc leaves
// it as it was, Tab saves and goes to the next one, to name many in a row; leaving it saves too.
var naming = null; // { id, value, at }: put back when the region is replaced meanwhile

function nameField() { return document.querySelector('#archive input.anamef'); }
function openName(b, value) {
  var f = document.createElement('input'), tile = b.closest('.ctile');
  f.className = 'anamef';
  f.maxLength = 200;
  f.autocomplete = 'off';
  f.setAttribute('aria-label', 'Name');
  f.dataset.was = b.dataset.name;
  f.value = value === undefined ? b.dataset.name : value;
  naming = { id: tile.dataset.id, value: f.value };
  tile.draggable = false; // the mouse selects text in the field
  b.hidden = true;
  b.after(f);
  f.focus({ preventScroll: true });
  tile.scrollIntoView({ block: 'nearest' });
  return f;
}
function closeName(save) {
  var f = nameField(), name = f && f.value.trim();
  naming = null;
  if (!f) return;
  var tile = f.closest('.ctile'), b = tile.querySelector('.aname'), was = f.dataset.was;
  tile.draggable = true;
  b.hidden = false;
  f.remove();
  if (!save || !name || name === was) return;
  b.textContent = b.dataset.name = name;
  post('/archive-files/' + tile.dataset.id + '/rename', { name: name }).then(function () { fire('prompts'); });
}
document.addEventListener('click', function (e) {
  var b = e.target.closest('#archive .aname');
  if (b) openName(b).select();
});
document.addEventListener('input', function (e) { if (naming && e.target === nameField()) naming.value = e.target.value; });
document.addEventListener('focusout', function (e) {
  if (!naming || e.target !== nameField()) return;
  setTimeout(function () { // a field that is gone was replaced, and one still focused is in a window that is not
    if (e.target.isConnected && document.activeElement !== e.target) closeName(true);
  });
});
// First in line: these keys are for the field, not for the tiles.
document.addEventListener('keydown', function (e) {
  var f = nameField();
  if (!f || e.target !== f) return;
  e.stopPropagation();
  if (e.isComposing || ['Enter', 'Escape', 'Tab'].indexOf(e.key) < 0) return;
  e.preventDefault();
  var tile = f.closest('.ctile'), to = e.shiftKey ? tile.previousElementSibling : tile.nextElementSibling;
  closeName(e.key !== 'Escape');
  if (e.key === 'Tab' && to) openName(to.querySelector('.aname')).select();
  else tile.focus({ preventScroll: true });
}, true);
document.addEventListener('htmx:beforeSwap', function () {
  var f = naming && nameField();
  if (f) naming.at = [f.selectionStart, f.selectionEnd];
});
document.addEventListener('htmx:afterSwap', function () {
  if (!naming || nameField()) return;
  var b = document.querySelector('#arc-' + naming.id + ' .aname'), at = naming.at;
  if (!b) { naming = null; return; }
  var f = openName(b, naming.value);
  if (at) f.setSelectionRange(at[0], at[1]);
});
