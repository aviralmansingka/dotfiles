import type { AssistantMessage } from "@earendil-works/pi-roam/v1/web";

type Usage = Pick<AssistantMessage["usage"], "input" | "output" | "cacheRead" | "cacheWrite" | "totalTokens" | "cost">;
export type Ledger = { models: Record<string, Usage>; tools: Record<string, Usage> };

export function summarize({ models, tools }: Ledger) {
  const totals = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, tokens: 0 };
  const rows = [];
  for (const [kind, bucket] of Object.entries({ Model: models, Tool: tools })) {
    for (const [name, usage] of Object.entries(bucket)) {
      const { input, output, cacheRead, cacheWrite } = usage;
      const tokens = usage.totalTokens ?? input + output + cacheRead + cacheWrite;
      totals.input += input;
      totals.output += output;
      totals.cacheRead += cacheRead;
      totals.cacheWrite += cacheWrite;
      totals.tokens += tokens;
      rows.push({ kind, name, tokens, cost: usage.cost.total });
    }
  }
  return { ...totals, rows: rows.sort((a, b) => b.cost - a.cost) };
}
