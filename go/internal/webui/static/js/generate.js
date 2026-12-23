// The bar under the text: revision, seeds, count, size and the settings of the next images.

// The revision Generate draws. An old one stays chosen until another prompt is
// opened or the text is edited, and the button names it.
var genRev = '';
function syncGenRev() {
  var s = document.getElementById('grev'), b = document.getElementById('genbtn');
  if (s) s.value = genRev;
  if (!s || s.selectedIndex < 0) { genRev = ''; if (s) s.value = ''; } // deleted, or of another prompt
  if (!b) return;
  // Beside an answer the big button is "Accept and generate"; this one takes the own text.
  b.textContent = genRev ? b.dataset.go + ' ' + s.selectedOptions[0].textContent :
    !reviewing() ? b.dataset.go : b.hasAttribute('data-needtext') ? 'Generate my text' : 'Request my edit';
  b.classList.toggle('go', !reviewing());
  syncProposal();
}
document.addEventListener('change', function (e) {
  if (e.target.id === 'grev') { genRev = e.target.value; syncGenRev(); }
});
document.addEventListener('input', function (e) {
  if (genRev && e.target.matches('textarea.ed')) { genRev = ''; syncGenRev(); }
});
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, syncGenRev);
});

// Generate controls: "Custom…" size shows a WxH field; a click on an
// image's seed types it (it stays until cleared, so one seed can be compared
// across revisions); Ctrl/Cmd+Enter generates.
document.addEventListener('change', function (e) {
  if (!e.target.matches('select.gsize')) return;
  var c = e.target.parentNode.querySelector('.gcustom');
  if (!c) return;
  c.hidden = e.target.value !== 'custom';
  var f = c.matches('input') ? [c] : c.querySelectorAll('input'); // one WxH, or width and height
  f.forEach(function (i) { i.disabled = c.hidden; });
  if (!c.hidden) { f[0].focus(); f[0].select(); }
});

// Typed seeds make one image each: the count is hidden while there are any.
function syncCount() {
  var s = document.getElementById('gseeds'), c = document.getElementById('gcount');
  if (s && c) c.hidden = s.value.trim() !== '';
}
document.addEventListener('input', function (e) { if (e.target.id === 'gseeds') { syncCount(); keepSeeds(); } });
// Typed seeds stay with their prompt until the browser tab closes, as the Ask field does.
var seeds = {}; // by prompt id
try { seeds = JSON.parse(sessionStorage.getItem('mig.seeds')) || {}; } catch (_) {}
function seedPrompt() { var ed = editor(); return ed && ed.id.replace('editor-', ''); }
function keepSeeds(id, text) {
  if (id === undefined) { var f = document.getElementById('gseeds'); id = seedPrompt(); text = f && f.value.trim(); }
  if (!id) return;
  if (text) seeds[id] = text;
  else delete seeds[id];
  try { sessionStorage.setItem('mig.seeds', JSON.stringify(seeds)); } catch (_) {}
}
function refillSeeds() {
  var f = document.getElementById('gseeds'), id = seedPrompt();
  if (!f || f.value || !id || !seeds[id]) return;
  f.value = seeds[id];
  syncCount();
}
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, refillSeeds); });
refillSeeds();
// The number of images beside Generate stays with its prompt too, until the tab closes.
var counts = {}; // by prompt id
try { counts = JSON.parse(sessionStorage.getItem('mig.count')) || {}; } catch (_) {}
document.addEventListener('change', function (e) {
  var id = seedPrompt();
  if (e.target.id !== 'gcount' || !id) return;
  if (e.target.value === '1') delete counts[id];
  else counts[id] = e.target.value;
  try { sessionStorage.setItem('mig.count', JSON.stringify(counts)); } catch (_) {}
});
function refillCount() {
  var c = document.getElementById('gcount'), id = seedPrompt();
  if (c && id) c.value = counts[id] || '1';
}
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, refillCount); });
refillCount();
document.addEventListener('DOMContentLoaded', refillAdv);

