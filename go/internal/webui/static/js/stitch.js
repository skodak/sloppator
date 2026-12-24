// "Stitch" of an archive: the video on the stage is the first, a click on another one says what follows. Then the panel with the last
// picture of the first one and the first of the second, each with a slider. The browser shows the frames, the server copies them.

// ---- choosing the second one
var stitch = ''; // the id of the first one meanwhile
function stitching() { return !!stitch; }
function setStitching(id) {
  if (id && selecting()) setSelecting(false);
  stitch = id || '';
  syncStitch();
}
function syncStitch() {
  if (stitch && !document.querySelector('#strip[data-archive] #arc-' + stitch)) stitch = '';
  rootClass.toggle('stitching', stitching());
  document.querySelectorAll('[data-stitch]').forEach(function (b) { b.setAttribute('aria-pressed', String(stitching())); });
  var hint = document.querySelector('[data-stitchhint]');
  if (hint) hint.hidden = !stitching();
  document.querySelectorAll('#strip[data-archive] .thumb').forEach(function (t) { t.classList.toggle('picked', stitching() && t.dataset.id === stitch); });
}
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncStitch); });
function openStitch(first, second, name) { // name: only one the user typed
  htmx.ajax('GET', '/archives/' + document.getElementById('strip').dataset.archive + '/stitch?first=' + first + '&second=' + second + (name ? '&name=' + encodeURIComponent(name) : ''), { target: '#side', swap: 'innerHTML' });
}
document.addEventListener('click', function (e) { // before it is shown
  var b = e.target.closest('[data-stitch]'), first = stitch;
  if (b) { setStitching(first ? '' : b.dataset.stitch); return; }
  var t = stitching() && e.target.closest('#strip .thumb');
  if (!t || !e.isTrusted || e.target.closest('[data-info]')) return; // the arrow keys go on showing them
  e.preventDefault();
  e.stopPropagation();
  if (!t.dataset.film) { toast('That is a picture: choose a video.'); return; }
  setStitching('');
  if (t.dataset.id !== first) openStitch(first, t.dataset.id); // on itself: never mind
}, true);

// ---- the panel
// framesOf reads single frames of a video, one after another. use gets the player while it shows the frame.
function framesOf(src, fps) {
  var v = document.createElement('video'), at = 0;
  var last = new Promise(function (ok, fail) {
    v.addEventListener('loadeddata', ok, { once: true });
    v.addEventListener('error', fail);
    setTimeout(fail, 20000);
  });
  v.muted = v.playsInline = true;
  v.preload = 'auto';
  v.src = src;
  v.load();
  return function (n, use) {
    last = last.then(function () {
      return new Promise(function (ok) {
        if (n === at) { use(v); ok(); return; }
        seekFrame(v, n, fps, function () { at = n; use(v); ok(); });
      });
    });
    return last;
  };
}
var joint = null; // the panel that is open: { root, parts: [the two], result }
function jointPart(box) {
  var p = { id: box.dataset.id, src: box.dataset.film, frames: +box.dataset.frames, fps: +box.dataset.fps, pick: box.querySelector('input'), out: box.querySelector('output') };
  var pic = box.querySelector('.jpic'), c = document.createElement('canvas'), busy = false;
  p.get = framesOf(p.src, p.fps);
  p.at = function () { return Math.round(p.pick.value); };
  p.show = function () {
    var n = p.at();
    p.out.textContent = 'Frame ' + n + ' of ' + p.frames + ', ' + (n / p.fps).toFixed(1) + ' s';
    if (busy) return busy;
    busy = p.get(n, function (v) {
      c.width = v.videoWidth;
      c.height = v.videoHeight;
      c.getContext('2d').drawImage(v, 0, 0);
      if (!c.isConnected) pic.replaceChildren(c);
    }).then(function () {
      busy = false;
      if (p.at() !== n) return p.show();
    });
    return busy;
  };
  p.set = function (n) { p.pick.value = n; joint.result.cut(); return p.show(); };
  function moved() { sayJoint(joint, ''); p.show(); joint.result.cut(); }
  p.pick.addEventListener('input', moved);
  pickKeys(p.pick, p.fps, moved);
  return p;
}
document.addEventListener('htmx:afterSwap', function (e) {
  if (e.target.id !== 'side') return;
  joint = null;
  var root = e.target.querySelector('.stitch');
  if (!root) return;
  var me = joint = { root: root, parts: Array.prototype.map.call(root.querySelectorAll('[data-part]'), jointPart) };
  me.result = resultOf(me);
  splitJoint();
  Promise.all(me.parts.map(function (p) { return p.show(); }).concat(me.result.ready)).then(function () { return matchJoint(me); }).then(function (found) {
    if (joint !== me) return;
    root.querySelectorAll('input, button').forEach(function (x) { x.disabled = false; });
    setMode(me, found ? 'merge' : 'cut');
    root.querySelector('[data-jplay]').focus({ preventScroll: true });
  }, function () { sayJoint(me, 'This browser could not read the videos.'); });
});
// The two modes: "cut" puts one after the other, "merge" is for videos that go on from each other and overlap, with
// all that helps to find where. It begins with the one that fits. The file is made the same way.
function setMode(j, mode) {
  j.result.stop();
  j.merge = mode === 'merge';
  j.root.querySelector('[name=jmode][value=' + mode + ']').checked = true;
  j.root.querySelectorAll('[data-jmatch], .jcol .toggle').forEach(function (x) { x.hidden = !j.merge; });
  j.root.querySelector('.jtrans').hidden = j.merge;
  j.result.setGhost(j.merge && j.root.querySelector('[data-jghost]').checked);
  j.result.cut();
}
function sayJoint(j, text) { j.root.querySelector('.jsay').textContent = text; }

