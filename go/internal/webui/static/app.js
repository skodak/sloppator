// sloppator's only script. Handlers are delegated and the markup carries
// data-* attributes, never on* handlers: the CSP allows nothing inline.

// Live updates (events.go): one EventSource per page, opened with the epoch
// the page was rendered by. Every server event is re-dispatched as
// "mig:<topic>" on <body>; regions listen with
// hx-trigger="mig:<topic> from:body" and refetch themselves. An event
// that comes while a region's refetch is loading is lost to htmx (the
// region is replaced, and its queue with it), so the region would keep an
// answer older than the event: such a region refetches once more after
// its swap (see "missed" below). Nothing here
// runs on a timer: new live UI must listen to a hub event.
var TOPICS = ['job', 'queue', 'images', 'seen', 'prompts', 'ai', 'flags'];
var es = null, esOpened = false, esRetry = null;
var loading = {}, missed = {};
function fire(topic, data) {
  document.querySelectorAll('[hx-trigger*="mig:' + topic + ' "]').forEach(function (el) {
    if (el.id && loading[el.id]) missed[el.id] = true;
  });
  document.body.dispatchEvent(new CustomEvent('mig:' + topic, { detail: { data: data || '' } }));
}
// The selection in the URL changed without a click (a delete moved it on).
document.addEventListener('mig:moved', function () { fire('images'); });
function liveRegion(e) {
  var el = e.detail.elt;
  return el && el.id && el.getAttribute('hx-trigger') && el.getAttribute('hx-trigger').indexOf('from:body') >= 0 ? el : null;
}
document.addEventListener('htmx:beforeRequest', function (e) {
  var el = liveRegion(e);
  if (el) loading[el.id] = true;
});
// Loading lasts until the replacement has settled (htmx binds its
// triggers then): an event between the answer and that is lost too.
function regionDone(id) {
  loading[id] = false;
  if (!missed[id]) return;
  missed[id] = false;
  var now = document.getElementById(id);
  if (now) htmx.ajax('GET', now.getAttribute('hx-get'), { source: now, target: now, swap: 'outerHTML' });
}
document.addEventListener('htmx:afterRequest', function (e) {
  var el = liveRegion(e);
  if (el && !e.detail.successful) regionDone(el.id); // no swap follows
});
document.addEventListener('htmx:afterSettle', function (e) {
  var el = liveRegion(e);
  if (el && loading[el.id]) setTimeout(function () { regionDone(el.id); }, 0);
});
function connectEvents() {
  var m = document.querySelector('meta[name="mig-epoch"]');
  if (es || !m || !window.EventSource || document.body.classList.contains('login')) return;
  es = new EventSource('/events?e=' + encodeURIComponent(m.content));
  TOPICS.forEach(function (t) { es.addEventListener(t, function (e) { fire(t, e.data); }); });
  // A new server process: the page may be from an older binary.
  es.addEventListener('reload', function () { location.reload(); });
  es.onopen = function () {
    // A reconnect may have missed events; every fetch is idempotent, so
    // replay them all.
    if (esOpened) TOPICS.forEach(function (t) { fire(t); });
    esOpened = true;
  };
  es.onerror = function () {
    // CLOSED: the browser gave up (a non-200: logged out, or the stream cap).
    // Reloading lands on /login when the session is gone.
    if (es && es.readyState === EventSource.CLOSED) {
      es = null;
      esRetry = setTimeout(function () { location.reload(); }, 3000);
    }
  };
}
// Stopped from this page: nothing here works any more, so only that is said.
// The class also keeps connectEvents from trying again.
document.addEventListener('mig:stopped', function () {
  var t = document.getElementById('stoppedpage');
  if (!t) return;
  disconnectEvents();
  var page = t.content.cloneNode(true);
  document.body.className = 'login';
  document.body.replaceChildren(page);
  document.title = 'sloppator';
});
function disconnectEvents() { clearTimeout(esRetry); if (es) { es.close(); es = null; } }
document.addEventListener('DOMContentLoaded', connectEvents);
// A hidden tab drops its stream (browsers cap connections per origin over
// HTTP/1.1) and catches up on return via the onopen replay.
document.addEventListener('visibilitychange', function () {
  if (document.hidden) disconnectEvents(); else connectEvents();
});

// Column refreshes (hx-get="/col/<name>" with no query) ask for the
// selection the page is showing now, which is the URL: a strip click or a
// diff toggle pushes a new one without re-rendering every column.
document.addEventListener('htmx:configRequest', function (e) {
  var p = e.detail.path;
  if (p.indexOf('/col/') === 0 && p.indexOf('?') < 0) e.detail.path = p + location.search;
  // data-withsel: the request is about what the page shows now (the image
  // a strip click put on the stage), which only the URL knows.
  else if (e.detail.elt && e.detail.elt.hasAttribute && e.detail.elt.hasAttribute('data-withsel')) e.detail.path = p.split('?')[0] + location.search;
});

// The tab title shows the number of new images: (4) sloppator.
function showUnseen() {
  var u = document.getElementById('unseen');
  if (!u) return;
  var n = parseInt(u.dataset.count, 10) || 0;
  document.title = (n ? '(' + n + ') ' : '') + 'sloppator';
}
document.addEventListener('DOMContentLoaded', showUnseen);
document.addEventListener('htmx:afterSettle', showUnseen);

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
function closeDialog() {
  var d = document.getElementById('dlg');
  if (d && d.open) d.close();
}
document.addEventListener('mig:dlgclose', closeDialog);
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

// The editor. New text (AI Accept, Revert changes) goes in by selecting all
// and inserting, never by setting .value, so Cmd+Z undoes it.
// While an AI proposal hides the editor, nothing may act on the hidden text:
// it has to be accepted or discarded first.
function proposal() { return document.querySelector('.aiprop'); }
// A prompt (not an edit) with nothing in the editor has nothing to generate,
// unless an older revision is chosen: Ask is the way on, and looks it.
function syncProposal() {
  var b = document.getElementById('genbtn');
  if (!b) return;
  if (!b.dataset.title) b.dataset.title = b.title;
  var ed = editor(), empty = b.hasAttribute('data-needtext') && ed && !ed.value.trim() && !genRev;
  b.disabled = !!proposal() || empty;
  b.title = proposal() ? 'Accept or discard the proposal first' : empty ? 'Write the prompt first, or ask the AI to write it' : b.dataset.title;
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
  if (!ed) return;
  ed.focus();
  ed.select();
  var text = e.detail.text;
  if (!document.execCommand(text === '' ? 'delete' : 'insertText', false, text)) {
    ed.value = text; // no execCommand: no undo, but the right text
    ed.dispatchEvent(new Event('input', { bubbles: true }));
  }
});
// A shortcut of edits: Request edit before the first instruction, with the
// editor empty and a request in the Ask field (data-first), asks the AI. Its
// answer shows as always (Retry, Discard), but its Accept also requests the
// edit, with the bar as it is then. Per prompt in sessionStorage until accepted
// or discarded.
var goNext = false;
function goKey(id) { return 'mig.go.' + id; }
function goOn(id) { try { return !!sessionStorage.getItem(goKey(id)); } catch (_) { return false; } }
function goSet(id, on) { try { on ? sessionStorage.setItem(goKey(id), '1') : sessionStorage.removeItem(goKey(id)); } catch (_) {} }
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('#genbtn'), ed = editor();
  var f = document.querySelector('#aibar form.aiask[data-first]'), req = f && f.querySelector('[name=request]');
  if (!b || !ed || ed.value.trim() || !req || !req.value.trim()) return;
  e.preventDefault();
  e.stopPropagation();
  goNext = true;
  htmx.trigger(f, 'submit');
}, true);
document.addEventListener('htmx:beforeRequest', function (e) {
  var el = e.detail.elt, bar = document.getElementById('aibar');
  if (!el.matches || !bar || !bar.contains(el)) return;
  var id = bar.dataset.prompt;
  if (el.matches('form.aiask')) { goSet(id, goNext); goNext = false; return; }
  if (!goOn(id) || !el.matches('.aihead button, .aiwarn button')) return;
  if (/\/ai\/retry/.test(el.getAttribute('hx-post'))) return; // asks again: still on
  goSet(id, false);
  if (!/\/ai\/accept/.test(el.getAttribute('hx-post'))) return; // discarded
  // Generate once the text is in the editor and the page has settled (the
  // regions the new revision refreshes may bring a new editor).
  var tries = 0, wait = setInterval(function () {
    var b = document.getElementById('genbtn'), ed = editor(), bar = document.getElementById('aibar');
    if (++tries > 300 || !bar || bar.dataset.prompt !== id) { clearInterval(wait); return; }
    if (!b || b.disabled || !ed || !ed.value.trim() || document.querySelector('.htmx-request') || bar.querySelector('.aiprop')) return;
    clearInterval(wait);
    b.click();
  }, 100);
});
// Its Accept says so.
document.addEventListener('htmx:afterSettle', function (e) {
  var bar = document.getElementById('aibar'), g = document.getElementById('genbtn');
  if (!bar || e.target !== bar || !g || !goOn(bar.dataset.prompt)) return;
  bar.querySelectorAll('.aihead button.go, .aiwarn button').forEach(function (b) {
    b.textContent = b.textContent.replace(/^Accept( anyway)?$/, 'Accept$1 and ' + g.dataset.go.toLowerCase());
  });
});

// "Copy to clipboard", in the dialog of an image's prompt and over a comparison
// of revisions. The browser has navigator.clipboard only on https and localhost;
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
  var box = b.closest('.diffpane, .dlgform, .cmsg');
  var text = (box.querySelector('.copytext') || box.querySelector('.rotext')).textContent;
  var label = b.dataset.label || (b.dataset.label = b.textContent);
  function say(what) { // on the button: a toast would be under the dialog
    b.textContent = what;
    setTimeout(function () { b.textContent = label; }, 2000);
  }
  copyText(text, b).then(function () { say('Copied'); }, function () { say('Could not copy'); });
});
document.addEventListener('keydown', function (e) {
  if ((e.metaKey || e.ctrlKey) && e.key === 's') {
    var b = document.getElementById('savebtn');
    if (b) { e.preventDefault(); if (!proposal()) b.click(); }
  }
});

