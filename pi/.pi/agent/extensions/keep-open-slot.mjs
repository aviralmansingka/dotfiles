export const KEEP_OPEN_COUNT_KEY = Symbol.for("pi-subagents/keep-open-count");
const HOLDER_KEY = Symbol.for("pi-subagents/keep-open-slot-holder");

function keepOpenHolder() {
	let holder = globalThis[HOLDER_KEY];
	if (holder === null || typeof holder !== "object") holder = null;
	if (!holder) {
		holder = Object.create(null);
		globalThis[HOLDER_KEY] = holder;
	}
	return holder;
}

const OWN_KEYS = ["foreign", "reader"];

function safeCount(fn) {
	if (typeof fn !== "function") return 0;
	try {
		const value = fn();
		return typeof value === "number" && value > 0 ? value : 0;
	} catch {
		return 0;
	}
}

export function publishKeepOpenCount(ownerKey, countFn) {
	const holder = keepOpenHolder();
	if (typeof holder.reader !== "function" || globalThis[KEEP_OPEN_COUNT_KEY] !== holder.reader) {
		for (const key of Object.keys(holder)) delete holder[key];
		const foreign = globalThis[KEEP_OPEN_COUNT_KEY];
		holder.foreign = typeof foreign === "function" ? foreign : null;
		holder.reader = () => {
			let total = safeCount(holder.foreign);
			for (const key of Object.keys(holder)) {
				if (OWN_KEYS.includes(key)) continue;
				total += safeCount(holder[key]);
			}
			return total;
		};
		globalThis[KEEP_OPEN_COUNT_KEY] = holder.reader;
	}
	holder[ownerKey] = countFn;
	return holder.reader;
}

export function releaseKeepOpenCount(ownerKey) {
	const holder = keepOpenHolder();
	delete holder[ownerKey];
}

export function readKeepOpenCount() {
	return safeCount(globalThis[KEEP_OPEN_COUNT_KEY]);
}
