export type InputMode = "answer" | "steering" | "note" | "follow-up";

export const INPUT_MODES: InputMode[] = ["answer", "steering", "note", "follow-up"];

export function nextInputMode(mode: InputMode): InputMode {
	const i = INPUT_MODES.indexOf(mode);
	if (i < 0) return INPUT_MODES[0];
	return INPUT_MODES[(i + 1) % INPUT_MODES.length];
}

export function inputModeLabel(mode: InputMode): string {
	switch (mode) {
		case "answer":
			return "Answer";
		case "steering":
			return "Steering";
		case "note":
			return "Note";
		case "follow-up":
			return "Follow-up";
	}
}

export function isInputBoxMode(mode: InputMode): boolean {
	return mode !== "answer";
}

export function inputModeHint(mode: InputMode, hasContextFiles = false): string {
	switch (mode) {
		case "steering":
			return hasContextFiles
				? "type a steer • Enter send, quiz stays open • o open files • Tab note • Esc answer"
				: "type a steer • Enter send, quiz stays open • Tab note • Esc answer";
		case "note":
			return "type a note — sent with your answer • Enter keep + back to answers • Tab follow-up • Esc answer";
		case "follow-up":
			return "type guidance • Enter end quiz and send • Tab answer • Esc answer";
		default:
			return "";
	}
}