// Picking: over the whole page (below) a click on a thumbnail picks it, to delete
// many or add them to a collection, instead of opening it. The picks live here,
// by image id in the order of the clicks, which a collection keeps, and are put
// back on the strip after each refresh (new images arriving redraw it).
var picking = { ids: [], last: null };
function wide() { return document.documentElement.classList.contains('wide'); }
function syncPicking() {
  var strip = document.getElementById('strip');
  if (!strip) return;
  var bar = strip.querySelector('.selbar');
  var all = {};
  strip.querySelectorAll('.thumb').forEach(function (t) { all[t.dataset.image] = t; });
  picking.ids = picking.ids.filter(function (id) { return all[id]; }); // forget images that went
  Object.keys(all).forEach(function (id) {
    var i = picking.ids.indexOf(id);
    all[id].classList.toggle('picked', i >= 0);
    all[id].dataset.n = i + 1;
  });
  if (!bar) return;
  bar.querySelector('[data-seldone]').disabled = !picking.ids.length;
  var n = picking.ids.length;
  bar.querySelector('.seln').textContent = n ? n + ' selected' : 'Pick images';
  var del = bar.querySelector('[data-seldelete]');
  del.disabled = bar.querySelector('[data-selcollect]').disabled = bar.querySelector('[data-selarchive]').disabled = !n;
  del.textContent = n > 1 ? 'Delete ' + n + '…' : 'Delete…';
}
function clearPicks() { picking = { ids: [], last: null }; syncPicking(); }
document.addEventListener('htmx:afterSettle', function (e) {
  if (e.detail.target && e.detail.target.id === 'strip') syncPicking();
});
// A refreshed strip stays scrolled where it was.
var stripTop = 0;
document.addEventListener('htmx:beforeSwap', function (e) {
  if (e.detail.target && e.detail.target.id === 'strip') stripTop = e.detail.target.scrollTop;
});
document.addEventListener('htmx:afterSwap', function (e) {
  if (!e.detail.target || e.detail.target.id !== 'strip') return;
  syncPicking();
  syncVers(); // before the scroll position: opened texts take height
  syncWide();
  document.getElementById('strip').scrollTop = stripTop;
});
// A newly chosen image is scrolled into view in the history: a prompt's tile opens its
// oldest new image, which may be far down. Its own refresh, or a click in it, moves nothing.
var thumbWas = null;
function onThumb() { var on = document.querySelector('#strip .thumb.on'); return on && on.dataset.image; }
function showThumb() {
  var on = document.querySelector('#strip .thumb.on');
  if (on && on.dataset.image !== thumbWas) on.scrollIntoView({ block: 'center' });
}
document.addEventListener('htmx:beforeSwap', function () { thumbWas = onThumb(); });
document.addEventListener('htmx:afterSettle', function (e) {
  if (!e.detail.target || e.detail.target.id !== 'strip') showThumb();
});
document.addEventListener('DOMContentLoaded', showThumb);
document.addEventListener('htmx:historyRestore', function () { thumbWas = null; showThumb(); });
// The folders and prompts too, also when a click replaces the whole page. A new
// selection is scrolled into view; a mere refresh moves nothing.
var colWas = {};
function eachCol(f) {
  ['folders', 'prompts'].forEach(function (id) {
    var c = document.getElementById(id);
    if (c) f(id, c, c.querySelector('.row.on, .pitem.on'));
  });
}
function showSelected() { eachCol(function (id, c, on) { if (on) on.scrollIntoView({ block: 'nearest' }); }); }
document.addEventListener('htmx:beforeSwap', function () {
  colWas = {};
  eachCol(function (id, c, on) {
    colWas[id] = { col: c, top: c.scrollTop, on: on && on.dataset.kind + on.dataset.id, folder: on && on.dataset.folder };
  });
});
document.addEventListener('htmx:afterSwap', function () {
  eachCol(function (id, c, on) {
    var was = colWas[id];
    if (!was || was.col === c) return;
    var item = c.querySelector('.pitem');
    // Prompts of another folder start at the top.
    if (!item || !was.folder || item.dataset.folder === was.folder) c.scrollTop = was.top;
    if (on && on.dataset.kind + on.dataset.id !== was.on) on.scrollIntoView({ block: 'nearest' });
  });
  colWas = {};
});
document.addEventListener('DOMContentLoaded', showSelected);
document.addEventListener('htmx:historyRestore', showSelected);
// The halves of a collection's page stay where they were, also when the whole page
// comes anew with another prompt beside it.
var paneWas = {};
function eachPane(f) {
  ['collection', 'source', 'archive'].forEach(function (id) {
    var c = document.getElementById(id);
    if (c) f(id, c, c.dataset.collection || c.dataset.from || c.dataset.archive);
  });
}
document.addEventListener('htmx:beforeSwap', function () {
  paneWas = {};
  eachPane(function (id, c, what) { paneWas[id] = { el: c, what: what, top: c.scrollTop }; });
});
document.addEventListener('htmx:afterSwap', function () {
  eachPane(function (id, c, what) {
    var was = paneWas[id];
    if (was && was.el !== c && was.what === what) c.scrollTop = was.top;
  });
  paneWas = {};
});
// The height of the strip's heading: what sticks below it needs to know.
var headSize = new ResizeObserver(function (es) {
  document.documentElement.style.setProperty('--striph', es[es.length - 1].target.offsetHeight + 'px');
});
// And what sticks over the history: the running image and the cancel buttons.
var topSize = new ResizeObserver(function (es) {
  document.documentElement.style.setProperty('--pjtoph', es[es.length - 1].target.offsetHeight + 'px');
});
function watchHead() {
  var h = document.querySelector('#strip .striphead'), t = document.querySelector('#strip .pjtop');
  headSize.disconnect();
  topSize.disconnect();
  if (h) headSize.observe(h);
  if (t) topSize.observe(t);
}
// The queue's slopglass (the hourglass of slop) goes by the clock: each of its animations
// is put at the moment of the 12 s cycle that the clock says, after every redraw of its
// region. The element stays (hx-preserve), but a browser may still start its animations
// over when it is moved; where it does not, this is a seek of a few milliseconds.
function syncGlass() {
  var t = Date.now() % 12000;
  document.querySelectorAll('#slopglass svg, #slopglass svg *').forEach(function (e) {
    e.getAnimations().forEach(function (a) { a.currentTime = t; });
  });
}
document.addEventListener('htmx:afterSwap', syncGlass);
document.addEventListener('DOMContentLoaded', syncGlass);
// A waiting image goes at once when cancelled, so that the next one is under
// the pointer for the next click, not only when the list is fetched again.
document.addEventListener('htmx:beforeRequest', function (e) {
  var row = e.detail.elt.closest && e.detail.elt.matches('#pjwait .stopjob') && e.detail.elt.closest('.pjob');
  if (row) row.hidden = true;
});
document.addEventListener('DOMContentLoaded', watchHead);
document.addEventListener('htmx:afterSwap', function (e) {
  if (e.detail.target && e.detail.target.contains && (e.detail.target.id === 'strip' || !e.detail.target.isConnected || e.detail.target.querySelector('#strip'))) watchHead();
});
document.addEventListener('mig:seldone', clearPicks);
// Capture phase: over the whole page a thumb click must not reach htmx (which
// would open the image).
document.addEventListener('click', function (e) {
  if (!wide()) return;
  var a = e.target.closest('#strip .thumb');
  if (!a || e.target.closest('[data-flag]')) return; // the flag is not a pick
  e.preventDefault();
  e.stopPropagation();
  pick(a, e.shiftKey);
}, true);
// pick toggles one image; with range, everything from the last one picked.
function pick(a, range) {
  var id = a.dataset.image, i = picking.ids.indexOf(id);
  var all = thumbs().map(function (t) { return t.dataset.image; });
  var from = range ? all.indexOf(picking.last) : -1;
  if (from >= 0) {
    var to = all.indexOf(id);
    // Oldest first, as a story is made; the history is the other way round.
    all.slice(Math.min(from, to), Math.max(from, to) + 1).reverse().forEach(function (x) {
      if (picking.ids.indexOf(x) < 0) picking.ids.push(x);
    });
  } else if (i >= 0) picking.ids.splice(i, 1);
  else picking.ids.push(id);
  picking.last = id;
  syncPicking();
}
// The images of the history, or of the collection shown instead.
function thumbs() { return Array.prototype.slice.call(document.querySelectorAll('#strip .thumb, #collection .ctile, #archive .ctile, #flagged .ctile')); }
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-seldone]')) clearPicks();
  else if (e.target.closest('[data-seldelete], [data-selcollect], [data-selarchive]') && picking.ids.length) {
    var q = location.search ? location.search + '&' : '?';
    htmx.ajax('GET', (e.target.closest('[data-selcollect]') ? '/dlg/collect' : e.target.closest('[data-selarchive]') ? '/dlg/archive-copy' : '/dlg/images/delete') + q + picking.ids.map(function (id) { return 'id=' + id; }).join('&'),
      { target: '#dlgbody', swap: 'innerHTML' });
  }
});
document.addEventListener('keydown', function (e) {
  var d = document.getElementById('dlg');
  if (e.key !== 'Escape' || !wide() || (d && d.open)) return;
  if (!picking.ids.length) setWide(false); else clearPicks();
});

// The strip over the whole page, to sort through many images: they are
// bigger, a click picks them, and the keyboard moves between them. The
// class is on <html>, so it outlives refreshes; a reload ends it.
function tileSize() { return parseInt(document.documentElement.style.getPropertyValue('--tile'), 10) || 240; }
function setTile(px) {
  px = Math.max(140, Math.min(600, px));
  document.documentElement.style.setProperty('--tile', px + 'px');
  try { localStorage.setItem('mig.tile', String(px)); } catch (_) {}
  syncWide();
  syncPages();
}
try { var tile0 = +localStorage.getItem('mig.tile'); if (tile0) document.documentElement.style.setProperty('--tile', tile0 + 'px'); } catch (_) {}
var wideAt = 0; // index of the image last focused, to go on from after a delete
function setWide(on) {
  var cur = document.querySelector(on ? '#strip .thumb.on' : '#strip .thumb:focus');
  if (on && !thumbs().length) return;
  setBig(false);
  document.documentElement.classList.toggle('wide', on);
  clearPicks();
  syncWide();
  if (!cur) cur = document.querySelector('#strip .thumb.on');
  if (cur) { cur.focus({ preventScroll: true }); cur.scrollIntoView({ block: 'nearest' }); }
}
// syncWide redoes what a refreshed strip lost: the slider, the full images
// (thumbnails are 256 px, too small for big tiles) and the button's label.
function syncWide() {
  var strip = document.getElementById('strip');
  if (!strip) return;
  strip.querySelectorAll('.ver[title], .ver[data-title]').forEach(function (v) {
    if (!v.dataset.title) v.dataset.title = v.title;
    v.title = wide() ? '' : v.dataset.title;
  });
  var on = wide(), s = strip.querySelector('.tilesize'), b = strip.querySelector('[data-wide]');
  if (s) s.value = tileSize();
  if (b) { b.querySelector('.wideicon').textContent = on ? '×' : '⤢'; b.title = on ? 'Back to the prompt (Esc)' : 'Sort through the images over the whole page'; b.setAttribute('aria-expanded', on); }
  if (on && tileSize() * (window.devicePixelRatio || 1) > 280) {
    strip.querySelectorAll('.thumb img[src$=".thumb"]').forEach(function (i) { i.src = i.getAttribute('src').slice(0, -6); });
  }
}
document.addEventListener('htmx:afterSettle', function (e) {
  if (!wide() || !e.detail.target || e.detail.target.id !== 'strip') return;
  var all = thumbs();
  if (!all.length) { setWide(false); return; }
  if (document.activeElement === document.body) all[Math.min(wideAt, all.length - 1)].focus({ preventScroll: true });
});
document.addEventListener('focusin', function (e) {
  var t = wide() && e.target.closest && e.target.closest('#strip .thumb');
  if (t) wideAt = thumbs().indexOf(t);
});
document.addEventListener('input', function (e) { if (e.target.matches('.tilesize')) setTile(+e.target.value); });
// openFromWide goes back to the prompt with this image on the stage.
function openFromWide(t) { setWide(false); t.click(); t.scrollIntoView({ block: 'nearest' }); }
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-wide]')) setWide(!wide());
});
// Over the whole page a version opens its text in place. Capture phase: the
// click must not reach htmx, which would load the diff into the prompt
// underneath. Only the heading toggles: the text can be selected.
var openVers = {};
function syncVers() {
  document.querySelectorAll('#strip .verwrap').forEach(function (w) {
    var on = !!openVers[w.dataset.version], b = w.querySelector('.verexp');
    w.classList.toggle('open', on);
    if (b) b.setAttribute('aria-expanded', String(on));
  });
}
document.addEventListener('click', function (e) {
  if (!wide() || !e.target.closest) return;
  var w = e.target.closest('#strip .verwrap');
  if (!w || !e.target.closest('.ver')) return;
  e.preventDefault();
  e.stopPropagation();
  openVers[w.dataset.version] = !openVers[w.dataset.version];
  syncVers();
}, true);
// A double click over the whole page opens the image. In the column, where the
// first click shows it, it makes the stage big (below), or small again if that
// image was the big one already.
var wasShown = false; // before the first click
document.addEventListener('click', function (e) {
  var t = e.detail === 1 && e.target.closest('#strip .thumb');
  if (t) wasShown = t.classList.contains('on');
}, true);
document.addEventListener('dblclick', function (e) {
  var t = e.target.closest('#strip .thumb');
  if (t && wide()) openFromWide(t);
  else if (t) setBig(!(big() && wasShown));
});
// The image above or below t: the nearest column in the next row that way.
function rowStep(all, t, down) {
  var r = t.getBoundingClientRect(), best = null, row = null;
  (down ? all.slice(all.indexOf(t) + 1) : all.slice(0, all.indexOf(t)).reverse()).some(function (x) {
    var q = x.getBoundingClientRect();
    if (Math.abs(q.top - r.top) < 2) return false;
    if (row === null) row = q.top;
    if (Math.abs(q.top - row) > 2) return true;
    if (!best || Math.abs(q.left - r.left) < Math.abs(best.getBoundingClientRect().left - r.left)) best = x;
    return false;
  });
  return best;
}
document.addEventListener('keydown', function (e) {
  if (!wide() || e.metaKey || e.ctrlKey || e.altKey) return;
  var d = document.getElementById('dlg');
  if ((d && d.open) || e.target.closest('input, button')) return;
  if (e.key === '+' || e.key === '=' || e.key === '-') { e.preventDefault(); setTile(tileSize() + (e.key === '-' ? -40 : 40)); return; }
  var all = thumbs(), t = e.target.closest('#strip .thumb'), next = null;
  if (e.key === 'Delete' || e.key === 'Backspace') {
    e.preventDefault();
    var del = document.querySelector('#strip [data-seldelete]');
    if (del && !del.disabled) del.click();
  } else if (t && e.key === 'Enter') { e.preventDefault(); openFromWide(t); }
  else if (t && e.key === ' ') { e.preventDefault(); pick(t, e.shiftKey); }
  else if (/^Arrow/.test(e.key)) {
    e.preventDefault();
    if (!t) next = all[Math.min(wideAt, all.length - 1)];
    else if (e.key === 'ArrowLeft') next = all[all.indexOf(t) - 1];
    else if (e.key === 'ArrowRight') next = all[all.indexOf(t) + 1];
    else next = rowStep(all, t, e.key === 'ArrowDown');
    if (next) { next.focus({ preventScroll: true }); next.scrollIntoView({ block: 'nearest' }); }
  }
});

