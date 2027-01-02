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
  var label = genRev ? b.dataset.go + ' ' + s.selectedOptions[0].textContent :
    !reviewing() ? b.dataset.go + (b.dataset.part ? ' ' + b.dataset.part : '') : b.hasAttribute('data-needtext') ? 'Generate my text' : 'Request my edit';
  // Only when it differs: this runs after every swap, and a new text node under a press can lose the click.
  if (b.textContent !== label) b.textContent = label;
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
var seeds = {}; // by the id of the part
try { seeds = JSON.parse(sessionStorage.getItem('mig.seeds')) || {}; } catch (_) {}
// partNow is the part of the prompt in the editor, whose text and settings these are.
function partNow() { var ed = editor(); return ed && ed.id.replace('editor-', ''); }
function keepSeeds(id, text) {
  if (id === undefined) { var f = document.getElementById('gseeds'); id = partNow(); text = f && f.value.trim(); }
  if (!id) return;
  if (text) seeds[id] = text;
  else delete seeds[id];
  try { sessionStorage.setItem('mig.seeds', JSON.stringify(seeds)); } catch (_) {}
}
function refillSeeds() {
  var f = document.getElementById('gseeds'), id = partNow();
  if (!f || f.value || !id || !seeds[id]) return;
  f.value = seeds[id];
  syncCount();
}
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, refillSeeds); });
refillSeeds();
// The number of images beside Generate stays with its prompt too, until the tab closes.
var counts = {}; // by the id of the part
try { counts = JSON.parse(sessionStorage.getItem('mig.count')) || {}; } catch (_) {}
document.addEventListener('change', function (e) {
  var id = partNow();
  if (e.target.id !== 'gcount' || !id) return;
  if (e.target.value === e.target.dataset.own) delete counts[id];
  else counts[id] = e.target.value;
  try { sessionStorage.setItem('mig.count', JSON.stringify(counts)); } catch (_) {}
});
function refillCount() {
  var c = document.getElementById('gcount'), id = partNow();
  if (c && id) c.value = counts[id] || c.dataset.own;
}
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, refillCount); });
refillCount();
document.addEventListener('DOMContentLoaded', refillAdv);

