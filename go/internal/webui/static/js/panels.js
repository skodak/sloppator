// What opens over the page: image details, the page of a revision, making an image again.

// The details of an image slide out of the bar under it: in the history, an archive and the source media (a
// click on the bar), and on the stage out of the line below the picture (that line, the ⓘ or I), where
// they follow the image shown, also while it is big. One sheet for all, outside the
// regions; it stays with its image when they are replaced, and marks what differs from
// the image shown.
var info = null; // {id, on: 'strip' or 'stage', for: the image it was compared with}
function infoSheet() { return document.getElementById('imginfo'); }
function shownId() { var a = document.querySelector(':is(#strip, #sources) .thumb.on'); return a ? a.dataset.image : ''; }
function infoBar() { return document.querySelector(':is(#strip, #sources) [data-info="' + info.id + '"]'); }
function openInfo(id, on) {
  if (!id || !infoSheet()) return;
  info = { id: id, on: on, for: null };
  loadInfo();
}
function closeInfo() {
  info = null;
  var el = infoSheet();
  if (el) { el.hidden = true; el.classList.remove('up', 'down'); el.replaceChildren(); }
  markInfo();
}
function loadInfo() {
  var now = info, el = infoSheet();
  now.for = shownId();
  var of = { a: '/archive-files/', s: '/sources/' }[now.id.charAt(0)]; // an item of an archive, or a source
  fetch((of ? of + now.id.slice(1) : '/dlg/image/' + now.id) + '/info?with=' + now.for.replace(/^(a|s.*)/, '') + (now.id.charAt(0) === 's' ? pageQuery().replace('?', '&') : ''), { credentials: 'same-origin' }).then(function (r) {
    return r.text().then(function (t) {
      if (info !== now || el !== infoSheet()) return;
      if (!r.ok) { closeInfo(); if (r.status !== 404) toast(t.trim() || 'Request failed'); return; }
      el.innerHTML = t;
      htmx.process(el);
      el.scrollTop = 0;
      el.hidden = false;
      placeInfo();
      markInfo();
    });
  }, function () { toast('sloppator is not reachable.'); });
}
function markInfo() {
  document.querySelectorAll('[data-info], [data-infostage]').forEach(function (b) {
    b.setAttribute('aria-expanded', String(!!info && (b.dataset.info ? info.on === 'strip' && b.dataset.info === info.id : info.on === 'stage')));
  });
}
function placeInfo() {
  var el = infoSheet();
  if (!info || !el || el.hidden) return;
  var left, width, top, floor, ceil, strip = document.getElementById('strip'), away = false;
  if (info.on === 'strip') {
    ceil = strip.querySelector('.striphead').getBoundingClientRect().bottom + 4;
    var bar = infoBar(), box = bar.closest('#strip, .srctiles'), s = box.getBoundingClientRect();
    var b = bar.getBoundingClientRect(), room = box.clientWidth - 12, seen = box === strip ? ceil : s.top;
    width = Math.min(room, Math.max(b.width, 300));
    left = Math.max(s.left + 6, Math.min(b.left, s.left + 6 + room - width));
    top = b.top; floor = b.bottom;
    away = b.bottom < seen || b.top > (box === strip ? window.innerHeight : s.bottom);
  } else {
    var a = document.querySelector('#stage .stagearea');
    var r = (big() ? a.querySelector('.stage') : a).getBoundingClientRect();
    ceil = Math.max(8, r.top); width = Math.min(560, r.width - 16);
    left = r.left + (r.width - width) / 2;
    var line = big() ? { top: r.bottom, bottom: r.bottom } : document.querySelector('#stage .meta').getBoundingClientRect();
    top = line.top; floor = line.bottom;
  }
  el.style.setProperty('--ileft', left + 'px');
  el.style.setProperty('--iwidth', width + 'px');
  el.style.setProperty('--imax', 'none');
  var above = top - ceil, below = window.innerHeight - 8 - floor;
  // Over its image in the history; on the stage over the editor, as the picture can be small.
  var high = el.scrollHeight + 2;
  var up = info.on === 'strip' ? above >= Math.min(high, below) : below < Math.min(high, above);
  el.style.setProperty('--itop', up ? 'auto' : floor + 'px');
  el.style.setProperty('--ibottom', up ? window.innerHeight - top + 'px' : 'auto');
  el.style.setProperty('--imax', Math.max(120, up ? above : below) + 'px');
  el.classList.toggle('up', up);
  el.classList.toggle('down', !up);
  el.classList.toggle('away', away);
}
// syncInfo keeps the sheet right after anything changed: a region came anew, another image is shown.
function syncInfo() {
  if (!info) return;
  if (info.on === 'stage') {
    var id = shownId();
    if (!id || !document.querySelector('#stage .stagearea')) { closeInfo(); return; }
    if (id !== info.id) { openInfo(id, 'stage'); return; }
  } else {
    if (!infoBar()) { closeInfo(); return; }
    if (info.for !== shownId()) { openInfo(info.id, 'strip'); return; }
  }
  placeInfo();
  markInfo();
}
['htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncInfo); });
document.addEventListener('scroll', function (e) { if (info && e.target !== infoSheet()) placeInfo(); }, { capture: true, passive: true });
window.addEventListener('resize', placeInfo);
// The divider, the slider, the big view and the editor's height move what it hangs on.
new MutationObserver(syncInfo).observe(document.documentElement, { attributes: true, attributeFilter: ['class', 'style'] });
function toggleInfo(id, on) {
  if (info && info.on === on && (on === 'stage' || info.id === id)) closeInfo();
  else openInfo(id, on);
}
// Capture phase, as the bar is inside the link of its image.
document.addEventListener('click', function (e) {
  if (!e.target.closest) return;
  var b = e.target.closest('[data-info]');
  if (!b) return;
  e.preventDefault();
  e.stopPropagation();
  if (e.detail < 2) toggleInfo(b.dataset.info, 'strip');
  // The frame of the focus would look like that of the image shown.
  if (document.activeElement && document.activeElement.contains(b)) document.activeElement.blur();
}, true);
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-infoclose]')) closeInfo();
  else if (e.target.closest('[data-infostage]') || e.target.closest('[data-infobar]') && !e.target.closest('button, a, input')) toggleInfo(shownId(), 'stage');
  // An image it was made from: as a click on it in the history, where it is there.
  var a = e.target.closest(':is(#imginfo, #again) [data-toimage]');
  var t = a && !e.metaKey && !e.ctrlKey && !e.shiftKey && document.querySelector(':is(#strip, #sources) .thumb[data-image="' + a.dataset.toimage + '"]');
  if (t) { e.preventDefault(); t.click(); t.scrollIntoView({ block: 'nearest' }); }
});
document.addEventListener('keydown', function (e) {
  if (e.metaKey || e.ctrlKey || e.altKey || e.repeat || dialogOpen()) return;
  if (e.target.closest('input:not([type=range]), textarea, select, [contenteditable]')) return;
  if (e.key !== 'i' && e.key !== 'I' || !shownId()) return;
  e.preventDefault();
  if (info) closeInfo();
  else openInfo(shownId(), covered() ? 'strip' : 'stage');
});
// The page of a revision (#diff) lies over everything but the history. A click on the
// revision opens it, and another one closes it, as do Esc, × and a click on an image.
function revOpen() { return document.querySelector('#diff .difftext'); }
function closeRev() { document.querySelector('#diff .close').click(); }
var revWas = null, revTop = 0; // the text shown before a swap, and how far it was scrolled
document.addEventListener('htmx:beforeSwap', function () {
  revWas = revOpen();
  revTop = revWas ? revWas.scrollTop : 0;
});
function syncRev() {
  var now = revOpen();
  document.querySelectorAll('#strip .revwrap').forEach(function (w) {
    w.querySelector('.rev').classList.toggle('on', !!now && w.dataset.revision === now.dataset.rev);
  });
  if (!now || now === revWas) return;
  closeAgain(); // one panel at a time
  if (revWas && revWas.dataset.rev === now.dataset.rev && revWas.dataset.view === now.dataset.view) now.scrollTop = revTop;
  // The keys scroll it; what had the focus may be hidden under it.
  if (!document.activeElement || !document.activeElement.closest('#diff, #strip input, dialog')) now.focus({ preventScroll: true });
  revWas = now;
}
['DOMContentLoaded', 'htmx:afterSettle', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncRev); });
document.addEventListener('click', function (e) {
  var v = e.target.closest && e.target.closest('#strip .revwrap .rev.on');
  if (!v || selecting() || !revOpen()) return;
  e.preventDefault();
  e.stopPropagation();
  if (e.detail < 2) closeRev();
}, true);
// Make an image again (#again): a panel like the page of a revision, for the image it was opened
// from. It stays open while its images are made, and goes when that image is deleted.
// "Show changes" opens in the same place, and goes when nothing is unsaved any more.
function againOpen() { return document.querySelector('#again > *'); }
function closeAgain() { if (againOpen()) document.getElementById('again').replaceChildren(); }
document.addEventListener('htmx:afterSettle', function (e) {
  var p = document.getElementById('again'), f = p && p.querySelector('form');
  if (!againOpen()) return;
  if (e.detail.target && e.detail.target.id === 'again') {
    if (info) closeInfo();
    var a = p.querySelector('[autofocus]');
    if (a) { a.focus(); if (a.select) a.select(); }
  } else if (!f) {
    if (!document.querySelector('.edstatus.dirty')) closeAgain();
  } else if (document.getElementById('strip') && !document.querySelector('#strip .thumb[data-image="' + f.dataset.image + '"]')) closeAgain();
});
document.addEventListener('htmx:historyRestore', closeAgain);
document.addEventListener('click', function (e) { if (e.target.closest('[data-againclose]')) closeAgain(); });

