import { existsSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";

export const HOMEBREW_JITI =
	"/opt/homebrew/lib/node_modules/@earendil-works/pi-coding-agent/node_modules/jiti/lib/jiti.cjs";
export const NVM_JITI =
	"/home/avirus/.nvm/versions/node/v22.22.3/lib/node_modules/@earendil-works/pi-coding-agent/node_modules/jiti/lib/jiti.cjs";

const BOOTSTRAP =
	"jiti not found; bootstrap it like the ci.yml pi-tests job: " +
	"npm install --prefix /tmp/jiti-root jiti@2 typebox@1.3.27 && " +
	"export JITI_PATH=/tmp/jiti-root/node_modules/jiti/lib/jiti.cjs NODE_PATH=/tmp/jiti-root/node_modules";

const jitiIn = (nodeModulesRoot) =>
	nodeModulesRoot ? join(nodeModulesRoot, "jiti/lib/jiti.cjs") : undefined;

const piInstallJiti = () => {
	const installRoot = join(homedir(), ".pi/agent/install");
	const versionFile = join(installRoot, "current-version");
	if (!existsSync(versionFile)) return undefined;
	const jiti = jitiIn(
		join(installRoot, "releases", readFileSync(versionFile, "utf8").trim(), "node_modules"),
	);
	return jiti && existsSync(jiti) ? jiti : undefined;
};

const nodeModulesRootOf = (jitiPath) => dirname(dirname(dirname(jitiPath)));

export function resolveJiti({ extraFallbacks = [] } = {}) {
	const explicit = process.env.JITI_PATH;
	if (explicit) {
		if (!existsSync(explicit)) {
			throw new Error(`JITI_PATH is set but does not exist: ${explicit}. ${BOOTSTRAP}`);
		}
		return { jitiPath: explicit, nodePath: nodeModulesRootOf(explicit) };
	}
	const candidates = [
		...(process.env.NODE_PATH || "").split(":").filter(Boolean).map(jitiIn),
		...extraFallbacks,
		piInstallJiti(),
	].filter(Boolean);
	const jitiPath = candidates.find((candidate) => existsSync(candidate));
	if (!jitiPath) throw new Error(BOOTSTRAP);
	return { jitiPath, nodePath: nodeModulesRootOf(jitiPath) };
}

export function jitiEnv(options) {
	const { jitiPath, nodePath } = resolveJiti(options);
	return { JITI_PATH: jitiPath, NODE_PATH: nodePath };
}
