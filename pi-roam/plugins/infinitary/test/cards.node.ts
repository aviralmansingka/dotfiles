// What the page's cases do on their server: a session's agent brings the captain a card, and what became of it.
import {
	BACKGROUND_CONTEXT as context,
	type PersonId,
	type RequestId,
	sessionOf,
	type WorkspaceId,
} from "@earendil-works/pi-roam/v1";
import { makeWorkspace, RequestOutcomeOf, Things } from "@earendil-works/pi-roam/v1/server";
import { SessionWorkspace } from "@earendil-works/pi-roam/v1/sessions";
import { agentAsks, caseServer } from "@earendil-works/pi-roam/v1/testing";
import { Card, type CardInput } from "../contract.ts";

/** Has the main agent of a new session in `workspace`, made by `person`, bring the captain `cards`, in order. */
export async function bringCards(
	workspace: WorkspaceId,
	person: PersonId,
	cards: readonly CardInput[],
): Promise<readonly RequestId[]> {
	const { host } = caseServer();
	const session = await host.root(async (ctx) => {
		const made = await makeWorkspace(
			await ctx.get(Things, {}),
			SessionWorkspace,
			{ workspace, name: "First mate", input: {}, by: { kind: "person", person } },
			ctx,
		);
		return sessionOf(made.workspace);
	}, context);
	const requests: RequestId[] = [];
	for (const input of cards) requests.push(await agentAsks(host, session, Card, { input, why: "" }, context));
	return requests;
}

/** How `request` stands: open, or its settled outcome. */
export async function outcomeOf(request: RequestId): Promise<{ readonly kind: string; readonly result?: unknown }> {
	return await caseServer().host.root(
		async (ctx) => (await ctx.get(RequestOutcomeOf, { request })).outcome.value,
		context,
	);
}