// Film strip: an image click swaps only the stage, so mark it here. Showing
// the image marks it seen on the server, so its "new" dot goes too.
document.addEventListener('click', function (e) {
  var a = e.target.closest('.strip .thumb');
  if (!a) return;
  document.querySelectorAll('.strip .thumb.on').forEach(function (x) { x.classList.remove('on'); });
  a.classList.add('on');
  imgHidden(false); // picking an image is asking to see it
  // ...so an open diff (shown in the image's place) closes; the link's URL
  // already leaves it out.
  var diff = document.getElementById('diff');
  if (diff) diff.innerHTML = '';
  var dot = a.querySelector('.dot');
  if (dot) dot.remove();
});

// Generate (and "Request edit") shows its result by itself, as a click on it in the history would,
// when it was the only image in the queue and the user has done nothing since.
// Any input ends the waiting; moving the mouse, or a modifier key alone
// (switching windows), does not.
var acts = 0, actsAtGo = 0, awaited = null; // {job, image}
['pointerdown', 'keydown', 'wheel', 'input', 'paste', 'drop'].forEach(function (type) {
  document.addEventListener(type, function (e) {
    if (!e.isTrusted || /^(Shift|Control|Alt|Meta)$/.test(e.key || '')) return;
    acts++;
    awaited = null;
  }, { capture: true, passive: true });
});
document.addEventListener('htmx:beforeRequest', function (e) {
  if (e.detail.elt.id === 'genbtn') { actsAtGo = acts; awaited = null; }
});
document.addEventListener('mig:await', function (e) {
  if (acts !== actsAtGo) return;
  awaited = { job: e.detail.job, image: null };
  askAwaited();
});
document.addEventListener('mig:queue', askAwaited, true); // it does not bubble
function askAwaited() {
  var a = awaited;
  if (!a || a.image) return;
  fetch('/jobs/' + a.job + '/result', { credentials: 'same-origin' }).then(function (r) {
    if (r.status === 202 || a !== awaited) return;
    if (r.status !== 200) { awaited = null; return; }
    return r.text().then(function (id) {
      if (a === awaited) { a.image = id; showAwaited(); }
    });
  }).catch(function () {}); // the next queue event asks again
}
// The history must have the image and not be about to be replaced.
function showAwaited() {
  if (!awaited || !awaited.image || loading.strip || loading.stage) return;
  var t = document.querySelector('#strip .thumb[data-image="' + awaited.image + '"]');
  if (!t) return;
  awaited = null;
  t.click();
}
document.addEventListener('htmx:afterSettle', function () { setTimeout(showAwaited, 0); });

// Drag and drop. Folders: drop on a folder's top or bottom quarter to put it
// before or after, on the middle to move it inside; on the Folders heading
// for the top level. Prompts and collections: drop on another to reorder, on a
// folder to move it there. The images of a collection (cimage): on each other;
// those of the prompt beside it (simage): among them. The pictures of an archive
// (aimage): on each other.
// The server is told the new parent and the index among the
// new siblings; the event stream refreshes the columns.
var drag = null;
function post(url, values) {
  var body = new URLSearchParams(values);
  return fetch(url, {
    method: 'POST', body: body, credentials: 'same-origin',
    headers: { 'X-CSRF-Token': document.body.dataset.csrf }
  }).then(function (r) {
    if (!r.ok) return r.text().then(function (t) { toast(t.trim() || 'Move failed'); });
  }, function () { toast('sloppator is not reachable.'); });
}
function clearDrop() {
  document.querySelectorAll('.drop-before,.drop-after,.drop-into,.drop-v').forEach(function (x) {
    x.classList.remove('drop-before', 'drop-after', 'drop-into', 'drop-v');
  });
}
// zone is where on target the pointer is: before | after | into.
function isPage(kind) { return kind === 'cimage' || kind === 'simage' || kind === 'fimage' || kind === 'aimage'; }
// The tiles the dragged one is dropped among: the flagged images, the archive, or the collection.
function pageBoxID() { return !drag ? 'collection' : drag.kind === 'fimage' ? 'flagged' : drag.kind === 'aimage' ? 'archive' : 'collection'; }
function pageBox() { return document.getElementById(pageBoxID()); }
function isItem(kind) { return kind === 'prompt' || kind === 'collection' || kind === 'archive'; }
function zone(e, target, kind) {
  var r = target.getBoundingClientRect(), y = (e.clientY - r.top) / r.height;
  if (target.id === 'collection') return 'into'; // the first one
  if (isPage(kind) && oneColumn()) return y < 0.5 ? 'before' : 'after';
  if (isPage(kind)) return e.clientX < r.left + r.width / 2 || e.clientY < r.top ? 'before' : 'after';
  if (target.dataset.drop === 'top') return 'into';
  if (isItem(target.dataset.kind)) return y < 0.5 ? 'before' : 'after';
  if (isItem(kind)) return 'into'; // onto a folder
  return y < 0.25 ? 'before' : y > 0.75 ? 'after' : 'into';
}
function dropTarget(e) {
  if (!drag) return null;
  if (isPage(drag.kind)) return pageTarget(e);
  var t = e.target.closest('[data-kind], [data-drop]');
  if (!t || t === drag.el) return null;
  if (drag.kind === 'folder' && isItem(t.dataset.kind)) return null;
  if (isPage(t.dataset.kind)) return null;
  if (isItem(drag.kind) && t.dataset.drop === 'top') return null;
  return t;
}
// oneColumn: the images of the collection are under each other, so they are dropped
// above or below one, not beside it.
function oneColumn() {
  var box = pageBox(), all = box ? box.querySelectorAll('.ctile') : [];
  return all.length > 0 && Array.prototype.every.call(all, function (x) { return x.offsetLeft === all[0].offsetLeft; }) &&
    all[0].offsetWidth * 2 > (box.classList.contains('ctiles') ? box : box.querySelector('.ctiles')).clientWidth;
}
// pageTarget: the image of the collection under the pointer, or beside a gap the
// nearest one; below them all the last. An empty collection itself.
function pageTarget(e) {
  var c = e.target.closest('#' + pageBoxID());
  if (!c || drag.kind !== 'fimage' && !c.dataset.collection && !c.dataset.archive) return null;
  var all = Array.prototype.slice.call(c.querySelectorAll('.ctile')), t = e.target.closest('.ctile'), best = Infinity;
  if (!all.length) return c;
  if (!t && all.every(function (x) { return x.getBoundingClientRect().bottom < e.clientY; })) t = all[all.length - 1];
  if (!t) all.forEach(function (x) {
    var r = x.getBoundingClientRect();
    var d = Math.hypot(Math.max(r.left - e.clientX, 0, e.clientX - r.right), Math.max(r.top - e.clientY, 0, e.clientY - r.bottom));
    if (d < best) { best = d; t = x; }
  });
  return t === drag.el ? null : t;
}
// Over the whole page the mouse picks images: a click that slips must not
// drag the picture or its link away.
document.addEventListener('dragstart', function (e) {
  if (wide() && e.target.closest && e.target.closest('#strip .thumb')) e.preventDefault();
});
document.addEventListener('dragstart', function (e) {
  var el = e.target.closest && e.target.closest('[draggable="true"][data-kind]');
  if (!el) return;
  drag = { el: el, kind: el.dataset.kind, id: el.dataset.id };
  e.dataTransfer.effectAllowed = drag.kind === 'simage' ? 'copy' : 'move';
  e.dataTransfer.setData('text/plain', el.dataset.kind + ':' + el.dataset.id);
  el.classList.add('dragging');
});
document.addEventListener('dragend', function () {
  if (drag) drag.el.classList.remove('dragging');
  if (drag && drag.opened) showFolders(false);
  drag = null;
  clearDrop();
});
document.addEventListener('dragover', function (e) {
  var t = dropTarget(e);
  clearDrop();
  if (!t) return;
  e.preventDefault();
  t.classList.add('drop-' + zone(e, t, drag.kind));
  if (isPage(drag.kind) && oneColumn()) t.classList.add('drop-v');
});
// siblingIndex: where among the rows matching sel (minus the dragged one)
// the target sits.
function siblingIndex(sel, target) {
  var rows = Array.prototype.filter.call(document.querySelectorAll(sel), function (x) { return x !== drag.el; });
  return rows.indexOf(target);
}
document.addEventListener('drop', function (e) {
  var t = dropTarget(e);
  clearDrop();
  if (!t) return;
  e.preventDefault();
  var z = zone(e, t, drag.kind), d = drag;
  if (d.kind === 'folder') {
    var parent, index;
    if (t.dataset.drop === 'top') { parent = 0; index = 1e6; }
    else if (z === 'into') { parent = t.dataset.id; index = 1e6; }
    else {
      parent = t.dataset.parent;
      index = siblingIndex('.folders [data-kind="folder"][data-parent="' + parent + '"]', t) + (z === 'after' ? 1 : 0);
    }
    if (String(parent) === d.id) return;
    post('/folders/' + d.id + '/move', { parent: parent, index: index });
  } else if (d.kind === 'fimage') {
    post('/flags/move', { image: d.id, index: siblingIndex('#flagged .ctile', t) + (z === 'after' ? 1 : 0) });
  } else if (d.kind === 'aimage') {
    post('/archive-files/' + d.id + '/move', { index: siblingIndex('#archive .ctile', t) + (z === 'after' ? 1 : 0) });
  } else if (isPage(d.kind)) {
    post('/collections/' + document.getElementById('collection').dataset.collection + (d.kind === 'simage' ? '/images/put' : '/images/move'),
      { image: d.id, index: z === 'into' ? 0 : siblingIndex('#collection .ctile', t) + (z === 'after' ? 1 : 0) });
  } else if (t.dataset.kind === 'folder') {
    post('/' + d.kind + 's/' + d.id + '/move', { folder: t.dataset.id, index: 1e6 });
  } else if (isItem(t.dataset.kind)) {
    var i = siblingIndex('.prompts .pitem', t) + (z === 'after' ? 1 : 0);
    post('/' + d.kind + 's/' + d.id + '/move', { folder: t.dataset.folder, index: i });
  }
});

// The sidebar button shows and hides the folder column (.nofold on <html>, remembered). A
// prompt dragged onto it shows the column until the drop.
var rootClass = document.documentElement.classList;
try { if (localStorage.getItem('mig.nofold')) rootClass.add('nofold'); } catch (_) {}
function showFolders(on) {
  rootClass.toggle('nofold', !on);
  syncFoldBtn();
}
function syncFoldBtn() {
  var b = document.querySelector('[data-folders]');
  if (b) b.setAttribute('aria-expanded', String(!rootClass.contains('nofold')));
}
document.addEventListener('htmx:afterSettle', syncFoldBtn);
// With nothing selected there is nothing else to do than pick a folder.
document.addEventListener('DOMContentLoaded', function () {
  if (document.getElementById('prompts') && !document.querySelector('#prompts .plist')) showFolders(true);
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
// Images join images, archive items archive items.
document.addEventListener('htmx:configRequest', function (e) {
  var kind = /^\/images\/delete/.test(e.detail.path) ? '' : /^\/archive-files\/\d+\/delete/.test(e.detail.path) ? 'archive' : null;
  if (kind === null) return;
  var t = document.getElementById('toast'), b = t && t.classList.contains('show') && t.querySelector('[data-join]');
  if (b && (b.dataset.joinkind || '') === kind) e.detail.parameters.join = b.dataset.join;
});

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

// The revision Generate draws. An old one stays chosen until another prompt is
// opened or the text is edited, and the button names it.
var genRev = '';
function syncGenRev() {
  var s = document.getElementById('grev'), b = document.getElementById('genbtn');
  if (s) s.value = genRev;
  if (!s || s.selectedIndex < 0) { genRev = ''; if (s) s.value = ''; } // deleted, or of another prompt
  if (b) b.textContent = b.dataset.go + (genRev ? ' ' + s.selectedOptions[0].textContent : '');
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
// across versions); Ctrl/Cmd+Enter generates.
document.addEventListener('change', function (e) {
  if (!e.target.matches('select.gsize')) return;
  var c = e.target.parentNode.querySelector('.gcustom');
  if (!c) return;
  c.hidden = e.target.value !== 'custom';
  var f = c.matches('input') ? [c] : c.querySelectorAll('input'); // one WxH, or width and height
  f.forEach(function (i) { i.disabled = c.hidden; });
  if (!c.hidden) { f[0].focus(); f[0].select(); }
});
// Redraw or regenerate: the fields of the other one are hidden and not sent.
document.addEventListener('change', function (e) {
  if (!e.target.matches('input[name=how]')) return;
  e.target.form.querySelectorAll('[data-how]').forEach(function (x) {
    x.hidden = x.dataset.how !== e.target.value;
    if (x.matches('fieldset')) x.disabled = x.hidden;
  });
});
// The redraw dialog's variations: only the numbers the choice needs show. The
// others are disabled, as a bad number nobody sees would block the form.
document.addEventListener('change', function (e) {
  if (!e.target.matches('input[name=vary]')) return;
  e.target.form.querySelectorAll('[data-vary]').forEach(function (x) {
    x.hidden = x.dataset.vary.split(' ').indexOf(e.target.value) < 0;
  });
  e.target.form.querySelectorAll('[data-vary] input').forEach(function (i) { i.disabled = !!i.closest('[hidden]'); });
});
// Stop the running job. The card it sits on is redrawn several times a
// second with progress, which can swallow a click (press and release on
// different elements), so a mouse acts on press; the keyboard on click.
function stopJob(b) {
  if (b.disabled) return;
  b.disabled = true;
  htmx.ajax('POST', '/jobs/' + b.dataset.stopjob + '/cancel', { source: b, swap: 'none' });
}
document.addEventListener('pointerdown', function (e) {
  var b = e.target.closest('[data-stopjob]');
  if (b && e.button === 0) { e.preventDefault(); stopJob(b); }
});
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-stopjob]');
  if (b && e.detail === 0) stopJob(b);
});

