// Paths: pi/.pi/agent/extensions/interactive-subagents/agents/**
import assert from "node:assert/strict";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { parseAgentDefinition } from "./interactive-subagents/pi-extension/subagents/agent-definitions.mjs";

const agentsDir = join(dirname(fileURLToPath(import.meta.url)), "interactive-subagents", "agents");

const ROLE_LISTS = [
	{
		role: "child",
		autoExit: true,
		profiles: [
			"worker",
			"scout",
			"researcher",
			"research-orchestrator",
			"tuicr-review",
			"mission-worker",
		],
	},
	{
		role: "durable",
		autoExit: false,
		profiles: ["mission-captain", "mission-commander"],
	},
	{
		role: "teaching",
		autoExit: false,
		profiles: ["professor", "reviser"],
	},
];

function readProfile(name) {
	const file = join(agentsDir, `${name}.md`);
	if (!existsSync(file)) return null;
	return parseAgentDefinition(readFileSync(file, "utf8"), name);
}

function showAutoExit(value) {
	return value === undefined ? "no auto-exit line in the frontmatter" : `auto-exit: ${value}`;
}

for (const { role, autoExit, profiles } of ROLE_LISTS) {
	test(`${role}-role profiles set auto-exit: ${autoExit}`, () => {
		for (const name of profiles) {
			const definition = readProfile(name);
			assert.ok(
				definition,
				`the ${role} role lists ${name}, but interactive-subagents/agents/${name}.md does not exist`,
			);
			assert.equal(
				definition.autoExit,
				autoExit,
				`${name} is a ${role}-role profile: expected "auto-exit: ${autoExit}", got ${showAutoExit(definition.autoExit)}`,
			);
		}
	});
}

test("every shipped profile belongs to a role list", () => {
	const shipped = readdirSync(agentsDir)
		.filter((file) => file.endsWith(".md"))
		.map((file) => file.slice(0, -3))
		.sort();
	const named = ROLE_LISTS.flatMap(({ profiles }) => profiles).sort();
	assert.deepEqual(
		shipped.filter((name) => !named.includes(name)),
		[],
		"the role lists name no profile for these shipped agents",
	);
	assert.deepEqual(
		named,
		shipped,
		"the role lists and the shipped agent profiles disagree",
	);
});
