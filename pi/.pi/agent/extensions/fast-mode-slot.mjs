export const FAST_MODE_SLOT = Symbol.for("pi/fast-mode-slot");

const OFF_VALUES = new Set(["0", "off", "false", "no"]);

export function resolveFastModeDefault(env = process.env) {
	return !OFF_VALUES.has((env.PI_FAST_MODE ?? "").trim().toLowerCase());
}

export function fastModeSlot() {
	const existing = globalThis[FAST_MODE_SLOT];
	if (existing && typeof existing.getEnabled === "function") return existing;

	const slot = Object.create(null);
	const listeners = new Set();
	slot.default = resolveFastModeDefault();
	slot.enabled = slot.default;
	slot.getEnabled = () => slot.enabled;
	slot.setEnabled = (value) => {
		slot.enabled = Boolean(value);
		return slot.enabled;
	};
	slot.onChange = (listener) => {
		if (typeof listener !== "function") return () => {};
		listeners.add(listener);
		return () => {
			listeners.delete(listener);
		};
	};
	slot.notify = () => {
		for (const listener of [...listeners]) {
			try {
				listener(slot.enabled);
			} catch {
			}
		}
	};
	globalThis[FAST_MODE_SLOT] = slot;
	return slot;
}

export function fastModeEnabled() {
	return fastModeSlot().getEnabled();
}

export function setFastModeEnabled(value) {
	return fastModeSlot().setEnabled(value);
}

export function onFastModeChange(listener) {
	return fastModeSlot().onChange(listener);
}

export function notifyFastModeChange() {
	fastModeSlot().notify();
}