// Hide image: the stage goes with its info row, so the editor gets the
// room. The class is on <html>, which no swap replaces, and is remembered.
// Picking an image in the strip (click or arrows) shows it again.
function imgHidden(on) {
  document.documentElement.classList.toggle('noimg', on);
  try { localStorage.setItem('mig.noimg', on ? '1' : ''); } catch (_) {}
}
// The divider between the image and the editor sets the editor height
// (--edh on <html>, so it outlives swaps; kept per browser). The CSS caps
// it so the image keeps some room whatever the window size.
function setEdh(px) {
  var root = document.documentElement;
  if (px == null) { root.style.removeProperty('--edh'); try { localStorage.removeItem('mig.edh'); } catch (_) {} return; }
  px = Math.max(280, Math.round(px));
  root.style.setProperty('--edh', px + 'px');
  try { localStorage.setItem('mig.edh', String(px)); } catch (_) {}
}
try { var edh0 = +localStorage.getItem('mig.edh'); if (edh0) document.documentElement.style.setProperty('--edh', edh0 + 'px'); } catch (_) {}
document.addEventListener('pointerdown', function (e) {
  var sp = e.target.closest && e.target.closest('[data-split]');
  if (!sp || e.button !== 0) return;
  e.preventDefault();
  var main = document.getElementById('main');
  var ed = main.querySelector('.editor');
  var bottom = main.getBoundingClientRect().bottom;
  var max = main.clientHeight - 220;
  var off = e.clientY - ed.getBoundingClientRect().top; // where on the divider it was grabbed
  sp.classList.add('dragging');
  sp.setPointerCapture(e.pointerId);
  function move(ev) { setEdh(Math.min(max, bottom - ev.clientY + off)); }
  function up() {
    sp.classList.remove('dragging');
    sp.removeEventListener('pointermove', move);
    sp.removeEventListener('pointerup', up);
    sp.removeEventListener('pointercancel', up);
  }
  sp.addEventListener('pointermove', move);
  sp.addEventListener('pointerup', up);
  sp.addEventListener('pointercancel', up);
});
// The big image: the stage covers everything but the history (.big on <html>),
// which goes on working: clicks, arrows and swipes change the image. A click on
// the picture opens it; a click anywhere on it, Esc or Space closes it. What it covers is hidden, so no key gets there.
function big() { return document.documentElement.classList.contains('big'); }
function setBig(on) {
  var strip = document.getElementById('strip');
  if (on === big() || on && !strip) return;
  if (on) document.documentElement.style.setProperty('--stripw', strip.offsetWidth + 'px');
  document.documentElement.classList.toggle('big', on);
}
window.addEventListener('resize', function () {
  if (big()) document.documentElement.style.setProperty('--stripw', document.getElementById('strip').offsetWidth + 'px');
});
var bigClick = -1e9; // when a click opened or closed it: the rest of a double click does nothing
window.addEventListener('click', function (e) {
  if (e.detail > 1 && e.timeStamp - bigClick < 600) ; // nothing
  else if (big() && stageLink(e)) { setBig(false); bigClick = e.timeStamp; }
  else return;
  e.preventDefault();
  e.stopPropagation();
}, true);
document.addEventListener('keydown', function (e) {
  if (wide() || document.querySelector('dialog[open], :popover-open')) return;
  if (e.key === 'Escape' && big()) { e.preventDefault(); setBig(false); return; }
  // Space does both, where it neither types nor presses something.
  if (e.key !== ' ' || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
  if (e.target.closest('input, textarea, select, button, [contenteditable]')) return;
  if (!big() && (!document.querySelector('#stage .stage a') || document.querySelector('#diff .difftext'))) return;
  e.preventDefault(); // no scrolling
  if (!e.repeat) setBig(!big());
});
// The last image is gone, or a comparison opened in its place.
['htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, function () {
    if (big() && (!document.querySelector('#stage .stage a') || document.querySelector('#diff .difftext'))) setBig(false);
  });
});
// Dragging the image itself does the same: down is bigger, up smaller. A press that hardly moves stays a click, which makes it big.
// <html> takes the pointer, as the stage can be replaced meanwhile.
// The link fills the stage; the white beside the picture is no part of it.
var sized = false; // the click at the end of such a drag does nothing
function stageLink(e) { return e.target.closest && e.target.closest('#stage .stage a'); }
function onPicture(a, e) {
  var i = a.querySelector('img.full'), r = i.getBoundingClientRect();
  if (!i.naturalWidth) return true;
  var k = Math.min(r.width / i.naturalWidth, r.height / i.naturalHeight) / 2;
  return Math.abs(e.clientX - r.left - r.width / 2) <= i.naturalWidth * k && Math.abs(e.clientY - r.top - r.height / 2) <= i.naturalHeight * k;
}
document.addEventListener('pointermove', function (e) {
  var a = stageLink(e);
  if (!a) return;
  var on = big() || onPicture(a, e);
  a.classList.toggle('beside', !on);
  a.title = big() ? '' : on ? 'Click: full view. Drag down or up: bigger or smaller.' : '';
});
['click', 'auxclick'].forEach(function (type) { // aux: the middle button opens too
  document.addEventListener(type, function (e) {
    var a = stageLink(e);
    if (!a) return;
    if (e.detail && !onPicture(a, e)) { e.preventDefault(); return; } // detail 0: from the keyboard
    // With a modifier or the middle button it is a link to the image.
    if (type !== 'click' || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    setBig(true);
    bigClick = e.timeStamp;
  });
});
document.addEventListener('pointerdown', function (e) {
  sized = false;
  if (big() || e.button !== 0 || e.pointerType === 'touch' || !stageLink(e) || !onPicture(stageLink(e), e)) return;
  var root = document.documentElement, main = document.getElementById('main');
  var from = e.clientY, height = main.querySelector('.editor').getBoundingClientRect().height;
  function move(ev) {
    if (ev.pointerId !== e.pointerId) return;
    if (!sized) {
      if (Math.abs(ev.clientY - from) < 6) return;
      sized = true;
      root.setPointerCapture(e.pointerId);
      root.classList.add('sizing');
    }
    setEdh(Math.min(main.clientHeight - 220, height + from - ev.clientY));
  }
  function up(ev) {
    if (ev.pointerId !== e.pointerId) return;
    root.classList.remove('sizing');
    root.removeEventListener('pointermove', move);
    root.removeEventListener('pointerup', up);
    root.removeEventListener('pointercancel', up);
  }
  root.addEventListener('pointermove', move);
  root.addEventListener('pointerup', up);
  root.addEventListener('pointercancel', up);
});
document.addEventListener('click', function (e) {
  if (!sized || !e.detail) return; // detail 0: from the keyboard
  sized = false;
  e.preventDefault();
  e.stopImmediatePropagation();
}, true);
document.addEventListener('dragstart', function (e) {
  if (e.target.closest && e.target.closest('#stage .stage')) e.preventDefault();
});
document.addEventListener('dblclick', function (e) {
  if (e.target.closest && e.target.closest('[data-split]')) setEdh(null);
});
document.addEventListener('keydown', function (e) {
  if (!e.target.matches || !e.target.matches('[data-split]')) return;
  if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
  e.preventDefault();
  var ed = document.querySelector('#main .editor');
  var main = document.getElementById('main');
  setEdh(Math.min(main.clientHeight - 220, ed.getBoundingClientRect().height + (e.key === 'ArrowUp' ? 40 : -40)));
});
try { if (localStorage.getItem('mig.noimg')) document.documentElement.classList.add('noimg'); } catch (_) {}
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-imgtoggle]')) imgHidden(true);
  if (e.target.closest('#collection .cbar a')) imgHidden(false); // a link to one image
});
// Ask makes room for the answer to read. Hidden at the click and not when the
// answer comes, so that the page does not move by itself.
document.addEventListener('submit', function (e) {
  if (e.target.matches('.aiask') && e.target.elements.request.value.trim()) imgHidden(true);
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
// Settings. The folder one came from opens with the prompt that was open in it; a form with changes asks before they
// are lost (capture phase: before htmx follows a link).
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
// LoRAs the server names (#loranames, from mpd-llm): choosing one puts in the
// strength its author recommends, once, and its row tells what else is known of it.
function loraOption(input) {
  var list = document.getElementById('loranames');
  if (!list || !input.value) return null;
  return Array.prototype.find.call(list.options, function (o) { return o.value === input.value; }) || null;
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
  if (o && o.dataset.scale && input.dataset.picked !== o.value) row.querySelector('input[name=scale]').value = o.dataset.scale;
  input.dataset.picked = o ? o.value : input.dataset.picked;
});
// Also when the list comes later than the rows.
document.addEventListener('htmx:load', function () { document.querySelectorAll('.lorarow').forEach(loraHint); });
document.addEventListener('DOMContentLoaded', function () { document.querySelectorAll('.lorarow').forEach(loraHint); });

// Generate image with another image model: its settings and its LoRAs.
document.addEventListener('change', function (e) {
  var sel = e.target.closest && e.target.closest('select.rconfig');
  if (!sel) return;
  var d = sel.selectedOptions[0].dataset, f = sel.form;
  f.elements.steps.value = d.steps || '';
  f.elements.guidance.value = d.guidance || '';
  f.elements.negative.value = d.negative || '';
  f.elements.sameseed.checked = !sel.value; // another model: the same seed would not compare anything
  f.querySelectorAll('fieldset.rloras').forEach(function (fs) {
    fs.hidden = fs.disabled = fs.dataset.for !== sel.value;
  });
}, true);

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
// "Advanced": settings other than the model's for the next images. Unticked, the
// fields are off, so nothing hidden is sent; ticked again, what was typed is back.
function advFields() { return Array.prototype.slice.call(document.querySelectorAll('#advrow input:not([type=hidden])')); }
function syncAdv() {
  var c = document.getElementById('advon'), on = document.documentElement.classList.contains('adv');
  if (!c) return;
  c.checked = on;
  document.querySelectorAll('#advrow input').forEach(function (i) { i.disabled = !on; });
  document.querySelector('[data-advsave]').disabled = !advFields().some(function (i) { return i.value.trim(); });
}
try { if (localStorage.getItem('mig.adv')) document.documentElement.classList.add('adv'); } catch (_) {}
document.addEventListener('change', function (e) {
  if (e.target.id === 'advon') {
    document.documentElement.classList.toggle('adv', e.target.checked);
    try { localStorage.setItem('mig.adv', e.target.checked ? '1' : ''); } catch (_) {}
    syncAdv();
  } else if (e.target.matches('.gconfig')) { // at once: a quick Generate must not send them with the other model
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
  if (a.fields !== advKey()) { keepAdv(id); return; } // another model now: they are gone
  f.forEach(function (i, n) { i.value = a.values[n] || ''; });
  syncAdv();
}
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, refillAdv); });
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:oobAfterSwap', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, syncAdv);
});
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

