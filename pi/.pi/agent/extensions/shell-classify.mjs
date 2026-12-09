const HEREDOC_OPENER = /^<<-?\s*(['"]?)([A-Za-z_][A-Za-z0-9_-]*)\1/;

export function matchHeredocOpener(text, offset = 0) {
	const match = HEREDOC_OPENER.exec(text.slice(offset));
	if (!match) return undefined;
	return { tag: match[2], quote: match[1], length: match[0].length };
}

export function isHeredocTerminator(tag, line) {
	return line.trim() === tag;
}

export function createQuoteTracker(initialQuote = "") {
	let quote = initialQuote;
	let escaped = false;
	return {
		get state() {
			return quote;
		},
		step(char) {
			if (escaped) {
				escaped = false;
				return "escaped";
			}
			if (char === "\\") {
				if (quote === "'") return "literal";
				escaped = true;
				return "escape";
			}
			if (quote) {
				if (char === quote) {
					quote = "";
					return "close";
				}
				return "literal";
			}
			if (char === "'" || char === '"') {
				quote = char;
				return "open";
			}
			return "plain";
		},
	};
}

export function containsUnquoted(text, chars = ";|&") {
	const tracker = createQuoteTracker();
	for (const char of text) {
		if (tracker.step(char) === "plain" && chars.includes(char)) return true;
	}
	return false;
}

export function scanCommandContext(text, state = {}, start = 0) {
	const tracker = createQuoteTracker(state.quote);
	let parenDepth = state.parenDepth ?? 0;
	const events = [];
	let trailingEscape = false;
	for (let k = start; k < text.length; k++) {
		const char = text[k];
		const event = tracker.step(char);
		if (event === "escape") {
			if (k === text.length - 1 && !tracker.state) trailingEscape = true;
			k++;
			continue;
		}
		if (event !== "plain") continue;
		if (char === "(") {
			parenDepth++;
			continue;
		}
		if (char === ")") {
			parenDepth = Math.max(0, parenDepth - 1);
			continue;
		}
		if (char === "<" && text[k - 1] !== "<") {
			const opener = matchHeredocOpener(text, k);
			if (opener) {
				events.push({ type: "heredoc", index: k, tag: opener.tag, length: opener.length });
				k += opener.length - 1;
			}
			continue;
		}
		if (parenDepth > 0) continue;
		if (char === "&" && text[k + 1] === "&") {
			events.push({ type: "operator", index: k, op: "&&" });
			k++;
			continue;
		}
		if (char === "|") {
			if (text[k + 1] === "|") {
				events.push({ type: "operator", index: k, op: "||" });
				k++;
			} else {
				events.push({ type: "operator", index: k, op: "|" });
			}
		}
	}
	return { events, quote: tracker.state, parenDepth, trailingEscape };
}

export function scanQuoteClose(text, quote, from = 0) {
	const tracker = createQuoteTracker(quote);
	let i = from;
	while (i < text.length) {
		const event = tracker.step(text[i]);
		if (event === "escape") {
			i += 2;
			continue;
		}
		if (event === "close") {
			i++;
			return { closed: true, closeIndex: i, quote: tracker.state };
		}
		i++;
	}
	return { closed: false, closeIndex: text.length, quote: tracker.state };
}

export const PYTHON_INVOCATION =
	/^(?:[A-Za-z_]\w*=(?:"[^"\n]*"|'[^'\n]*'|[^\s]+)\s+)*(?:uv\s+run\s+)?python3?(?:\.\d+)?(?=\s|$)/;

export function wrapsInlinePython(command) {
	const source = command.replace(/^(?:\s*#[^\n]*\n)+/, "");
	const invocation = (source.split("\n", 1)[0] ?? "").trim();
	const beforeHeredoc = invocation.split("<<", 1)[0];
	if (containsUnquoted(beforeHeredoc)) return false;
	const invocationMatch = PYTHON_INVOCATION.exec(invocation);
	if (!invocationMatch) return false;
	const args = beforeHeredoc.slice(invocationMatch[0].length).trim().split(/\s+/).filter(Boolean);
	return args.includes("-") || args.includes("-c") || invocation.includes("<<");
}
