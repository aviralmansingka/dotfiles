import { createServer } from "node:http";
import { appendFileSync } from "node:fs";

export default async function (pi: any) {
	const server = createServer(async (req, res) => {
		let body = "";
		for await (const chunk of req) body += chunk;
		const { messages } = JSON.parse(body);
		const last = messages.at(-1);
		const text = typeof last.content === "string" ? last.content : last.content.map((part: any) => part.text ?? "").join("");
		if (process.env.PROMPT_LOG) appendFileSync(process.env.PROMPT_LOG, `${last.role}: ${JSON.stringify(text)}\n`);
		res.writeHead(200, { "content-type": "text/event-stream" });
		const send = (delta: any, finish_reason: any = null) =>
			res.write(`data: ${JSON.stringify({ id: "1", object: "chat.completion.chunk", model: "mock", choices: [{ index: 0, delta, finish_reason }] })}\n\n`);
		if (last.role === "user" && text.includes("ask me")) {
			await new Promise((resolve) => setTimeout(resolve, 3500));
			const args = { question: "Which colour?", options: [{ label: "Red" }, { label: "Green" }, { label: "Blue" }] };
			send({ role: "assistant", tool_calls: [{ index: 0, id: "call_1", type: "function", function: { name: "ask_user_question", arguments: JSON.stringify(args) } }] });
			send({}, "tool_calls");
		} else {
			send({ role: "assistant", content: last.role === "tool" ? "Thanks, I have your answer." : `Received:\n\n\`\`\`\n${text}\n\`\`\`` });
			send({}, "stop");
		}
		res.end("data: [DONE]\n\n");
	});
	await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
	server.unref();
	pi.registerProvider("mock", {
		name: "Mock",
		baseUrl: `http://127.0.0.1:${(server.address() as any).port}/v1`,
		apiKey: "none",
		api: "openai-completions",
		models: [{ type: "chat", id: "mock", name: "Mock", reasoning: false, input: ["text"], cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 }, contextWindow: 128000, maxTokens: 4096 }],
	});
}
