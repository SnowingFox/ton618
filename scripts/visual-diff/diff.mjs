import fs from "node:fs";
import path from "node:path";
import { PNG } from "pngjs";
import pixelmatch from "pixelmatch";

const before = process.env.VISUAL_BASELINE ?? "renders/button-reuse/baseline";
const after = process.env.VISUAL_AFTER ?? "renders/button-reuse/after";
const output = process.env.VISUAL_DIFF_OUTPUT ?? "renders/button-reuse/diffs";
fs.mkdirSync(output, { recursive: true });
const rows = [];

for (const file of fs.readdirSync(before).filter((entry) => entry.endsWith(".png")).sort()) {
  const baseline = PNG.sync.read(fs.readFileSync(path.join(before, file)));
  const current = PNG.sync.read(fs.readFileSync(path.join(after, file)));
  if (baseline.width !== current.width || baseline.height !== current.height) {
    throw new Error(`${file} has different dimensions`);
  }
  const diff = new PNG({ width: baseline.width, height: baseline.height });
  const changed = pixelmatch(
    baseline.data,
    current.data,
    diff.data,
    baseline.width,
    baseline.height,
    { threshold: 0.1, includeAA: false },
  );
  const total = baseline.width * baseline.height;
  const row = { file, changed, total, percent: (changed / total) * 100 };
  rows.push(row);
  if (!changed) continue;

  const stem = file.replace(/\.png$/, "");
  fs.writeFileSync(path.join(output, `${stem}-diff.png`), PNG.sync.write(diff));
  let minX = baseline.width;
  let minY = baseline.height;
  let maxX = -1;
  let maxY = -1;
  for (let y = 0; y < baseline.height; y += 1) {
    for (let x = 0; x < baseline.width; x += 1) {
      if (!diff.data[(y * baseline.width + x) * 4 + 3]) continue;
      minX = Math.min(minX, x);
      minY = Math.min(minY, y);
      maxX = Math.max(maxX, x);
      maxY = Math.max(maxY, y);
    }
  }
  const pad = 8;
  minX = Math.max(0, minX - pad);
  minY = Math.max(0, minY - pad);
  maxX = Math.min(baseline.width - 1, maxX + pad);
  maxY = Math.min(baseline.height - 1, maxY + pad);
  row.crop = [minX, minY, maxX + 1, maxY + 1];
  const crop = new PNG({ width: maxX - minX + 1, height: maxY - minY + 1 });
  PNG.bitblt(current, crop, minX, minY, crop.width, crop.height, 0, 0);
  fs.writeFileSync(path.join(output, `${stem}-crop.png`), PNG.sync.write(crop));
}

fs.writeFileSync(path.join(output, "diff-table.json"), `${JSON.stringify(rows, null, 2)}\n`);
console.table(rows.map(({ file, percent, changed }) => ({ file, percent: percent.toFixed(4), changed })));