// Image navigation: ← newer, → older (the strip's order, newest first), ↑/↓ the revision
// above or below,
// and a horizontal swipe on the large image (Magic Mouse, trackpad): swipe
// left for the next (older) image, right for the previous — like a photo
// viewer. Keys are ignored while typing or with a dialog open.
function stepImage(delta) {
  if (wide()) return false;
  var thumbs = Array.prototype.slice.call(document.querySelectorAll('#strip .thumb'));
  if (!thumbs.length) return false;
  var i = thumbs.findIndex(function (t) { return t.classList.contains('on'); });
  var next = thumbs[Math.max(0, Math.min(thumbs.length - 1, (i < 0 ? 0 : i + delta)))];
  if (!next || next.classList.contains('on')) return false;
  next.click();
  // Focus follows the selection: a clicked thumbnail keeps focus, and its
  // focus ring would stay behind as a second highlight.
  if (document.activeElement && document.activeElement.closest && document.activeElement.closest('#strip')) next.focus({ preventScroll: true });
  next.scrollIntoView({ block: 'nearest' });
  return true;
}
// Up and down: to the image at the same place in the newer or older revision (the last
// one where it has fewer); with no image chosen, as left and right.
function stepRevision(delta) {
  if (wide()) return false;
  var on = document.querySelector('#strip .thumb.on');
  if (!on) return stepImage(delta);
  var groups = Array.prototype.slice.call(document.querySelectorAll('#strip .shots'));
  var g = groups.indexOf(on.parentNode), to = groups[g + delta];
  if (g < 0 || !to) return false;
  var thumbs = to.querySelectorAll('.thumb');
  var next = thumbs[Math.min(thumbs.length - 1, Array.prototype.indexOf.call(on.parentNode.children, on))];
  if (!next) return false;
  next.click();
  if (document.activeElement && document.activeElement.closest && document.activeElement.closest('#strip')) next.focus({ preventScroll: true });
  next.scrollIntoView({ block: 'nearest' });
  return true;
}
document.addEventListener('keydown', function (e) {
  if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
  var t = e.target;
  if (t.closest && t.closest('input, textarea, select, [contenteditable], [data-split]')) return;
  var d = document.getElementById('dlg');
  if (d && d.open) return;
  var delta = { ArrowLeft: -1, ArrowRight: 1 }[e.key], rev = { ArrowUp: -1, ArrowDown: 1 }[e.key];
  if (delta && stepImage(delta) || rev && stepRevision(rev)) e.preventDefault();
  // Delete (Backspace is the Mac's Delete key) asks about the marked image;
  // the stage can still be a moment behind it.
  var on = document.querySelector('#strip .thumb.on');
  if ((e.key !== 'Delete' && e.key !== 'Backspace') || e.repeat || wide() || showOn() || !on) return;
  e.preventDefault();
  htmx.ajax('GET', '/dlg/images/delete' + (location.search ? location.search + '&' : '?') + 'id=' + on.dataset.image,
    { target: '#dlgbody', swap: 'innerHTML' });
});
// Up and down belong to the column whose item was clicked (or reached with Tab) last: in
// the folders and in the list beside them they go through its items, and left and right
// do nothing. Any other click,
// also elsewhere in those columns, gives them back to the images, above. An item opens when the keys rest on it: one only passed is not
// opened, as that would count its image as seen.
var keyCol = '', keyTo = null, keyTimer = 0;
function keyArea(e) {
  var t = e.target.closest ? e.target : document.body;
  if (t.closest('#menu, dialog')) return; // they belong to the column they came from
  var item = t.closest('.row, .pitem, .setitem');
  keyCol = !item ? '' : item.closest('.left') ? '.left' : item.closest('.mid') ? '.mid' : '';
  keyStop();
}
function keyStop() {
  clearTimeout(keyTimer);
  keyTo = null;
  document.querySelectorAll('.keyat').forEach(function (n) { n.classList.remove('keyat'); });
}
document.addEventListener('pointerdown', keyArea, true);
document.addEventListener('keyup', function (e) { if (e.key === 'Tab') keyArea(e); }, true);
document.addEventListener('keydown', function (e) {
  if (!keyCol || !/^Arrow/.test(e.key) || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
  if (wide() || big() || document.querySelector('dialog[open], :popover-open')) return;
  if (e.target.closest('input, textarea, select, [contenteditable], [data-split]')) return;
  // Left and right do not go through the images either: the keys are the column's.
  if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') { e.stopImmediatePropagation(); return; }
  var all = Array.prototype.slice.call(document.querySelectorAll(keyCol + ' :is(.row, .pitem, .setitem)'));
  if (!all.length || !all[0].offsetWidth) return; // nothing there, or a hidden column
  e.preventDefault();
  e.stopImmediatePropagation();
  function link(n) { return n.matches('a') ? n : n.querySelector('a'); }
  var on = all.findIndex(function (n) { return n.classList.contains('on'); });
  // By address: the column may have been refreshed meanwhile.
  var at = keyTo ? all.findIndex(function (n) { return link(n).href === keyTo; }) : on;
  var next = Math.max(0, Math.min(all.length - 1, at < 0 ? 0 : at + (e.key === 'ArrowDown' ? 1 : -1)));
  keyStop();
  all[next].scrollIntoView({ block: 'nearest' });
  if (next === on) return;
  all[next].classList.add('keyat');
  keyTo = link(all[next]).href;
  keyTimer = setTimeout(function () {
    var n = Array.prototype.find.call(document.querySelectorAll(keyCol + ' :is(.row a, a.pitem, a.setitem)'), function (a) { return a.href === keyTo; });
    if (n) n.click();
    else keyStop();
  }, 250);
}, true);
// The marked one is open now, or the page is another.
document.addEventListener('htmx:pushedIntoHistory', keyStop);
// A swipe is a burst of horizontal wheel events followed by momentum events
// that keep coming, slowing down, for a second or more. One swipe = one
// step; after a step the rest of the gesture is ignored until a new one
// starts: after a pause, a change of direction, or when the recent deltas
// are clearly bigger than the ones before (momentum only decays; averaging
// 8 events keeps its jitter from looking like a new swipe). Steps are at
// least 300 ms apart. The selection follows the finger: swipe left goes to
// the image on the left in the strip (newer), right to the older one. A collection reads forward, so there the
// page follows the finger, as in a book: swipe left goes on.
// The pointer position is checked, not the event target: the image under
// the pointer is replaced by each step.
var swipe = { acc: 0, locked: false, last: 0, stepAt: 0, dir: 0, buf: [] };
function mean(a) { return a.reduce(function (s, x) { return s + x; }, 0) / a.length; }
window.addEventListener('wheel', function (e) {
  var st = showOn() ? document.getElementById('show') : document.querySelector('#stage .stage');
  if (!st) return;
  var r = st.getBoundingClientRect();
  if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) return;
  var dx = e.deltaX * (e.deltaMode === 1 ? 16 : 1);
  if (Math.abs(dx) <= Math.abs(e.deltaY) || dx === 0) return;
  e.preventDefault(); // no browser back/forward swipe over the image
  var now = performance.now(), dir = dx > 0 ? 1 : -1;
  if (now - swipe.last > 150) { swipe.buf = []; swipe.locked = false; swipe.acc = 0; }
  swipe.last = now;
  swipe.buf.push(Math.abs(dx));
  if (swipe.buf.length > 16) swipe.buf.shift();
  if (swipe.locked && now - swipe.stepAt > 300) {
    var b = swipe.buf;
    if (dir !== swipe.dir || (b.length === 16 && mean(b.slice(8)) > mean(b.slice(0, 8)) * 1.3)) {
      swipe.locked = false;
      swipe.acc = 0;
      swipe.buf = [];
    }
  }
  if (swipe.locked) return;
  if (swipe.acc !== 0 && (swipe.acc > 0) !== (dx > 0)) swipe.acc = 0;
  swipe.acc += dx;
  if (Math.abs(swipe.acc) > 60) {
    swipe.locked = true;
    swipe.stepAt = now;
    swipe.dir = swipe.acc > 0 ? 1 : -1;
    var step = swipe.acc > 0 ? -1 : 1;
    if (document.getElementById('collection') || document.getElementById('archive')) step = -step;
    (showOn() ? showStep : stepImage)(step);
  }
}, { passive: false, capture: true });

// Slideshow: the strip's images one after another, starting with the one on
// the stage (or focused, over the whole page). The strip is read anew at
// each step, so images that arrive meanwhile join in. The bar behaves like
// mod_mudeck's: shown at the start, then when the pointer nears the bottom.
var show = { id: null, timer: null, hide: null };
function showOn() { var d = document.getElementById('show'); return !!(d && d.open); }
function showEl(sel) { return document.querySelector('#show ' + sel); }
function showAt() { return thumbs().findIndex(function (t) { return t.dataset.image === show.id; }); }
function fullSrc(t) { return t.querySelector('img').getAttribute('src').replace(/\.thumb$/, ''); }
function showSecs() { return Math.max(1, Math.min(600, parseFloat(showEl('#showsecs').value) || 5)); }
function openShow(from) {
  var all = thumbs(), d = document.getElementById('show');
  if (!all.length || d.open) return;
  var t = from || (wide() && all[wideAt]) || all.find(function (x) { return x.classList.contains('on'); }) || all[0];
  try {
    showEl('#showauto').checked = localStorage.getItem('mig.showauto') === '1';
    showEl('#showsecs').value = +localStorage.getItem('mig.showsecs') || 5;
  } catch (_) {}
  d.showModal();
  showEl('.showbox').focus();
  showImage(t);
  showBar(3000);
}
// showImage keeps the old picture until the new one has loaded; the time
// for auto-advance counts from then.
function showImage(t) {
  var all = thumbs(), i = all.indexOf(t), img = showEl('img'), src = fullSrc(t), auto = showEl('#showauto').checked;
  show.id = t.dataset.image;
  clearTimeout(show.timer);
  showEl('.showcount').textContent = (i + 1) + ' / ' + all.length;
  showEl('[data-showstep="-1"]').disabled = i === 0;
  showEl('[data-showstep="1"]').disabled = i === all.length - 1 && !auto;
  var load = new Image(), id = show.id;
  load.onload = load.onerror = function () {
    if (!showOn() || show.id !== id) return;
    img.src = src;
    showArm();
    var next = thumbs()[showAt() + 1];
    if (next) new Image().src = fullSrc(next);
    // Looked at: no longer new. Asking for the stage is what marks it.
    var dot = t.querySelector('.dot');
    if (dot) { dot.remove(); fetch(t.getAttribute('hx-get'), { credentials: 'same-origin', headers: { 'HX-Request': 'true' } }).catch(function () {}); }
  };
  load.src = src;
}
function showArm() {
  clearTimeout(show.timer);
  if (!showOn() || !showEl('#showauto').checked || thumbs().length < 2) return;
  show.timer = setTimeout(function () {
    if (document.hidden) { showArm(); return; } // nobody is looking
    showStep(1);
  }, showSecs() * 1000);
}
// showStep stops at both ends, except that auto-advance starts over.
function showStep(delta) {
  var all = thumbs(), i = showAt() + delta;
  if (!all.length) { document.getElementById('show').close(); return; }
  if (i >= all.length && showEl('#showauto').checked) i = 0;
  if (i >= 0 && i < all.length) showImage(all[i]);
}
function showBar(ms) { // ms: how long; null = until told otherwise
  clearTimeout(show.hide);
  var box = showEl('.showbox');
  box.classList.remove('quiet');
  if (ms !== null) show.hide = setTimeout(function () { box.classList.add('quiet'); }, ms);
}
function showFull() {
  if (document.fullscreenElement) document.exitFullscreen();
  else showEl('.showbox').requestFullscreen().catch(function () {});
}
function showAutoChanged() {
  var i = showAt();
  try { localStorage.setItem('mig.showauto', showEl('#showauto').checked ? '1' : ''); localStorage.setItem('mig.showsecs', String(showSecs())); } catch (_) {}
  showEl('[data-showstep="1"]').disabled = i === thumbs().length - 1 && !showEl('#showauto').checked;
  showArm();
}
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-show]')) { openShow(); return; }
  if (e.target.closest('[data-read]')) { readAs(''); openShow(thumbs()[0]); return; }
  if (e.target.closest('[data-scroll]')) { readAs('scroll'); openStrip(strip.from || thumbs()[0]); return; }
  var page = e.target.closest('#collection .ctile, #archive .ctile');
  if (page && !e.target.closest('.cbar')) { openPages(page); return; }
  if (!showOn() || !e.target.closest('#show')) return;
  var step = e.target.closest('[data-showstep]');
  if (step) showStep(+step.dataset.showstep);
  else if (e.target.closest('[data-showfull]')) showFull();
  else if (e.target.closest('[data-showclose]')) { document.getElementById('show').close(); return; }
  else if (!e.target.closest('.showbar')) { // the picture: its outer quarters step
    var x = e.clientX / window.innerWidth;
    if (x < 0.25) showStep(-1); else if (x > 0.75) showStep(1); else showBar(2500);
  }
  // Back to the picture, so that Space goes forward again.
  if (!e.target.closest('label')) showEl('.showbox').focus();
});
document.addEventListener('change', function (e) {
  if (e.target.id !== 'showauto' && e.target.id !== 'showsecs') return;
  if (e.target.id === 'showsecs') e.target.value = showSecs();
  showAutoChanged();
  if (e.target.id === 'showauto') showEl('.showbox').focus();
});
document.addEventListener('pointermove', function (e) {
  if (!showOn()) return;
  if (e.clientY >= window.innerHeight * 0.85) showBar(null); else if (!showEl('.showbox').classList.contains('quiet')) showBar(1000);
});
// First in line (window, capture), and no key reaches the page underneath.
window.addEventListener('keydown', function (e) {
  if (!showOn()) return;
  e.stopPropagation();
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  var num = e.target.id === 'showsecs', act = null;
  if (num) { if (e.key === 'Enter') { e.target.blur(); showEl('.showbox').focus(); } return; }
  if (e.key === ' ' && e.target.closest('button, input')) return; // Space presses a focused control
  if (e.key === ' ' || e.key === 'ArrowRight' || e.key === 'ArrowDown' || e.key === 'PageDown') act = function () { showStep(1); };
  else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp' || e.key === 'PageUp') act = function () { showStep(-1); };
  else if (e.key === 'Home') act = function () { showImage(thumbs()[0]); };
  else if (e.key === 'End') act = function () { showImage(thumbs().pop()); };
  else if (e.key === 'f' || e.key === 'F') act = showFull;
  else if (e.key === 'a' || e.key === 'A') act = function () { var c = showEl('#showauto'); c.checked = !c.checked; showAutoChanged(); showBar(1500); };
  if (act) { e.preventDefault(); act(); }
}, true);
// Closed: go on with the image it ended at.
document.addEventListener('close', function (e) {
  if (e.target.id !== 'show') return;
  clearTimeout(show.timer);
  clearTimeout(show.hide);
  if (document.fullscreenElement) document.exitFullscreen();
  showEl('img').removeAttribute('src');
  var t = thumbs()[showAt()];
  if (!t) return;
  if (wide() || t.matches('.ctile')) t.focus({ preventScroll: true });
  else if (!t.classList.contains('on')) t.click();
  t.scrollIntoView({ block: 'nearest' });
}, true);

