// The queue while it works: the slopglass, Stop, Pause, and the ads.

// The queue's slopglass (the hourglass of slop) goes by the clock: each of its animations
// is put at the moment of the 12 s cycle that the clock says, after every redraw of its
// region. The element stays (hx-preserve), but a browser may still start its animations
// over when it is moved; where it does not, this is a seek of a few milliseconds.
function syncGlass() {
  // Paused, the slime is frozen (.frozen in app.css), always in the middle of its flow.
  var t = document.querySelector('.statusbtn.frozen') ? 4500 : Date.now() % 12000;
  document.querySelectorAll('#slopglass svg, #slopglass svg *').forEach(function (e) {
    e.getAnimations().forEach(function (a) { a.currentTime = t; });
  });
}
document.addEventListener('htmx:afterSwap', syncGlass);
document.addEventListener('DOMContentLoaded', syncGlass);

// A waiting image goes at once when cancelled, so that the next one is under
// the pointer for the next click, not only when the list is fetched again.
document.addEventListener('htmx:beforeRequest', function (e) {
  var row = e.detail.elt.closest && e.detail.elt.matches('.waitshot button') && e.detail.elt.closest('.waitshot');
  if (row) row.hidden = true;
});

// Stop the running job. The card it sits on is redrawn several times a
// second with progress, which can swallow a click (press and release on
// different elements), so a mouse acts on press; the keyboard on click.
function stopJob(b) {
  if (b.disabled) return;
  b.disabled = true;
  if (b.closest('#aibar')) keepAsk(askBar().dataset.prompt, ''); // done with that question
  htmx.ajax('POST', '/jobs/' + b.dataset.stopjob + '/cancel', { source: b, swap: 'none' });
}
// Pause and resume, beside the running image: redrawn as often, so on press too.
function pauseQueue(b) {
  if (b.disabled) return;
  b.disabled = true;
  htmx.ajax('POST', '/queue/pause', { source: b, swap: 'none', values: { on: b.dataset.qpause } });
}
document.addEventListener('pointerdown', function (e) {
  var p = e.target.closest('[data-qpause]');
  if (p && e.button === 0) { e.preventDefault(); pauseQueue(p); }
  var b = e.target.closest('[data-stopjob]');
  if (b && e.button === 0) { e.preventDefault(); stopJob(b); }
});
document.addEventListener('click', function (e) {
  var b = e.target.closest('[data-stopjob]'), p = e.target.closest('[data-qpause]');
  if (b && e.detail === 0) stopJob(b);
  if (p && e.detail === 0) pauseQueue(p);
});

