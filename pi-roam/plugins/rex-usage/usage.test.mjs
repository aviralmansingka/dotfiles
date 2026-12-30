import assert from "node:assert/strict";
import test from "node:test";
import { summarize } from "./usage.ts";

test("count cache tokens once and separate tools from models with the same name", () => {
  const entry = { input: 2, output: 3, cacheRead: 4, cacheWrite: 1, cost: { total: 1 } };
  assert.deepEqual(summarize({ models: { x: entry }, tools: { x: { ...entry, totalTokens: 12, cost: { total: 2 } } } }), {
    input: 4, output: 6, cacheRead: 8, cacheWrite: 2, tokens: 22,
    rows: [{ kind: "Tool", name: "x", tokens: 12, cost: 2 }, { kind: "Model", name: "x", tokens: 10, cost: 1 }],
  });
});
