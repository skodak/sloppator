// "Stitch" of an archive: first a click on two videos, then the panel with the last picture of the first one and
// the first of the second, each with a slider. The browser shows the frames, the server copies them.

// ---- choosing the two
var stitch = null; // while they are chosen: the ids so far
function stitching() { return !!stitch; }
function filmTiles() { return document.querySelectorAll('#archive .ctile[data-film]'); }
function setStitching(on) {
  stitch = on ? [] : null;
  syncStitch();
}
function syncStitch() {
  var row = document.querySelector('.arctools');
  if (!row) { stitch = null; return; }
  row.hidden = filmTiles().length < 2;
  if (row.hidden) stitch = null;
  rootClass.toggle('stitching', stitching());
  row.querySelector('[data-stitch]').setAttribute('aria-pressed', String(stitching()));
  var hint = row.querySelector('[data-stitchhint]');
  hint.hidden = !stitching();
  hint.textContent = stitching() && stitch.length ? 'Now the one that follows it.' : 'Click the video that comes first. Esc stops.';
  document.querySelectorAll('#archive .ctile').forEach(function (t) { t.classList.toggle('picked', stitching() && stitch.indexOf(t.dataset.id) >= 0); });
}
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) { document.addEventListener(type, syncStitch); });
function openStitch(first, second) {
  htmx.ajax('GET', '/archives/' + document.getElementById('archive').dataset.archive + '/stitch?first=' + first + '&second=' + second, { target: '#side', swap: 'innerHTML' });
}
document.addEventListener('click', function (e) { // before the tile opens
  if (e.target.closest('[data-stitch]')) { setStitching(!stitching()); return; }
  var t = stitching() && e.target.closest('#archive .ctile');
  if (!t) return;
  e.preventDefault();
  e.stopPropagation();
  if (!t.dataset.film) { toast('That is a picture: choose two videos.'); return; }
  var at = stitch.indexOf(t.dataset.id);
  if (at >= 0) stitch.splice(at, 1); else stitch.push(t.dataset.id);
  if (stitch.length === 2) {
    openStitch(stitch[0], stitch[1]);
    setStitching(false);
  } else syncStitch();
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
        v.addEventListener('seeked', function () { at = n; use(v); ok(); }, { once: true });
        v.currentTime = (n - 0.9) / fps; // just after its start, see "Continue this video"
      });
    });
    return last;
  };
}
var joint = null; // the panel that is open: { root, parts: [the two] }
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
  p.set = function (n) { p.pick.value = n; return p.show(); };
  function moved() { stopJoint(); sayJoint(joint, ''); p.show(); }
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
  Promise.all(me.parts.map(function (p) { return p.show(); })).then(function () { return matchJoint(me); }).then(function () {
    if (joint !== me) return;
    root.querySelectorAll('input, button').forEach(function (x) { x.disabled = false; });
    root.querySelector('[data-jplay]').focus({ preventScroll: true });
  }, function () { sayJoint(me, 'This browser could not read the videos.'); });
});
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
      return Promise.all([a.set(best.end), b.set(best.begin)]);
    }
    sayJoint(j, 'No two frames near the joint look alike: choose with the sliders where to cut.');
  });
}

// ---- playing the joint: a second before it and one after it, over the two pictures
function stopJoint() {
  var box = joint && joint.root.querySelector('.jplay');
  if (!box) return;
  box.hidden = true;
  box.replaceChildren(); // which stops the players
  joint.playing = null;
}
function playJoint() {
  stopJoint();
  var j = joint, box = j.root.querySelector('.jplay'), me = j.playing = {}, a = j.parts[0], b = j.parts[1], end = a.at() / a.fps, begin = (b.at() - 1) / b.fps;
  function player(src, at) {
    var v = document.createElement('video');
    v.playsInline = true;
    v.preload = 'auto';
    v.src = src;
    return new Promise(function (ok, fail) {
      v.addEventListener('loadedmetadata', function () { v.currentTime = Math.max(0, at) + 0.1 / a.fps; }, { once: true });
      v.addEventListener('seeked', function () { ok(v); }, { once: true });
      v.addEventListener('error', fail);
    });
  }
  Promise.all([player(a.src, end - 1), player(b.src, begin)]).then(function (two) {
    if (j.playing !== me) return;
    var one = two[0], next = two[1], cut = false;
    box.append(next, one);
    box.hidden = false;
    one.play().catch(function () {});
    (function look() {
      if (j.playing !== me || !box.isConnected) return;
      if (!cut && (one.currentTime >= end - 1.5 / a.fps || one.ended)) { // it takes a moment to begin
        cut = true;
        next.play().catch(function () {});
        var over = function () { one.remove(); };
        if (next.requestVideoFrameCallback) next.requestVideoFrameCallback(over); else setTimeout(over, 40);
      }
      if (one.currentTime >= end) one.pause();
      if (cut && (next.currentTime >= begin + 1 || next.ended)) {
        next.pause();
        setTimeout(function () { if (j.playing === me) stopJoint(); }, 500);
        return;
      }
      requestAnimationFrame(look);
    })();
  }, function () { sayJoint(j, 'This browser could not play the joint.'); });
}
document.addEventListener('click', function (e) {
  if (!joint || !e.target.closest('.stitch')) return;
  var j = joint, a = j.parts[0], b = j.parts[1], wait = e.target.closest('[data-jmatch]');
  if (e.target.closest('[data-jplay]')) playJoint();
  else if (wait) {
    stopJoint();
    wait.disabled = true;
    matchJoint(j).then(function () { wait.disabled = false; });
  } else if (e.target.closest('[data-jswap]')) openStitch(b.id, a.id);
  else if (e.target.closest('[data-jgo]')) {
    stopJoint();
    j.root.querySelectorAll('input, button').forEach(function (x) { x.disabled = true; });
    htmx.ajax('POST', '/archives/' + j.root.dataset.archive + '/stitch', { source: j.root, swap: 'none', values: { first: a.id, second: b.id, end: a.at(), begin: b.at() } });
  }
});
document.addEventListener('htmx:responseError', function (e) {
  if (joint && e.detail.elt === joint.root) joint.root.querySelectorAll('input, button').forEach(function (x) { x.disabled = false; });
});
// Done: the new one is at the end of the archive, ready to be stitched again.
document.addEventListener('mig:stitched', function (e) {
  var id = e.detail.value, tries = 0;
  closeSide();
  toast('Stitched: a new video at the end of the archive.');
  fire('prompts');
  (function find() {
    var t = document.getElementById('arc-' + id);
    if (t) { t.scrollIntoView({ block: 'nearest' }); t.focus({ preventScroll: true }); } else if (tries++ < 40) setTimeout(find, 100);
  })();
});
