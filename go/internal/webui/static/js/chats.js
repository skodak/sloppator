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
// How long an answer has been waited for, in a chat and in the line of Ask AI.
function chatSecs() {
  document.querySelectorAll('.cwait[data-started], .aislot[data-started]').forEach(function (w) {
    var t = Date.parse(w.dataset.started.replace(/(\.\d{3})\d+/, '$1')), s = w.querySelector('.secs');
    if (!s || isNaN(t)) return;
    var n = Math.max(0, Math.round((Date.now() - t) / 1000)), two = function (x) { return String(x).padStart(2, '0'); };
    s.textContent = n < 60 ? n + ' s' : (n < 3600 ? '' : Math.floor(n / 3600) + ':') + two(Math.floor(n / 60) % 60) + ':' + two(n % 60);
  });
}
document.addEventListener('htmx:afterSwap', chatSecs);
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
