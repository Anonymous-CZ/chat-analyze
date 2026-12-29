export type Histogram = Record<number, number>;
export type Counts = {
  messages: number;
  kinds: Record<string, number>;
  text: Histogram | null;
  voice: Histogram | null;
};
export type Identity = {
  source: string;
  account: string;
  sender: string;
  name: string;
  self: boolean;
};
export type Member = Counts & Identity;
export type TypeStats = { all: Counts; members: Member[] };

export function memberKey(m: Identity) {
  return JSON.stringify([m.source, m.account, m.self, m.sender]);
}

export function histogram(counts: Counts, includeVoice: boolean) {
  const hist: Histogram = { ...counts.text };
  if (includeVoice) {
    for (const [length, n] of Object.entries(counts.voice ?? {}))
      hist[+length] = (hist[+length] ?? 0) + n;
  }
  return hist;
}

// 频数累加定位顺序统计量，不展开成逐条消息数组。
export function describe(hist: Histogram, threshold: number) {
  const lengths = Object.keys(hist).map(Number).sort((a, b) => a - b);
  let total = 0, sum = 0, short = 0, long = 0;
  const cumulative = lengths.map((n) => {
    total += hist[n];
    sum += hist[n] * n;
    if (n <= 5) short += hist[n];
    if (n >= threshold) long += hist[n];
    return total;
  });
  if (!total) return null;
  function at(index: number) {
    return lengths[cumulative.findIndex((count) => count > index)];
  }
  function percentile(p: number) {
    const rank = (total - 1) * p / 100;
    const left = at(Math.floor(rank));
    return left + (at(Math.ceil(rank)) - left) * (rank % 1);
  }
  return {
    total, mean: sum / total, max: lengths[lengths.length - 1], short, long,
    percentiles: [25, 50, 75, 90].map((p) => ({ p, length: percentile(p) })),
  };
}

export function bins(hist: Histogram, exact: boolean) {
  if (exact) return Array.from({ length: 25 }, (_, i) => ({
    label: String(i + 1), count: hist[i + 1] ?? 0,
  }));
  const limits = [5, 10, 15, 20, 25, 30, 50, 100, 200, Infinity];
  const groups = limits.map((end, i) => ({
    label: isFinite(end) ? ((limits[i - 1] ?? 0) + 1) + "–" + end : "201+",
    count: 0,
  }));
  for (const [n, count] of Object.entries(hist))
    groups[limits.findIndex((end) => +n <= end)].count += count;
  return groups;
}
