// Line diff for the save-conflict view (SPEC-0011). Pure: runs under Node too.
//
// Common lines at both ends are taken off first, then the middle is diffed by longest common
// subsequence. A middle too big to diff cheaply is shown as all removed then all added,
// which is still correct, only less precise.

const MAX_CELLS = 4_000_000;

// [{ t: ' ' | '-' | '+', s }] turning a into b.
export function diffLines(a, b) {
  const A = a.split('\n'), B = b.split('\n');
  let pre = 0;
  while (pre < A.length && pre < B.length && A[pre] === B[pre]) pre++;
  let suf = 0;
  while (suf < A.length - pre && suf < B.length - pre && A[A.length - 1 - suf] === B[B.length - 1 - suf]) suf++;
  const out = A.slice(0, pre).map((s) => ({ t: ' ', s }));
  const a1 = A.slice(pre, A.length - suf), b1 = B.slice(pre, B.length - suf);
  if ((a1.length + 1) * (b1.length + 1) > MAX_CELLS) {
    for (const s of a1) out.push({ t: '-', s });
    for (const s of b1) out.push({ t: '+', s });
  } else {
    const n = a1.length, m = b1.length;
    const w = m + 1;
    const L = new Uint32Array((n + 1) * w);
    for (let i = n - 1; i >= 0; i--) {
      for (let j = m - 1; j >= 0; j--) {
        L[i * w + j] = a1[i] === b1[j] ? L[(i + 1) * w + j + 1] + 1 : Math.max(L[(i + 1) * w + j], L[i * w + j + 1]);
      }
    }
    let i = 0, j = 0;
    while (i < n && j < m) {
      if (a1[i] === b1[j]) { out.push({ t: ' ', s: a1[i] }); i++; j++; }
      else if (L[(i + 1) * w + j] >= L[i * w + j + 1]) out.push({ t: '-', s: a1[i++] });
      else out.push({ t: '+', s: b1[j++] });
    }
    while (i < n) out.push({ t: '-', s: a1[i++] });
    while (j < m) out.push({ t: '+', s: b1[j++] });
  }
  for (const s of A.slice(A.length - suf)) out.push({ t: ' ', s });
  return out;
}

// Changed lines with `context` unchanged lines around each change; long unchanged stretches
// become one { t: '…', n } entry saying how many lines were skipped.
export function hunks(ops, context = 3) {
  const keep = new Uint8Array(ops.length);
  ops.forEach((o, k) => {
    if (o.t === ' ') return;
    for (let x = Math.max(0, k - context); x <= Math.min(ops.length - 1, k + context); x++) keep[x] = 1;
  });
  const out = [];
  let skipped = 0;
  ops.forEach((o, k) => {
    if (keep[k]) { if (skipped) out.push({ t: '…', n: skipped }); skipped = 0; out.push(o); } else skipped++;
  });
  if (skipped) out.push({ t: '…', n: skipped });
  return out;
}