// Sloppator advertises itself under the progress while the queue works: the lines of
// slogans.txt in random order, each coming and going with a random effect.
var ad = { every: 15000, text: '', look: 0, looks: 7, at: 0, busy: 0, bag: [], all: null };
var adEffects = [
  { opacity: 0 },
  { transform: 'translateX(-110%)' },
  { transform: 'translateY(110%)' },
  { transform: 'translateY(-110%)' },
  { transform: 'scale(0)' },
  { transform: 'scale(4)', opacity: 0 },
  { transform: 'rotate(360deg) scale(0)' },
  { transform: 'perspective(300px) rotateX(90deg)' },
  { transform: 'perspective(300px) rotateY(90deg)' },
  { filter: 'blur(12px)', opacity: 0 },
  { transform: 'skewX(60deg) translateX(110%)' },
  { transform: 'scaleY(0) translateY(60px)', filter: 'blur(3px)' }, // melts
];
// Off in Settings (data-off), or dismissed with × for the rest of the day in this browser.
function adsOff() {
  if (document.querySelector('#ad[data-off]')) return true;
  try { return localStorage.getItem('mig.noads') === new Date().toDateString(); } catch (_) { return false; }
}
function adPlay(el, out) {
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) return Promise.resolve();
  var away = adEffects[Math.floor(Math.random() * adEffects.length)], here = {};
  Object.keys(away).forEach(function (k) { here[k] = k === 'opacity' ? 1 : 'none'; });
  return el.animate(out ? [here, away] : [away, here], { duration: 600, easing: out ? 'ease-in' : 'ease-out', fill: out ? 'forwards' : 'none' }).finished.catch(function () {});
}
// A slogan too long for three lines gets smaller letters.
function adFit(el) {
  var box = el.closest('.ad');
  box.classList.remove('long');
  if (el.getBoundingClientRect().height > 3 * parseFloat(getComputedStyle(el).lineHeight)) box.classList.add('long');
}
function adNext() {
  if (!ad.bag.length) {
    ad.bag = ad.all.filter(function (x) { return x !== ad.text; });
    for (var i = ad.bag.length - 1; i > 0; i--) { // shuffle
      var j = Math.floor(Math.random() * (i + 1)), x = ad.bag[i];
      ad.bag[i] = ad.bag[j];
      ad.bag[j] = x;
    }
  }
  var el = document.querySelector('#ad span'), first = !el.textContent;
  ad.text = ad.bag.pop();
  ad.at = Date.now();
  (first ? Promise.resolve() : adPlay(el, true)).then(function () {
    // Never the same colours twice in a row (.ad in app.css).
    ad.look = (ad.look + 1 + Math.floor(Math.random() * (ad.looks - 1))) % ad.looks;
    el.closest('.ad').dataset.look = ad.look;
    el.textContent = ad.text;
    el.getAnimations().forEach(function (a) { a.cancel(); });
    adFit(el);
    adPlay(el, false);
  });
}
function adTick() {
  var box = document.getElementById('ad'), now = Date.now();
  if (!box || document.hidden) return;
  if (document.querySelector('#status .statusbtn:not(.frozen)')) ad.busy = now;
  // A few seconds longer, so that it does not blink between two images.
  if (adsOff() || now - ad.busy > 3000) { box.hidden = true; return; }
  if (!ad.all) {
    ad.all = [];
    fetch('/static/slogans.txt', { credentials: 'same-origin' }).then(function (r) { return r.ok ? r.text() : ''; }).then(function (t) {
      ad.all = t.split('\n').filter(function (l) { return l.trim(); });
    }, function () { ad.all = null; });
  }
  if (ad.all.length < 2) return;
  var el = box.querySelector('span');
  if (box.hidden) { box.hidden = false; el.textContent = ''; adNext(); return; }
  if (now - ad.at > ad.every) adNext();
}
setInterval(adTick, 1000);
// Another page: the same ad goes on, without an effect.
document.addEventListener('htmx:afterSwap', function () {
  var box = document.getElementById('ad');
  if (!box || !box.hidden || !ad.text || adsOff() || Date.now() - ad.busy > 3000) return;
  box.dataset.look = ad.look;
  box.querySelector('span').textContent = ad.text;
  box.hidden = false;
  adFit(box.querySelector('span'));
});
function dismissAds(yes) { try { localStorage.setItem('mig.noads', yes ? new Date().toDateString() : ''); } catch (_) {} adTick(); }
document.addEventListener('click', function (e) {
  if (!e.target.closest('[data-noads]')) return;
  dismissAds(true);
  toast('No more ads today, for free. For good: Settings.', 5000);
});
document.addEventListener('change', function (e) {
  if (!e.target.matches('[data-ads]')) return;
  document.getElementById('ad').toggleAttribute('data-off', !e.target.checked);
  dismissAds(false); // who ticks it wants to see them
});

// What was queued is seen to go there: a shadow of the button flies to where its job shows,
// the top of the history, or the queue in the folder column. Only when it was really queued.
function goButton(el) {
  return el.id === 'genbtn' ? el : el.matches && el.matches('.againform') ? el.querySelector('.go') : null;
}
var goFrom = null; // {text, box} of the button, as its panel is closed by the answer
document.addEventListener('htmx:beforeRequest', function (e) {
  var b = goButton(e.detail.elt);
  if (b) goFrom = { text: b.innerText, box: b.getBoundingClientRect() };
});
document.addEventListener('htmx:afterRequest', function (e) {
  if (!goButton(e.detail.elt) || !goFrom) return;
  var from = goFrom;
  goFrom = null;
  if (e.detail.successful) flyToQueue(from);
});
function flyToQueue(from) {
  if (!from.box.width || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  var to = [document.querySelector('.pjtop'), document.getElementById('status')].map(function (el) {
    return el && el.getBoundingClientRect();
  }).find(function (r) { return r && r.width; });
  if (!to) return;
  var g = document.createElement('div');
  g.className = 'go goghost';
  g.setAttribute('aria-hidden', 'true');
  g.textContent = from.text;
  g.style.left = from.box.left + 'px';
  g.style.top = from.box.top + 'px';
  g.style.width = from.box.width + 'px';
  g.style.height = from.box.height + 'px';
  document.body.append(g);
  var x = to.left + to.width / 2 - from.box.left - from.box.width / 2, y = to.top + 28 - from.box.top - from.box.height / 2;
  function end() { g.remove(); }
  g.animate([
    { transform: 'none', opacity: .9 },
    { transform: 'translate(' + x + 'px,' + y + 'px)', opacity: .7, offset: .8 },
    { transform: 'translate(' + x + 'px,' + y + 'px) scale(1.5)', opacity: 0 },
  ], { duration: 800, easing: 'ease-in-out' }).finished.then(end, end);
}
