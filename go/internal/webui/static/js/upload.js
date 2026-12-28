// An image file dropped, pasted anywhere or picked goes where the page wants one
// (data-upload, the address): the AI bar of a new, empty prompt describes it, and
// its answer is the bar with the job; the panel "Add…" adds it to the source media.
// Text in the editor or a revision hides the drop area at once (app.css): then
// no file is taken either, nor while the warning of the panel stands alone.
// The panel comes before the page under it, but what is dropped or picked goes where that was done.
function dropZone(at) {
  var b = at && at.closest('[data-upload]') || document.querySelector('#side [data-upload]') || document.querySelector('[data-upload]'), area = b && b.querySelector('.aifile');
  return b && !(area && (!area.offsetWidth || getComputedStyle(area).visibility === 'hidden')) ? b : null;
}
var uploading = false;
// HEIC, the photos of Apple's devices: no decoder in Go, but Safari reads them.
// It draws one into an sRGB canvas (turning its colours and orientation), which
// goes up as a PNG of at most 2048 pixels, the most anything here uses.
function isHeic(file) { return /^image\/hei[cf]/.test(file.type) || /\.hei[cf]$/i.test(file.name || ''); }
function heicToPNG(file) {
  var url = URL.createObjectURL(file), img = new Image();
  img.src = url;
  return img.decode().then(function () {
    var w = img.naturalWidth, h = img.naturalHeight, s = Math.min(1, 2048 / Math.max(w, h));
    var c = document.createElement('canvas');
    c.width = Math.max(1, Math.round(w * s));
    c.height = Math.max(1, Math.round(h * s));
    c.getContext('2d').drawImage(img, 0, 0, c.width, c.height);
    return new Promise(function (ok, fail) {
      c.toBlob(function (b) { b ? ok(new File([b], (file.name || 'photo').replace(/\.hei[cf]$/i, '') + '.png', { type: 'image/png' })) : fail(); }, 'image/png');
    });
  }).finally(function () { URL.revokeObjectURL(url); });
}
// sendFiles: an archive (data-multi) takes them all, one after another; else the first.
function sendFiles(files, at) {
  var zone = dropZone(at), list = Array.prototype.slice.call(files || []);
  if (!zone || !list.length || uploading) return;
  if (!zone.hasAttribute('data-multi')) { sendFile(list[0], zone); return; }
  sendAll(list, zone.dataset.upload, zone);
}
// sendAll sends them to an address, the first to another one if there is one, one after another; the page notices by its events.
// An answer is the notice of what the first replaced.
function sendAll(list, to, zone, first) {
  var done = 0, failed = 0, notice = false;
  uploading = true;
  zone.classList.add('sending');
  function next() {
    var file = list.shift();
    if (!file) {
      uploading = false;
      zone.classList.remove('sending');
      if (done > 1 && !notice || failed) toast(done + ' picture' + (done === 1 ? '' : 's') + ' added' + (failed ? ', ' + failed + ' failed' : '') + '.');
      return;
    }
    var heic = isHeic(file);
    if (!heic && !/^image\//.test(file.type)) { failed++; toast((file.name || 'That') + ' is not an image.'); next(); return; }
    (heic ? heicToPNG(file) : Promise.resolve(file)).then(function (f) {
      var fd = new FormData();
      fd.append('file', f, f.name || 'pasted image');
      var url = first || to;
      first = '';
      return fetch(url, {
        method: 'POST', body: fd, credentials: 'same-origin',
        headers: { 'X-CSRF-Token': document.body.dataset.csrf, 'HX-Request': 'true' }
      }).then(function (r) {
        if (r.ok) {
          done++;
          return r.text().then(function (t) {
            if (!t.trim()) return;
            var el = document.getElementById('toast'), at = r.headers.get('HX-Replace-Url');
            notice = true;
            el.innerHTML = t;
            htmx.process(el);
            toast(null, 15000);
            if (at) { history.replaceState(history.state, '', at); fire('images'); }
          });
        }
        failed++;
        return r.text().then(function (t) { toast((file.name ? file.name + ': ' : '') + (t.trim() || 'Upload failed'), 8000); });
      });
    }, function () {
      failed++;
      toast('This browser cannot read HEIC photos: open Sloppator in Safari, or export the photo as JPEG.', 8000);
    }).catch(function () { failed++; toast('sloppator is not reachable.'); }).then(next);
  }
  next();
}
function sendFile(file, zone) {
  var heic = isHeic(file);
  if (!heic && !/^image\//.test(file.type)) { toast('That is not an image.'); return; }
  var to = zone.dataset.upload;
  uploading = true;
  zone.classList.add('sending');
  function done() { uploading = false; zone.classList.remove('sending'); }
  (heic ? heicToPNG(file) : Promise.resolve(file)).then(function (f) {
    var fd = new FormData();
    fd.append('file', f, f.name || 'pasted image');
    return fetch(to + (to.indexOf('?') < 0 ? location.search : location.search.replace('?', '&')), {
      method: 'POST', body: fd, credentials: 'same-origin',
      headers: { 'X-CSRF-Token': document.body.dataset.csrf, 'HX-Request': 'true' }
    }).then(function (r) {
      return r.text().then(function (t) {
        done();
        if (!r.ok) { toast(t.trim() || 'Upload failed'); return; }
        if (!document.querySelector('[data-upload="' + to + '"]')) return; // another prompt meanwhile
        if (r.headers.get('HX-Redirect')) { location.href = r.headers.get('HX-Redirect'); return; }
        var bar = document.getElementById('aibar');
        bar.outerHTML = t;
        htmx.process(document.getElementById('aibar'));
      });
    }, function () { done(); toast('sloppator is not reachable.'); });
  }, function () {
    done();
    toast('This browser cannot read HEIC photos: open Sloppator in Safari, or export the photo as JPEG.', 8000);
  });
}
document.addEventListener('click', function (e) { // a button for it, outside the drop area
  if (e.target.closest('[data-pickfile]')) document.querySelector('.arcfoot [data-aifile]').click();
});
document.addEventListener('change', function (e) {
  if (e.target.matches && e.target.matches('[data-aifile]') && e.target.files[0]) { sendFiles(e.target.files, e.target); e.target.value = ''; }
});
// zoneAt: also the items of an archive, which are beside it.
function zoneAt(e) { return !drag && e.target.closest && (e.target.closest('[data-upload]') || e.target.closest('#strip[data-archive]') && document.querySelector('[data-upload]')); }
document.addEventListener('dragover', function (e) {
  var bar = zoneAt(e);
  if (!bar || !e.dataTransfer || Array.prototype.indexOf.call(e.dataTransfer.types, 'Files') < 0) return;
  e.preventDefault(); // else the browser would leave the page for the file
  if (dropZone(bar)) bar.classList.add('dropping');
});
document.addEventListener('dragleave', function (e) {
  var bar = zoneAt(e);
  if (bar && !bar.contains(e.relatedTarget)) bar.classList.remove('dropping');
});
document.addEventListener('drop', function (e) {
  var bar = zoneAt(e);
  if (!bar || !e.dataTransfer || !e.dataTransfer.files.length) return;
  e.preventDefault();
  bar.classList.remove('dropping');
  sendFiles(e.dataTransfer.files, bar);
});
document.addEventListener('paste', function (e) {
  if (!dropZone() || !e.clipboardData) return;
  var items = e.clipboardData.items || [];
  for (var i = 0; i < items.length; i++) {
    if (items[i].kind === 'file' && /^image\//.test(items[i].type)) {
      e.preventDefault();
      sendFiles([items[i].getAsFile()]);
      return;
    }
  }
});