// The long strip: a collection's images under each other, all of one width, to
// scroll through. A tile opens in this or in the slideshow, whichever was used last.
var strip = { id: null, top: 0, last: null, from: null, hide: null, watch: null };
function readAs(how) { try { localStorage.setItem('mig.read', how); } catch (_) {} }
function openPages(from) {
  var how = '';
  try { how = localStorage.getItem('mig.read'); } catch (_) {}
  (how === 'scroll' ? openStrip : openShow)(from);
}
function stripOn() { var d = document.getElementById('scroll'); return !!(d && d.open); }
function stripEl(sel) { return document.querySelector('#scroll ' + sel); }
function openStrip(from) {
  var all = thumbs(), d = document.getElementById('scroll'), box = stripEl('.scroller'), col = stripEl('.longstrip');
  if (!all.length || d.open) return;
  var at = Math.max(0, all.indexOf(from));
  col.replaceChildren.apply(col, all.map(function (t) {
    var img = new Image(), tile = t.querySelector('img');
    ['width', 'height'].forEach(function (a) { if (tile.hasAttribute(a)) img.setAttribute(a, tile.getAttribute(a)); });
    img.alt = t.getAttribute('aria-label');
    img.draggable = false;
    img.dataset.image = t.dataset.image;
    img.dataset.full = fullSrc(t);
    img.src = img.dataset.full + '.thumb';
    return img;
  }));
  d.showModal();
  box.focus();
  box.scrollTop = col.children[at].offsetTop;
  strip.id = all[at].dataset.image;
  strip.top = box.scrollTop;
  // The thumbnail holds the place until the image comes within two screens.
  strip.watch = new IntersectionObserver(function (seen) {
    seen.forEach(function (s) {
      if (!s.isIntersecting) return;
      strip.watch.unobserve(s.target);
      var load = new Image();
      load.onload = function () { s.target.src = load.src; };
      load.src = s.target.dataset.full;
    });
  }, { root: box, rootMargin: '200% 0px' });
  Array.prototype.forEach.call(col.children, function (i) { strip.watch.observe(i); });
  stripCount();
  stripBar(3000);
}
// stripAt is the image in the middle of the screen; the last one at the end, as
// a low one never gets there, and the first one shown until something moves.
function stripAt() {
  var box = stripEl('.scroller'), all = Array.prototype.slice.call(stripEl('.longstrip').children), i = 0;
  if (Math.abs(box.scrollTop - strip.top) < 2) i = all.findIndex(function (x) { return x.dataset.image === strip.id; });
  else if (box.scrollTop + box.clientHeight >= box.scrollHeight - 2) i = all.length - 1;
  else while (i < all.length - 1 && all[i + 1].offsetTop <= box.scrollTop + box.clientHeight / 2) i++;
  return all[i];
}
function stripCount() { // notes the image in view too: closed, they have no size any more
  var all = stripEl('.longstrip').children, img = stripAt();
  strip.last = img.dataset.image;
  stripEl('.showcount').textContent = (Array.prototype.indexOf.call(all, img) + 1) + ' / ' + all.length;
}
function setStrip(px) {
  document.documentElement.style.setProperty('--strip', px + 'px');
}
try { var strip0 = +localStorage.getItem('mig.strip'); if (strip0) setStrip(strip0); } catch (_) {}
// stripWidth keeps the same spot of the same image in the middle of the screen.
function stripWidth(dir) {
  var box = stripEl('.scroller'), img = stripAt(), mid = box.clientHeight / 2, still = Math.abs(box.scrollTop - strip.top) < 2;
  var part = still ? 0 : (box.scrollTop + mid - img.offsetTop) / img.offsetHeight;
  var px = Math.max(320, Math.min(box.clientWidth, stripEl('.longstrip').offsetWidth + dir * 80));
  setStrip(px);
  try { localStorage.setItem('mig.strip', String(px)); } catch (_) {}
  box.scrollTop = img.offsetTop + part * img.offsetHeight - (still ? 0 : mid);
  if (still) strip.top = box.scrollTop;
  stripCount();
  stripBar(1500);
}
function stripBar(ms) { // as showBar
  clearTimeout(strip.hide);
  var box = stripEl('.showbox');
  box.classList.remove('quiet');
  if (ms !== null) strip.hide = setTimeout(function () { box.classList.add('quiet'); }, ms);
}
function stripFull() {
  if (document.fullscreenElement) document.exitFullscreen();
  else stripEl('.showbox').requestFullscreen().catch(function () {});
}
// The marked tile loses the focus to the button: remember it before.
document.addEventListener('pointerdown', function (e) {
  if (e.target.closest('[data-scroll]')) strip.from = document.activeElement.closest('#collection .ctile, #archive .ctile');
}, true);
document.addEventListener('click', function (e) {
  if (!stripOn() || !e.target.closest('#scroll')) return;
  var w = e.target.closest('[data-stripw]');
  if (w) stripWidth(+w.dataset.stripw);
  else if (e.target.closest('[data-stripfull]')) stripFull();
  else if (e.target.closest('[data-stripclose]')) { document.getElementById('scroll').close(); return; }
  else if (!e.target.closest('.showbar')) stripBar(2500);
  stripEl('.scroller').focus({ preventScroll: true }); // so that Space scrolls again
});
document.addEventListener('scroll', function (e) {
  if (stripOn() && e.target === stripEl('.scroller')) stripCount();
}, true);
document.addEventListener('pointermove', function (e) {
  if (!stripOn() || stripEl('.scroller').classList.contains('held')) return;
  if (e.clientY >= window.innerHeight * 0.85) stripBar(null); else if (!stripEl('.showbox').classList.contains('quiet')) stripBar(1000);
});
// Pull the strip with the mouse, as a wheel can be poor over a remote desktop.
// A finger does so by itself.
document.addEventListener('pointerdown', function (e) {
  var box = e.target.closest && e.target.closest('#scroll .scroller');
  if (!box || e.button !== 0 || e.pointerType === 'touch' || e.clientX >= box.getBoundingClientRect().left + box.clientWidth) return; // its scrollbar
  var y = e.clientY;
  function move(ev) {
    if (ev.pointerId !== e.pointerId) return;
    box.scrollTop += y - ev.clientY;
    y = ev.clientY;
  }
  function up(ev) {
    if (ev.pointerId !== e.pointerId) return;
    box.classList.remove('held');
    box.removeEventListener('pointermove', move);
    box.removeEventListener('lostpointercapture', up);
  }
  box.setPointerCapture(e.pointerId);
  box.classList.add('held');
  box.addEventListener('pointermove', move);
  box.addEventListener('lostpointercapture', up); // released, cancelled or closed
});
// No key reaches the page underneath; the browser itself scrolls with Space,
// the arrows, Page Up and Down, Home and End.
window.addEventListener('keydown', function (e) {
  if (!stripOn()) return;
  e.stopPropagation();
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === '+' || e.key === '=') stripWidth(1);
  else if (e.key === '-') stripWidth(-1);
  else if (e.key === 'f' || e.key === 'F') stripFull();
  else return;
  e.preventDefault();
}, true);
// Closed: go on with the image it ended at.
function stripLeave() {
  strip.watch.disconnect();
  clearTimeout(strip.hide);
  strip.from = null;
  if (document.fullscreenElement) document.exitFullscreen();
  stripEl('.longstrip').replaceChildren();
  var t = thumbs().find(function (x) { return x.dataset.image === strip.last; });
  if (t) { t.focus({ preventScroll: true }); t.scrollIntoView({ block: 'nearest' }); }
}
document.addEventListener('close', function (e) { if (e.target.id === 'scroll') stripLeave(); }, true);

// The page of a collection: arrows move between its images, Space or Enter reads
// from the one marked, Delete takes it out.
function syncPages() {
  var page = document.getElementById('collection') || document.getElementById('archive');
  if (!page) return;
  rootClass.remove('wide', 'big'); // left over from a prompt, by Back
  var s = document.querySelector('#collhead .tilesize, .arcadd .tilesize');
  if (s) s.value = tileSize();
  if (tileSize() * (window.devicePixelRatio || 1) > 280) {
    document.querySelectorAll('.ctile>img[src$=".thumb"], .stile>img[src$=".thumb"]').forEach(function (i) { i.src = i.getAttribute('src').slice(0, -6); });
  }
}
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, syncPages);
});
document.addEventListener('keydown', function (e) {
  if (!document.querySelector('.ctile, .stile') || e.metaKey || e.ctrlKey || e.altKey) return;
  if (document.querySelector('dialog[open], :popover-open') || e.target.closest('input, textarea, select, button, a')) return;
  var all = thumbs(), t = e.target.closest('.ctile'), next = null;
  if ((e.key === ' ' || e.key === 'Enter') && document.getElementById('flagged')) { if (t) t.querySelector('.cbar a').click(); }
  else if (e.key === ' ' || e.key === 'Enter' && t) openPages(t || all[0]);
  else if (e.key === '+' || e.key === '=' || e.key === '-') setTile(tileSize() + (e.key === '-' ? -40 : 40));
  else if ((e.key === 'Delete' || e.key === 'Backspace') && t) {
    if (e.repeat) return;
    next = all[all.indexOf(t) + 1] || all[all.indexOf(t) - 1];
    t.querySelector('.cdel').click();
  } else if (e.key === 'ArrowLeft') next = t ? all[all.indexOf(t) - 1] : all[0];
  else if (e.key === 'ArrowRight') next = t ? all[all.indexOf(t) + 1] : all[0];
  else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') next = t ? rowStep(all, t, e.key === 'ArrowDown') : all[0];
  else return;
  e.preventDefault();
  if (next) { next.focus({ preventScroll: true }); next.scrollIntoView({ block: 'nearest' }); }
});
// The dialog that adds images: a new collection needs a name.
document.addEventListener('change', function (e) {
  if (!e.target.matches('[data-collchoice]')) return;
  var f = e.target.form.querySelector('[data-collnew]');
  f.hidden = e.target.value !== '0';
  if (!f.hidden) f.querySelector('input').focus();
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
  f.setSelectionRange(0, 0);
  f.scrollTop = 0;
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
// answer is discarded or fails, to be tried in other words. An accepted one is done.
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
  if (e.target.matches('form[action="/logout"]')) try { sessionStorage.removeItem('mig.asks'); sessionStorage.removeItem('mig.seeds'); sessionStorage.removeItem('mig.count'); sessionStorage.removeItem('mig.adv'); } catch (_) {}
});
// The cursor outlives a refresh of the bar, which any AI job can cause.
var typed = null;
document.addEventListener('htmx:beforeSwap', function () {
  var f = askField();
  typed = f && { prompt: askBar().dataset.prompt, field: f, focus: document.activeElement === f, from: f.selectionStart, to: f.selectionEnd };
});
document.addEventListener('htmx:afterSwap', function (e) {
  var info = e.detail.requestConfig, bar = askBar(), f = askField(), was = typed;
  typed = null;
  if (!bar) return;
  var id = bar.dataset.prompt;
  if (info && /\/ai\/accept/.test(info.path) && !proposal() && asks[id] && asks[id].sent) keepAsk(id, '');
  if (!f || was && was.field === f) return;
  refillAsk();
  if (was && was.prompt === id && was.focus) { f.focus(); f.setSelectionRange(was.from, was.to); }
});
document.addEventListener('htmx:historyRestore', refillAsk);
refillAsk();

