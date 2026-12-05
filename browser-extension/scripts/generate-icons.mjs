#!/usr/bin/env node
// Generates the extension's toolbar/manifest PNGs from the Redline gauge
// (macos/Sources/RedlineMenuBar/Resources/AppIcon.svg). Run from
// browser-extension/: `node scripts/generate-icons.mjs`. Requires rsvg-convert
// (librsvg; `brew install librsvg`). Outputs public/icon/{16,32,48,128}.png,
// which WXT picks up for `icons` and `action.default_icon`.
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const out = join(root, "public", "icon");

// Same 1024 geometry as AppIcon.svg: dial centre (512, 650), radius 310,
// track 155°→25°, redline 48°→25°, needle at 55°. The drop shadow is dropped
// (it muddies transparent toolbar PNGs) and the tile fills more of the canvas.
// Small sizes thicken the strokes and drop the notches, which only blur at
// 16–32 px, and scale the dial up so it reads at toolbar size.
function gauge(small) {
  const stroke = small ? 96 : 68;
  const notches = small
    ? ""
    : `<g stroke="#111114" stroke-width="18" stroke-linecap="round" opacity=".75">
    <path d="M276.9 485.4 L239.2 459"/><path d="M390.7 389.9 L371.3 348.2"/>
    <path d="M633.3 389.9 L652.7 348.2"/><path d="M747.1 485.4 L784.8 459"/></g>`;
  const needle = small
    ? `<path d="M477.6 625.9 L656.5 443.6 L546.4 674.1 Z" fill="#f7f7f8"/>` // wider base, same 55° axis
    : `<path d="M487.4 632.8 L656.5 443.6 L536.6 667.2 Z" fill="#f7f7f8"/>`;
  const inset = small ? 16 : 40;
  return `<svg xmlns="http://www.w3.org/2000/svg" width="1024" height="1024" viewBox="0 0 1024 1024">
  <defs><linearGradient id="bg" x1="0" y1="0" x2="1" y2="1">
    <stop offset="0" stop-color="#29292d"/><stop offset="1" stop-color="#111114"/>
  </linearGradient></defs>
  <rect x="${inset}" y="${inset}" width="${1024 - 2 * inset}" height="${1024 - 2 * inset}" rx="${small ? 230 : 212}" fill="url(#bg)"/>
  <g${small ? ' transform="translate(512 512) scale(1.24) translate(-512 -508)"' : ""}>
  <path d="M231 519 A310 310 0 0 1 793 519" fill="none" stroke="#f7f7f8" stroke-width="${stroke}" stroke-linecap="round" opacity=".95"/>
  <path d="M719.4 419.6 A310 310 0 0 1 793 519" fill="none" stroke="#ef3f45" stroke-width="${stroke}" stroke-linecap="round"/>
  ${notches}
  ${needle}
  <circle cx="512" cy="650" r="${small ? 74 : 62}" fill="#f7f7f8"/>
  <circle cx="512" cy="650" r="${small ? 32 : 26}" fill="#ef3f45"/>
  </g>
</svg>`;
}

mkdirSync(out, { recursive: true });
const work = mkdtempSync(join(tmpdir(), "redline-icons-"));
try {
  for (const small of [true, false])
    writeFileSync(
      join(work, `${small ? "small" : "detail"}.svg`),
      gauge(small),
    );
  for (const size of [16, 32, 48, 128]) {
    const source = join(work, size <= 32 ? "small.svg" : "detail.svg");
    execFileSync("rsvg-convert", [
      "-w",
      String(size),
      "-h",
      String(size),
      "-o",
      join(out, `${size}.png`),
      source,
    ]);
    console.log(`public/icon/${size}.png`);
  }
} finally {
  rmSync(work, { recursive: true, force: true });
}