// matchJoint looks for a frame at the end of the first video and one at the beginning of the second that look the same
// and move the same way, and cuts so that the second takes the place of the first there. The outermost frames are left
// out, as models can begin and end a clip badly.
var NEAR = 24, EDGE = 2, ALIKE = 12;
function matchJoint(j) {
  var a = j.parts[0], b = j.parts[1], W = 64, H = 40, c = document.createElement('canvas'), x, A = {}, B = {}, best = null;
  c.width = W;
  c.height = H;
  x = c.getContext('2d', { willReadFrequently: true });
  function look(p, into, from, to) {
    var all = [];
    for (var n = from; n <= to; n++) (function (n) {
      if (!into[n]) all.push(p.get(n, function (v) { x.drawImage(v, 0, 0, W, H); into[n] = x.getImageData(0, 0, W, H).data; }));
    })(n);
    return Promise.all(all);
  }
  function apart(p, q) {
    var sum = 0;
    for (var i = 0; i < p.length; i += 4) sum += Math.abs(p[i] - q[i]) + Math.abs(p[i + 1] - q[i + 1]) + Math.abs(p[i + 2] - q[i + 2]);
    return sum / (W * H * 3);
  }
  var toB = Math.min(NEAR, b.frames - 1);
  function search(from, to) {
    for (var i = Math.max(from, 2); i <= to - 1; i++) for (var k = 1 + EDGE; k <= toB - 1; k++) {
      if (!A[i - 1] || !A[i + 1]) continue;
      var d = (2 * apart(A[i], B[k]) + apart(A[i - 1], B[k - 1]) + apart(A[i + 1], B[k + 1])) / 4;
      var cost = d + 0.02 * (a.frames - i + k); // as good: the one that keeps more
      if (!best || cost < best.cost) best = { cost: cost, d: d, end: i - 1, begin: k };
    }
  }
  sayJoint(j, 'Comparing the frames near the joint…');
  var from = Math.max(1, a.frames - NEAR), to = a.frames - EDGE;
  return look(b, B, 1, toB).then(function () { return look(a, A, from, to); }).then(function () {
    search(from, to);
    if (from === 1 || best && best.d < ALIKE / 3) return;
    sayJoint(j, 'Comparing all frames of the first video…'); // the second may go on from the middle of it
    return look(a, A, 1, from).then(function () { search(1, from + 1); });
  }).then(function () {
    if (best && best.d < ALIKE) {
      sayJoint(j, 'These two frames go together best. Play the joint, and move the sliders if it jumps.');
      return Promise.all([a.set(best.end), b.set(best.begin)]).then(function () { return true; });
    }
    sayJoint(j, 'No two frames look alike. Choose with the sliders where one ends and the next begins.');
    return false;
  });
}

