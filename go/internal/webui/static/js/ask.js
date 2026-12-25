// Ask AI: the field, its suggestions, and the answer in the panel over its line.

// A quick look at the answer, also while it is written: a panel that slides up from the line
// of Ask AI. Asking opens it, with the first words; closed by the user it stays closed for that
// question. Each prompt has its own. The bar is replaced at every bit of text, so the panel is
// put back, with its place: at the end while that is in view.
var peeks = {}, peekAt = null, barWas = null;
function peeking() { var bar = askBar(); return !!bar && bar.classList.contains('peek'); }
function syncPeek() {
  var bar = askBar();
  if (!bar) return;
  var on = !!peeks[bar.dataset.prompt] && !!bar.querySelector('.aiprop, .aidraft');
  if (on) {
    var line = bar.querySelector('.aislot').getBoundingClientRect(), area = document.querySelector('#stage .stagearea');
    var above = line.top - (area || document.getElementById('main')).getBoundingClientRect().top;
    var below = window.innerHeight - line.bottom - 100; // not over Generate
    var down = above < Math.min(200, below);
    bar.style.setProperty('--peekh', Math.max(120, down ? below : above) + 'px');
    bar.classList.toggle('down', down);
  }
  if (on !== bar.classList.contains('peek')) { bar.classList.toggle('peek', on); syncGenRev(); }
  var c = bar.querySelector('.aislot .chev'), r = bar.querySelector('[data-review]');
  if (c) c.setAttribute('aria-expanded', String(on));
  if (r) r.classList.toggle('go', !on); // open, the panel has the big one
}
function slidePeek(bar) {
  bar.classList.add('sliding');
  setTimeout(function () { bar.classList.remove('sliding'); }, 250);
}
function setPeek(on) {
  var bar = askBar();
  if (on) peeks[bar.dataset.prompt] = true; else delete peeks[bar.dataset.prompt];
  slidePeek(bar);
  syncPeek();
  var d = bar.querySelector('.aidraft .aidiff');
  if (on && d) d.scrollTop = d.scrollHeight;
}
document.addEventListener('htmx:beforeSwap', function (e) {
  var bar = e.detail.target && e.detail.target.id === 'aibar' && e.detail.target, d = bar && bar.querySelector('.aidraft .aidiff');
  barWas = bar && { prompt: bar.dataset.prompt, asked: !!bar.querySelector('.aislot[data-started]'), form: !!bar.querySelector('.aiask'), peek: peeking() };
  peekAt = d && { top: d.scrollTop, end: d.scrollHeight - d.scrollTop - d.clientHeight < 30 };
});
document.addEventListener('htmx:afterSwap', function () {
  var bar = askBar(), was = barWas;
  barWas = null;
  if (bar && was && was.prompt === bar.dataset.prompt) { // a new question, a retry, or an answer back by Undo
    if (bar.querySelector('.aislot[data-started]') ? !was.asked : was.form && proposal()) peeks[was.prompt] = true;
    else if (bar.querySelector('.aiask')) delete peeks[was.prompt];
  }
  syncPeek();
  if (was && !was.peek && peeking()) slidePeek(bar);
  var d = document.querySelector('#aibar .aidraft .aidiff');
  if (d && peekAt) d.scrollTop = peekAt.end ? d.scrollHeight : peekAt.top;
  peekAt = null;
});
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncPeek); });
window.addEventListener('resize', syncPeek);
// The divider and the big view move the line.
new MutationObserver(syncPeek).observe(document.documentElement, { attributes: true, attributeFilter: ['class', 'style'] });
// The whole line opens and closes it. A mouse acts on press, as for Stop: the line can be
// replaced before the release.
function peekLine(e) {
  var l = e.target.closest && e.target.closest('.ailine');
  return l && l.querySelector('[data-aipeek]') && !fullPage();
}
document.addEventListener('pointerdown', function (e) {
  if (e.button === 0 && peekLine(e)) { e.preventDefault(); setPeek(!peeking()); }
});
document.addEventListener('click', function (e) {
  if (e.detail === 0 && peekLine(e)) setPeek(!peeking()); // the keyboard
});
// "Accept and generate": Generate is pressed once the text is in the editor and the page has
// settled (the regions the new revision refreshes may bring a new editor).
var genWait = 0, beforeAccept = '';
document.addEventListener('htmx:beforeRequest', function (e) {
  var el = e.detail.elt;
  if (!el.closest || !el.closest('.aiprop')) return;
  clearInterval(genWait);
  if (editor()) beforeAccept = editor().value;
  if (!el.matches('[data-acceptgo]')) return;
  var tries = 0, id = askBar().dataset.prompt;
  genWait = setInterval(function () {
    var b = document.getElementById('genbtn'), ed = editor(), bar = askBar();
    if (++tries > 300 || !bar || bar.dataset.prompt !== id) { clearInterval(genWait); return; }
    if (!b || b.disabled || !ed || !ed.value.trim() || document.querySelector('.htmx-request') || proposal()) return;
    clearInterval(genWait);
    b.click();
  }, 100);
});
document.addEventListener('htmx:afterRequest', function (e) {
  var el = e.detail.elt;
  if (el.matches && el.matches('[data-acceptgo]') && !e.detail.successful) clearInterval(genWait);
  if (el.id === 'genbtn' && e.detail.successful) setFullPage(false); // back to where the image will show
});
// Generate beside an answer is the choice of the own text: the answer goes.
document.addEventListener('htmx:configRequest', function (e) {
  if (e.detail.elt.id === 'genbtn' && reviewing()) e.detail.parameters.dropai = '1';
});
document.addEventListener('input', function (e) {
  var w = document.querySelector('.aiwarn');
  if (w && e.target.matches('textarea.ed')) w.hidden = false;
});
// An answer that went, by Accept too, comes back with Undo; Accept also gives back the text.
document.addEventListener('mig:aidropped', function (e) {
  var d = e.detail, text = beforeAccept;
  keepAsk(d.prompt, ''); // done with that question
  setTimeout(function () { // over the notice of the queue
    toastUndo(d.say, function () {
      post('/prompts/' + d.prompt + '/ai/restore', {}).then(function () {
        var bar = askBar();
        if (d.say === 'Accepted.' && bar && bar.dataset.prompt === String(d.prompt)) htmx.trigger(document.body, 'mig:settext', { text: text });
      });
    });
  });
});