// The settings of the next images. They apply whether the fields are open (.adv on <html>)
// or not; one line says what they are, bold where they are not the model's own.
function advFields() { return Array.prototype.slice.call(document.querySelectorAll('#advrow input:not([type=hidden])')); }
function advOpen() { return document.documentElement.classList.contains('adv'); }
function syncAdv() {
  var sum = document.querySelector('.advsum'), list = document.querySelector('.advlist');
  if (!sum) return;
  var any = advFields().filter(function (i) { return i.value.trim(); });
  list.textContent = '';
  advFields().forEach(function (i) {
    var v = i.value.trim(), neg = i.name === 'negative', own = neg ? i.dataset.own : i.placeholder;
    var lora = i.parentNode.querySelector('.advlora'), other = v && v !== own;
    var now = v || own;
    if (!now || now === 'auto') return;
    if (list.childNodes.length) list.append(' · ');
    var t = document.createElement(other ? 'b' : 'span');
    t.textContent = lora ? lora.textContent + ' ×' + now : neg ? 'negative: ' + (now.length > 40 ? now.slice(0, 40) + '…' : now) : i.name === 'steps' ? now + ' steps' : i.name + ' ' + now;
    list.append(t);
    if (other && !neg) list.append(' (' + own + ')');
  });
  if (!list.childNodes.length) list.textContent = "The model preset's own settings";
  list.title = list.textContent;
  document.querySelectorAll('[data-advsave], #advrow [data-advreset]').forEach(function (b) { b.disabled = !any.length; });
  document.querySelectorAll('.chev[data-advopen]').forEach(function (b) { b.setAttribute('aria-expanded', String(advOpen())); });
}
try { if (localStorage.getItem('mig.adv')) document.documentElement.classList.add('adv'); } catch (_) {}
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-advopen]')) {
    document.documentElement.classList.toggle('adv');
    try { localStorage.setItem('mig.adv', advOpen() ? '1' : ''); } catch (_) {}
    syncAdv();
  } else if (e.target.closest('[data-advreset]')) {
    var id = seedPrompt(), was = advs[id];
    advFields().forEach(function (i) { i.value = ''; });
    keepAdv();
    syncAdv();
    toastUndo('Changes reset.', function () {
      advs[id] = was;
      try { sessionStorage.setItem('mig.adv', JSON.stringify(advs)); } catch (_) {}
      refillAdv(); // not while others are typed there already, or for another model
    });
  }
});
document.addEventListener('change', function (e) {
  if (e.target.matches('.gpreset')) { // at once: a quick Generate must not send them with the other model
    advFields().forEach(function (i) { i.value = ''; });
    keepAdv();
    syncAdv();
  }
}, true);
document.addEventListener('input', function (e) { if (e.target.closest('#advrow')) { keepAdv(); syncAdv(); } });
// What is typed there stays with its prompt until the tab closes, as the seeds do, for
// the model it was typed for: another one, or other LoRAs, have other fields.
var advs = {}; // by prompt id: {fields, values}
try { advs = JSON.parse(sessionStorage.getItem('mig.adv')) || {}; } catch (_) {}
function advKey() {
  return advFields().map(function (i) { return i.name; }).concat(Array.prototype.map.call(document.querySelectorAll('#advrow input[type=hidden]'), function (i) { return i.value; })).join('\n');
}
function keepAdv(id) {
  if (id === undefined) id = seedPrompt();
  if (!id) return;
  var values = id === seedPrompt() ? advFields().map(function (i) { return i.value; }) : [];
  if (values.some(function (v) { return v.trim(); })) advs[id] = { fields: advKey(), values: values };
  else delete advs[id];
  try { sessionStorage.setItem('mig.adv', JSON.stringify(advs)); } catch (_) {}
}
function refillAdv() {
  var id = seedPrompt(), a = id && advs[id], f = advFields();
  if (!a || !f.length || f.some(function (i) { return i.value; })) return;
  if (a.set) { // from an image: by the names of the fields
    f.forEach(function (i) {
      i.value = (i.name === 'scale' ? a.set.scales[i.parentNode.querySelector('[name=lora]').value] : a.set[i.name]) || '';
    });
    keepAdv();
    syncAdv();
    return;
  }
  if (a.fields !== advKey()) { keepAdv(id); return; } // another model now: they are gone
  f.forEach(function (i, n) { i.value = a.values[n] || ''; });
  syncAdv();
}
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, refillAdv); });
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:oobAfterSwap', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, syncAdv);
});
// "New prompt like this" in the details of an image: a new prompt with its text. The seed,
// the size and what is not the model's own are filled into the bar.
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-like]');
  if (!b || b.disabled) return;
  b.disabled = true;
  fetch('/images/' + b.dataset.like + '/like', {
    method: 'POST', credentials: 'same-origin',
    headers: { 'X-CSRF-Token': document.body.dataset.csrf }
  }).then(function (r) {
    if (!r.ok) return r.text().then(function (t) { b.disabled = false; toast(t.trim() || 'Request failed'); });
    return r.json().then(function (l) {
      keepSeeds(l.prompt, l.seed);
      if (l.size) keepSize(l.prompt, l.size);
      if (l.advanced || l.scales) {
        advs[l.prompt] = { set: Object.assign({ scales: l.scales || {} }, l.advanced) };
        try { sessionStorage.setItem('mig.adv', JSON.stringify(advs)); } catch (_) {}
      }
      if (l.say) try { sessionStorage.setItem('mig.say', l.say); } catch (_) {}
      location.assign(l.url);
    });
  }, function () { b.disabled = false; toast('sloppator is not reachable.'); });
});
try { // said after the page changed
  var said = sessionStorage.getItem('mig.say');
  sessionStorage.removeItem('mig.say');
  if (said) document.addEventListener('DOMContentLoaded', function () { toast(said, 15000); });
} catch (_) {}
// The size of such a prompt, until another is chosen or it has images: then it is the last one used.
var sizes = {}; // by prompt id
try { sizes = JSON.parse(sessionStorage.getItem('mig.size')) || {}; } catch (_) {}
function keepSize(id, size) {
  if (size) sizes[id] = size;
  else delete sizes[id];
  try { sessionStorage.setItem('mig.size', JSON.stringify(sizes)); } catch (_) {}
}
function refillSize() {
  var id = seedPrompt(), s = document.querySelector('#runcfg .gsize'), c = document.querySelector('#runcfg .gcustom');
  if (!s || !id || !sizes[id]) return;
  if (document.querySelector('#strip .thumb')) { keepSize(id); return; }
  var listed = Array.prototype.some.call(s.options, function (o) { return o.value === sizes[id]; });
  s.value = listed ? sizes[id] : 'custom';
  c.value = listed ? '' : sizes[id];
  c.hidden = listed;
}
document.addEventListener('input', function (e) { if (e.target.matches('.gsize, .gcustom')) keepSize(seedPrompt()); });
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, refillSize); });
// Enter in a field of the generate bar (seeds, custom size) generates.
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Enter' || e.isComposing || e.shiftKey || e.altKey || e.metaKey || e.ctrlKey) return;
  if (!e.target.matches || !e.target.matches('#genctl input[type=text], #genctl input:not([type])')) return;
  var b = document.getElementById('genbtn');
  if (b) { e.preventDefault(); b.click(); }
});
document.addEventListener('DOMContentLoaded', syncCount);
document.addEventListener('htmx:afterSettle', syncCount);
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-seed], [data-seedclear]');
  if (!b) return;
  var s = document.getElementById('gseeds');
  if (s) { s.value = b.dataset.seed || ''; syncCount(); keepSeeds(); s.focus(); }
});
document.addEventListener('keydown', function (e) {
  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
    var f = e.target.closest && e.target.closest('[data-chatform]');
    if (f) { e.preventDefault(); f.requestSubmit(); return; }
    var b = document.getElementById('genbtn');
    if (b) { e.preventDefault(); b.click(); }
  }
});