// ---- the result
// Two players on top of each other, as Sloppator makes the file only at the end. Frame r of the result is frame r of the
// first video, up to its cut, then the second takes over. Both go on beyond the cut as far as they have
// pictures: that is the overlap, where the ghost view shows both. A transition (transitions.js) lies over them.
function resultOf(j) {
  var box = j.root.querySelector('.jresult'), pic = box.querySelector('.jpic'), pick = box.querySelector('input'), out = box.querySelector('output'), map = box.querySelector('.jmap');
  var a = j.parts[0], b = j.parts[1], fps = a.fps, res = { ghost: false, kind: '', frames: 24 }, run = null; // run: while it plays
  function player(p) {
    var v = document.createElement('video'), s = { v: v, at: 0, want: 0, busy: false };
    v.playsInline = true;
    v.preload = 'auto';
    v.src = p.src;
    s.ready = new Promise(function (ok, fail) {
      v.addEventListener('loadeddata', ok, { once: true });
      v.addEventListener('error', fail);
    });
    // seek goes to a frame; of many asked for in a row only the last one counts.
    s.seek = function (n) {
      s.want = n;
      if (s.busy || !n || n === s.at) return;
      s.busy = true;
      s.at = n;
      seekFrame(v, n, fps, function () {
        s.busy = false;
        if (s.want && s.want !== s.at) s.seek(s.want); else if (!run) look();
      });
    };
    pic.append(v);
    return s;
  }
  var A = player(a), B = player(b);
  res.ready = Promise.all([A.ready, B.ready]);
  function cutAt() { return a.at(); } // the last frame of the first one
  // The transition: how many frames it has, as many as both have room for, always even, and the first and last of them.
  function over() { return !!TRANSITIONS[res.kind].over; }
  function trans() {
    if (j.merge || !res.kind) return 0;
    var room = Math.min(a.at(), b.frames - b.at() + 1);
    return Math.floor(Math.min(res.frames, over() ? room : 2 * room) / 2) * 2;
  }
  function transFrom() { return cutAt() + 1 - (over() ? trans() : trans() / 2); }
  function transTo() { return transFrom() + trans() - 1; }
  function inTrans(r) { return trans() && r >= transFrom() && r <= transTo() ? r - transFrom() + 1 : 0; }
  function middle() { return trans() ? transFrom() + trans() / 2 - 1 : cutAt(); }
  function beginB() { return cutAt() + 1 - (trans() && over() ? trans() : 0); } // where the second one comes in
  function shift() { return b.at() - beginB(); } // from a frame of the result to that of the second video
  function total() { return beginB() + b.frames - b.at(); }
  function inB(r) { var n = r + shift(); return n >= 1 && n <= b.frames ? n : 0; }
  function inA(r) { return r <= a.frames ? r : 0; }
  function at() { return Math.max(1, Math.min(total(), Math.round(pick.value))); }
  // look shows the one that counts for frame r, or both.
  var veil = document.createElement('canvas'), drawn = { key: '', frames: null }, soon = 0;
  veil.hidden = true;
  pic.append(veil);
  function draw(c, i, va, vb) {
    TRANSITIONS[res.kind].draw(c.getContext('2d'), c.width, c.height, i / (trans() + 1), va, vb);
  }
  // each draws all frames of the transition, one after another, no bigger than most, and gives them to then.
  res.each = function (most, then) {
    var n = trans(), key = transKey(), from = transFrom(), i = 1, pics = [a, b].map(function () { return document.createElement('canvas'); });
    function take(p, c, frame) {
      return frame ? p.get(frame, function (v) {
        var k = Math.min(1, most / Math.max(v.videoWidth, v.videoHeight));
        c.width = Math.round(v.videoWidth * k);
        c.height = Math.round(v.videoHeight * k);
        c.getContext('2d').drawImage(v, 0, 0, c.width, c.height);
      }) : null;
    }
    return (function next() {
      if (i > n) return Promise.resolve(true);
      if (transKey() !== key || !box.isConnected) return Promise.resolve(false);
      var r = from + i - 1;
      return Promise.all([take(a, pics[0], r <= cutAt() ? r : 0), take(b, pics[1], r >= beginB() ? inB(r) : 0)]).then(function () {
        if (transKey() !== key) return false;
        var c = document.createElement('canvas'), size = pics[0].width && r <= cutAt() ? pics[0] : pics[1];
        c.width = size.width;
        c.height = size.height;
        draw(c, i, pics[0], pics[1]);
        return Promise.resolve(then(c, i, n)).then(function () { i++; return next(); });
      });
    })();
  };
  function transKey() { return trans() ? [res.kind, trans(), a.at(), b.at()].join() : ''; }
  // prepare draws it for playing, as two videos and a transition at once are too much.
  function prepare() {
    clearTimeout(soon);
    var key = transKey(), frames = [];
    if (!key || drawn.key === key) return;
    drawn = { key: key, frames: null };
    res.each(960, function (c) { frames.push(c); }).then(function (all) { if (drawn.key === key) drawn = all ? { key: key, frames: frames } : { key: '', frames: null }; });
  }
  function look(r) {
    r = r || at();
    var i = inTrans(r);
    veil.hidden = !i;
    if (i) {
      var p = i / (trans() + 1), c = run && drawn.frames ? drawn.frames[i - 1] : null, size = c || (A.v.videoWidth ? { width: A.v.videoWidth, height: A.v.videoHeight } : null);
      if (size && veil.width !== size.width) { veil.width = size.width; veil.height = size.height; }
      if (c) veil.getContext('2d').drawImage(c, 0, 0);
      else if (!run) draw(veil, i, A.v, B.v);
      A.v.muted = B.v.muted = false;
      A.v.volume = over() ? 1 - p : Math.max(0, 1 - 2 * p);
      B.v.volume = over() ? p : Math.max(0, 2 * p - 1);
      return;
    }
    var both = res.ghost && inA(r) && inB(r), first = both || r <= cutAt();
    A.v.classList.toggle('off', !first);
    B.v.classList.toggle('off', !both && first);
    B.v.classList.toggle('half', !!both);
    A.v.volume = B.v.volume = both ? 0.5 : 1;
    A.v.muted = !first;
    B.v.muted = !both && first;
  }
  function tell() {
    var r = at();
    out.textContent = 'Frame ' + r + ' of ' + total() + ', ' + (r / fps).toFixed(1) + ' of ' + (total() / fps).toFixed(1) + ' s';
  }
  function show() {
    stop();
    tell();
    A.seek(inA(at()));
    B.seek(inB(at()));
    if (!A.busy && !B.busy) look();
  }
  // cut: a slider of the two moved. The result shows the joint then.
  res.cut = function () {
    var n = total(), from = j.merge ? Math.max(1, 1 - shift()) : trans() ? transFrom() : cutAt(), to = j.merge ? Math.min(a.frames, n) : trans() ? transTo() : cutAt();
    pick.max = n;
    pick.value = middle();
    // Where the joint is, and the overlap around it.
    map.style.setProperty('--cut', (middle() - 0.5) / Math.max(1, n - 1) * 100 + '%');
    map.style.setProperty('--from', (from - 1) / Math.max(1, n - 1) * 100 + '%');
    map.style.setProperty('--to', (to - 1) / Math.max(1, n - 1) * 100 + '%');
    show();
    clearTimeout(soon);
    soon = setTimeout(prepare, 500); // once the sliders rest
  };
  res.count = trans;
  res.setTrans = function (kind, frames) {
    res.kind = kind;
    res.frames = frames;
    res.cut();
  };
  res.setGhost = function (on) {
    res.ghost = on;
    if (!run) show();
  };
  function stop() {
    if (!run) return;
    run = null;
    A.v.pause();
    B.v.pause();
    A.at = B.at = 0; // wherever they stand now
    playing(false);
    if (held) hold(false);
  }
  // What plays is the result as it will be: the ghost view is off meanwhile, and its switch with it. It is for comparing
  // pictures that stand still: two videos at once were choppy, and nobody can compare at that speed.
  var held = false;
  function hold(on) {
    var s = j.root.querySelector('[data-jghost]');
    held = on;
    res.ghost = s.checked = !on;
    s.disabled = on;
  }
  function playing(on) {
    j.root.querySelectorAll('[data-jplay]').forEach(function (x) { x.setAttribute('aria-pressed', String(on && run && run.what === x.dataset.jplay)); });
  }
  res.stop = function () { if (run) show(); };
  // play: "joint", "all" from the beginning or "here", from the slider; again, it stops. Each player starts a little before it is seen, as that takes a moment.
  res.play = function (what) {
    if (run) { var same = what === 'here' || run.what === what; show(); if (same) return; }
    var first = trans() ? transFrom() : cutAt(), last = trans() ? transTo() : cutAt();
    var from = what === 'joint' ? Math.max(1, first - fps) : what === 'all' || at() >= total() ? 1 : at(), end = what === 'joint' ? Math.min(total(), last + fps) : total(), me = { what: what };
    pick.value = from;
    if (res.ghost) hold(true);
    var begin = beginB();
    prepare();
    A.seek(from <= cutAt() ? from : 0);
    B.seek(inB(Math.max(from, begin)));
    run = me;
    playing(true);
    tell();
    (function wait() {
      if (run !== me || !box.isConnected) return;
      if (A.busy || B.busy || trans() && from <= transTo() && !drawn.frames) { requestAnimationFrame(wait); return; }
      var one = from <= cutAt(), two = false;
      function second() { two = true; B.v.play().catch(function () {}); }
      look(from);
      if (one) A.v.play().catch(function () {});
      if (!one || from >= begin) second();
      (function step() {
        if (run !== me || !box.isConnected) return;
        var r = one ? A.v.currentTime * fps + 1 : B.v.currentTime * fps + 1 - shift(); // as it is on the screen now
        if (!two && r >= begin - 1.5) second();
        if (one && two && (A.v.ended || r >= cutAt() + 0.9)) {
          one = false;
          A.v.pause();
        }
        var n = Math.min(end, Math.floor(r + 0.05));
        look(one ? Math.min(n, cutAt()) : Math.max(n, cutAt() + 1));
        pick.value = Math.max(1, Math.min(end, r));
        tell();
        if (r >= end + 0.5 || !one && B.v.ended) { pick.value = what === 'joint' ? middle() : total(); show(); return; }
        requestAnimationFrame(step);
      })();
    })();
  };
  pick.addEventListener('input', show);
  pickKeys(pick, fps, show);
  return res;
}
// Space plays the result from the slider, wherever the focus is but on a button or in the name. So Enter is for the switch, which has the focus after a click.
document.addEventListener('keydown', function (e) {
  if (joint && e.key === 'Enter' && e.target.matches && e.target.matches('[data-jghost]')) { e.preventDefault(); e.target.click(); return; }
  if (joint && e.key === 'Enter' && !e.isComposing && e.target.matches && e.target.matches('[data-jname]')) { e.preventDefault(); joint.root.querySelector('[data-jgo]').click(); return; }
  if (!joint || e.key !== ' ' || !e.target.closest || !e.target.closest('.stitch') || e.target.closest('button, [data-jname]')) return;
  e.preventDefault();
  if (!joint.root.querySelector('[data-jplay]').disabled) joint.result.play('here');
}, true);

