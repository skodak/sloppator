// The help of the settings above Generate, in the side panel (advhelp.html). It follows the model
// preset chosen there and the prompt shown. Trigger words are copied on a click, never put into the text.
document.addEventListener('htmx:afterSettle', function () {
  var panel = document.querySelector('#side [data-advhelp]'), b = document.querySelector('[data-advhelpfor]');
  var chosen = document.querySelector('#runcfg .gpreset');
  if (!panel || !b || !chosen) return;
  var id = b.dataset.advhelpfor, preset = chosen.value;
  if (panel.dataset.advhelp === id && panel.dataset.preset === preset) return;
  htmx.ajax('GET', '/prompts/' + id + '/advhelp?preset=' + encodeURIComponent(preset), { target: '#side', swap: 'innerHTML' });
});
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-copyword]');
  if (!b) return;
  copyText(b.dataset.copyword, b).then(function () { toast('Copied: ' + b.dataset.copyword, 3000); }, function () { toast('Could not copy.'); });
});
