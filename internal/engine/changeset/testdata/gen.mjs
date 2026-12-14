// Writes fixtures.json: change sets made and combined by CodeMirror's own
// @codemirror/state, which the Go package's tests replay.
//
// Run from the repository root:
//
//	node internal/engine/changeset/testdata/gen.mjs
import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const lib = new URL("../../../../web/node_modules/@codemirror/state/dist/index.js", import.meta.url);
const { ChangeSet, Text } = await import(lib.href);

// mulberry32: a small seeded PRNG, so the fixtures are the same on every run.
function prng(seed) {
  return () => {
    seed |= 0;
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
const rand = prng(1048);
const int = (n) => Math.floor(rand() * n);

// Code points, not UTF-16 units, so astral characters are never split.
const alphabet = ["a", "b", "c", "x", " ", "\n", "\n", "é", "中", "😀", "𝒳", "-"];
function text(maxLen) {
  let s = "";
  for (let n = int(maxLen + 1); n > 0; n--) s += alphabet[int(alphabet.length)];
  return s;
}

// Positions (UTF-16) where a code point starts, plus the end.
function boundaries(s) {
  const out = [0];
  let pos = 0;
  for (const ch of s) {
    pos += ch.length;
    out.push(pos);
  }
  return out;
}
const pick = (arr) => arr[int(arr.length)];

function specs(doc) {
  const b = boundaries(doc);
  const out = [];
  for (let n = int(5); n > 0; n--) {
    let from = pick(b), to = pick(b);
    if (from > to) [from, to] = [to, from];
    if (rand() < 0.4) to = from; // pure insertion
    const insert = rand() < 0.25 ? "" : text(6);
    out.push({ from, to, insert });
  }
  if (rand() < 0.6) out.sort((x, y) => x.from - y.from || x.to - y.to);
  return out;
}

const docOf = (s) => Text.of(s.split("\n"));
const strOf = (t) => t.toString();

const cases = [];
for (let i = 0; i < 220; i++) {
  const doc = i < 3 ? "" : text(i % 7 == 0 ? 60 : 20);
  const tdoc = docOf(doc);
  let a, aSpecs = null;
  if (i % 4 == 3) {
    // A made by composing two or three sets, for section shapes `of` alone
    // does not make.
    a = ChangeSet.of(specs(doc), tdoc.length);
    for (let k = 1 + int(2); k > 0; k--) {
      const cur = strOf(a.apply(tdoc));
      a = a.compose(ChangeSet.of(specs(cur), docOf(cur).length));
    }
  } else {
    aSpecs = specs(doc);
    a = ChangeSet.of(aSpecs, tdoc.length);
  }
  const b = ChangeSet.of(specs(doc), tdoc.length);
  const applied = a.apply(tdoc);
  const bPrime = ChangeSet.of(specs(strOf(applied)), applied.length);
  const composed = a.compose(bPrime);

  const mapPos = [];
  const bs = boundaries(doc);
  for (let k = 0; k < 4; k++) {
    const pos = pick(bs), assoc = rand() < 0.5 ? -1 : 1;
    mapPos.push({ pos, assoc, result: a.mapPos(pos, assoc) });
  }
  const ranges = [];
  a.iterChangedRanges((fromA, toA, fromB, toB) => ranges.push([fromA, toA, fromB, toB]));

  cases.push({
    doc,
    aSpecs,
    a: a.toJSON(),
    aLength: a.length,
    aNewLength: a.newLength,
    aEmpty: a.empty,
    applied: strOf(applied),
    b: b.toJSON(),
    bPrime: bPrime.toJSON(),
    composed: composed.toJSON(),
    composedApplied: strOf(composed.apply(tdoc)),
    mapAfter: a.map(b).toJSON(),
    mapBefore: a.map(b, true).toJSON(),
    bMapAfter: b.map(a).toJSON(),
    inverted: a.invert(tdoc).toJSON(),
    mapPos,
    ranges,
  });
}

const out = fileURLToPath(new URL("fixtures.json", import.meta.url));
writeFileSync(out, JSON.stringify({ library: "@codemirror/state 6.7.6", cases }, null, 1) + "\n");
console.log(`wrote ${cases.length} cases to ${out}`);
