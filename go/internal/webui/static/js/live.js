// The scripts are plain files, loaded in the order of head.html, that share their functions
// and variables: no modules, no build step. What runs while they load may use only files
// before it; what runs later may use all. Handlers are delegated and the markup carries
// data-* attributes, never on* handlers: the CSP allows nothing inline.

// Live updates (events.go, stream.js): one EventSource per page, opened with the epoch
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
document.addEventListener('mig:moved', function () { fire(inArchive() ? 'prompts' : 'images'); });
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
  es = openStream(m.content, function (source, once) {
    TOPICS.forEach(function (t) { source.addEventListener(t, function (e) { fire(t, e.data); }); });
    // A new server process: the page may be from an older binary.
    source.addEventListener('reload', function () { location.reload(); });
    source.onopen = function () {
      // A reconnect may have missed events; every fetch is idempotent, so
      // replay them all. With "once" the server knows what was missed.
      if (esOpened && !once) TOPICS.forEach(function (t) { fire(t); });
      esOpened = true;
    };
    source.onerror = function () {
      // CLOSED: the browser gave up (a non-200: logged out, or the stream cap).
      // Reloading lands on /login when the session is gone.
      if (es && es.source === source && source.readyState === EventSource.CLOSED) {
        es = null;
        esRetry = setTimeout(function () { location.reload(); }, 3000);
      }
    };
  });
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

// The selection of the page, always with the part of the prompt that the editor shows: the address may not name it, and in another tab
// another one may be worked on since.
function pageQuery() {
  var q = new URLSearchParams(location.search), ed = document.querySelector('textarea.ed');
  if (!q.get('prompt') || q.get('part') || !ed) return location.search;
  return location.search + '&part=' + ed.id.replace('editor-', '');
}
// Column refreshes (hx-get="/col/<name>" with no query) ask for the
// selection the page is showing now, which is the URL: a strip click or a
// diff toggle pushes a new one without re-rendering every column.
document.addEventListener('htmx:configRequest', function (e) {
  var p = e.detail.path;
  if (p.indexOf('/col/') === 0 && p.indexOf('?') < 0) e.detail.path = p + pageQuery();
  // data-withsel: the request is about what the page shows now (the image
  // a strip click put on the stage), which only the URL knows.
  else if (e.detail.elt && e.detail.elt.hasAttribute && e.detail.elt.hasAttribute('data-withsel')) e.detail.path = p.split('?')[0] + pageQuery();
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
