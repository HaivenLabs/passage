import { writeFileSync } from "fs";

const S = "#64A48E";
const T = "#027A64";
const F = "#17372F";
const out = "D:/dev/HaivenLabs/passage/brand/explorations";

function hex(cx, cy, r) {
  return Array.from({ length: 6 }, (_, i) => {
    const a = ((-90 + i * 60) * Math.PI) / 180;
    return [+(cx + r * Math.cos(a)).toFixed(2), +(cy + r * Math.sin(a)).toFixed(2)];
  });
}

const d = (arr) => `M${arr.map((p) => p.join(",")).join("L")}Z`;
const pts = (arr) => arr.map((p) => p.join(",")).join(" ");

function wrap(name, body, vb) {
  return `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="${vb}" fill="none">
  <title>${name}</title>
  <g fill="none" stroke="${F}" stroke-width="2.5" stroke-linejoin="miter" stroke-miterlimit="2.6">
${body}
  </g>
</svg>
`;
}

function poly(points, fill) {
  return `<polygon points="${pts(points)}" fill="${fill}"/>`;
}

function atX(a, b, x) {
  const t = (x - a[0]) / (b[0] - a[0]);
  return [x, +(a[1] + t * (b[1] - a[1])).toFixed(2)];
}

function atY(a, b, y) {
  const t = (y - a[1]) / (b[1] - a[1]);
  return [+(a[0] + t * (b[0] - a[0])).toFixed(2), y];
}

const sL = 40;
const sR = 108;
const foot = 316;
const bitH = 32;

function stem(top) {
  return poly(
    [
      [sL, top],
      [sR, top],
      [sR, foot],
      [sL, foot],
    ],
    F,
  );
}

function bit(y, len, fill) {
  const x = sR + len;
  const c = 8;
  return poly(
    [
      [sR, y],
      [x - c, y],
      [x, y + c],
      [x, y + bitH - c],
      [x - c, y + bitH],
      [sR, y + bitH],
    ],
    fill,
  );
}

function clipY(polyPts, y, above) {
  const outPts = [];
  for (let i = 0; i < polyPts.length; i++) {
    const a = polyPts[i];
    const b = polyPts[(i + 1) % polyPts.length];
    const aIn = above ? a[1] <= y + 0.05 : a[1] >= y - 0.05;
    if (aIn) outPts.push(a);
    if ((a[1] - y) * (b[1] - y) < 0) outPts.push(atY(a, b, y));
  }
  return outPts;
}

// ---------- 1 hex bow, open counter ----------
{
  const top = 32;
  const bot = 186;
  const shoulder = 178;
  const dx = 32;
  const dy = +(dx * Math.sqrt(3)).toFixed(2);
  const right = shoulder + dx;
  const bow = [
    [sR, top],
    [shoulder, top],
    [right, top + dy],
    [right, bot - dy],
    [shoulder, bot],
    [sR, bot],
  ];
  const hole = hex(162, 128, 32);
  const split = +(top + dy).toFixed(2);
  const body = [
    poly(clipY(bow, split, true), S),
    `<path fill-rule="evenodd" fill="${T}" d="${d(clipY(bow, split, false))}${d(hole)}"/>`,
    stem(top),
    bit(212, 52, T),
    bit(256, 86, S),
  ].join("\n");
  writeFileSync(
    `${out}/passage-mark-1-hex.svg`,
    wrap("Passage mark 1, hex bow", body, "0 0 280 348"),
  );
  console.log("1 split", split, "hole", pts(hole), "right", right, "dy", dy);
}

// ---------- 2 pointed bow, keyhole counter ----------
{
  const R = 78;
  const cx = 166;
  const cy = 108;
  const v = hex(cx, cy, R);
  const cap = v[0][1];
  const bow = [[sR, cap], v[0], v[1], v[2], v[3], [sR, v[3][1]]];
  const head = hex(176, 108, 28);
  const slotL = 162;
  const slotR = 190;
  const slotB = 156;
  const keyhole = [
    head[0],
    head[1],
    head[2],
    atX(head[2], head[3], slotR),
    [slotR, slotB],
    [slotL, slotB],
    atX(head[3], head[4], slotL),
    head[4],
    head[5],
  ];
  const split = v[1][1];
  const body = [
    poly(clipY(bow, split, true), S),
    `<path fill-rule="evenodd" fill="${T}" d="${d(clipY(bow, split, false))}${d(keyhole)}"/>`,
    stem(cap),
    bit(214, 78, S),
    bit(256, 46, T),
  ].join("\n");
  writeFileSync(
    `${out}/passage-mark-2-keyhole.svg`,
    wrap("Passage mark 2, keyhole bow", body, "0 0 300 348"),
  );
  console.log("2 bow", pts(bow));
  console.log("2 keyhole", pts(keyhole), "split", split);
}

// ---------- 3 block bow ----------
{
  const top = 36;
  const bot = 184;
  const right = 216;
  const ch = 40;
  const bow = [
    [sR, top],
    [right - ch, top],
    [right, top + ch],
    [right, bot - ch],
    [right - ch, bot],
    [sR, bot],
  ];
  const hole = [
    [136, 96],
    [172, 96],
    [188, 112],
    [188, 132],
    [172, 148],
    [136, 148],
  ];
  const ward = [
    [sR, 252],
    [198, 252],
    [198, 270],
    [166, 270],
    [166, 288],
    [sR, 288],
  ];
  const body = [
    poly(clipY(bow, top + ch, true), S),
    `<path fill-rule="evenodd" fill="${T}" d="${d(clipY(bow, top + ch, false))}${d(hole)}"/>`,
    stem(top),
    bit(208, 48, S),
    poly(ward, T),
  ].join("\n");
  writeFileSync(
    `${out}/passage-mark-3-block.svg`,
    wrap("Passage mark 3, block bow", body, "0 0 280 348"),
  );
}

// ---------- 4 crystal passage ----------
{
  const c = [160, 168];
  const outer = hex(c[0], c[1], 132);
  const mid = hex(c[0], c[1], 86);
  const head = hex(c[0], 154, 36);
  const slotL = 144;
  const slotR = 176;
  const slotB = 228;
  const keyhole = [
    head[0],
    head[1],
    head[2],
    atX(head[2], head[3], slotR),
    [slotR, slotB],
    [slotL, slotB],
    atX(head[3], head[4], slotL),
    head[4],
    head[5],
  ];
  const center = c;
  const facets = [
    poly([outer[5], outer[0], outer[1], center], S),
    poly([outer[1], outer[2], outer[3], center], T),
    poly([outer[3], outer[4], outer[5], center], F),
    poly([mid[5], mid[0], mid[1], center], S),
    poly([mid[1], mid[2], mid[3], center], T),
    poly([mid[3], mid[4], mid[5], center], F),
  ];
  const body = `<defs><mask id="door"><rect width="320" height="340" fill="#fff"/><polygon points="${pts(keyhole)}" fill="#000"/></mask></defs>
<g mask="url(#door)">
${facets.join("\n")}
</g>
<polygon points="${pts(keyhole)}" fill="none"/>`;
  writeFileSync(
    `${out}/passage-mark-4-passage.svg`,
    wrap("Passage mark 4, passage", body, "0 0 320 340"),
  );
  console.log("4 outer", pts(outer));
  console.log("4 keyhole", pts(keyhole));
}

console.log("ok");
