// What opens over the page: image details, the page of a revision, making an image again.

// The details of an image slide out of the bar under it: in the history (a click on the
// bar), and on the stage out of the line below the picture (that line, the ⓘ or I), where
// they follow the image shown, also while it is big. One sheet for all, outside the
// regions; it stays with its image when they are replaced, and marks what differs from
// the image shown.
var info = null; // {id, on: 'strip' or 'stage', for: the image it was compared with}
function infoSheet() { return document.getElementById('imginfo'); }
function shownId() { var a = document.querySelector('#strip .thumb.on'); return a ? a.dataset.image : ''; }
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
  fetch('/dlg/image/' + now.id + '/info?with=' + now.for, { credentials: 'same-origin' }).then(function (r) {
    return r.text().then(function (t) {
      if (info !== now || el !== infoSheet()) return;
      if (!r.ok) { closeInfo(); if (r.status !== 404) toast(t.trim() || 'Request failed'); return; }
      el.innerHTML = t;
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
    var bar = strip.querySelector('[data-info="' + info.id + '"]'), s = strip.getBoundingClientRect();
    var b = bar.getBoundingClientRect(), room = strip.clientWidth - 12;
    ceil = strip.querySelector('.striphead').getBoundingClientRect().bottom + 4;
    width = Math.min(room, Math.max(b.width, 300));
    left = Math.max(s.left + 6, Math.min(b.left, s.left + 6 + room - width));
    top = b.top; floor = b.bottom;
    away = b.bottom < ceil || b.top > window.innerHeight;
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
    if (!document.querySelector('#strip [data-info="' + info.id + '"]')) { closeInfo(); return; }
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
  else if (e.target.closest('[data-infostage]') || e.target.closest('[data-infobar]') && !e.target.closest('button, a')) toggleInfo(shownId(), 'stage');
  // An image it was made from: as a click on it in the history, where it is there.
  var a = e.target.closest(':is(#imginfo, #again) [data-toimage]');
  var t = a && !e.metaKey && !e.ctrlKey && !e.shiftKey && document.querySelector('#strip .thumb[data-image="' + a.dataset.toimage + '"]');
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
function againOpen() { return document.querySelector('#again form'); }
function closeAgain() { if (againOpen()) document.getElementById('again').replaceChildren(); }
document.addEventListener('htmx:afterSettle', function (e) {
  var f = againOpen();
  if (!f) return;
  if (e.detail.target && e.detail.target.id === 'again') {
    if (info) closeInfo();
    var a = f.querySelector('[autofocus]');
    if (a) { a.focus(); if (a.select) a.select(); }
  } else if (document.getElementById('strip') && !document.querySelector('#strip .thumb[data-image="' + f.dataset.image + '"]')) closeAgain();
});
document.addEventListener('htmx:historyRestore', closeAgain);
document.addEventListener('click', function (e) { if (e.target.closest('[data-againclose]')) closeAgain(); });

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
