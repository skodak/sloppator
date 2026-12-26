// The stream of events (events.go), for the page and the radio: openStream(epoch, bind) opens it and calls bind with
// each new EventSource, to listen to it. Some proxies, such as the quick tunnels of Cloudflare, let the headers through
// but hold the rest back until the answer ends, and this one never does. So when not even its first event ("hello")
// comes, each answer is one with the next events, and ends then ("once"): the browser asks again by itself, and the
// server keeps what comes in between.
function openStream(epoch, bind) {
  var stream = { source: null, close: function () { clearTimeout(soon); this.source.close(); } }, soon = 0;
  function open(once) {
    var url = '/events?e=' + encodeURIComponent(epoch);
    if (once) url += '&once=' + Date.now().toString(36) + Math.random().toString(36).slice(2);
    bind(stream.source = new EventSource(url), once);
  }
  var held = false;
  try { held = sessionStorage.getItem('mig.once') === '1'; } catch (_) {}
  open(held);
  if (held) return stream;
  var first = stream.source;
  soon = setTimeout(function () {
    first.close();
    try { sessionStorage.setItem('mig.once', '1'); } catch (_) {}
    open(true);
  }, 4000);
  // It works, or nobody is there: that is no such proxy.
  ['hello', 'error'].forEach(function (t) { first.addEventListener(t, function () { clearTimeout(soon); }); });
  return stream;
}
