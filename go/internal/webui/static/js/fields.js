// Fields of any form: names, the cursor, tokens, remembered choices, no spelling checks.

// Enter in a name field (prompt, collection, archive, chat) saves it, as before, and
// leaves the field, which then looks as it does when not edited. Esc puts back what
// it had when it was entered, and leaves it without saving.
document.addEventListener('focusin', function (e) {
  if (e.target.matches && e.target.matches('input.title')) e.target.dataset.was = e.target.value;
});
document.addEventListener('keydown', function (e) {
  if (e.isComposing || !e.target.matches || !e.target.matches('input.title')) return;
  var f = e.target;
  if (e.key === 'Enter') setTimeout(function () { f.blur(); }); // after the form's submit
  else if (e.key === 'Escape') {
    e.preventDefault();
    e.stopPropagation();
    if (f.dataset.was !== undefined) f.value = f.dataset.was; // no change, so nothing is saved
    f.blur();
  }
}, true);

// A field with text in it begins with the cursor at the end, however it gets the focus: a
// browser puts it at the start of text that came with the page. A click puts it where it
// clicks, and a field left before keeps its place.
var entered = new WeakSet();
document.addEventListener('pointerdown', function (e) { if (e.target.matches && e.target.matches('input, textarea')) entered.add(e.target); }, true);
document.addEventListener('focusin', function (e) {
  var f = e.target;
  if (!f.matches || !f.matches('input, textarea') || entered.has(f)) return;
  entered.add(f);
  if (!f.value || f.selectionStart !== 0 || f.selectionEnd !== 0) return; // null where it has no cursor
  f.setSelectionRange(f.value.length, f.value.length);
  if (f.matches('textarea')) f.scrollTop = f.scrollHeight;
});

// A name that is only suggested (data-suggested) is there to be replaced: the first click into the field selects it, the next
// one puts the cursor. Not once it was changed, nor when the mouse selected a part of it.
var suggestedClick = null;
document.addEventListener('pointerdown', function (e) {
  var f = e.target.closest && e.target.closest('[data-suggested]');
  suggestedClick = f && f !== document.activeElement && f.value === f.defaultValue ? f : null;
}, true);
document.addEventListener('click', function (e) {
  var f = suggestedClick;
  suggestedClick = null;
  if (f && e.target === f && f.selectionStart === f.selectionEnd) f.select();
});