// ---- the divider: the share of the pictures, kept per browser
function splitJoint(share) {
  var main = joint.root.querySelector('.sidemain');
  if (share === undefined) try { share = +localStorage.getItem('mig.jsplit') || 0.5; } catch (_) { share = 0.5; }
  share = Math.max(0.15, Math.min(0.85, share));
  main.style.setProperty('--jtop', share.toFixed(3) + 'fr');
  main.style.setProperty('--jlow', (1 - share).toFixed(3) + 'fr');
  return share;
}
function keepSplit(share) { try { localStorage.setItem('mig.jsplit', String(splitJoint(share))); } catch (_) {} }
document.addEventListener('pointerdown', function (e) {
  var bar = joint && e.target.closest && e.target.closest('.jsplit');
  if (!bar || e.button !== 0) return;
  e.preventDefault();
  bar.setPointerCapture(e.pointerId);
  bar.classList.add('dragging');
  var top = joint.root.querySelector('.joint'), low = joint.root.querySelector('.jlow'), y = e.clientY, h = top.offsetHeight, both = h + low.offsetHeight;
  function move(ev) { keepSplit((h + ev.clientY - y) / both); }
  function up() {
    bar.classList.remove('dragging');
    bar.removeEventListener('pointermove', move);
    bar.removeEventListener('lostpointercapture', up);
  }
  bar.addEventListener('pointermove', move);
  bar.addEventListener('lostpointercapture', up);
});
document.addEventListener('dblclick', function (e) { if (joint && e.target.closest('.jsplit')) keepSplit(0.5); });
document.addEventListener('keydown', function (e) {
  var d = { ArrowUp: -0.05, ArrowDown: 0.05 }[e.key];
  if (!d || !joint || !e.target.closest || !e.target.closest('.jsplit')) return;
  e.preventDefault();
  keepSplit(splitJoint() + d);
}, true);
document.addEventListener('change', function (e) {
  if (joint && e.target.matches('.stitch [data-jghost]')) joint.result.setGhost(e.target.checked);
  if (joint && e.target.matches('.stitch [name=jmode]')) { sayJoint(joint, ''); setMode(joint, e.target.value); }
  if (joint && e.target.matches('.stitch .jtrans input')) joint.result.setTrans(joint.root.querySelector('[name=jtrans]:checked').value, +joint.root.querySelector('[name=jlong]:checked').value);
});
document.addEventListener('click', function (e) {
  if (!joint || !e.target.closest('.stitch')) return;
  var j = joint, a = j.parts[0], b = j.parts[1], wait = e.target.closest('[data-jmatch]'), play = e.target.closest('[data-jplay]');
  if (play) j.result.play(play.dataset.jplay);
  else if (wait) {
    j.result.stop();
    wait.disabled = true;
    matchJoint(j).then(function () { wait.disabled = false; });
  } else if (e.target.closest('[data-jswap]')) {
    var name = j.root.querySelector('[data-jname]');
    openStitch(b.id, a.id, 'own' in name.dataset || name.value !== name.defaultValue ? name.value : '');
  }
  else if (e.target.closest('[data-jgo]')) {
    j.result.stop();
    j.root.querySelectorAll('input, button').forEach(function (x) { x.disabled = true; });
    var to = '/archives/' + j.root.dataset.archive + '/stitch', values = { first: a.id, second: b.id, end: a.at(), begin: b.at(), name: j.root.querySelector('[data-jname]').value };
    if (j.result.count()) sendTransition(j, to, values);
    else htmx.ajax('POST', to, { source: j.root, swap: 'none', values: values });
  }
});
// The frames of the transition go along as PNG files, in full size: nothing else here can read the videos.
function sendTransition(j, to, values) {
  var body = new FormData();
  Object.keys(values).forEach(function (k) { body.append(k, values[k]); });
  body.append('transition', j.result.kind);
  function failed(text) {
    if (joint !== j) return;
    sayJoint(j, '');
    j.root.querySelectorAll('input, button').forEach(function (x) { x.disabled = false; });
    toast(text, 8000);
  }
  j.result.each(Infinity, function (c, i, n) {
    sayJoint(j, 'Drawing the transition, ' + i + ' of ' + n + '…');
    return new Promise(function (ok, fail) { c.toBlob(function (blob) { if (blob) { body.append('frame', blob, i + '.png'); ok(); } else fail(); }, 'image/png'); });
  }).then(function (all) {
    if (!all || joint !== j) return; // closed meanwhile
    sayJoint(j, 'Making the video…');
    return fetch(to, { method: 'POST', body: body, credentials: 'same-origin', headers: { 'X-CSRF-Token': document.body.dataset.csrf, 'HX-Request': 'true' } }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { failed(t.trim() || 'Request failed'); });
      document.body.dispatchEvent(new CustomEvent('mig:stitched', { bubbles: true, detail: { value: JSON.parse(r.headers.get('HX-Trigger'))['mig:stitched'] } }));
    }, function () { failed('sloppator is not reachable.'); });
  }, function () { failed('This browser could not draw the transition.'); });
}
document.addEventListener('htmx:responseError', function (e) {
  if (joint && e.detail.elt === joint.root) joint.root.querySelectorAll('input, button').forEach(function (x) { x.disabled = false; });
});
// Done: the new one is at the end of the archive, ready to be stitched again.
document.addEventListener('mig:stitched', function (e) {
  var id = e.detail.value, tries = 0;
  closeSide();
  toast(e.detail.text || 'Stitched: a new video at the end of the archive.');
  fire('prompts');
  (function find() {
    var t = document.getElementById('arc-' + id);
    if (t) { t.scrollIntoView({ block: 'nearest' }); t.click(); } else if (tries++ < 40) setTimeout(find, 100);
  })();
});
