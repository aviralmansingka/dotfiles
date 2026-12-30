import assert from "node:assert/strict";
import test from "node:test";
import { run } from "../run.mjs";

test("Rex uses the existing Pi tools without sending credentials or private URLs to other readers", async t => {
	process.env.TAVILY_API_KEY = "test-only";
	const fetch = t.mock.method(globalThis, "fetch", async (url, options) => {
		if (url === "https://api.tavily.com/search") {
			assert.equal(options.headers.Authorization, "Bearer test-only");
			return new Response("test-only", { status: 403 });
		}
		if (url.endsWith("/json/version")) return Response.json({});
		if (url.endsWith("/json/list")) return Response.json([{ type: "page", title: "Example" }]);
		if (url.endsWith("/private")) return new Response("", { status: 403 });
		return new Response("test article");
	});
	await assert.rejects(run("web_search", { query: "example" }), { message: "Tavily API 403" });
	assert.match(await run("chrome_launch", {}), /0  Example/);
	assert.match(await run("web_fetch", { url: "https://example.org/" }), /test article/);
	await assert.rejects(run("web_fetch", { url: "https://example.org/private" }));
	await assert.rejects(run("chrome_launch", { url: "--flag" }));
	assert.equal(fetch.mock.calls.length, 5);
});
