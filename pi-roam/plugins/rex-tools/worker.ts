import { agentTool, arr, bool, defineFacet, int, obj, opt, str } from "@earendil-works/pi-roam/v1";
import { answered, type CodeModeTool, switchedTools, switchesTools } from "@earendil-works/pi-roam/v1/worker/harness";
import { names, RexTools, seed } from "./contract.ts";

type Name = (typeof names)[number];
const index = opt(int({ min: 0 }));
const tools: Record<Name, [string, object]> = {
	web_search: ["Search with Tavily. Give a query or exact phrases. Use site for a single domain.", obj({
		query: opt(str()), exactPhrases: opt(arr(str())), excludeTerms: opt(arr(str())), site: opt(str()),
		count: opt(int({ min: 1, max: 10 })),
	})],
	web_fetch: ["Extract text from an HTTP(S) page or PDF. No external reader fallback.", obj({ url: str() })],
	python: ["Run Python with uv in the session folder. Returns stdout, stderr and exit code.", obj({
		code: str({ min: 1 }), timeoutMs: opt(int({ min: 1000, max: 600000 })),
	})],
	chrome_launch: ["Start Chrome with the agent profile or list current tabs and their indices.", obj({
		headless: opt(bool()), url: opt(str()),
	})],
	chrome_eval: ["Evaluate JavaScript in a tab. Awaits promises. Default index: 0.", obj({ expression: str(), index })],
	chrome_screenshot: ["Save a PNG of a tab. Use read on the returned path to see it.", obj({
		path: opt(str()), fullPage: opt(bool()), index,
	})],
};

function tool(name: Name): CodeModeTool {
	const [description, parameters] = tools[name];
	const python = name === "python";
	return {
		name: agentTool(RexTools.name, name), description, parameters,
		structuredOutputSchema: python ? obj({ stdout: str(), stderr: str(), exitCode: int() }) : str(),
		async execute(args, { env }, context) {
			if (!env) throw new Error("Rex tools require a session machine.");
			const { code, timeoutMs = 120000 } = args as { code: string; timeoutMs?: number };
			const command = python
				? ["uv", "run", "python", "-c", code]
				: ["sh", "-c", 'exec node "$HOME/dotfiles/pi-roam/plugins/rex-tools/run.mjs" "$@"', "rex", name, JSON.stringify(args)];
			let stdout = "";
			let stderr = "";
			const result = await env.exec(command, {
				timeout: python ? timeoutMs / 1000 : 90,
				onOutput(text, _, { stream }) {
					if (stream === "stdout") stdout = append(stdout, text);
					else stderr = append(stderr, text);
				},
			}, context);
			if (!result.ok) throw result.error;
			const { exitCode } = result.value;
			if (python) return answered({ stdout, stderr, exitCode });
			if (exitCode) throw new Error(stderr || `${name} failed (${exitCode})`);
			return answered(stdout);
		},
	};
}

function append(previous: string, chunk: string) {
	const limit = 256 * 1024;
	if (previous.length > limit) return previous;
	const next = previous + chunk;
	return next.length > limit ? `${next.slice(0, limit)}\n[truncated]` : next;
}

export default defineFacet((_, self) => {
	switchedTools(self, RexTools, names.map(tool));
	switchesTools(self, RexTools, { names, seed, description: "Rex: web search, web fetch, Python and Chrome." });
});
