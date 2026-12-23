// Settings. The folder one came from opens with the prompt that was open in it; a form with
// changes asks before they are lost (capture phase: before htmx follows a link).
function keepPlace() {
  if (/[?&]settings=/.test(location.search)) return;
  try { sessionStorage.setItem('mig.back', location.pathname + location.search); } catch (_) {}
}
['DOMContentLoaded', 'htmx:beforeRequest', 'htmx:pushedIntoHistory'].forEach(function (t) { document.addEventListener(t, keepPlace); });
// The answer to the question whether the server is there (#setcheck), when another page is
// shown by then: that one asks itself. Its target is <body>, as events of an element that is
// gone do not get here. A list of models in use stays as it is.
document.addEventListener('htmx:beforeSwap', function (e) {
  var by = e.detail.requestConfig && e.detail.requestConfig.elt;
  if (by && by.id === 'setcheck' && !by.isConnected) e.detail.shouldSwap = false;
});
document.addEventListener('htmx:oobBeforeSwap', function (e) {
  if (e.detail.target && e.detail.target.id === 'setmodels' && unsaved()) e.detail.shouldSwap = false;
});
// LoRAs suggested in their fields (#loranames): choosing one puts in the strength it has in
// another model preset, else the one its author recommends, and its note, once; its row tells what
// else the server knows of it.
function loraOption(input) {
  if (!input.value) return null;
  return Array.prototype.find.call(document.querySelectorAll('#loralists option'), function (o) { return o.value === input.value; }) || null;
}
function loraHint(row) {
  var input = row.querySelector('input[name=lora]'), hint = row.querySelector('.lorahint');
  if (!input || !hint) return;
  if (input.dataset.picked === undefined) input.dataset.picked = input.value; // what it had: no new strength
  var o = loraOption(input), parts = [];
  if (o && o.dataset.fit === 'no') parts.push('Not made for this model.');
  if (o && o.dataset.scale) parts.push('Recommended strength ' + o.dataset.scale + '.');
  if (o && o.dataset.hint) parts.push(o.dataset.hint.charAt(0).toUpperCase() + o.dataset.hint.slice(1) + '.');
  hint.textContent = parts.join(' ');
  hint.hidden = !parts.length;
}
document.addEventListener('input', function (e) {
  var input = e.target.closest && e.target.closest('.lorarow input[name=lora]');
  if (!input) return;
  var row = input.closest('.lorarow');
  loraHint(row);
  var o = loraOption(input);
  if (o && input.dataset.picked !== o.value) {
    var scale = o.dataset.use || o.dataset.scale, note = row.querySelector('input[name=note]');
    if (scale) row.querySelector('input[name=scale]').value = scale;
    if (!note.value || note.value === note.dataset.filled) note.value = note.dataset.filled = o.dataset.note || ''; // never over what was typed
  }
  input.dataset.picked = o ? o.value : input.dataset.picked;
});
// Also when the list comes later than the rows.
document.addEventListener('htmx:load', function () { document.querySelectorAll('.lorarow').forEach(loraHint); });
document.addEventListener('DOMContentLoaded', function () { document.querySelectorAll('.lorarow').forEach(loraHint); });

function unsaved() { return document.querySelector('form[data-guard].changed'); }
function formChanged(e) {
  var f = e.target.closest && e.target.closest('form[data-guard]');
  if (f) f.classList.add('changed');
}
document.addEventListener('input', formChanged);
document.addEventListener('change', formChanged);
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-rowdel]')) formChanged(e);
  if (e.target.closest('[data-stop]') && unsaved() && !confirm('Stop without saving your changes?')) {
    e.preventDefault();
    e.stopImmediatePropagation();
    return;
  }
  var a = e.target.closest('a[href]');
  if (!a || a.target || e.metaKey || e.ctrlKey || e.shiftKey) return;
  var f = unsaved();
  if (f && !confirm('Leave without saving your changes?')) {
    e.preventDefault();
    e.stopImmediatePropagation();
    return;
  }
  if (f) f.classList.remove('changed');
  if (!document.getElementById('setpage') || !a.closest('.folders')) return;
  var back = null;
  try { back = sessionStorage.getItem('mig.back'); } catch (_) {}
  var folder = new URLSearchParams(a.search).get('folder');
  if (!back || !folder || new URLSearchParams(back.split('?')[1]).get('folder') !== folder) return;
  e.preventDefault();
  e.stopPropagation();
  location.assign(back);
}, true);
window.addEventListener('beforeunload', function (e) { if (unsaved()) e.preventDefault(); });
