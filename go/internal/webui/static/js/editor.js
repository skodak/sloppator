// The text of the prompt, and copying texts.

// The editor. New text (AI Accept, Revert changes) goes in by selecting all
// and inserting, never by setting .value, so Cmd+Z undoes it.
function proposal() { return document.querySelector('.aiprop'); }
// The answer is seen, beside the text or in the panel over its line.
function reviewing() { return !!proposal() && (fullPage() || peeking()); }
// A prompt with nothing in the editor (an edit only beside an answer, else it asks) has
// nothing to generate, unless an older revision is chosen: Ask is the way on, and looks it.
function syncProposal() {
  var b = document.getElementById('genbtn');
  if (!b) return;
  if (!b.dataset.title) b.dataset.title = b.title;
  var ed = editor(), empty = (b.hasAttribute('data-needtext') || proposal()) && ed && !ed.value.trim() && !genRev;
  b.disabled = empty;
  b.title = empty ? 'Write the text first, or ask the AI to write it' : b.dataset.title;
  var ask = document.querySelector('#aibar form.aiask button:not([type])');
  if (ask) ask.classList.toggle('go', !!empty);
}
document.addEventListener('DOMContentLoaded', syncProposal);
document.addEventListener('htmx:afterSwap', syncProposal);
document.addEventListener('input', function (e) { if (e.target.matches && e.target.matches('textarea.ed')) setTimeout(syncProposal); });
document.addEventListener('change', function (e) { if (e.target.id === 'grev') setTimeout(syncProposal); });
document.addEventListener('mig:settext', function () { setTimeout(syncProposal); });
function editor() { return document.querySelector('textarea.ed'); }
document.addEventListener('mig:settext', function (e) {
  var ed = editor();
  if (!ed || e.detail.part && ed.id !== 'editor-' + e.detail.part) return; // another prompt or part by now
  closeAgain(); // "Unsaved changes" with its Revert: a hidden field takes no text
  putText(ed, e.detail.text);
});
// Revert and Restore revision change marks too, which Cmd+Z does not bring back.
document.addEventListener('mig:draftgone', function (e) {
  fire('images');
  toastUndo(e.detail.say, function () {
    fetch('/draft-undo/' + e.detail.undo, { method: 'POST', credentials: 'same-origin', headers: { 'X-CSRF-Token': document.body.dataset.csrf } }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { toast(t.trim() || 'Request failed'); });
      return r.json().then(function (d) {
        htmx.trigger(document.body, 'mig:settext', d);
        fire('images');
      });
    }).catch(function () { toast('sloppator is not reachable.'); });
  });
});
function putText(ed, text) {
  if (ed.value === text) return;
  ed.focus();
  ed.select();
  if (!document.execCommand(text === '' ? 'delete' : 'insertText', false, text)) {
    ed.value = text; // no execCommand: no undo, but the right text
    ed.dispatchEvent(new Event('input', { bubbles: true }));
  }
}
// What of a song will be sung, by the rule of gen.SplitSong: a forgotten [verse] is seen here before the song is made.
function syncSong() {
  var out = document.getElementById('songsum'), ed = editor();
  if (!out || !ed) return;
  var at = ed.value.search(/^[ \t]*\[/m), n = at < 0 ? 0 : ed.value.slice(at).split('\n').filter(function (l) { return l.trim() && !/^[ \t]*\[/.test(l); }).length;
  out.textContent = genRev || !ed.value.trim() ? '' : at < 0 ? 'No lyrics' : n + (n === 1 ? ' line to sing' : ' lines to sing');
}
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore', 'input', 'change', 'mig:settext'].forEach(function (type) { document.addEventListener(type, function () { setTimeout(syncSong); }); });

// The draft is saved a moment after the last key (page.html). Who leaves sooner, by a click, Back, a reload
// or closing the tab, takes that field away, and its save with it: then it is sent here.
var typed = null; // the editor with text that is not saved yet
document.addEventListener('input', function (e) { if (e.target.matches && e.target.matches('textarea.ed')) typed = e.target; });
document.addEventListener('htmx:beforeRequest', function (e) { if (e.target === typed) typed.dataset.sent = typed.value; });
document.addEventListener('htmx:afterRequest', function (e) {
  if (e.target === typed && e.detail.successful && typed.dataset.sent === typed.value) typed = null;
});
function saveTyped() {
  if (!typed) return;
  var body = new URLSearchParams({ text: typed.value }), id = typed.id.replace('editor-', '');
  typed = null;
  fetch('/parts/' + id + '/draft', {
    method: 'POST', credentials: 'same-origin', body: body,
    keepalive: body.toString().length < 60000, // survives the page; browsers take only 64 KB so
    headers: { 'X-CSRF-Token': document.body.dataset.csrf }
  }).catch(function () { toast('sloppator is not reachable: the last change of the text is not saved.'); });
}
document.addEventListener('htmx:beforeSwap', function (e) { if (typed && e.detail.target && e.detail.target.contains(typed)) saveTyped(); });
// beforeunload comes before the next page is asked for, so that a reload shows it; pagehide where there is none.
['popstate', 'beforeunload', 'pagehide'].forEach(function (type) { window.addEventListener(type, saveTyped); });
// A shortcut of edits: Request edit before the first instruction, with the editor empty and
// a request in the Ask field (data-first), asks the AI.
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('#genbtn'), ed = editor();
  var f = document.querySelector('#aibar form.aiask[data-first]'), req = f && f.querySelector('[name=request]');
  if (!b || !ed || ed.value.trim() || !req || !req.value.trim()) return;
  e.preventDefault();
  e.stopPropagation();
  htmx.trigger(f, 'submit');
}, true);
document.addEventListener('click', function (e) { if (e.target.closest('[data-review]')) setFullPage(true); });

// "Copy to clipboard", on the page of a revision, in chats and dialogs. The browser has navigator.clipboard only on https and localhost;
// elsewhere a field inside the dialog, as nothing outside it can be selected.
function copyText(text, near) {
  if (navigator.clipboard) return navigator.clipboard.writeText(text);
  var t = document.createElement('textarea');
  t.value = text;
  t.className = 'copyfield';
  near.parentNode.appendChild(t);
  t.select();
  var ok = document.execCommand('copy');
  t.remove();
  near.focus();
  return ok ? Promise.resolve() : Promise.reject();
}
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-copytext]');
  if (!b) return;
  var box = b.closest('.revpage, .dlgform, .cmsg, .imginfo');
  var code = b.closest('.mdcode'); // a block in an answer: only that
  var text = (code ? code.querySelector('code') : box.querySelector('.copytext') || box.querySelector('.rotext')).textContent;
  if (b.matches('.ccopy')) { // an icon: a tick instead of words
    copyText(text, b).then(function () {
      b.classList.add('done');
      setTimeout(function () { b.classList.remove('done'); }, 2000);
    }, function () { toast('Could not copy.'); });
    return;
  }
  var word = b.querySelector('span') || b, label = b.dataset.label || (b.dataset.label = word.textContent); // its icon stays
  function say(what) { // on the button: a toast would be under the dialog
    word.textContent = what;
    setTimeout(function () { word.textContent = label; }, 2000);
  }
  copyText(text, b).then(function () { say('Copied'); }, function () { say('Could not copy'); });
});
document.addEventListener('keydown', function (e) {
  if ((e.metaKey || e.ctrlKey) && e.key === 's') {
    var b = document.getElementById('savebtn');
    if (b) { e.preventDefault(); b.click(); }
  }
});
