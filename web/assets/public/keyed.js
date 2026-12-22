// Keyed lists (SPEC-0013): what changes between one drawing of a list and the next, so the
// list can be updated in place instead of being rebuilt. Pure (no page in it), so the unit
// tests run it under Node; flip.js puts it on the page.

// The plan for going from the keys `prev` to the keys `next` (each a list of unique keys):
//   removed  keys in prev and not in next
//   added    keys in next and not in prev
//   stay     keys in both that keep their place relative to each other: the longest run of
//            them already in order, which need not be touched
//   moved    keys in both that must be moved in the document to reach next's order
//   same     true when nothing at all changes
// `pinned` (a key, optional) is kept among those that stay when that is possible without
// moving more nodes, so the element holding the keyboard's focus is left where it is.
export function planOrder(prev, next, pinned = null) {
  const nextSet = new Set(next);
  const prevIndex = new Map(prev.map((k, i) => [k, i]));
  const removed = prev.filter((k) => !nextSet.has(k));
  const added = next.filter((k) => !prevIndex.has(k));
  const kept = next.filter((k) => prevIndex.has(k));
  const keep = longestInOrder(kept.map((k) => prevIndex.get(k)), pinned != null && prevIndex.has(pinned) ? prevIndex.get(pinned) : null);
  const stay = new Set(keep.map((i) => prev[i]));
  const moved = kept.filter((k) => !stay.has(k));
  const same = !removed.length && !added.length && !moved.length && prev.length === next.length;
  return { removed, added, stay: [...stay], moved, same };
}

// The longest increasing subsequence of `seq` (distinct numbers), as its values. Where there
// are several of the same length, one that holds `prefer` when one does.
export function longestInOrder(seq, prefer = null) {
  const n = seq.length;
  if (!n) return [];
  // len[i]: the longest run ending at i; back[i]: the one before it. O(n²) is plenty for a
  // list of sessions and keeps the tie-breaking plain.
  const len = new Array(n).fill(1), back = new Array(n).fill(-1);
  const has = new Array(n).fill(false); // the run ending at i holds `prefer`
  for (let i = 0; i < n; i++) {
    has[i] = seq[i] === prefer;
    for (let j = 0; j < i; j++) {
      if (seq[j] >= seq[i]) continue;
      const l = len[j] + 1, h = has[j] || seq[i] === prefer;
      if (l > len[i] || (l === len[i] && h && !has[i])) { len[i] = l; back[i] = j; has[i] = h; }
    }
  }
  let best = 0;
  for (let i = 1; i < n; i++) if (len[i] > len[best] || (len[i] === len[best] && has[i] && !has[best])) best = i;
  const out = [];
  for (let i = best; i >= 0; i = back[i]) out.push(seq[i]);
  return out.reverse();
}

// Whether two plain values (strings, numbers, booleans, null, arrays and plain objects of
// them) are the same, deeply.
export function same(a, b) {
  if (a === b) return true;
  if (typeof a !== 'object' || typeof b !== 'object' || !a || !b) return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  const ka = Object.keys(a), kb = Object.keys(b);
  if (ka.length !== kb.length) return false;
  return ka.every((k) => same(a[k], b[k]));
}

// The fields of `next` that differ from `prev` (all of them when there is no prev).
export function changedFields(prev, next) {
  if (!prev) return Object.keys(next);
  return Object.keys(next).filter((k) => !same(prev[k], next[k]));
}
