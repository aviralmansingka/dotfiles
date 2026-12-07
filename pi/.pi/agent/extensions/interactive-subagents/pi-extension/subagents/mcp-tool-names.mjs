// Tool names pi-mcp-adapter registers, derived from its config the way the
// adapter itself derives them. Shared by the subagent spawn gate in index.ts
// (findUnknownProfileTools, against the host's live config) and the
// bundled-profile test (against the repository's settings.json and
// mcp.json.example), so a profile `tools:` entry such as `mcp` or
// `mcp__<server>` resolves by one rule in both places.
//
// The adapter (npm:pi-mcp-adapter 7.0.1) registers:
//   - `mcp`, the single proxy tool (index.ts registerProxyTool, name: "mcp");
//   - `mcp__<formatServerNamespace(server)>`, one namespace proxy per enabled
//     server in its config (namespace-tools.ts namespaceProxyCandidate,
//     mcp-references.ts namespaceProxyName). Whether a given proxy is live at
//     any instant also depends on the server's metadata cache, failure backoff
//     and directTools mode; the configured server list is the stable part.
import { createHash } from "node:crypto";
import { existsSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

export const MCP_PROXY_TOOL = "mcp";
export const MCP_NAMESPACE_PREFIX = "mcp__";

// pi-mcp-adapter types.ts: ENCODED_SERVER_NAMESPACE_MARKER and
// MAX_SERVER_NAMESPACE_LENGTH (64-char provider limit minus `mcp__`).
const ENCODED_SERVER_NAMESPACE_MARKER = "_mcpns_";
const MAX_SERVER_NAMESPACE_LENGTH = 59;

function encodeServerNamespace(name) {
	return Array.from(name, (character) => {
		if (character === "_") return "__";
		return /^[A-Za-z0-9]$/.test(character)
			? character
			: `_${character.codePointAt(0).toString(16)}_`;
	}).join("");
}

/** Port of pi-mcp-adapter types.ts formatServerNamespace. */
export function formatServerNamespace(serverName) {
	const normalized = serverName.replace(/-/g, "_");
	const safe =
		/^[A-Za-z0-9_]*$/.test(normalized) &&
		!normalized.startsWith(ENCODED_SERVER_NAMESPACE_MARKER);
	const body = safe ? normalized : encodeServerNamespace(normalized);
	const namespace = safe ? body : `${ENCODED_SERVER_NAMESPACE_MARKER}${body}`;
	if (namespace.length <= MAX_SERVER_NAMESPACE_LENGTH) return namespace;
	const digest = createHash("sha256").update(namespace, "utf8").digest("hex").slice(0, 16);
	const hashPrefix = `${ENCODED_SERVER_NAMESPACE_MARKER}_h_`;
	const head = body.slice(
		0,
		MAX_SERVER_NAMESPACE_LENGTH - hashPrefix.length - digest.length - 1,
	);
	return `${hashPrefix}${head}_${digest}`;
}

/** Port of pi-mcp-adapter mcp-references.ts namespaceProxyName. */
export function namespaceProxyName(serverName) {
	return `${MCP_NAMESPACE_PREFIX}${formatServerNamespace(serverName)}`;
}

function readJson(path) {
	try {
		return JSON.parse(readFileSync(path, "utf8"));
	} catch {
		return undefined;
	}
}

/** Whether an agent dir's settings.json loads pi-mcp-adapter as a package
 *  (`"npm:pi-mcp-adapter"`, optionally versioned, or `{ source: ... }`). */
export function isMcpAdapterEnabled(agentDir) {
	const settings = readJson(join(agentDir, "settings.json"));
	const packages = Array.isArray(settings?.packages) ? settings.packages : [];
	return packages.some((entry) => {
		const source = typeof entry === "string" ? entry : entry?.source;
		return typeof source === "string" && /(^|[:/])pi-mcp-adapter(@[^/]*)?$/.test(source);
	});
}

/** Enabled server names in the given MCP config files' `mcpServers` maps.
 *  Missing or unreadable files contribute nothing; a server whose definition
 *  is `disabled: true` registers no proxy (adapter isServerDisabled). */
export function configuredMcpServerNames(configPaths) {
	const names = new Set();
	for (const path of configPaths) {
		if (!existsSync(path)) continue;
		const servers = readJson(path)?.mcpServers;
		if (!servers || typeof servers !== "object") continue;
		for (const [name, definition] of Object.entries(servers)) {
			if (definition?.disabled === true) continue;
			names.add(name);
		}
	}
	return names;
}

/** The config files the adapter reads servers from on a host: the agent
 *  dir's adapter config and Pi MCP config, the user-global standard MCP and
 *  .agents configs, and the project configs under `cwd` (pi-mcp-adapter
 *  config.ts discovery sources). */
export function liveMcpConfigPaths(agentDir, cwd = process.cwd(), home = homedir()) {
	return [
		join(agentDir, "mcp-adapter.json"),
		join(agentDir, "mcp.json"),
		join(home, ".config", "mcp", "mcp.json"),
		join(home, ".agents", "mcp.json"),
		join(home, ".agents", "mcp", "mcp.json"),
		join(cwd, ".mcp.json"),
		join(cwd, ".pi", "mcp.json"),
		join(cwd, ".pi", "mcp-adapter.json"),
	];
}

/** Every tool name the adapter can register for these servers: `mcp` plus
 *  one `mcp__<server>` namespace proxy each. Empty when the adapter is not
 *  loaded. */
export function mcpAdapterToolNames({ adapterEnabled, serverNames }) {
	if (!adapterEnabled) return new Set();
	const names = new Set([MCP_PROXY_TOOL]);
	for (const server of serverNames) names.add(namespaceProxyName(server));
	return names;
}
