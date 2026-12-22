"use strict";

const box = { width: 150, height: 46, gap: 14, lane: 10 }; // of the service map, in pixels
const serviceId = (s) => "#map/" + [s.Cluster, s.Namespace, s.Name].map(encodeURIComponent).join("/");

// layout places each service in a column to the right of its callers. A connection that
// passes other columns gets a lane there, shared by all that go to the same service.
function layout(connections) {
  const nodes = new Map();
  const node = (service) => {
    const key = serviceId(service);
    if (!nodes.has(key)) nodes.set(key, { key, service, height: box.height, in: [], out: [] });
    return nodes.get(key);
  };
  const byKey = (c) => serviceId(c.Client) + " " + serviceId(c.Server); // the same data always gives the same picture
  const links = [...connections].sort((a, b) => (byKey(a) < byKey(b) ? -1 : 1)).map((c) => {
    const link = { from: node(c.Client), to: node(c.Server), calls: c.Calls, failed: c.Calls ? Math.min(1, c.Failed / c.Calls) : 0 };
    link.from.out.push(link);
    link.to.in.push(link);
    return link;
  });

  const visiting = new Set(); // services can call each other in a circle
  const column = (n) => {
    if (visiting.has(n)) return n.column ?? -1;
    visiting.add(n);
    return n.column = 1 + Math.max(-1, ...n.in.map((l) => column(l.from)));
  };
  nodes.forEach(column);
  for (const n of nodes.values()) { // those that nobody calls go next to what they call
    if (!n.in.length) n.column = Math.max(0, Math.min(...n.out.map((l) => l.to.column)) - 1);
  }

  const columns = [];
  const add = (item) => {
    item.left = new Set();
    item.right = new Set();
    (columns[item.column] ??= []).push(item);
    return item;
  };
  nodes.forEach(add);
  const lanes = new Map();
  for (const l of links) {
    l.path = [l.from];
    for (let c = l.from.column + 1; c < l.to.column; c++) {
      const key = c + l.to.key;
      if (!lanes.has(key)) lanes.set(key, add({ column: c, height: box.lane }));
      l.path.push(lanes.get(key));
    }
    l.path.push(l.to);
    if (l.to.column <= l.from.column) continue; // part of a circle
    l.path.slice(1).forEach((item, i) => {
      item.left.add(l.path[i]);
      l.path[i].right.add(item);
    });
  }

  const stack = (items) => items.reduce((y, item) => { item.y = y; return y + item.height + box.gap; }, 0);
  const middle = (item) => item.y + item.height / 2;
  const wanted = (item, sides) => {
    const near = sides.flatMap((side) => [...item[side]]);
    return near.length ? near.reduce((sum, n) => sum + middle(n), 0) / near.length : middle(item);
  };
  columns.forEach(stack);
  for (let round = 0; round < 24; round++) { // put each item near what it is connected with, so that few lines cross
    const side = round % 2 ? "right" : "left";
    for (const items of round % 2 ? columns.toReversed() : columns) {
      const at = new Map(items.map((item) => [item, wanted(item, [side])]));
      items.sort((a, b) => at.get(a) - at.get(b));
      stack(items);
      const shift = items.reduce((sum, item) => sum + at.get(item) - middle(item), 0) / items.length;
      items.forEach((item) => { item.y += shift; });
    }
  }
  for (let round = 0; round < 24; round++) { // then use the free space, in the same order
    for (const items of round % 2 ? columns.toReversed() : columns) {
      const at = items.map((item) => wanted(item, ["left", "right"]) - item.height / 2);
      const down = [], up = [];
      items.forEach((item, i) => { down[i] = i ? Math.max(at[i], down[i - 1] + items[i - 1].height + box.gap) : at[i]; });
      for (let i = items.length - 1; i >= 0; i--) up[i] = i < items.length - 1 ? Math.min(at[i], up[i + 1] - items[i].height - box.gap) : at[i];
      items.forEach((item, i) => { item.y = (down[i] + up[i]) / 2; });
    }
  }
  const all = columns.flat();
  const top = Math.min(...all.map((item) => item.y));
  all.forEach((item) => { item.y -= top; });
  return { nodes: [...nodes.values()].sort((a, b) => a.column - b.column || a.y - b.y), links, columns: columns.length, height: Math.max(0, ...all.map((item) => item.y + item.height)) };
}

// curve draws a connection through its lanes, step pixels from column to column.
function curve({ path }, step) {
  const y = (item) => item.y + item.height / 2;
  let d = `M ${path[0].column * step + box.width} ${y(path[0])}`;
  path.slice(1).forEach((item, i) => {
    const from = path[i].column * step + box.width, to = item.column * step;
    const bend = Math.max(30, Math.abs(to - from) / 2);
    d += ` C ${from + bend} ${y(path[i])} ${to - bend} ${y(item)} ${to} ${y(item)}`;
    if (item !== path.at(-1)) d += ` H ${to + box.width}`;
  });
  return d;
}
