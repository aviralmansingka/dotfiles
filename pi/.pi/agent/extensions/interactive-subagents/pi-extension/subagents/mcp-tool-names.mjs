import { createHash } from "node:crypto";
import { existsSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

export const MCP_PROXY_TOOL = "mcp";
export const MCP_NAMESPACE_PREFIX = "mcp__";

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

export function isMcpAdapterEnabled(agentDir) {
	const settings = readJson(join(agentDir, "settings.json"));
	const packages = Array.isArray(settings?.packages) ? settings.packages : [];
	return packages.some((entry) => {
		const source = typeof entry === "string" ? entry : entry?.source;
		return typeof source === "string" && /(^|[:/])pi-mcp-adapter(@[^/]*)?$/.test(source);
	});
}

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

export function mcpAdapterToolNames({ adapterEnabled, serverNames }) {
	if (!adapterEnabled) return new Set();
	const names = new Set([MCP_PROXY_TOOL]);
	for (const server of serverNames) names.add(namespaceProxyName(server));
	return names;
}
