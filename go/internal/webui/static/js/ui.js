// Toasts, dialogs, ⋮ menus and the folder column.

// Toast: errors from any action (plain-text 4xx/5xx), and notices like Undo.
var toastTimer = null;
function toast(html, ms) {
  var t = document.getElementById('toast');
  if (!t) return;
  if (html !== null) t.textContent = html;
  t.classList.add('show');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(function () { t.classList.remove('show'); }, ms || 8000);
}
// toastUndo says what was done, with a button to take it back.
function toastUndo(text, undo) {
  toast(text, 15000);
  var b = document.createElement('button');
  b.type = 'button';
  b.textContent = 'Undo';
  b.addEventListener('click', function () {
    document.getElementById('toast').classList.remove('show');
    undo();
  });
  document.getElementById('toast').append(' ', b);
}
document.addEventListener('htmx:responseError', function (e) {
  toast((e.detail.xhr.responseText || 'Request failed').trim());
});
document.addEventListener('htmx:sendError', function () { toast('sloppator is not reachable.'); });
document.addEventListener('htmx:afterSwap', function (e) {
  var t = e.detail.target;
  if (t && t.id === 'toast') { if (!t.textContent.trim()) t.classList.remove('show'); else toast(null, 15000); }
});
document.addEventListener('htmx:oobAfterSwap', function (e) {
  var t = e.detail.target || e.target;
  if (t && t.id === 'toast') toast(null, 15000);
});

// Dialog: content arrives in #dlgbody; mig:dlgclose (HX-Trigger) or a
// [data-dlgclose] button closes it. Opened after settle, once htmx has bound
// the new form: before that, a quick Enter would submit it natively.
document.addEventListener('htmx:afterSettle', function (e) {
  if (e.detail.target && e.detail.target.id === 'dlgbody') {
    var d = document.getElementById('dlg');
    if (!d.open) d.showModal();
    var f = d.querySelector('[autofocus]');
    if (f) f.focus();
  }
});
// A dialog or a menu is open: the keys are for it.
function dialogOpen() { return !!document.querySelector('dialog[open], :popover-open'); }
function closeDialog() {
  var d = document.getElementById('dlg');
  if (d && d.open) d.close();
}
document.addEventListener('mig:dlgclose', function () {
  closeDialog();
  setTimeout(closeSide); // it goes with the form, on which the other events of the answer still fire
});
document.addEventListener('click', function (e) { // a LoRA in Settings
  var b = e.target.closest('[data-rowdel]');
  if (b) b.closest('.lorarow').remove();
});
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-dlgclose]')) closeDialog();
  else if (e.target.id === 'dlg') closeDialog(); // backdrop
});
document.addEventListener('close', function (e) {
  if (e.target.id === 'dlg') document.getElementById('dlgbody').innerHTML = '';
}, true);

// ⋮ menus. All share one popover outside the columns, so that a column's
// refresh does not close an open menu; it is filled from the <template> in
// the button. The browser closes it (click elsewhere, Esc).
var menuBtn = null, menuWas = null;
function menuEl() { return document.getElementById('menu'); }
function openMenu(b) {
  var m = menuEl(), r = b.getBoundingClientRect();
  m.replaceChildren(b.querySelector('template').content.cloneNode(true));
  htmx.process(m);
  if (menuBtn) menuBtn.removeAttribute('aria-expanded'); // straight from another menu
  menuBtn = b;
  b.setAttribute('aria-expanded', 'true');
  m.showPopover();
  var w = m.offsetWidth, h = m.offsetHeight;
  var x = r.left + w + 8 > window.innerWidth ? r.right - w : r.left;
  var y = r.bottom + h + 8 > window.innerHeight ? r.top - h - 2 : r.bottom + 2;
  m.style.setProperty('left', Math.max(8, x) + 'px');
  m.style.setProperty('top', Math.max(8, y) + 'px');
  m.querySelector('button').focus();
}
// A press outside an open menu closes it before the click comes. That click
// does nothing more (it would open the image or folder that happens to be
// there), except on another menu's button.
document.addEventListener('pointerdown', function (e) {
  var m = menuEl();
  menuWas = m && m.matches(':popover-open') ? menuBtn : null;
}, true);
document.addEventListener('click', function (e) {
  var was = menuWas, b = e.target.closest('[data-menu]');
  menuWas = null;
  if (!was || !e.detail || e.target.closest('#menu') || (b && b !== was)) return; // detail 0: from the keyboard
  e.preventDefault();
  e.stopImmediatePropagation();
}, true);
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-menu]');
  if (b) openMenu(b);
  else if (e.target.closest('#menu button')) menuEl().hidePopover();
});
document.addEventListener('toggle', function (e) {
  if (e.target.id !== 'menu' || e.newState !== 'closed' || !menuBtn) return;
  if (!menuEl().matches(':popover-open')) { menuBtn.removeAttribute('aria-expanded'); menuBtn = null; }
}, true);
// The mouse moves the focus along, so that only one item is highlighted and
// the arrows go on from there.
document.addEventListener('pointermove', function (e) {
  var b = e.target.closest && e.target.closest('#menu button');
  if (b && b !== document.activeElement) b.focus({ preventScroll: true });
});
// Capture phase: the arrows move in the menu, not through the images.
document.addEventListener('keydown', function (e) {
  if (!e.target.closest || !e.target.closest('#menu')) return;
  var all = Array.prototype.slice.call(menuEl().querySelectorAll('button')), i = all.indexOf(e.target);
  var to = { ArrowDown: (i + 1) % all.length, ArrowUp: (i - 1 + all.length) % all.length, Home: 0, End: all.length - 1 }[e.key];
  if (to === undefined) return;
  e.preventDefault();
  e.stopPropagation();
  all[to].focus();
}, true);

