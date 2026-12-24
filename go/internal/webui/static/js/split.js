// "Split this video" of an archive (split.go): cuts it into pieces, a click on one leaves it out. The server copies the frames of those
// that stay; here they are only shown, by two players in turn, so that the next piece is ready when one ends.
var splitter = null; // the panel that is open
function splitterOf(root) {
  var frames = +root.dataset.frames, fps = +root.dataset.fps, src = root.dataset.film, me = { root: root };
  var pic = root.querySelector('.jpic'), pick = root.querySelector('.framepick input'), out = root.querySelector('output'), row = root.querySelector('.pieces');
  var cuts = [1], gone = {}, run = null, thumbs = {}; // cuts: the first frame of each piece; gone: those left out, by that
  var read = framesOf(src, fps);
  function player() {
    var v = document.createElement('video'), s = { v: v, at: 0, want: 0, busy: false };
    v.playsInline = true;
    v.preload = 'auto';
    v.src = src;
    s.ready = new Promise(function (ok, fail) { v.addEventListener('loadeddata', ok, { once: true }); v.addEventListener('error', fail); });
    s.seek = function (n) { // as in resultOf of stitch.js
      s.want = n;
      if (s.busy || n === s.at) return;
      s.busy = true;
      s.at = n;
      seekFrame(v, n, fps, function () { s.busy = false; if (s.want !== s.at) s.seek(s.want); });
    };
    pic.append(v);
    return s;
  }
  var P = [player(), player()], on = 0; // on: the one that is seen
  function see(i) {
    on = i;
    P.forEach(function (p, k) { p.v.classList.toggle('off', k !== i); p.v.muted = k !== i; });
  }
  function at() { return Math.max(1, Math.min(frames, Math.round(pick.value))); }
  function pieces() { return cuts.map(function (from, i) { return { from: from, to: (cuts[i + 1] || frames + 1) - 1, out: !!gone[from] }; }); }
  function kept() { return pieces().filter(function (p) { return !p.out; }); }
  function secs(n) { return (n / fps).toFixed(1) + ' s'; }
  function tell() {
    var n = at();
    out.textContent = 'Frame ' + n + ' of ' + frames + ', ' + secs(n);
    root.querySelector('[data-cut]').disabled = !me.ready || cuts.indexOf(n) >= 0;
  }
  function show() {
    stop();
    tell();
    P[on].seek(at());
  }
  // The pieces as tiles, each with its first picture, and as a bar under the slider.
  function draw() {
    var all = pieces(), stay = kept(), focus = document.activeElement && document.activeElement.dataset.piece;
    row.replaceChildren.apply(row, all.map(function (p, i) {
      var box = document.createElement('div'), b = document.createElement('button'), text = document.createElement('span');
      box.className = 'piece' + (p.out ? ' out' : '');
      b.type = 'button';
      b.dataset.piece = p.from;
      b.setAttribute('aria-pressed', String(!p.out));
      b.title = p.out ? 'Left out. Click: keep it' : 'Click: leave it out';
      b.append(thumb(p.from));
      text.textContent = (i + 1) + ' · ' + secs(p.to - p.from + 1);
      b.append(text);
      box.append(b);
      if (i) {
        var x = document.createElement('button');
        x.type = 'button';
        x.className = 'uncut';
        x.dataset.uncut = p.from;
        x.title = 'Take this cut away';
        x.setAttribute('aria-label', 'Take this cut away');
        x.textContent = '×';
        box.append(x);
      }
      return box;
    }));
    var bar = root.querySelector('.piecebar');
    bar.replaceChildren.apply(bar, all.map(function (p) {
      var i = document.createElement('i');
      i.style.flexGrow = p.to - p.from + 1;
      i.className = p.out ? 'out' : '';
      return i;
    }));
    var n = stay.reduce(function (sum, p) { return sum + p.to - p.from + 1; }, 0), each = root.querySelector('[data-each]'), one = root.querySelector('[data-one]');
    root.querySelector('.jsay').textContent = all.length === 1 ? 'Go to a frame and cut. A click on a piece leaves it out.' : n ? secs(n) + ' of ' + secs(frames) + ' stay.' : 'Nothing is left.';
    one.disabled = !me.ready || !n || n === frames;
    one.textContent = stay.length > 1 ? 'Make one video' : 'Make video';
    each.hidden = stay.length < 2;
    each.textContent = 'Make ' + stay.length + ' videos';
    root.querySelector('[data-splay]').disabled = !me.ready || !n;
    if (focus) { var back = row.querySelector('[data-piece="' + focus + '"]'); if (back) back.focus({ preventScroll: true }); }
    tell();
  }
  function thumb(n) {
    if (thumbs[n]) return thumbs[n];
    var c = thumbs[n] = document.createElement('canvas');
    read(n, function (v) {
      c.height = 144;
      c.width = Math.round(144 * v.videoWidth / v.videoHeight);
      c.getContext('2d').drawImage(v, 0, 0, c.width, c.height);
    });
    return c;
  }
  me.cut = function () {
    var n = at(), in1 = pieces().filter(function (p) { return p.from <= n && n <= p.to; })[0];
    if (cuts.indexOf(n) >= 0) return;
    if (cuts.length >= 50) { toast('50 pieces are the most.'); return; }
    stop();
    cuts.push(n);
    cuts.sort(function (a, b) { return a - b; });
    if (in1.out) gone[n] = true;
    draw();
  };
  me.uncut = function (n) {
    show();
    cuts.splice(cuts.indexOf(n), 1);
    delete gone[n];
    draw();
  };
  me.toggle = function (n) {
    show();
    if (gone[n]) delete gone[n]; else gone[n] = true;
    draw();
  };
  function stop() {
    if (!run) return;
    run = null;
    P.forEach(function (p) { p.v.pause(); p.at = 0; });
    root.querySelector('[data-splay]').setAttribute('aria-pressed', 'false');
  }
  // play: all that stays, or with here from the slider on; again, it stops.
  me.play = function (here) {
    if (run) { show(); return; }
    var list = kept(), n = here ? at() : 1, k = 0, now = me;
    if (!list.length) return;
    while (list[k] && list[k].to <= n) k++;
    if (!list[k]) { k = 0; n = 1; } // at the end: from the beginning
    var from = Math.max(n, list[k].from), started = false;
    now = run = {};
    root.querySelector('[data-splay]').setAttribute('aria-pressed', 'true');
    pick.value = from;
    tell();
    P[on].seek(from);
    function ahead() { if (list[k + 1]) P[1 - on].seek(list[k + 1].from); }
    ahead();
    (function wait() {
      if (run !== now || !root.isConnected) return;
      if (P[on].busy || P[1 - on].busy) { requestAnimationFrame(wait); return; }
      P[on].v.play().catch(function () {});
      (function step() {
        if (run !== now || !root.isConnected) return;
        var v = P[on].v, r = v.currentTime * fps + 1, p = list[k], next = list[k + 1];
        if (next && !started && r >= p.to - 0.5) { started = true; P[1 - on].v.play().catch(function () {}); }
        if (r >= p.to + 0.9 || v.ended) {
          if (!next) { pick.value = p.to; show(); return; }
          v.pause();
          P[on].at = 0;
          see(1 - on);
          k++;
          started = false;
          ahead();
          r = P[on].v.currentTime * fps + 1;
          p = next;
        }
        pick.value = Math.max(p.from, Math.min(p.to, r));
        tell();
        requestAnimationFrame(step);
      })();
    })();
  };
  me.stop = function () { if (run) show(); };
  // make sends the pieces and the first picture of each new video, in full size.
  me.make = function (each) {
    stop();
    var list = kept(), body = new FormData(), stills = each ? list : list.slice(0, 1);
    body.append('pieces', list.map(function (p) { return p.from + '-' + p.to; }).join());
    body.append('name', root.querySelector('[data-sname]').value);
    if (each) body.append('each', '1');
    root.querySelectorAll('input, button:not(.jclose)').forEach(function (x) { x.disabled = true; });
    function failed(text) {
      if (!root.isConnected) return;
      root.querySelectorAll('input, button').forEach(function (x) { x.disabled = false; });
      draw();
      toast(text, 8000);
    }
    stills.reduce(function (before, p) {
      return before.then(function () {
        var c = document.createElement('canvas');
        return read(p.from, function (v) {
          c.width = v.videoWidth;
          c.height = v.videoHeight;
          c.getContext('2d').drawImage(v, 0, 0);
        }).then(function () {
          return new Promise(function (ok, fail) { c.toBlob(function (b) { if (b) { body.append('still', b, 'still.png'); ok(); } else fail(); }, 'image/png'); });
        });
      });
    }, Promise.resolve()).then(function () {
      if (!root.isConnected) return; // closed meanwhile
      return fetch('/archive-files/' + root.dataset.id + '/split', { method: 'POST', body: body, credentials: 'same-origin', headers: { 'X-CSRF-Token': document.body.dataset.csrf, 'HX-Request': 'true' } }).then(function (r) {
        if (!r.ok) return r.text().then(function (t) { failed(t.trim() || 'Request failed'); });
        document.body.dispatchEvent(new CustomEvent('mig:stitched', { bubbles: true, detail: { value: JSON.parse(r.headers.get('HX-Trigger'))['mig:stitched'],
          text: each ? list.length + ' new videos at the end of the archive.' : 'A new video at the end of the archive.' } }));
      }, function () { failed('sloppator is not reachable.'); });
    }, function () { failed('This browser could not read the video.'); });
  };
  pick.addEventListener('input', show);
  pickKeys(pick, fps, show);
  see(0);
  Promise.all([P[0].ready, P[1].ready]).then(function () {
    if (!root.isConnected) return;
    var wait = root.querySelector('.spinner');
    if (wait) wait.remove();
    me.ready = true;
    root.querySelectorAll('input, button').forEach(function (x) { x.disabled = false; });
    draw();
    pick.focus({ preventScroll: true });
  }, function () { root.querySelector('.jsay').textContent = 'This browser could not read the video.'; });
  return me;
}
document.addEventListener('htmx:afterSwap', function (e) {
  if (e.target.id !== 'side') return;
  var root = e.target.querySelector('.splitter');
  splitter = root ? splitterOf(root) : null;
});
document.addEventListener('click', function (e) {
  if (!splitter || !e.target.closest('.splitter')) return;
  var piece = e.target.closest('[data-piece]'), x = e.target.closest('[data-uncut]');
  if (x) splitter.uncut(+x.dataset.uncut);
  else if (piece) splitter.toggle(+piece.dataset.piece);
  else if (e.target.closest('[data-cut]')) {
    splitter.cut();
    splitter.root.querySelector('.framepick input').focus({ preventScroll: true }); // on to the next cut with the arrow keys
  } else if (e.target.closest('[data-splay]')) splitter.play(false);
  else if (e.target.closest('[data-one]')) splitter.make(false);
  else if (e.target.closest('[data-each]')) splitter.make(true);
});
// Space plays from the slider, wherever the focus is but on a button or in the name.
document.addEventListener('keydown', function (e) {
  if (!splitter || e.key !== ' ' || !e.target.closest || !e.target.closest('.splitter') || e.target.closest('button, [data-sname]')) return;
  e.preventDefault();
  if (splitter.ready && !e.repeat) splitter.play(true);
}, true);