// The Ask field grows with its text. Enter sends, Shift+Enter makes a line.
function growAsk(f) {
  f.rows = 1;
  while (f.rows < 12 && f.scrollHeight > f.clientHeight + 2) f.rows++;
}
function fillAsk(f, text) { f.value = text; growAsk(f); }
document.addEventListener('input', function (e) {
  if (e.target.matches && e.target.matches('.aireq')) growAsk(e.target);
});
document.addEventListener('keydown', function (e) {
  if (e.key !== 'Enter' || e.shiftKey || e.isComposing || !e.target.matches || !e.target.matches('.aireq')) return;
  e.preventDefault();
  e.target.form.requestSubmit();
});
// A ready-made request from the ⋮ menu is only put there, to be changed or sent.
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-fillask]'), f = document.querySelector('.aireq');
  if (!b || !f) return;
  if (b.hasAttribute('data-needstext') && editor() && !editor().value.trim()) { toast('There is no prompt to change yet.'); return; }
  f.focus();
  f.select();
  // Undoable, as it may replace something typed.
  if (!document.execCommand('insertText', false, b.dataset.fillask)) f.value = b.dataset.fillask;
  growAsk(f);
  f.setSelectionRange(f.value.length, f.value.length);
  f.scrollTop = f.scrollHeight;
});
// One for an edit is the instruction itself: it goes into the editor, below what is
// there, with its first [part] selected to type over it.
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-filledit]'), ed = b && editor();
  if (!ed) return;
  var text = b.dataset.filledit, blank = !ed.value.trim();
  ed.focus();
  ed.setSelectionRange(blank ? 0 : ed.value.length, ed.value.length);
  if (!blank && !/\n$/.test(ed.value)) text = '\n' + text;
  if (!document.execCommand('insertText', false, text)) { // as in mig:settext
    ed.setRangeText(text, ed.selectionStart, ed.selectionEnd, 'end');
    ed.dispatchEvent(new Event('input', { bubbles: true }));
  }
  var end = ed.selectionEnd, part = /\[[^\]\n]+\]/.exec(text);
  if (part) ed.setSelectionRange(end - text.length + part.index, end - text.length + part.index + part[0].length);
});
// Typing there suggests what was asked before with these words; arrow down shows them also
// in an empty field. Nothing is chosen until the arrows do it, so that Enter still sends
// what is typed.
var sugTimer = 0, sugFor = null;
function sugList() { var l = document.getElementById('asksug'); return l && !l.hidden ? l : null; }
function closeSug() {
  clearTimeout(sugTimer);
  sugFor = null;
  var l = document.getElementById('asksug'), f = askField();
  if (l) { l.hidden = true; l.replaceChildren(); }
  if (f) { f.setAttribute('aria-expanded', 'false'); f.removeAttribute('aria-activedescendant'); }
}
function suggest(f) {
  var q = f.value;
  sugFor = q;
  fetch('/prompts/' + askBar().dataset.prompt + '/ai/suggest?q=' + encodeURIComponent(q), { credentials: 'same-origin' }).then(function (r) {
    return r.ok ? r.text() : '';
  }).then(function (t) {
    if (f !== askField() || sugFor !== q || f.value !== q || document.activeElement !== f) return;
    if (!t.trim()) { closeSug(); return; }
    var l = document.getElementById('asksug');
    if (!l) {
      l = document.createElement('div');
      l.id = 'asksug';
      l.setAttribute('role', 'listbox');
      l.setAttribute('aria-label', 'Suggestions');
      l.addEventListener('mousedown', function (e) { e.preventDefault(); }); // the field keeps the focus
      f.closest('.askbox').appendChild(l);
    }
    l.innerHTML = t;
    l.hidden = false;
    l.scrollTop = 0;
    f.setAttribute('aria-expanded', 'true');
    f.removeAttribute('aria-activedescendant');
  }, closeSug);
}
function pickSug(l, by) {
  var all = Array.prototype.slice.call(l.children), at = all.findIndex(function (x) { return x.getAttribute('aria-selected') === 'true'; });
  // Past either end nothing is chosen: back in what is typed.
  at = at < 0 && by < 0 ? all.length - 1 : at + by;
  all.forEach(function (x, i) { x.setAttribute('aria-selected', String(i === at)); });
  if (all[at]) { all[at].scrollIntoView({ block: 'nearest' }); askField().setAttribute('aria-activedescendant', all[at].id); }
  else askField().removeAttribute('aria-activedescendant');
}
document.addEventListener('input', function (e) {
  if (!e.target.matches || !e.target.matches('.aireq')) return;
  var f = e.target;
  clearTimeout(sugTimer);
  if (f.value.trim().length < 2 || /\n/.test(f.value)) { closeSug(); return; }
  sugTimer = setTimeout(function () { suggest(f); }, 120);
});
document.addEventListener('keydown', function (e) {
  if (e.isComposing || !e.target.matches || !e.target.matches('.aireq')) return;
  var l = sugList(), on = l && l.querySelector('[aria-selected=true]');
  if (e.key === 'Escape' && l) closeSug();
  else if (e.key === 'ArrowDown' && l) pickSug(l, 1);
  else if (e.key === 'ArrowUp' && l) pickSug(l, -1);
  else if (e.key === 'ArrowDown' && !/\n/.test(e.target.value)) suggest(e.target);
  else if ((e.key === 'Enter' && !e.shiftKey || e.key === 'Tab') && on) on.click();
  else { if (e.key === 'Enter' && !e.shiftKey) closeSug(); return; }
  e.preventDefault();
  e.stopPropagation();
}, true);
document.addEventListener('click', function (e) { if (e.target.closest('#asksug, .aiask')) closeSug(); }); // one was put in, or Ask
document.addEventListener('focusout', function (e) { if (e.target.matches && e.target.matches('.aireq')) closeSug(); });
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-askclear]'), f = b && b.parentNode.querySelector('.aireq');
  if (!f) return;
  f.focus();
  f.select();
  if (!document.execCommand('delete')) { f.value = ''; keepAsk(askBar().dataset.prompt, ''); } // undoable, as above
  growAsk(f);
});
// What stands in the Ask field is kept for each prompt until this browser tab closes: it
// is there again after a look at other pages, and what was asked comes back when its
// answer fails, to be tried in other words. One accepted, discarded or cancelled is done.
var asks = {}; // by prompt id: text, and whether it was sent
try { asks = JSON.parse(sessionStorage.getItem('mig.asks')) || {}; } catch (_) {}
function keepAsk(id, text, sent) {
  if (text) asks[id] = { text: text, sent: !!sent };
  else delete asks[id];
  try { sessionStorage.setItem('mig.asks', JSON.stringify(asks)); } catch (_) {}
}
function askBar() { return document.getElementById('aibar'); }
function askField() { var bar = askBar(); return bar && bar.querySelector('.aireq'); }
function refillAsk() {
  var f = askField(), id = f && askBar().dataset.prompt;
  if (!f || f.value || !asks[id]) return;
  fillAsk(f, asks[id].text);
  keepAsk(id, f.value);
}
document.addEventListener('input', function (e) {
  if (e.target === askField()) keepAsk(askBar().dataset.prompt, e.target.value);
});
document.addEventListener('htmx:beforeRequest', function (e) {
  if (e.target.matches && e.target.matches('.aiask')) keepAsk(askBar().dataset.prompt, askField().value, true);
});
// A new prompt can get the number of a deleted one, but not its text.
document.addEventListener('htmx:beforeOnLoad', function (e) {
  var to = /[?&]prompt=(\d+)/.exec(e.detail.xhr.getResponseHeader('HX-Redirect') || '');
  if (to && /^\/(prompts|prompts\/\d+\/copy|images\/\d+\/edit)(\?|$)/.test(e.detail.requestConfig.path)) { keepAsk(to[1], ''); keepSeeds(to[1], ''); delete advs[to[1]]; keepAdv(to[1]); }
});
document.addEventListener('submit', function (e) {
  if (e.target.matches('form[action="/logout"]')) try { sessionStorage.removeItem('mig.asks'); sessionStorage.removeItem('mig.chat'); sessionStorage.removeItem('mig.seeds'); sessionStorage.removeItem('mig.size'); sessionStorage.removeItem('mig.count'); sessionStorage.removeItem('mig.adv'); } catch (_) {}
});
// The cursor outlives a refresh of the bar, which any AI job can cause.
var askTyped = null;
document.addEventListener('htmx:beforeSwap', function () {
  var f = askField();
  askTyped = f && { prompt: askBar().dataset.prompt, field: f, focus: document.activeElement === f, from: f.selectionStart, to: f.selectionEnd };
});
document.addEventListener('htmx:afterSwap', function (e) {
  var info = e.detail.requestConfig, bar = askBar(), f = askField(), was = askTyped;
  askTyped = null;
  if (!bar) return;
  var id = bar.dataset.prompt;
  if (info && /\/ai\/discard/.test(info.path)) keepAsk(id, '');
  if (info && /\/ai\/accept/.test(info.path) && !proposal() && asks[id] && asks[id].sent) keepAsk(id, '');
  if (!f || was && was.field === f) return;
  refillAsk();
  if (was && was.prompt === id && was.focus) { f.focus(); f.setSelectionRange(was.from, was.to); }
});
document.addEventListener('htmx:historyRestore', refillAsk);
refillAsk();

// What became of an AI job: tell about an error (an answer shows in the bar).
// (On <body>, as the mig:* events do not bubble.)
document.body.addEventListener('mig:ai', function (e) {
  var n;
  try { n = JSON.parse(e.detail.data || '{}'); } catch (_) { return; }
  var bar = document.getElementById('aibar');
  if (!bar || String(n.prompt) !== bar.dataset.prompt) return;
  if (n.error) { toast('AI: ' + n.error, 15000); return; }
});
