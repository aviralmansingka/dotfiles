import { defineFacet } from "@earendil-works/pi-roam/v1";
import { serveRequestTypes, thingServer } from "@earendil-works/pi-roam/v1/server";
import { Card, TaskKind } from "./contract.ts";
import { serveStore, type TaskField, TaskStore } from "./store.ts";

export default defineFacet((host, self) => {
	serveStore(host);
	serveRequestTypes(self, [Card]);
	thingServer(host, TaskKind, {
		implement: ({ thing, self }) => {
			const store = self.get(TaskStore, {});
			const read = () => self.liveQuery(store.rows.one, { task: thing }, { first: 1 });
			let row: ReturnType<typeof read> | undefined;
			const field = (name: TaskField) => () => {
				row ??= read();
				return self.derive([row], ([{ rows }]) => rows[0]?.[name] ?? "");
			};
			return {
				key: field("key"),
				project: field("project"),
				goal: field("goal"),
				status: field("status"),
				priority: field("priority"),
				rigor: field("rigor"),
				parent: field("parent"),
				branch: field("branch"),
				worktree: field("worktree"),
				crew: field("crew"),
				model: field("model"),
				repo: field("repo"),
				card: field("card"),
				update: (changes, ctx) => store.update({ ...changes, task: thing }, ctx),
			};
		},
		making: async ({ thing, input }, ctx) => {
			await (await ctx.get(TaskStore, {})).create({ ...input, task: thing }, ctx);
		},
		deleted: async (thing, ctx) => {
			await (await ctx.get(TaskStore, {})).clear({ task: thing }, ctx);
		},
	});
});