// Token field: the ticked things are
// pills in front of a text input; typing, a click or an arrow lists the
// others. Each pill holds its checkbox, so the form needs nothing from here.
function tokInput(box) { return box.querySelector('input[type=text]'); }
function tokLeft(box, q) {
  return Array.prototype.filter.call(box.querySelectorAll('.token'), function (t) {
    return !t.querySelector('input').checked && t.children[1].textContent.toLowerCase().indexOf(q.trim().toLowerCase()) >= 0;
  });
}
function tokClose(box, keep) {
  var i = tokInput(box);
  box.querySelector('ul').hidden = true;
  i.setAttribute('aria-expanded', 'false');
  i.removeAttribute('aria-activedescendant');
  if (!keep) i.value = ''; // not chosen: it must not look like a value
}
function tokActive(box, n) {
  var all = box.querySelectorAll('li[role]'), i = tokInput(box);
  all.forEach(function (l, k) { l.classList.toggle('on', k === n); l.setAttribute('aria-selected', String(k === n)); });
  if (all[n]) { i.setAttribute('aria-activedescendant', all[n].id); all[n].scrollIntoView({ block: 'nearest' }); }
  else i.removeAttribute('aria-activedescendant');
}
function tokOpen(box) {
  var ul = box.querySelector('ul'), i = tokInput(box), left = tokLeft(box, i.value);
  ul.replaceChildren.apply(ul, left.map(function (t, n) {
    var li = document.createElement('li');
    li.id = ul.id + '-' + n;
    li.setAttribute('role', 'option');
    li.textContent = t.children[1].textContent;
    li.token = t;
    return li;
  }));
  if (!left.length) {
    var none = document.createElement('li');
    none.textContent = i.value.trim() ? 'Nothing like that.' : 'All of them are in.';
    ul.append(none);
  }
  ul.hidden = false;
  i.setAttribute('aria-expanded', 'true');
  tokActive(box, 0);
}
function tokSet(box, token, on) {
  var i = tokInput(box);
  token.querySelector('input').checked = on;
  if (on) i.before(token); // in the order they were added
  i.setCustomValidity(box.querySelector('.token :checked') ? '' : 'Add at least one.');
  tokClose(box);
  i.focus();
  box.dispatchEvent(new Event('change', { bubbles: true }));
}
document.addEventListener('mousedown', function (e) {
  if (e.target.closest('.tokens li')) e.preventDefault(); // the field keeps the focus
});
document.addEventListener('click', function (e) {
  var box = e.target.closest('.tokens');
  if (!box) return;
  var li = e.target.closest('li'), b = e.target.closest('.token button');
  if (li) { if (li.token) tokSet(box, li.token, true); }
  else if (b) tokSet(box, b.closest('.token'), false);
  else if (!e.target.closest('.token')) { tokInput(box).focus(); tokOpen(box); }
});
document.addEventListener('input', function (e) {
  if (e.target.matches && e.target.matches('.tokens input[type=text]')) tokOpen(e.target.closest('.tokens'));
});
document.addEventListener('focusout', function (e) {
  if (e.target.matches && e.target.matches('.tokens input[type=text]')) tokClose(e.target.closest('.tokens'));
});
document.addEventListener('keydown', function (e) {
  if (!e.target.matches || !e.target.matches('.tokens input[type=text]') || e.isComposing) return;
  var box = e.target.closest('.tokens'), open = !box.querySelector('ul').hidden;
  var all = Array.prototype.slice.call(box.querySelectorAll('li[role]')), n = all.findIndex(function (l) { return l.classList.contains('on'); });
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    if (!open) tokOpen(box);
    else if (all.length) tokActive(box, (n + (e.key === 'ArrowDown' ? 1 : all.length - 1)) % all.length);
  } else if (e.key === 'Enter' && open) {
    e.preventDefault();
    if (all[n]) tokSet(box, all[n].token, true);
  } else if (e.key === 'Escape' && open) {
    e.preventDefault(); // only the list closes, the dialog stays
    tokClose(box);
  } else if (e.key === 'Backspace' && !e.target.value && !e.repeat) {
    var on = box.querySelectorAll('.token:has(:checked)');
    if (on.length) tokSet(box, on[on.length - 1], false);
  }
});

// A select, a checkbox or a set of radio buttons with data-remember keeps its choice in this browser.
function rememberSelects() {
  document.querySelectorAll('[data-remember]:not([data-remembered])').forEach(function (s) {
    s.dataset.remembered = '1';
    try {
      var v = localStorage.getItem(s.dataset.remember);
      if (s.type === 'checkbox') { if (v) s.checked = v === '1'; }
      else if (s.type === 'radio') { if (v === s.value) s.checked = true; }
      else if (v && Array.prototype.some.call(s.options, function (o) { return o.value === v; })) s.value = v;
    } catch (_) {}
  });
}
document.addEventListener('change', function (e) {
  var s = e.target;
  if (s.matches && s.matches('[data-remember]')) try { localStorage.setItem(s.dataset.remember, s.type === 'checkbox' ? (s.checked ? '1' : '0') : s.value); } catch (_) {}
});
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, rememberSelects); });

// No spelling or grammar checks anywhere: they send the typed text away (enhanced spell
// check, Microsoft Editor, Grammarly), and Ask AI is there to fix the text. spellcheck and
// writingsuggestions are off on <html>; extensions want their own marks on each field.
function noGrammar(root) {
  if (!root.querySelectorAll) return;
  var fields = Array.prototype.slice.call(root.querySelectorAll('textarea, input:not([type]), input[type=text], input[type=search]'));
  if (root.matches && root.matches('textarea, input')) fields.push(root);
  fields.forEach(function (f) {
    f.setAttribute('data-gramm', 'false');
    f.setAttribute('data-gramm_editor', 'false');
    f.setAttribute('data-enable-grammarly', 'false');
  });
}
document.addEventListener('htmx:load', function (e) { noGrammar(e.detail.elt); });
document.addEventListener('DOMContentLoaded', function () { noGrammar(document.body); });
