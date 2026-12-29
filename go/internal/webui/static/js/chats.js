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
  // The chat Help comes back to, while it is there.
  try {
    var last = f.dataset.chatform;
    if (last !== '0') sessionStorage.setItem('mig.chat', last);
    else if ((last = sessionStorage.getItem('mig.chat')) && !document.querySelector('#chatlist a[href="/?chat=' + last + '"]')) sessionStorage.removeItem('mig.chat');
  } catch (_) {}
}
// "Help" opens the chat used last in this browser tab; "+ New chat" there a new one.
document.addEventListener('htmx:configRequest', function (e) {
  if (!e.detail.elt.matches('[data-help]')) return;
  var last = null;
  try { last = sessionStorage.getItem('mig.chat'); } catch (_) {}
  if (last) e.detail.path = '/?chat=' + last;
});
document.addEventListener('input', function (e) {
  var f = e.target.closest && e.target.closest('[data-chatform]');
  if (f) { try { sessionStorage.setItem(chatKey(f), e.target.value); } catch (_) {} }
});
// The field grows with the text: the end of the log stays in view, if it was.
var logAtEnd = false;
document.addEventListener('beforeinput', function (e) {
  var log = document.getElementById('chatlog');
  logAtEnd = !!(log && e.target.closest('[data-chatform]') && log.scrollHeight - log.clientHeight - log.scrollTop < 4);
});
document.addEventListener('input', function (e) {
  if (logAtEnd && e.target.closest('[data-chatform]')) document.getElementById('chatlog').scrollTop = 1e9;
});
// The divider over the field sets its least height (--chath on <html>, kept per browser): it still grows with the text.
function setChath(px) {
  var root = document.documentElement, log = document.getElementById('chatlog');
  var end = log && log.scrollHeight - log.clientHeight - log.scrollTop < 4;
  if (px === null) root.style.removeProperty('--chath');
  else root.style.setProperty('--chath', (px = Math.round(Math.max(38, Math.min(innerHeight * 0.6, px)))) + 'px');
  try { if (px === null) localStorage.removeItem('mig.chath'); else localStorage.setItem('mig.chath', String(px)); } catch (_) {}
  if (end) log.scrollTop = 1e9;
}
try { var chath0 = +localStorage.getItem('mig.chath'); if (chath0) document.documentElement.style.setProperty('--chath', chath0 + 'px'); } catch (_) {}
document.addEventListener('pointerdown', function (e) {
  var sp = e.target.closest && e.target.closest('[data-chatsplit]');
  if (!sp || e.button !== 0) return;
  e.preventDefault();
  var from = e.clientY, height = chatForm().querySelector('textarea').offsetHeight;
  sp.classList.add('dragging');
  sp.setPointerCapture(e.pointerId);
  function move(ev) { setChath(height + from - ev.clientY); }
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
document.addEventListener('dblclick', function (e) { if (e.target.closest && e.target.closest('[data-chatsplit]')) setChath(null); });
document.addEventListener('keydown', function (e) {
  if (!e.target.matches || !e.target.matches('[data-chatsplit]') || e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
  e.preventDefault();
  setChath(chatForm().querySelector('textarea').offsetHeight + (e.key === 'ArrowUp' ? 20 : -20));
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
var chatScroll = null, chatLeft = null;
// While an answer is written the end stays in view, unless the user scrolled up to read.
var chatEnd = false;
document.addEventListener('htmx:beforeSwap', function (e) {
  if (!e.detail.target || e.detail.target.id !== 'chatwait') return;
  var log = document.getElementById('chatlog');
  chatEnd = !!log && log.scrollHeight - log.scrollTop - log.clientHeight < 40;
});
document.addEventListener('htmx:afterSwap', function (e) {
  if (!chatEnd || !e.detail.target || e.detail.target.id !== 'chatwait') return;
  var log = document.getElementById('chatlog');
  if (log) log.scrollTop = log.scrollHeight;
});
document.addEventListener('htmx:beforeSwap', function (e) {
  var log = e.detail.target;
  if (!log || log.id !== 'chatlog') return;
  chatScroll = { top: log.scrollTop, end: log.scrollHeight - log.scrollTop - log.clientHeight < 40, n: log.querySelectorAll('.cmsg').length };
});
// A text from which something was made is folded (app.css), from the moment that is asked for. A click opens it, until
// the chat is opened again.
var chatOpened = {}; // by the id of what was made
function foldable(code) { return !!(code && code.nextElementSibling && code.nextElementSibling.querySelector('.madep')); }
function chatFolds(first) {
  if (first) chatOpened = {};
  document.querySelectorAll('#chatlog .mdcode').forEach(function (code) {
    var pre = code.querySelector('pre'), can = foldable(code), open = can && !!chatOpened[code.nextElementSibling.id];
    code.classList.toggle('open', open);
    if (can) {
      pre.tabIndex = 0;
      pre.setAttribute('role', 'button');
      pre.setAttribute('aria-expanded', String(open));
    } else ['tabindex', 'role', 'aria-expanded'].forEach(function (a) { pre.removeAttribute(a); });
  });
}
function openText(code, on) {
  chatOpened[code.nextElementSibling.id] = on;
  chatFolds(false);
}
document.addEventListener('click', function (e) {
  var pre = e.target.closest && e.target.closest('#chatlog .mdcode pre'), code = pre && pre.parentNode;
  if (!foldable(code)) return;
  var open = code.classList.contains('open');
  if (e.detail > 1) openText(code, true); // a double click chooses a word
  else if (!open || getSelection().isCollapsed) openText(code, !open);
});
document.addEventListener('keydown', function (e) {
  if ((e.key !== 'Enter' && e.key !== ' ') || !e.target.matches('#chatlog .mdcode pre') || !foldable(e.target.parentNode)) return;
  e.preventDefault();
  openText(e.target.parentNode, !e.target.parentNode.classList.contains('open'));
});
document.addEventListener('htmx:afterSwap', function (e) {
  var t = e.detail.target;
  if (t && (t.id === 'chatlog' || t.matches('.made'))) chatFolds(false);
});
function chatPlace(first) {
  var log = document.getElementById('chatlog');
  if (!log) return;
  chatFolds(first);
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
  if (first && chatLeft && chatForm() && chatLeft.chat === chatForm().dataset.chatform && chatLeft.n === all.length) {
    var made = document.getElementById(chatLeft.made); // the text above it can be folded again
    log.scrollTop = made ? log.scrollTop + made.getBoundingClientRect().top - chatLeft.at : chatLeft.top;
    return;
  }
  if (!was || was.end || all.length > was.n) {
    if (last && was && all.length > was.n && last.offsetHeight > log.clientHeight) log.scrollTop = last.offsetTop - log.offsetTop - 12;
    else log.scrollTop = log.scrollHeight;
  } else log.scrollTop = was.top;
}
document.addEventListener('htmx:afterSettle', function (e) {
  var t = e.detail.target; // none after the browser's Back: see historyRestore
  if (t && t.id === 'chatlog') chatPlace(false);
  else if (t && document.getElementById('chatlog') && (t === document.body || t.id === 'main')) chatPlace(true);
  chatSync();
});
document.addEventListener('DOMContentLoaded', function () { chatPlace(true); chatSync(); });
document.addEventListener('htmx:historyRestore', function () { chatPlace(true); chatSync(); });
// Who looks at a prompt or picture made from an answer comes back to that place.
document.addEventListener('click', function (e) {
  var log = document.getElementById('chatlog');
  var made = log && e.target.closest('.made a') && e.target.closest('.made');
  if (made) chatLeft = { chat: chatForm().dataset.chatform, top: log.scrollTop, made: made.id, at: made.getBoundingClientRect().top, n: log.querySelectorAll('.cmsg').length };
}, true);

// The user's own mates: "Start from" puts the text of another into the field, in a way that the browser's undo takes back.
document.addEventListener('click', function (e) {
  var b = e.target.closest && e.target.closest('[data-matefrom]'), f = b && document.getElementById('mtext');
  if (!f) return;
  document.querySelectorAll('[data-matefrom]').forEach(function (x) { x.setAttribute('aria-pressed', String(x === b)); });
  f.focus();
  f.select();
  var text = b.querySelector('span').textContent;
  if (!document.execCommand('insertText', false, text)) f.value = text;
  f.setSelectionRange(0, 0);
  f.scrollTop = 0;
});
document.addEventListener('mig:matesaved', function () {
  var f = document.querySelector('#side form[data-guard]');
  if (f) f.classList.remove('changed');
  closeSide();
  htmx.trigger(document.body, 'mig:mates');
});
document.addEventListener('mig:mategone', function (e) {
  var d = e.detail;
  htmx.trigger(document.body, 'mig:mates');
  toastUndo(d.name + ' is gone. The chats stay.', function () {
    post('/mates-undo/' + d.token, {}).then(function () { htmx.trigger(document.body, 'mig:mates'); });
  });
});

// "New prompt from this" on a code block of an answer opens a panel over the right half of
// the window: the text, the folder (the one visited last is chosen) and the model preset
// (that of the folder, until another is clicked), and the shape, size and length used last there.
// With model presets for both, it makes an image or a video, as the answer says. The text goes as it is.
var nf = null; // while it is open: { text, message, block, folder, media, preset: the one clicked or null }
var nfTexts = {}; // what was changed in the text of a block, until the page is loaded anew
document.addEventListener('input', function (e) { if (nf && e.target.matches('.nftext')) nf.text = nfTexts[nf.key] = e.target.value; });
function newFrom() { return document.getElementById('newfrom'); }
function newFromOpen() { var p = newFrom(); return !!p && !p.hidden; }
function closeNewFrom() {
  if (!newFromOpen()) return;
  var p = newFrom(), b = document.querySelector('[data-newfrom][aria-expanded="true"]'), had = p.contains(document.activeElement);
  p.hidden = true;
  if (!b) return;
  b.setAttribute('aria-expanded', 'false');
  if (had) b.focus({ preventScroll: true });
}
function nfSet() { return newFrom().querySelector('[data-nfset="' + nf.media + '"]'); }
// The model preset of a folder: the nearest one set, going up, else the default.
function folderPreset(id) {
  var rows = foldRows();
  for (var r; (r = rows.find(function (x) { return x.dataset.id === id; })); id = r.dataset.parent) {
    var set = r.getAttribute('data-preset-' + nf.media);
    if (set) return set;
  }
  return nfSet().dataset.default;
}
function syncNewFrom() {
  var p = newFrom(), preset = nf.preset || folderPreset(nf.folder);
  p.classList.toggle('cont', !!nf.cont);
  p.querySelectorAll('.nfrow').forEach(function (x) { x.setAttribute('aria-pressed', String(x === nf.row)); });
  p.querySelectorAll('[data-nfkind]').forEach(function (x) { x.setAttribute('aria-pressed', String(x.dataset.nfkind === (nf.cont ? 'continue' : nf.media))); });
  p.querySelectorAll('[data-nfset]').forEach(function (x) { x.hidden = x.dataset.nfset !== nf.media; });
  p.querySelectorAll('[data-nfpreset]').forEach(function (x) { x.setAttribute('aria-pressed', String(x.dataset.nfpreset === preset)); });
}
// "square 512x512": the shape and size chosen last, for a video also its seconds, kept per browser.
var nfSizes = { image: 'square', video: 'landscape' }, nfKeys = { image: 'mig.nfsize', video: 'mig.nfvideo' };
Object.keys(nfKeys).forEach(function (m) { try { nfSizes[m] = localStorage.getItem(nfKeys[m]) || nfSizes[m]; } catch (_) {} });
function syncNfSize(change, once) { // { shape, size, secs }: what was chosen, else shows what is kept; once = not to be remembered
  var p = nfSet();
  if (!p.querySelector('[data-nfsize]')) { nf.size = nf.seconds = ''; return; } // a song
  var was = nfSizes[nf.media].split(' '), c = change || {}, shape = c.shape || was[0];
  if (!p.querySelector('[data-nfsize="' + shape + '"]')) shape = p.querySelector('[data-nfsize]').dataset.nfsize;
  var list = p.querySelector('[data-nfsize="' + shape + '"]');
  if (!change && Array.prototype.some.call(list.options, function (o) { return o.value === was[1]; })) list.value = was[1];
  nf.size = list.value;
  nf.seconds = '';
  if (p.querySelector('[data-nfsecs]')) nf.seconds = c.secs || (p.querySelector('[data-nfsecs="' + was[2] + '"]') ? was[2] : '4');
  nfSizes[nf.media] = [shape, nf.size].concat(nf.seconds || []).join(' ');
  if (change && !once) try { localStorage.setItem(nfKeys[nf.media], nfSizes[nf.media]); } catch (_) {}
  p.querySelectorAll('[data-nfshape]').forEach(function (x) { x.setAttribute('aria-pressed', String(x.dataset.nfshape === shape)); });
  p.querySelectorAll('[data-nfsize]').forEach(function (x) { x.hidden = x !== list; });
  p.querySelectorAll('[data-nfsecs]').forEach(function (x) { x.setAttribute('aria-pressed', String(x.dataset.nfsecs === nf.seconds)); });
}
document.addEventListener('change', function (e) { if (nf && e.target.matches('[data-nfsize]')) syncNfSize({}); });
// The images made from this chat, for a video to begin with, and the videos to go on from.
function loadStarts() {
  var to = document.getElementById('nfstarts'), mine = nf;
  if (!to) return;
  to.textContent = '';
  htmx.ajax('GET', '/col/chatstarts?chat=' + new URLSearchParams(location.search).get('chat'), { target: to, swap: 'innerHTML' }).then(function () {
    if (nf !== mine) return;
    var c = newFrom().querySelector('[data-nfkind="continue"]');
    if (c) c.hidden = !to.querySelector('[data-nfvideo]');
    firstStart();
  });
}
function firstStart() { // the first one is chosen already
  var b = nf.media === 'video' && document.querySelector(nf.cont ? '[data-nfvideo]' : '[data-nfstart]');
  if (b && nf.cont) chooseVideo(b); else if (b) chooseStart(b);
}
function chooseStart(b) { // null = none
  nf.start = b ? b.dataset.nfstart : '';
  document.querySelectorAll('[data-nfstart]').forEach(function (x) { x.setAttribute('aria-pressed', String(x === b)); });
  if (!b) return;
  var o = Array.prototype.find.call(nfSet().querySelectorAll('[data-nfsize] option'), function (o) { return o.value === b.dataset.size; });
  if (!o) return;
  o.parentNode.value = o.value;
  syncNfSize({ shape: o.parentNode.dataset.nfsize }, true);
}
// The next part goes into the folder of the video, in its size.
function chooseVideo(b) {
  nf.video = b.dataset.nfvideo;
  document.querySelectorAll('[data-nfvideo]').forEach(function (x) { x.setAttribute('aria-pressed', String(x === b)); });
  nf.vsize = b.dataset.size;
  var row = newFrom().querySelector('.nfrow[data-folder="' + b.dataset.folder + '"]');
  if (row) { nf.row = row; nf.folder = row.dataset.folder; }
  syncNewFrom();
  htmx.ajax('GET', '/images/' + nf.video + '/continue?frame', { target: '#nfframe', swap: 'innerHTML' }); // video.js draws it
}
function openNewFrom(b) {
  var rows = foldRows(), p = newFrom(), code = b.closest('.mdcode'), msg = b.closest('.cmsg'), last = [], card;
  if (!rows.length) { toast('There is no folder yet: add one first.'); return; }
  var list = p.querySelector('.nffolders');
  nf = { text: code.querySelector('code').textContent, message: msg.id.slice(1), block: Array.prototype.indexOf.call(msg.querySelectorAll('.mdcode'), code), preset: null };
  nf.media = 'image'; // also for a text for a video: from text alone those are mostly rubbish, it needs an image to begin with
  if ('song' in code.dataset || /^[ \t]*\[(verse|chorus|intro)/im.test(nf.text)) nf.media = 'music';
  if (!nfSet()) nf.media = p.querySelector('[data-nfset]').dataset.nfset; // there is no model for that
  nf.key = nf.message + '.' + nf.block;
  if (nf.key in nfTexts) nf.text = nfTexts[nf.key];
  p.querySelector('.nftext').value = nf.text;
  p.querySelector('.nftext').scrollTop = 0;
  list.textContent = '';
  function head(what) { // and the card for the folders that follow
    var h = document.createElement('h3');
    h.textContent = what;
    card = document.createElement('div');
    card.className = 'nfcard';
    list.append(h, card);
  }
  function add(row, name, title, depth) {
    var x = document.createElement('button');
    x.type = 'button';
    x.className = 'nfrow d' + Math.min(depth, 4);
    x.textContent = name;
    x.title = title;
    x.dataset.folder = row.dataset.id;
    card.appendChild(x);
  }
  visitedFolders().forEach(function (id) {
    var r = rows.find(function (r) { return r.dataset.id === id; });
    if (r && last.length < 4) last.push(r);
  });
  if (last.length) head('Folders visited last');
  last.forEach(function (r) { var n = folderNames(r); add(r, n.slice(-2).join(' / '), n.join(' / '), 0); });
  head('All folders');
  rows.forEach(function (r) { var n = folderNames(r); add(r, n[n.length - 1], n.join(' / '), n.length - 1); });
  b.setAttribute('aria-expanded', 'true');
  p.hidden = false;
  list.scrollTop = 0;
  nf.row = list.querySelector('.nfrow');
  nf.folder = nf.row.dataset.folder;
  syncNewFrom();
  syncNfSize();
  loadStarts();
  (p.querySelector('.go') || p.querySelector('[data-nfgo]')).focus({ preventScroll: true });
}
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-newfromclose]')) closeNewFrom();
  var row = e.target.closest('#newfrom .nfrow'), chip = e.target.closest('[data-nfpreset]'), go = e.target.closest('[data-nfgo]'), b = e.target.closest('[data-newfrom]');
  if (row) { nf.row = row; nf.folder = row.dataset.folder; syncNewFrom(); }
  if (chip) { nf.preset = chip.dataset.nfpreset; syncNewFrom(); }
  var kind = e.target.closest('[data-nfkind]');
  if (kind && kind.getAttribute('aria-pressed') !== 'true') {
    var media = kind.dataset.nfkind === 'continue' ? 'video' : kind.dataset.nfkind;
    if (media !== nf.media) nf.preset = null;
    nf.media = media;
    nf.cont = kind.dataset.nfkind === 'continue';
    syncNewFrom();
    syncNfSize();
    firstStart();
  }
  var start = e.target.closest('[data-nfstart]');
  if (start) chooseStart(start.dataset.nfstart === nf.start ? null : start);
  var video = e.target.closest('[data-nfvideo]');
  if (video) chooseVideo(video);
  var shape = e.target.closest('[data-nfshape]'), secs = e.target.closest('[data-nfsecs]');
  if (shape || secs) syncNfSize({ shape: shape && shape.dataset.nfshape, secs: secs && secs.dataset.nfsecs });
  if (go) {
    var gos = document.querySelectorAll('[data-nfgo]'), now = go.dataset.nfgo === 'generate';
    var v = { folder: nf.folder, text: nf.text, message: nf.message, block: nf.block, media: nf.media, size: nf.size, seconds: nf.seconds, start: nf.media === 'video' && !nf.cont && nf.start || '', generate: now ? '1' : '' };
    v.preset = nf.preset && nf.preset !== folderPreset(nf.folder) ? nf.preset : ''; // else it follows the folder
    gos.forEach(function (x) { x.disabled = true; });
    var done = function (e) {
      if (e.detail.elt !== newFrom()) return;
      document.removeEventListener('htmx:afterRequest', done);
      gos.forEach(function (x) { x.disabled = false; });
      if (now && e.detail.successful) closeNewFrom();
    };
    document.addEventListener('htmx:afterRequest', done);
    var send = function () { htmx.ajax('POST', '/prompts', { source: newFrom(), swap: 'none', values: v }); };
    newFrom().removeAttribute('hx-encoding');
    if (!nf.cont) { send(); return; }
    v.size = nf.size = nf.vsize;
    v.video = nf.video;
    var box = document.getElementById('nfframe'), mine = nf;
    frameOf(box, function (frame) {
      if (nf === mine && newFromOpen() && frame) {
        v.frame = Math.round(box.querySelector('.framepick input').value);
        v.file = frame;
        newFrom().setAttribute('hx-encoding', 'multipart/form-data');
        send();
        return;
      }
      document.removeEventListener('htmx:afterRequest', done);
      gos.forEach(function (x) { x.disabled = false; });
      if (!frame) toast('This browser could not read the frame.');
    });
  }
  if (!b) return;
  var was = b.getAttribute('aria-expanded') === 'true' && newFromOpen();
  closeNewFrom();
  if (!was) openNewFrom(b);
});

// "Open prompt": the prompt begins with the size and length chosen here.
document.addEventListener('htmx:beforeOnLoad', function (e) {
  var to = e.detail.elt === newFrom() && e.detail.xhr.getResponseHeader('HX-Redirect'), id = to && new URL(to, location.href).searchParams.get('prompt');
  if (id) keepSize('p' + id, nf.size, nf.seconds); // its part is not known here
});

// The picture of a prompt made from an answer opens big; the browser's Back leads to the chat.
document.addEventListener('click', function (e) {
  var a = e.target.closest && e.target.closest('[data-madepic]');
  if (!a || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  jumpTo(a.getAttribute('href'), true);
});
