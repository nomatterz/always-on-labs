"use strict";

const serviceId = (s) => "#map/" + [s.Cluster, s.Namespace, s.Name].map(encodeURIComponent).join("/");
const label = { letter: 7.3, height: 40, margin: 14 }; // of a dot and its name, in pixels

// layout places the services on width x height pixels, or more height if their names need
// it. Connected ones are close together, as if connections were springs and services pushed
// each other away. The same data always gives the same picture.
//
// shortcut: compares all pairs of services, which is fine for a few hundred.
function layout(connections, width, height) {
  const nodes = new Map();
  const node = (service) => {
    const key = serviceId(service);
    if (!nodes.has(key)) nodes.set(key, { key, service, in: [], out: [], width: Math.max(24, service.Name.length * label.letter) + label.margin });
    return nodes.get(key);
  };
  const byKey = (c) => serviceId(c.Client) + " " + serviceId(c.Server);
  const links = [...connections].sort((a, b) => (byKey(a) < byKey(b) ? -1 : 1)).map((c) => {
    const link = { from: node(c.Client), to: node(c.Server), calls: c.Calls, failed: c.Calls ? Math.min(1, c.Failed / c.Calls) : 0 };
    link.from.out.push(link);
    link.to.in.push(link);
    return link;
  });

  const all = [...nodes.values()];
  height = Math.max(height, 3 * label.height * all.reduce((total, n) => total + n.width, 0) / width);
  all.forEach((n, i) => { // start on a spiral, so that no two are at the same place
    n.x = Math.sqrt(i + 1) * Math.cos(i * 2.4);
    n.y = Math.sqrt(i + 1) * Math.sin(i * 2.4);
  });
  const pairs = all.flatMap((a, i) => all.slice(i + 1).map((b) => [a, b]));
  const degree = (n) => n.in.length + n.out.length;
  const inside = (n) => {
    n.x = Math.min(width - n.width / 2, Math.max(n.width / 2, n.x));
    n.y = Math.min(height - label.height / 2, Math.max(label.height / 2, n.y));
  };
  // spread moves all services in smaller and smaller steps until those at a distance of
  // about gap feel no force. Services push each other if they are closer than reach gaps, and
  // pull draws all to the middle.
  const spread = (gap, step, reach, pull, keep) => {
    const rounds = 400;
    for (let round = 0; round < rounds; round++) {
      for (const n of all) {
        n.dx = -pull * n.x;
        n.dy = -pull * n.y;
      }
      const push = (a, b, force) => {
        const x = a.x - b.x, y = a.y - b.y, distance = Math.max(gap / 100, Math.hypot(x, y));
        const f = force(distance) / distance;
        a.dx += x * f; a.dy += y * f;
        b.dx -= x * f; b.dy -= y * f;
      };
      for (const [a, b] of pairs) push(a, b, (d) => (d < reach * gap ? gap * gap / d : 0));
      for (const l of links) { // looser between busy services
        if (l.from !== l.to) push(l.from, l.to, (d) => -d * d / gap / Math.sqrt(Math.min(degree(l.from), degree(l.to))));
      }
      for (const n of all) {
        const length = Math.max(gap / 100, Math.hypot(n.dx, n.dy)), most = step * (1 - round / rounds);
        n.x += n.dx / length * Math.min(length, most);
        n.y += n.dy / length * Math.min(length, most);
        keep(n);
      }
    }
  };
  spread(1, 1, Infinity, 0.06, () => {}); // the pull keeps separate parts together

  // Turn the picture so that its longest side is level, as the area is wide.
  const sum = (of) => all.reduce((total, n) => total + of(n), 0);
  const cx = sum((n) => n.x) / all.length, cy = sum((n) => n.y) / all.length;
  const turn = Math.atan2(2 * sum((n) => (n.x - cx) * (n.y - cy)), sum((n) => (n.x - cx) ** 2 - (n.y - cy) ** 2)) / 2;
  for (const n of all) {
    const x = n.x - cx, y = n.y - cy;
    n.x = x * Math.cos(turn) + y * Math.sin(turn);
    n.y = y * Math.cos(turn) - x * Math.sin(turn);
  }

  const fit = (axis, size, room) => { // use all of the size
    const low = Math.min(...all.map((n) => n[axis])), high = Math.max(...all.map((n) => n[axis]));
    for (const n of all) n[axis] = high > low ? room(n) + (n[axis] - low) / (high - low) * (size - 2 * room(n)) : size / 2;
  };
  const fill = () => {
    fit("x", width, (n) => n.width / 2);
    fit("y", height, () => label.height / 2);
  };
  fill();
  spread(0.75 * Math.sqrt(width * height / Math.max(1, all.length)), 20, 1.6, 0, inside); // into the free space
  fill();
  for (let round = 0; round < 200; round++) { // no name may cover another
    for (const [a, b] of pairs) {
      const x = (a.width + b.width) / 2 - Math.abs(a.x - b.x), y = label.height - Math.abs(a.y - b.y);
      if (x <= 0 || y <= 0) continue;
      const [axis, by] = x < y ? ["x", x] : ["y", y];
      const [first, second] = a[axis] < b[axis] ? [a, b] : [b, a];
      first[axis] -= by / 2;
      second[axis] += by / 2;
    }
    all.forEach(inside);
  }
  return { nodes: all, links, height };
}

// connection returns the paths of a slightly bent line between two dots, and of the arrow
// at its end. The bend keeps calls in both directions apart.
function connection({ from, to }) {
  const x = to.x - from.x, y = to.y - from.y, length = Math.max(1, Math.hypot(x, y));
  const middle = { x: (from.x + to.x) / 2 - y * 0.08, y: (from.y + to.y) / 2 + x * 0.08 };
  const beside = (n) => { // the point on the way from n to the middle, outside of the dot and the name below it
    const d = Math.max(1, Math.hypot(middle.x - n.x, middle.y - n.y)), dx = (middle.x - n.x) / d, dy = (middle.y - n.y) / d;
    const side = (n.width - label.margin) / 2 / Math.abs(dx), below = (n.radius + 20) / dy;
    const gap = Math.min(length / 3, dy > 0 && side * dy > n.radius + 2 ? Math.min(side, below) : n.radius + 3);
    return { x: n.x + dx * gap, y: n.y + dy * gap };
  };
  const start = beside(from), tip = beside(to);
  const angle = Math.atan2(tip.y - middle.y, tip.x - middle.x);
  const wing = (turn) => `${tip.x - 8 * Math.cos(angle + turn)} ${tip.y - 8 * Math.sin(angle + turn)}`;
  return [`M ${start.x} ${start.y} Q ${middle.x} ${middle.y} ${tip.x} ${tip.y}`, `M ${tip.x} ${tip.y} L ${wing(0.42)} L ${wing(-0.42)} Z`];
}
