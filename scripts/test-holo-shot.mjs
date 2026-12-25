#!/usr/bin/env node
// Paths: scripts/holo-shot

import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const { toHTML } = require(fileURLToPath(new URL("./holo-shot", import.meta.url)));

const fill = "\x1b[48;2;69;133;136;38;2;255;255;255m";
const cap = "\x1b[38;2;69;133;136m";
for (const [left, right] of [["\u25d6", "\u25d7"], ["\ue0b6", "\ue0b4"]]) {
  const html = toHTML(`${cap}${left}${fill}@bo\x1b[0m${cap}${right}\x1b[0m\n`);
  assert.match(html, /<i class="cap l" style="--c:#458588"><\/i>/, `left cap ${escape(left)}`);
  assert.match(html, /<i class="cap r" style="--c:#458588"><\/i>/, `right cap ${escape(right)}`);
  assert.doesNotMatch(html, /[\u25d6\u25d7\ue0b4\ue0b6]/u, "a cap glyph reached the font");
}
console.log("ok holo-shot pill caps");

const link = toHTML("\x1b]8;;https://example.com\x1b\\docs\x1b]8;;\x1b\\ \x1b]8;;https://example.com\x07more\x1b]8;;\x07\n");
assert.doesNotMatch(link, /example\.com|\]8;/, "a hyperlink's address reached the picture");
assert.match(link, /docs/);
console.log("ok holo-shot hyperlinks");