// An image file dropped, pasted anywhere or picked goes where the page wants one
// (data-upload, the address): the AI bar of a new, empty prompt describes it, and
// its answer is the bar with the job; a new edit starts from it and opens.
// Text in the editor or a revision hides the drop area at once (app.css): then
// no file is taken either, nor while the warning of a new edit stands alone.
function dropZone() {
  var b = document.querySelector('[data-upload]'), area = b && b.querySelector('.aifile');
  return b && !(area && (!area.offsetWidth || getComputedStyle(area).visibility === 'hidden')) ? b : null;
}
var uploading = false;
// HEIC, the photos of Apple's devices: no decoder in Go, but Safari reads them.
// It draws one into an sRGB canvas (turning its colours and orientation), which
// goes up as a PNG of at most 2048 pixels, the most anything here uses.
function isHeic(file) { return /^image\/hei[cf]/.test(file.type) || /\.hei[cf]$/i.test(file.name || ''); }
function heicToPNG(file) {
  var url = URL.createObjectURL(file), img = new Image();
  img.src = url;
  return img.decode().then(function () {
    var w = img.naturalWidth, h = img.naturalHeight, s = Math.min(1, 2048 / Math.max(w, h));
    var c = document.createElement('canvas');
    c.width = Math.max(1, Math.round(w * s));
    c.height = Math.max(1, Math.round(h * s));
    c.getContext('2d').drawImage(img, 0, 0, c.width, c.height);
    return new Promise(function (ok, fail) {
      c.toBlob(function (b) { b ? ok(new File([b], (file.name || 'photo').replace(/\.hei[cf]$/i, '') + '.png', { type: 'image/png' })) : fail(); }, 'image/png');
    });
  }).finally(function () { URL.revokeObjectURL(url); });
}
// sendFiles: an archive (data-multi) takes them all, one after another; else the first.
function sendFiles(files) {
  var zone = dropZone(), list = Array.prototype.slice.call(files || []);
  if (!zone || !list.length || uploading) return;
  if (!zone.hasAttribute('data-multi')) { sendFile(list[0]); return; }
  var to = zone.dataset.upload, done = 0, failed = 0;
  uploading = true;
  zone.classList.add('sending');
  function next() {
    var file = list.shift();
    if (!file) {
      uploading = false;
      zone.classList.remove('sending');
      if (done > 1 || failed) toast(done + ' picture' + (done === 1 ? '' : 's') + ' added' + (failed ? ', ' + failed + ' failed' : '') + '.');
      return;
    }
    var heic = isHeic(file);
    if (!heic && !/^image\//.test(file.type)) { failed++; toast((file.name || 'That') + ' is not an image.'); next(); return; }
    (heic ? heicToPNG(file) : Promise.resolve(file)).then(function (f) {
      var fd = new FormData();
      fd.append('file', f, f.name || 'pasted image');
      return fetch(to, {
        method: 'POST', body: fd, credentials: 'same-origin',
        headers: { 'X-CSRF-Token': document.body.dataset.csrf, 'HX-Request': 'true' }
      }).then(function (r) {
        if (r.ok) { done++; return; }
        failed++;
        return r.text().then(function (t) { toast((file.name ? file.name + ': ' : '') + (t.trim() || 'Upload failed'), 8000); });
      });
    }, function () {
      failed++;
      toast('This browser cannot read HEIC photos: open Sloppator in Safari, or export the photo as JPEG.', 8000);
    }).catch(function () { failed++; toast('sloppator is not reachable.'); }).then(next);
  }
  next();
}
function sendFile(file) {
  var zone = dropZone();
  if (!zone || !file || uploading) return;
  var heic = isHeic(file);
  if (!heic && !/^image\//.test(file.type)) { toast('That is not an image.'); return; }
  var to = zone.dataset.upload;
  uploading = true;
  zone.classList.add('sending');
  function done() { uploading = false; zone.classList.remove('sending'); }
  (heic ? heicToPNG(file) : Promise.resolve(file)).then(function (f) {
    var fd = new FormData();
    fd.append('file', f, f.name || 'pasted image');
    return fetch(to + location.search, {
      method: 'POST', body: fd, credentials: 'same-origin',
      headers: { 'X-CSRF-Token': document.body.dataset.csrf, 'HX-Request': 'true' }
    }).then(function (r) {
      return r.text().then(function (t) {
        done();
        if (!r.ok) { toast(t.trim() || 'Upload failed'); return; }
        var now = document.querySelector('[data-upload]');
        if (!now || now.dataset.upload !== to) return; // another prompt meanwhile
        if (r.headers.get('HX-Redirect')) { location.href = r.headers.get('HX-Redirect'); return; }
        now.outerHTML = t;
        htmx.process(document.getElementById('aibar'));
      });
    }, function () { done(); toast('sloppator is not reachable.'); });
  }, function () {
    done();
    toast('This browser cannot read HEIC photos: open Sloppator in Safari, or export the photo as JPEG.', 8000);
  });
}
document.addEventListener('change', function (e) {
  if (e.target.matches && e.target.matches('[data-aifile]') && e.target.files[0]) { sendFiles(e.target.files); e.target.value = ''; }
});
document.addEventListener('dragover', function (e) {
  var bar = e.target.closest && e.target.closest('[data-upload]');
  if (!bar || !e.dataTransfer || Array.prototype.indexOf.call(e.dataTransfer.types, 'Files') < 0) return;
  e.preventDefault(); // else the browser would leave the page for the file
  if (dropZone()) bar.classList.add('dropping');
});
document.addEventListener('dragleave', function (e) {
  var bar = e.target.closest && e.target.closest('[data-upload]');
  if (bar && !bar.contains(e.relatedTarget)) bar.classList.remove('dropping');
});
document.addEventListener('drop', function (e) {
  var bar = e.target.closest && e.target.closest('[data-upload]');
  if (!bar || !e.dataTransfer || !e.dataTransfer.files.length) return;
  e.preventDefault();
  bar.classList.remove('dropping');
  sendFiles(e.dataTransfer.files);
});
document.addEventListener('paste', function (e) {
  if (!dropZone() || !e.clipboardData) return;
  var items = e.clipboardData.items || [];
  for (var i = 0; i < items.length; i++) {
    if (items[i].kind === 'file' && /^image\//.test(items[i].type)) {
      e.preventDefault();
      sendFiles([items[i].getAsFile()]);
      return;
    }
  }
});
// What became of an AI job: tell about an error (an answer shows in the bar).
// (app.js is deferred: <body> exists; the mig:* events do not bubble.)
document.body.addEventListener('mig:ai', function (e) {
  var n;
  try { n = JSON.parse(e.detail.data || '{}'); } catch (_) { return; }
  var bar = document.getElementById('aibar');
  if (!bar || String(n.prompt) !== bar.dataset.prompt) return;
  if (n.error) { toast('AI: ' + n.error, 15000); return; }
});

// No flicker: a swapped region comes with new <img> elements, which stay
// blank until loaded and decoded. An image that was there before keeps its old
// element; on the stage, the old picture stays until the new one is ready.
// (Observers run after the swap, before anything is painted.)
function imgsIn(records, key) {
  var out = [];
  records.forEach(function (r) {
    r[key].forEach(function (n) {
      if (n.nodeType !== 1) return;
      if (n.matches('img')) out.push(n);
      else out.push.apply(out, n.querySelectorAll('img'));
    });
  });
  return out;
}
// The same picture can be in two places, as in a collection and on its tile: an
// element goes back only where one like it was, as its size comes with it.
function imgKey(i) { return [i.src, i.getAttribute('width'), i.getAttribute('height'), i.alt].join(' '); }
var imgKeeper = new MutationObserver(function (records) {
  var old = imgsIn(records, 'removedNodes').filter(function (i) { return !i.isConnected && i.complete && i.naturalWidth; });
  if (!old.length) return;
  var byKey = new Map(), was = null;
  old.forEach(function (i) {
    if (i.classList.contains('full') && !i.classList.contains('wait')) was = i;
    else byKey.set(imgKey(i), i);
  });
  imgsIn(records, 'addedNodes').forEach(function (n) {
    if (!n.isConnected || old.indexOf(n) >= 0) return;
    if (!n.classList.contains('full')) {
      var k = imgKey(n), o = byKey.get(k);
      if (o) { byKey.delete(k); n.replaceWith(o); return; }
      // The preview of a running job has a new address at every step: the old
      // picture stays until the next one is loaded.
      k = imgKey(n).replace(/\?n=\d+/, '');
      byKey.forEach(function (o, ok) {
        if (!o || ok.replace(/\?n=\d+/, '') !== k || k.indexOf('/preview') < 0) return;
        byKey.set(ok, null);
        var pre = new Image(), src = n.src;
        n.replaceWith(o);
        pre.src = src;
        pre.decode().then(function () { if (o.isConnected) o.src = src; }, function () {});
      });
      return;
    }
    if (!was) return;
    var keep = was;
    was = null;
    keep.classList.remove('was');
    if (keep.src === n.src) { n.replaceWith(keep); return; }
    keep.classList.add('was');
    n.classList.add('wait');
    n.after(keep);
    function show() { n.classList.remove('wait'); if (keep.parentNode === n.parentNode) keep.remove(); }
    n.decode().then(show, show);
  });
  imgKeeper.takeRecords(); // its own changes: not to be undone in turn
});
imgKeeper.observe(document.body, { childList: true, subtree: true });

// Token field (after tool_mulib's autocompletemany): the ticked things are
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

// Sloppator advertises itself under the progress while the queue works: the lines of
// slogans.txt in random order, each coming and going with a random effect.
var ad = { every: 15000, text: '', look: 0, looks: 7, at: 0, busy: 0, bag: [], all: null };
var adEffects = [
  { opacity: 0 },
  { transform: 'translateX(-110%)' },
  { transform: 'translateY(110%)' },
  { transform: 'translateY(-110%)' },
  { transform: 'scale(0)' },
  { transform: 'scale(4)', opacity: 0 },
  { transform: 'rotate(360deg) scale(0)' },
  { transform: 'perspective(300px) rotateX(90deg)' },
  { transform: 'perspective(300px) rotateY(90deg)' },
  { filter: 'blur(12px)', opacity: 0 },
  { transform: 'skewX(60deg) translateX(110%)' },
  { transform: 'scaleY(0) translateY(60px)', filter: 'blur(3px)' }, // melts
];
// Off in Settings (data-off), or dismissed with × for the rest of the day in this browser.
function adsOff() {
  if (document.querySelector('#ad[data-off]')) return true;
  try { return localStorage.getItem('mig.noads') === new Date().toDateString(); } catch (_) { return false; }
}
function adPlay(el, out) {
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) return Promise.resolve();
  var away = adEffects[Math.floor(Math.random() * adEffects.length)], here = {};
  Object.keys(away).forEach(function (k) { here[k] = k === 'opacity' ? 1 : 'none'; });
  return el.animate(out ? [here, away] : [away, here], { duration: 600, easing: out ? 'ease-in' : 'ease-out', fill: out ? 'forwards' : 'none' }).finished.catch(function () {});
}
// A slogan too long for three lines gets smaller letters.
function adFit(el) {
  var box = el.closest('.ad');
  box.classList.remove('long');
  if (el.getBoundingClientRect().height > 3 * parseFloat(getComputedStyle(el).lineHeight)) box.classList.add('long');
}
function adNext() {
  if (!ad.bag.length) {
    ad.bag = ad.all.filter(function (x) { return x !== ad.text; });
    for (var i = ad.bag.length - 1; i > 0; i--) { // shuffle
      var j = Math.floor(Math.random() * (i + 1)), x = ad.bag[i];
      ad.bag[i] = ad.bag[j];
      ad.bag[j] = x;
    }
  }
  var el = document.querySelector('#ad span'), first = !el.textContent;
  ad.text = ad.bag.pop();
  ad.at = Date.now();
  (first ? Promise.resolve() : adPlay(el, true)).then(function () {
    // Never the same colours twice in a row (.ad in app.css).
    ad.look = (ad.look + 1 + Math.floor(Math.random() * (ad.looks - 1))) % ad.looks;
    el.closest('.ad').dataset.look = ad.look;
    el.textContent = ad.text;
    el.getAnimations().forEach(function (a) { a.cancel(); });
    adFit(el);
    adPlay(el, false);
  });
}
function adTick() {
  var box = document.getElementById('ad'), now = Date.now();
  if (!box || document.hidden) return;
  if (document.querySelector('#status .statusbtn:not(.idle)')) ad.busy = now;
  // A few seconds longer, so that it does not blink between two images.
  if (adsOff() || now - ad.busy > 3000) { box.hidden = true; return; }
  if (!ad.all) {
    ad.all = [];
    fetch('/static/slogans.txt', { credentials: 'same-origin' }).then(function (r) { return r.ok ? r.text() : ''; }).then(function (t) {
      ad.all = t.split('\n').filter(function (l) { return l.trim(); });
    }, function () { ad.all = null; });
  }
  if (ad.all.length < 2) return;
  var el = box.querySelector('span');
  if (box.hidden) { box.hidden = false; el.textContent = ''; adNext(); return; }
  if (now - ad.at > ad.every) adNext();
}
setInterval(adTick, 1000);
// Another page: the same ad goes on, without an effect.
document.addEventListener('htmx:afterSwap', function () {
  var box = document.getElementById('ad');
  if (!box || !box.hidden || !ad.text || adsOff() || Date.now() - ad.busy > 3000) return;
  box.dataset.look = ad.look;
  box.querySelector('span').textContent = ad.text;
  box.hidden = false;
  adFit(box.querySelector('span'));
});
function dismissAds(yes) { try { localStorage.setItem('mig.noads', yes ? new Date().toDateString() : ''); } catch (_) {} adTick(); }
document.addEventListener('click', function (e) {
  if (!e.target.closest('[data-noads]')) return;
  dismissAds(true);
  toast('No more ads today, for free. For good: Settings.', 5000);
});
document.addEventListener('change', function (e) {
  if (!e.target.matches('[data-ads]')) return;
  document.getElementById('ad').toggleAttribute('data-off', !e.target.checked);
  dismissAds(false); // who ticks it wants to see them
});

// The flag in the top right corner of an image (or F on the selected one) puts it on
// the Flagged page, or takes it off. It acts before the image's own click, which would
// open it.
function toggleFlag(m) {
  var id = m.dataset.flag;
  fetch('/images/' + id + '/flag', {
    method: 'POST', credentials: 'same-origin',
    headers: { 'X-CSRF-Token': document.body.dataset.csrf }
  }).then(function (r) {
    return r.text().then(function (t) {
      if (!r.ok) { toast(t.trim() || 'Marking failed'); return; }
      document.querySelectorAll('[data-flag="' + id + '"]').forEach(function (x) {
        x.classList.toggle('on', t === '1');
        x.setAttribute('aria-checked', String(t === '1'));
      });
    });
  }, function () { toast('sloppator is not reachable.'); });
}
document.addEventListener('click', function (e) {
  var m = e.target.closest && e.target.closest('[data-flag]');
  if (!m) return;
  e.preventDefault();
  e.stopPropagation();
  toggleFlag(m);
}, true);
document.addEventListener('keydown', function (e) {
  if (e.key !== 'f' && e.key !== 'F' || e.metaKey || e.ctrlKey || e.altKey || e.repeat) return;
  var t = e.target;
  if (t.closest && t.closest('input, textarea, select, [contenteditable]')) return;
  var d = document.getElementById('dlg');
  if (d && d.open) return;
  // Over the whole page the arrows move the focus, not the image shown.
  var cur = wide() && document.querySelector('#strip .thumb:focus') || document.querySelector('#strip .thumb.on');
  var m = cur && cur.querySelector('[data-flag]');
  if (m) { e.preventDefault(); toggleFlag(m); }
});
// A select or checkbox with data-remember keeps its choice in this browser.
function rememberSelects() {
  document.querySelectorAll('[data-remember]:not([data-remembered])').forEach(function (s) {
    s.dataset.remembered = '1';
    try {
      var v = localStorage.getItem(s.dataset.remember);
      if (s.type === 'checkbox') { if (v) s.checked = v === '1'; }
      else if (v && Array.prototype.some.call(s.options, function (o) { return o.value === v; })) s.value = v;
    } catch (_) {}
  });
}
document.addEventListener('change', function (e) {
  var s = e.target;
  if (s.matches && s.matches('[data-remember]')) try { localStorage.setItem(s.dataset.remember, s.type === 'checkbox' ? (s.checked ? '1' : '0') : s.value); } catch (_) {}
});
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, rememberSelects); });