// The side panel (#side) lies over the right half of the window, for what is done with things that
// should stay in view. Its content comes from the server; Esc, × or mig:dlgclose closes it.
var sideFrom = null; // the button that opened it gets the focus back
function sideOpen() { return document.querySelector('#side > *'); }
function closeSide() {
  if (!sideOpen() || document.querySelector('#side form[data-guard].changed') && !confirm('Close without saving your changes?')) return;
  var p = document.getElementById('side'), had = p.contains(document.activeElement);
  p.replaceChildren();
  if (had && sideFrom && sideFrom.isConnected) sideFrom.focus({ preventScroll: true });
}
document.addEventListener('htmx:afterSettle', function (e) {
  if (document.querySelector('#side [data-visited] .nfcard:empty')) fillVisited();
  if (!e.detail.target || e.detail.target.id !== 'side') return;
  sideFrom = e.detail.requestConfig && e.detail.requestConfig.elt;
  if (info && document.querySelector('#side [data-likeform]')) closeInfo(); // opened from there
  // The flagged images are from anywhere: begin with the folder visited last.
  var last = document.querySelector('#flagpage') && document.querySelector('#side [data-visited] [data-infolder]');
  if (last) setInFolder(last);
  var a = document.querySelector('#side .sidename') || document.querySelector('#side :checked') || document.querySelector('#side [autofocus]') || document.querySelector('#side .nfrow:not(:disabled)');
  if (!a) return;
  a.focus({ preventScroll: true });
  a.scrollIntoView({ block: 'nearest' });
});
// The folder of a new collection or archive: its name is a button that shows the folders in the
// place of the list, and a click on one goes back.
function setInFolder(row) {
  document.querySelectorAll('#side [data-infolder]').forEach(function (x) { x.setAttribute('aria-pressed', String(x.value === row.value)); });
  document.getElementById('addfolder').value = row.value;
  document.querySelector('#side [data-inpick]').textContent = row.dataset.infolder;
}
function pickInFolder(on) {
  var main = document.querySelector('#side .sidemain'), b = document.querySelector('#side [data-inpick]');
  Array.prototype.forEach.call(main.children, function (x) { x.hidden = x.matches('[data-infolders]') !== on; });
  b.setAttribute('aria-expanded', String(on));
  main.scrollTop = 0;
}
document.addEventListener('click', function (e) {
  var b = e.target.closest('#side [data-inpick]'), row = e.target.closest('#side [data-infolder]');
  if (b) pickInFolder(b.getAttribute('aria-expanded') !== 'true');
  if (!row) return;
  setInFolder(row);
  pickInFolder(false);
  document.getElementById('addtitle').focus();
});
// The four folders visited last stand above all of them.
function fillVisited() {
  var box = document.querySelector('#side [data-visited]'), rows = foldRows(), card = box && box.querySelector('.nfcard');
  if (!box) return;
  visitedFolders().forEach(function (id) {
    var to = box.parentNode.querySelector('.nfrow[value="' + id + '"]:enabled'), r = rows.find(function (r) { return r.dataset.id === id; });
    if (!to || !r || card.childElementCount > 3) return;
    var x = to.cloneNode(true), names = folderNames(r);
    x.className = 'nfrow d0';
    x.firstElementChild.textContent = names.slice(-2).join(' / ');
    x.title = names.join(' / ');
    card.appendChild(x);
  });
  box.hidden = !card.childElementCount;
}
// While the focus is in the panel, the keys are for it: up and down go through its rows.
document.addEventListener('keydown', function (e) {
  if (!e.target.closest || !e.target.closest('#side') || e.key === 'Escape' || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.target.closest('.framepick')) return; // has keys of its own (video.js)
  e.stopPropagation();
  var d = { ArrowUp: -1, ArrowDown: 1 }[e.key], row = e.target.closest('.nfrow');
  if (!d || !row) return;
  e.preventDefault();
  var all = Array.prototype.slice.call(document.querySelectorAll('#side .nfrow:not(:disabled)')).filter(function (x) { return x.offsetParent; }), to = all[all.indexOf(row) + d];
  if (to) to.focus();
}, true);
document.addEventListener('htmx:historyRestore', closeSide);
document.addEventListener('click', function (e) { if (e.target.closest('[data-sideclose]')) closeSide(); });

// Redraw or Generate image: the fields of the other one are hidden and not sent.
document.addEventListener('change', function (e) {
  if (!e.target.matches('input[name=how]')) return;
  e.target.form.querySelectorAll('[data-how]').forEach(function (x) {
    x.hidden = x.dataset.how !== e.target.value;
    if (x.matches('fieldset')) x.disabled = x.hidden;
  });
});
// The variations of a redraw: only the numbers the choice needs show. The
// others are disabled, as a bad number nobody sees would block the form.
document.addEventListener('change', function (e) {
  if (!e.target.matches('input[name=vary]')) return;
  e.target.form.querySelectorAll('[data-vary]').forEach(function (x) {
    x.hidden = x.dataset.vary.split(' ').indexOf(e.target.value) < 0;
  });
  e.target.form.querySelectorAll('[data-vary] input').forEach(function (i) { i.disabled = !!i.closest('[hidden]'); });
});

// Generate image with another model preset: its settings and its LoRAs.
document.addEventListener('change', function (e) {
  var sel = e.target.closest && e.target.closest('select.rpreset');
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