// The settings of the next images. They apply whether the fields are open (.adv on <html>)
// or not; one line says what they are, bold where they are not the model's own.
function advFields() { return Array.prototype.slice.call(document.querySelectorAll('#advrow input:not([type=hidden]), #advrow select')); }
// What a field changes, "" for nothing: the text, another choice of a list, or "on" or "off" for a LoRA that the model has otherwise.
function advGet(i) { return i.tagName === 'SELECT' ? (i.value === i.dataset.own ? '' : i.value) : i.type !== 'checkbox' ? i.value : i.checked === i.defaultChecked ? '' : i.checked ? 'on' : 'off'; }
function advPut(i, v) {
  if (i.type === 'checkbox') i.checked = v ? v === 'on' : i.defaultChecked;
  else i.value = v || (i.tagName === 'SELECT' ? i.dataset.own : '');
  if (i.tagName === 'SELECT' && i.selectedIndex < 0) i.value = i.dataset.own; // 1-stage, with a sound
}
function advOpen() { return document.documentElement.classList.contains('adv'); }
function syncAdv() {
  var sum = document.querySelector('.advsum'), list = document.querySelector('.advlist');
  if (!sum) return;
  var any = advFields().filter(function (i) { return advGet(i).trim(); });
  list.textContent = '';
  advFields().forEach(function (i) {
    if (i.type === 'checkbox') return; // told with its strength
    if (i.tagName === 'SELECT') { // its name says it all
      if (list.childNodes.length) list.append(' · ');
      var m = document.createElement(advGet(i) ? 'b' : 'span');
      m.textContent = i.options[i.selectedIndex].text;
      list.append(m);
      return;
    }
    var v = i.value.trim(), neg = i.name === 'negative', own = neg ? i.dataset.own : i.placeholder;
    var row = i.closest('.advlr'), lora = row && row.querySelector('.advlora'), use = row && row.querySelector('[name=lon]');
    if (use && !use.checked && !use.defaultChecked) return;
    if (!v && i.hasAttribute('data-noown')) return; // the placeholder says what to type, not what is used
    var other = v && v !== own, now = v || own;
    if (!now || now === 'auto') return;
    if (list.childNodes.length) list.append(' · ');
    var t = document.createElement(other || use && advGet(use) ? 'b' : 'span');
    t.textContent = lora ? (use.checked ? lora.textContent + ' ×' + now : 'without ' + lora.textContent) : neg ? 'negative: ' + (now.length > 40 ? now.slice(0, 40) + '…' : now) : i.name === 'steps' ? now + ' steps' : i.name === 'weights' ? 'layer weights ' + (now.length > 24 ? now.slice(0, 24) + '…' : now) : i.name + ' ' + now;
    list.append(t);
    if (other && !neg && !(use && !use.checked) && !i.hasAttribute('data-noown')) list.append(' (' + own + ')');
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
    var id = partNow(), was = advs[id];
    advFields().forEach(function (i) { advPut(i, ''); });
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
    advFields().forEach(function (i) { advPut(i, ''); });
    keepAdv();
    syncAdv();
  }
}, true);
document.addEventListener('input', function (e) { if (e.target.closest('#advrow')) { keepAdv(); syncAdv(); } });
// What is typed there stays with its prompt until the tab closes, as the seeds do, for
// the model it was typed for: another one, or other LoRAs, have other fields.
var advs = {}; // by the id of the part: {fields, values}
try { advs = JSON.parse(sessionStorage.getItem('mig.adv')) || {}; } catch (_) {}
function advKey() {
  return advFields().map(function (i) { return i.name; }).concat(Array.prototype.map.call(document.querySelectorAll('#advrow input[type=hidden]'), function (i) { return i.value; })).join('\n');
}
function keepAdv(id) {
  if (id === undefined) id = partNow();
  if (!id) return;
  var values = id === partNow() ? advFields().map(advGet) : [];
  if (values.some(function (v) { return v.trim(); })) advs[id] = { fields: advKey(), values: values };
  else delete advs[id];
  try { sessionStorage.setItem('mig.adv', JSON.stringify(advs)); } catch (_) {}
}
function refillAdv() {
  var id = partNow(), a = id && advs[id], f = advFields();
  if (!a || !f.length || f.some(advGet)) return;
  if (a.set) { // from an image: by the names of the fields
    f.forEach(function (i) {
      advPut(i, i.name === 'scale' ? a.set.scales[i.closest('.advlr').querySelector('[name=lora]').value] : i.name === 'lon' ? (a.set.lons || {})[i.value] : a.set[i.name]);
    });
    keepAdv();
    syncAdv();
    return;
  }
  if (a.fields !== advKey()) { keepAdv(id); return; } // another model now: they are gone
  f.forEach(function (i, n) { advPut(i, a.values[n]); });
  syncAdv();
}
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, refillAdv); });
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:oobAfterSwap', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, syncAdv);
});
// "Fork prompt": a new prompt with the text of an image and what was ticked. The seed,
// the size and what is not the model's own are filled into the bar.
document.addEventListener('submit', function (e) {
  var f = e.target.closest('[data-likeform]'), b = f && f.querySelector('.go');
  if (!f) return;
  e.preventDefault();
  if (b.disabled) return;
  b.disabled = true;
  fetch(f.dataset.likeform, {
    method: 'POST', credentials: 'same-origin', body: new URLSearchParams(new FormData(f)),
    headers: { 'X-CSRF-Token': document.body.dataset.csrf }
  }).then(function (r) {
    if (!r.ok) return r.text().then(function (t) { b.disabled = false; toast(t.trim() || 'Request failed'); });
    return r.json().then(function (l) {
      if (l.seed) keepSeeds(l.part, l.seed);
      else { // of a revision: with what is beside Generate now
        var size = document.querySelector('#runcfg .gsize'), secs = document.querySelector('#runcfg .gsecs'), adv = advs[partNow()];
        if (size || secs) keepSize(l.part, !size ? '-' : size.value === 'custom' ? document.querySelector('#runcfg .gcustom').value.trim() : size.value, secs && secs.value);
        if (adv) advs[l.part] = adv;
        try { sessionStorage.setItem('mig.adv', JSON.stringify(advs)); } catch (_) {}
      }
      if (l.size || l.seconds) keepSize(l.part, l.size || '-', l.seconds);
      if (l.advanced || l.scales || l.switch) {
        advs[l.part] = { set: Object.assign({ scales: l.scales || {}, lons: l.switch || {} }, l.advanced) };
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
// The size of such a prompt (for a video with its seconds, "704x448 4", for a sound "- 10"), until another is chosen or it has images: then it is the last one used.
var sizes = {}; // by the id of the part
try { sizes = JSON.parse(sessionStorage.getItem('mig.size')) || {}; } catch (_) {}
function keepSize(id, size, seconds) {
  if (size) sizes[id] = size + (seconds ? ' ' + seconds : '');
  else delete sizes[id];
  try { sessionStorage.setItem('mig.size', JSON.stringify(sizes)); } catch (_) {}
}
function refillSize() {
  var id = partNow(), s = document.querySelector('#runcfg .gsize'), c = document.querySelector('#runcfg .gcustom');
  var kept0 = sizes['p' + promptNow()]; // from a chat
  if (id && kept0) { delete sizes['p' + promptNow()]; keepSize(id, kept0); }
  if (!id || !sizes[id]) return;
  if (document.querySelector('#strip .thumb')) { keepSize(id); return; }
  var kept = sizes[id].split(' '), secs = document.querySelector('#runcfg .gsecs');
  if (secs && kept[1]) secs.value = kept[1];
  if (!s) return;
  var listed = Array.prototype.some.call(s.options, function (o) { return o.value === kept[0]; });
  if (!listed && !c) return; // a voice that another model has
  s.value = listed ? kept[0] : 'custom';
  if (!c) return;
  c.value = listed ? '' : kept[0];
  c.hidden = listed;
}
document.addEventListener('input', function (e) { if (e.target.matches('.gsize, .gcustom, .gsecs')) keepSize(partNow()); });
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
    var b = document.querySelector(newFromOpen() ? '#newfrom .go' : '#genbtn');
    if (b) { e.preventDefault(); b.click(); }
  }
});
