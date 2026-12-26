// The size of tiles: a slider for any grid of them (repeat(auto-fill,minmax(min(var(--NAME),100%),1fr))):
//   <input type="range" class="tilesize" data-tiles="GRID" data-size="NAME" data-least="PX">
// GRID is a selector (the first one is measured), NAME a CSS variable on <html>, kept in this
// browser as mig.NAME and listed here, PX the smallest tile. Tiles fill the width, so only another number
// of columns changes anything: the slider has one stop for each. What is kept is a
// size, so that more room gets more columns.
var tileSizes = ['tile', 'thumb', 'ftile'];
var tileMost = 900; // no bigger than about this, while there is room for two
function putSize(name, px) {
  document.documentElement.style.setProperty('--' + name, px + 'px');
  if (name === 'thumb') document.documentElement.classList.toggle('bigthumbs', px >= 160);
}
tileSizes.forEach(function (name) {
  try { var px = +localStorage.getItem('mig.' + name); if (px) putSize(name, px); } catch (_) {}
});
// tilesOf measures the grid of a slider; the flagged images have only the keys.
function tilesOf(slider) {
  var d = slider ? slider.dataset : { tiles: '#flagged', size: 'tile', least: 140 };
  var g = document.querySelector(d.tiles);
  if (!g || !g.clientWidth) return null;
  var c = getComputedStyle(g), gap = parseFloat(c.columnGap) || 0;
  var room = g.clientWidth - parseFloat(c.paddingLeft) - parseFloat(c.paddingRight) + gap;
  var cols = c.gridTemplateColumns.split(' ').length;
  var most = Math.max(1, Math.floor(room / (+d.least + gap)));
  return {
    name: d.size, cols: cols, most: most, width: room / cols - gap,
    fewest: Math.min(most, Math.ceil(room / (tileMost + gap))),
    // A little less than what fills the row, so that a few pixels less room keep the columns.
    size: function (n) {
      var w = room / n - gap;
      return Math.floor(Math.max(w * 0.95, (w + room / (n + 1) - gap) / 2));
    }
  };
}
function setCols(slider, n) {
  var t = tilesOf(slider);
  if (!t) return;
  n = Math.max(t.fewest, Math.min(t.most, n));
  if (n === t.cols) return;
  // The chosen image of the history stays in view if it was.
  var strip = document.getElementById('strip'), on = strip && strip.querySelector('.thumb.on');
  var a = on && strip.getBoundingClientRect(), b = on && on.getBoundingClientRect();
  putSize(t.name, t.size(n));
  try { localStorage.setItem('mig.' + t.name, String(t.size(n))); } catch (_) {}
  if (on && b.bottom > a.top && b.top < a.bottom) on.scrollIntoView({ block: 'nearest' });
  syncSizes();
  syncPages();
}
function syncSliders() {
  document.querySelectorAll('.tilesize').forEach(function (s) {
    var t = tilesOf(s);
    s.disabled = !t || t.most === t.fewest;
    if (!t) return;
    s.min = 0; s.step = 1; s.max = t.most - t.fewest;
    s.value = t.most - t.cols;
    s.setAttribute('aria-valuetext', t.cols === 1 ? '1 column' : t.cols + ' columns');
  });
}
document.addEventListener('input', function (e) {
  if (!e.target.matches('.tilesize')) return;
  var t = tilesOf(e.target);
  if (t) setCols(e.target, t.most - e.target.value);
});
// The keys + and -: one column less or more.
function stepTiles(dir) {
  var s = document.querySelector('.tilesize'), t = tilesOf(s);
  if (t) setCols(s, t.cols - dir);
}
// After the mouse let it go, the arrow keys are for the images again.
document.addEventListener('pointerup', function () {
  var a = document.activeElement;
  if (a && a.matches('.tilesize')) setTimeout(function () { a.blur(); });
});
// Another width of the window or of a column: other stops, and maybe sharper images.
var widthSoon = 0;
function widthChanged() { clearTimeout(widthSoon); widthSoon = setTimeout(function () { syncSizes(); syncPages(); }, 150); }
window.addEventListener('resize', widthChanged);
window.addEventListener('load', widthChanged); // Safari may have measured without the styles

// syncSizes redoes what a refreshed strip lost: the slider and the full images.
function syncSizes() {
  var t = tilesOf(document.querySelector('#strip .tilesize'));
  if (t) document.documentElement.classList.toggle('bigthumbs', t.width >= 160); // as drawn, not as set
  syncSliders();
  sharpen();
}
// Where they are drawn bigger than the 256 px of a thumbnail they become the full images,
// but only near what is in view: the column is always there and can hold hundreds. So do the
// tiles of the Flagged page.
var sharp = {}, sharpObs = null; // sharp: the addresses made full before, so that a refresh does not blur them
function sharpen() {
  if (sharpObs) sharpObs.disconnect();
  sharpObs = null;
  var box = document.getElementById('strip') || document.getElementById('flagpage') || document.querySelector('#folderpage .plist');
  if (!box) return;
  sharpObs = new IntersectionObserver(function (seen) {
    seen.forEach(function (x) {
      var i = x.target, src = i.getAttribute('src');
      if (!x.isIntersecting || !/\.thumb$/.test(src) || i.offsetWidth * (window.devicePixelRatio || 1) <= 280) return;
      sharp[src] = true;
      i.src = src.slice(0, -6);
    });
  }, { root: box.id !== 'flagpage' ? box : null, rootMargin: '400px 0px' });
  box.querySelectorAll(':is(.thumb, .fimg, .pitem) img[src$=".thumb"]').forEach(function (i) {
    var src = i.getAttribute('src');
    if (sharp[src]) i.src = src.slice(0, -6);
    else sharpObs.observe(i);
  });
}
['DOMContentLoaded', 'htmx:afterSwap', 'htmx:historyRestore'].forEach(function (type) {
  document.addEventListener(type, function (e) {
    var t = e.detail && e.detail.target;
    if (type !== 'htmx:afterSwap' || !t || !t.isConnected || t !== document.getElementById('strip') && t.querySelector('#strip')) syncSizes();
  });
});
