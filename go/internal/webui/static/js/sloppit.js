// The slop pit, the row of new images under the history (templates/sloppit.html), and J, which goes to the
// next new image in the order they were made, in whatever prompt it is; Shift+J goes back.
// Big stays big. All jumps in a row are one step for the browser's Back.
//
// The place J goes on from is the image the user chose last, not the one on the stage: when
// that is deleted, another one comes there by itself.
var jump = { at: null, past: [], going: null, asking: false, run: false, mine: null, tap: -1e9 }; // at: {id, prompt}
function jumpFrom() { return jump.at && jump.at.prompt === promptNow() ? jump.at.id : onThumb() || '0'; }
// jumpTo shows the image at an address of the server; false while another one is on its way.
function jumpTo(url, makeBig, back) {
  if (jump.going) return false;
  var q = new URL(url, location.href).searchParams, id = q.get('image'), prompt = q.get('prompt'), was = onThumb();
  if (!back && was && was !== id) jump.past = jump.past.concat(was).slice(-500);
  var how = jump.run ? 'replace' : 'push';
  var t = prompt === promptNow() && document.querySelector('#strip .thumb[data-image="' + id + '"]');
  jump.mine = id;
  jump.going = { id: id, prompt: prompt, big: makeBig, sent: false };
  if (t) {
    var push = t.getAttribute('hx-push-url');
    if (how === 'replace') { t.removeAttribute('hx-push-url'); t.setAttribute('hx-replace-url', push); }
    var after = function (e) {
      if (e.detail.elt !== t) return;
      document.removeEventListener('htmx:afterRequest', after);
      t.removeAttribute('hx-replace-url');
      t.setAttribute('hx-push-url', push);
    };
    document.addEventListener('htmx:afterRequest', after);
    t.click();
    t.scrollIntoView({ block: 'nearest' });
    landed();
    return true;
  }
  setFullPage(false);
  closeAgain();
  // A link like all others, so that all that is asked or saved when leaving is.
  var a = document.createElement('a');
  a.href = url;
  a.hidden = true;
  a.setAttribute('hx-boost', 'true');
  if (how === 'replace') a.setAttribute('hx-replace-url', 'true');
  document.body.appendChild(a);
  htmx.process(a);
  jump.going.link = a;
  a.click();
  if (jump.going && !jump.going.sent) { jump.going = null; a.remove(); return false; } // stays, for unsaved settings
  return true;
}
function landed() {
  var g = jump.going;
  jump.going = null;
  jump.at = { id: g.id, prompt: g.prompt };
  if (g.big) setBig(true);
}
document.addEventListener('htmx:beforeRequest', function (e) {
  if (jump.going && e.detail.elt === jump.going.link) jump.going.sent = true;
});
document.addEventListener('htmx:afterRequest', function (e) {
  if (!jump.going || e.detail.elt !== jump.going.link) return;
  if (!e.detail.successful) { jump.going.link.remove(); jump.going = null; }
});
// A page of its own, by a jump or by anything else.
document.addEventListener('htmx:afterSettle', function (e) {
  if (e.detail.target !== document.body) return;
  if (jump.going) landed();
  else jump.at = { id: onThumb() || '0', prompt: promptNow() };
});
document.addEventListener('DOMContentLoaded', function () { jump.at = { id: onThumb() || '0', prompt: promptNow() }; });
document.addEventListener('htmx:historyRestore', function () { jump.at = null; jump.run = false; });
// The first jump makes a step for Back, the next ones replace it, until something else makes one.
document.addEventListener('htmx:pushedIntoHistory', function () {
  jump.run = !!jump.mine && new URLSearchParams(location.search).get('image') === jump.mine;
});
document.addEventListener('click', function (e) {
  var t = e.target.closest && e.target.closest('#strip .thumb');
  if (!t || jump.going || e.target.closest('[data-info]')) return;
  jump.mine = null;
  jump.at = { id: t.dataset.image, prompt: promptNow() };
});

function jumpAsk(query) {
  return fetch('/new/next?' + query, { credentials: 'same-origin' }).then(function (r) {
    if (!r.ok) throw 0;
    return r.status === 204 ? '' : r.text();
  });
}
function jumpNext() {
  return jumpAsk('after=' + jumpFrom()).then(function (url) {
    if (url) jumpTo(url);
    else toast('No fresh drips.', 3000);
  });
}
function jumpBack() {
  var id = jump.past.pop();
  if (!id) return;
  return jumpAsk('id=' + id).then(function (url) { return url ? void jumpTo(url, false, true) : jumpBack(); }); // that one is deleted
}
document.addEventListener('keydown', function (e) {
  if (e.key !== 'j' && e.key !== 'J' || e.metaKey || e.ctrlKey || e.altKey || e.repeat || dialogOpen()) return;
  if (e.target.closest && e.target.closest('input:not([type=range]), textarea, select, [contenteditable]')) return;
  e.preventDefault();
  if (jump.asking || jump.going) return;
  jump.asking = true;
  Promise.resolve(e.shiftKey ? jumpBack() : jumpNext()).catch(function () { toast('sloppator is not reachable.'); }).then(function () { jump.asking = false; });
});

// A click in the row shows the image big. It leaves the row at once, so the next one comes
// under the pointer; the second half of a double click must not take that one too.
document.addEventListener('click', function (e) {
  var a = e.target.closest && e.target.closest('[data-new]');
  if (!a || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  if (e.detail > 1 && e.timeStamp - jump.tap < 350) return;
  jump.tap = e.timeStamp;
  if (!jumpTo(a.getAttribute('href'), true) || !a.isConnected) return;
  var n = document.querySelector('#sloppit .newn');
  a.remove();
  if (n) n.textContent = Math.max(0, n.textContent - 1);
});

// One row, or many (.newopen on <html>, kept per browser).
function syncNew() {
  var b = document.querySelector('[data-newmore]'), on = document.documentElement.classList.contains('newopen');
  if (!b) return;
  b.setAttribute('aria-expanded', String(on));
  b.title = on ? 'One row' : 'Show more rows';
  b.setAttribute('aria-label', b.title);
}
try { document.documentElement.classList.toggle('newopen', localStorage.getItem('mig.newopen') === '1'); } catch (_) {}
document.addEventListener('click', function (e) {
  if (!e.target.closest('[data-newmore]')) return;
  var on = document.documentElement.classList.toggle('newopen');
  try { if (on) localStorage.setItem('mig.newopen', '1'); else localStorage.removeItem('mig.newopen'); } catch (_) {}
  if (!on) document.querySelector('#sloppit .newtiles').scrollTop = 0;
  syncNew();
});
var newTop = 0;
document.addEventListener('htmx:beforeSwap', function () { var l = document.querySelector('#sloppit .newtiles'); newTop = l ? l.scrollTop : 0; });
document.addEventListener('htmx:afterSwap', function () { syncNew(); var l = document.querySelector('#sloppit .newtiles'); if (l) l.scrollTop = newTop; });
['DOMContentLoaded', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncNew); });