// The sidebar button shows and hides the folders (.nofold on <html>, remembered), which leaves the icons. A
// prompt dragged onto it shows the column until the drop.
var rootClass = document.documentElement.classList;
try { if (localStorage.getItem('mig.nofold')) rootClass.add('nofold'); } catch (_) {}
function showFolders(on) {
  rootClass.toggle('nofold', !on);
  widthChanged();
  syncFoldBtn();
}
function syncFoldBtn() {
  var b = document.querySelector('[data-folders]');
  if (b) b.setAttribute('aria-expanded', String(!rootClass.contains('nofold')));
  b = document.querySelector('[data-mid]');
  if (b) b.setAttribute('aria-expanded', String(!rootClass.contains('nomid')));
}
// The button beside it makes the items of the folder small (.nomid). The open one, or else the first
// in view, stays at its height.
try { if (localStorage.getItem('mig.nomid')) rootClass.add('nomid'); } catch (_) {}
document.addEventListener('click', function (e) {
  if (!e.target.closest('[data-mid]')) return;
  var c = document.getElementById('prompts'), box = c.getBoundingClientRect(), on = c.querySelector('.pitem.on');
  var seen = Array.prototype.filter.call(c.querySelectorAll('.pitem'), function (x) {
    var r = x.getBoundingClientRect();
    return r.top >= box.top && r.bottom <= box.bottom;
  });
  var at = seen.indexOf(on) >= 0 ? on : seen[0], was = at && at.getBoundingClientRect().top;
  var small = rootClass.toggle('nomid');
  try { localStorage.setItem('mig.nomid', small ? '1' : ''); } catch (_) {}
  if (at) { c.scrollTop += at.getBoundingClientRect().top - was; at.scrollIntoView({ block: 'nearest' }); }
  widthChanged();
  syncFoldBtn();
});
document.addEventListener('htmx:afterSettle', syncFoldBtn);
// With nothing selected there is nothing else to do than pick a folder.
document.addEventListener('DOMContentLoaded', function () {
  if (document.querySelector('main>.empty') && !document.querySelector('#prompts .plist')) showFolders(true);
  else syncFoldBtn();
});
document.addEventListener('click', function (e) {
  if (!e.target.closest('[data-folders]')) return;
  var on = rootClass.contains('nofold');
  showFolders(on);
  try { localStorage.setItem('mig.nofold', on ? '' : '1'); } catch (_) {}
});
document.addEventListener('dragenter', function (e) {
  if (!drag || !rootClass.contains('nofold') || !e.target.closest || !e.target.closest('[data-folders]')) return;
  drag.opened = true;
  showFolders(true);
});

// A delete while the notice of the last one shows joins it: one Undo for all, and
// the notice stays for 15 seconds after the latest.
// Images join images, archive items archive items, source media source media.
document.addEventListener('htmx:configRequest', function (e) {
  var kind = /^\/images\/delete/.test(e.detail.path) ? '' : /^\/archive-files\/(\d+\/)?delete/.test(e.detail.path) ? 'archive' : /^\/sources\/\d+\/(delete|replace)/.test(e.detail.path) ? 'source' : null;
  if (kind === null) return;
  var t = document.getElementById('toast'), b = t && t.classList.contains('show') && t.querySelector('[data-join]');
  if (b && (b.dataset.joinkind || '') === kind) e.detail.parameters.join = b.dataset.join;
});

// A menu item that opens another page loads it whole, as a link does.
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('#menu [data-href]');
  if (b) location.assign(b.dataset.href);
});

// Actions announce themselves with HX-Trigger: {"mig:toast": {"text": …}}.
// The same text again drops in again, so that a second "Saved." is seen.
document.addEventListener('mig:toast', function (e) {
  var t = document.getElementById('toast');
  if (t) { t.classList.remove('show'); void t.offsetWidth; }
  toast(e.detail.text, 4000);
});