// The column of the × is as wide as the icons beside the picture, which take more columns
// as the height shrinks: the picture stays in the middle.
// Measured by the icons themselves: the box of a grid that flows into columns can be wider.
var toolsSeen = null, toolsObs = window.ResizeObserver ? new ResizeObserver(function () {
  var t = document.querySelector('#stage .stagetools');
  if (!t) return;
  var left = t.getBoundingClientRect().left, w = 44;
  Array.prototype.forEach.call(t.children, function (c) { if (c.offsetWidth) w = Math.max(w, c.getBoundingClientRect().right - left); });
  document.documentElement.style.setProperty('--toolw', Math.round(w) + 'px');
}) : null;
function watchTools() {
  var t = document.querySelector('#stage .stagearea');
  if (!toolsObs || t === toolsSeen) return;
  if (toolsSeen) toolsObs.unobserve(toolsSeen);
  toolsSeen = t;
  if (t) toolsObs.observe(t);
}
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, watchTools); });

// Moving by keys: what the mouse shows by hovering goes until it moves again, so that only
// the image the keys are on shows its flag.
document.addEventListener('keydown', function (e) {
  if (/^Arrow|^Page|^Home$|^End$/.test(e.key)) document.documentElement.classList.add('bykeys');
}, true);
document.addEventListener('mousemove', function () { document.documentElement.classList.remove('bykeys'); }, { passive: true });

// Search (search.go): the field is hx-preserve'd, so it keeps what is being typed over
// every swap; it shows the search of the page whenever it is not in use. / goes to it,
// Esc leaves the results, arrow down goes from it into them, and up and down through them.
function searchSync() {
  var f = document.getElementById('searchq');
  if (!f || f === document.activeElement) return;
  var q = new URLSearchParams(location.search);
  f.value = q.has('search') ? q.get('search') : '';
}
document.addEventListener('htmx:afterSettle', searchSync);
document.addEventListener('htmx:historyRestore', searchSync);
window.addEventListener('popstate', function () { setTimeout(searchSync, 0); });
document.addEventListener('keydown', function (e) {
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  var f = document.getElementById('searchq');
  if (!f) return;
  var rows = function () {
    return Array.prototype.filter.call(document.querySelectorAll('#srchpage :is(a.srow, summary)'), function (n) { return n.offsetParent; });
  };
  if (e.target === f) {
    if (e.key === 'Escape') {
      e.preventDefault();
      f.value = '';
      f.blur();
      if (document.getElementById('srchpage')) history.back();
    } else if (e.key === 'ArrowDown' && rows().length) {
      e.preventDefault();
      rows()[0].focus();
    }
    return;
  }
  if (e.key === '/' && !e.target.closest('input, textarea, select, [contenteditable]') && !document.querySelector('dialog[open], :popover-open')) {
    e.preventDefault();
    f.focus();
    f.select();
    return;
  }
  var row = e.target.closest && e.target.closest('#srchpage :is(a.srow, summary)');
  if (row && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
    e.preventDefault();
    e.stopImmediatePropagation();
    var all = rows(), at = all.indexOf(row) + (e.key === 'ArrowDown' ? 1 : -1);
    if (at < 0) f.focus();
    else if (all[at]) all[at].focus();
  } else if (row && e.key === 'Escape') {
    e.preventDefault();
    f.focus();
  }
}, true);
// The revisions shown under a result stay shown when the page refreshes itself.
var searchOpen = {};
document.addEventListener('toggle', function (e) {
  var hit = e.target.closest && e.target.matches('details.smore') && e.target.closest('[data-pid]');
  if (hit) searchOpen[hit.dataset.pid] = e.target.open;
}, true);
document.addEventListener('htmx:afterSwap', function () {
  document.querySelectorAll('#srchpage [data-pid] > details.smore').forEach(function (d) {
    if (searchOpen[d.parentNode.dataset.pid]) d.open = true;
  });
});
document.addEventListener('htmx:pushedIntoHistory', function () { searchOpen = {}; });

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

// Chats (chats.html). The composer keeps what is typed per chat until the tab closes; it
// empties once a message is sent. Send waits while an answer is waited for.
function chatForm() { return document.querySelector('[data-chatform]'); }
function chatKey(f) { return 'mig.chatin.' + f.dataset.chatform; }
function chatSync() {
  var f = chatForm();
  if (!f) return;
  var t = f.querySelector('textarea');
  if (!t.value) { try { t.value = sessionStorage.getItem(chatKey(f)) || ''; } catch (_) {} }
  var log = document.getElementById('chatlog');
  f.querySelector('[data-chatsend]').disabled = !!(log && log.hasAttribute('data-busy'));
  chatSecs();
}
document.addEventListener('input', function (e) {
  var f = e.target.closest && e.target.closest('[data-chatform]');
  if (f) { try { sessionStorage.setItem(chatKey(f), e.target.value); } catch (_) {} }
});
// Forgotten as it is sent: a new chat answers with a redirect, which comes first.
document.addEventListener('htmx:beforeRequest', function (e) {
  var f = e.detail.elt;
  if (f.matches && f.matches('[data-chatform]')) { try { sessionStorage.removeItem(chatKey(f)); } catch (_) {} }
});
document.addEventListener('htmx:afterRequest', function (e) {
  var f = e.detail.elt;
  if (!f.matches || !f.matches('[data-chatform]')) return;
  var t = f.querySelector('textarea');
  if (e.detail.successful) t.value = '';
  else if (e.detail.failed) { try { sessionStorage.setItem(chatKey(f), t.value); } catch (_) {} } // (a redirect is neither)
});
// The seconds an answer has been waited for.
function chatSecs() {
  var w = document.querySelector('.cwait[data-started]');
  if (!w) return;
  var t = Date.parse(w.dataset.started.replace(/(\.\d{3})\d+/, '$1'));
  var s = w.querySelector('.secs');
  if (s && !isNaN(t)) s.textContent = Math.max(0, Math.round((Date.now() - t) / 1000)) + ' s';
}
setInterval(chatSecs, 1000);
// Scrolling: a new chat opens at its end, or at the message a search found (#m<id>); a
// refresh keeps the place, but a new message shows: its start, if it is longer than the view.
var chatScroll = null;
document.addEventListener('htmx:beforeSwap', function (e) {
  var log = e.detail.target;
  if (!log || log.id !== 'chatlog') return;
  chatScroll = { top: log.scrollTop, end: log.scrollHeight - log.scrollTop - log.clientHeight < 40, n: log.querySelectorAll('.cmsg').length };
});
function chatPlace(first) {
  var log = document.getElementById('chatlog');
  if (!log) return;
  var was = chatScroll;
  chatScroll = null;
  var hit = first && location.hash && document.getElementById(location.hash.slice(1));
  if (hit && log.contains(hit)) {
    hit.scrollIntoView({ block: 'start' });
    hit.classList.add('hit');
    setTimeout(function () { hit.classList.remove('hit'); }, 2500);
    return;
  }
  var all = log.querySelectorAll('.cmsg'), last = all[all.length - 1];
  if (!was || was.end || all.length > was.n) {
    if (last && was && all.length > was.n && last.offsetHeight > log.clientHeight) log.scrollTop = last.offsetTop - log.offsetTop - 12;
    else log.scrollTop = log.scrollHeight;
  } else log.scrollTop = was.top;
}
document.addEventListener('htmx:afterSettle', function (e) {
  if (e.detail.target && e.detail.target.id === 'chatlog') chatPlace(false);
  else if (document.getElementById('chatlog') && (e.detail.target === document.body || e.detail.target.id === 'main')) chatPlace(true);
  chatSync();
});
document.addEventListener('DOMContentLoaded', function () { chatPlace(true); chatSync(); });
