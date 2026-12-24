// What is between two videos that are stitched ("Cut" in stitch.js): how each kind looks. The same function draws the preview and the
// frames that go into the file, so what shows is what comes out. The kinds are also in transitions of stitch.go.
//   over: both videos are seen at the same time, so it takes frames of both at once; else first the one, then the other
//   draw(g, w, h, p, a, b): p goes from just above 0 to just below 1; a and b are the pictures, null when not over and not needed
var TRANSITIONS = {
  fade: { over: true, draw: function (g, w, h, p, a, b) {
    g.drawImage(a, 0, 0, w, h);
    g.globalAlpha = p;
    g.drawImage(b, 0, 0, w, h);
    g.globalAlpha = 1;
  } },
  black: { draw: function (g, w, h, p, a, b) { throughColour(g, w, h, p, a, b, '#000'); } },
  white: { draw: function (g, w, h, p, a, b) { throughColour(g, w, h, p, a, b, '#fff'); } },
  wipe: { over: true, draw: function (g, w, h, p, a, b) { // from the left, with a soft edge
    var soft = w * 0.12, edge = p * (w + soft) - soft, strips = 24;
    g.drawImage(a, 0, 0, w, h);
    function part(x, width, alpha) {
      g.save();
      g.beginPath();
      g.rect(x, 0, width, h);
      g.clip();
      g.globalAlpha = alpha;
      g.drawImage(b, 0, 0, w, h);
      g.restore();
    }
    if (edge > 0) part(0, Math.round(edge), 1);
    for (var i = 0; i < strips; i++) {
      var x0 = Math.round(Math.max(0, edge) + i * soft / strips), x1 = Math.round(Math.max(0, edge) + (i + 1) * soft / strips);
      var alpha = 1 - ((x0 + x1) / 2 - edge) / soft;
      if (alpha > 0) part(x0, x1 - x0, Math.min(1, alpha));
    }
  } },
  slime: { over: true, draw: function (g, w, h, p, a, b) { // it runs down over the first one, and off the second
    var down = Math.min(1, p / 0.6), off = Math.max(0, (p - 0.4) / 0.6);
    g.drawImage(a, 0, 0, w, h);
    slimeTo(g, w, h, down, 0);
    var green = g.createLinearGradient(0, 0, 0, h);
    green.addColorStop(0, '#4fae0c');
    green.addColorStop(1, '#7dff1f');
    g.fillStyle = green;
    g.fill();
    g.lineWidth = w * 0.006;
    g.strokeStyle = '#2f6b07';
    g.stroke();
    if (!off) return;
    g.save();
    slimeTo(g, w, h, off, 1.7);
    g.clip();
    g.drawImage(b, 0, 0, w, h);
    g.restore();
    slimeTo(g, w, h, off, 1.7);
    g.stroke();
  } }
};
function throughColour(g, w, h, p, a, b, colour) {
  g.drawImage(p < 0.5 ? a : b, 0, 0, w, h);
  g.globalAlpha = 1 - Math.abs(2 * p - 1);
  g.fillStyle = colour;
  g.fillRect(0, 0, w, h);
  g.globalAlpha = 1;
}
// slimeTo is the outline of all above an edge with drips: at 0 it is over the picture, at 1 below it. shift: other drips.
function slimeTo(g, w, h, way, shift) {
  var hang = h * 0.45, steps = 480;
  function drip(x) { // 0 to 1
    var d = 0.18 + 0.12 * Math.sin(x * 9 + shift * 5) + 0.06 * Math.sin(x * 23 + shift);
    for (var i = 0; i < 9; i++) {
      var at = (i + 0.5) / 9 + 0.035 * Math.sin(i * 7.3 + shift * 3), long = 0.25 + 0.45 * Math.abs(Math.sin(i * 2.4 + 1 + shift)), k = (x - at) / 0.028;
      d = Math.max(d, d + long * Math.exp(-k * k * k * k));
    }
    return Math.min(1, d);
  }
  g.beginPath();
  g.moveTo(-w * 0.02, -h * 0.02);
  for (var i = 0; i <= steps; i++) g.lineTo(w * (i / steps * 1.04 - 0.02), way * (h + hang) - hang * (1 - drip(i / steps)));
  g.lineTo(w * 1.02, -h * 0.02);
  g.closePath();
}
