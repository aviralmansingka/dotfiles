import { spawn } from "node:child_process";

const INCOMPLETE = Symbol("incomplete");

function sized(length, fixBase, fixMax, tag8, tag16, tag32) {
	if (length <= fixMax) return Buffer.from([fixBase | length]);
	if (tag8 !== undefined && length < 0x100) return Buffer.from([tag8, length]);
	const wide = length >= 0x10000;
	const header = Buffer.alloc(wide ? 5 : 3);
	header[0] = wide ? tag32 : tag16;
	if (wide) header.writeUInt32BE(length, 1);
	else header.writeUInt16BE(length, 1);
	return header;
}

export function encode(value) {
	if (value === null || value === undefined) return Buffer.from([0xc0]);
	if (typeof value === "boolean") return Buffer.from([value ? 0xc3 : 0xc2]);
	if (typeof value === "number") {
		if (Number.isInteger(value) && value >= 0 && value < 0x80) return Buffer.from([value]);
		const number = Buffer.alloc(9);
		number[0] = Number.isInteger(value) ? 0xd3 : 0xcb;
		if (Number.isInteger(value)) number.writeBigInt64BE(BigInt(value), 1);
		else number.writeDoubleBE(value, 1);
		return number;
	}
	if (typeof value === "string") {
		const bytes = Buffer.from(value, "utf8");
		return Buffer.concat([sized(bytes.length, 0xa0, 31, 0xd9, 0xda, 0xdb), bytes]);
	}
	if (Array.isArray(value)) {
		return Buffer.concat([sized(value.length, 0x90, 15, undefined, 0xdc, 0xdd), ...value.map(encode)]);
	}
	const entries = Object.entries(value);
	return Buffer.concat([sized(entries.length, 0x80, 15, undefined, 0xde, 0xdf), ...entries.flat().map(encode)]);
}

export class Decoder {
	#buffer = Buffer.alloc(0);
	#offset = 0;

	push(chunk) {
		this.#buffer = Buffer.concat([this.#buffer, chunk]);
		const values = [];
		while (this.#buffer.length) {
			this.#offset = 0;
			try {
				values.push(this.#value());
			} catch (error) {
				if (error === INCOMPLETE) break;
				throw error;
			}
			this.#buffer = this.#buffer.subarray(this.#offset);
		}
		return values;
	}

	#take(length) {
		const start = this.#offset;
		if (start + length > this.#buffer.length) throw INCOMPLETE;
		this.#offset += length;
		return this.#buffer.subarray(start, this.#offset);
	}

	#uint(length) {
		return this.#take(length).readUIntBE(0, length);
	}

	#string(length) {
		return this.#take(length).toString("utf8");
	}

	#array(length) {
		return Array.from({ length }, () => this.#value());
	}

	#map(length) {
		return Object.fromEntries(Array.from({ length }, () => [this.#value(), this.#value()]));
	}

	#extension(length) {
		this.#take(1);
		return new Decoder().push(this.#take(length))[0];
	}

	#value() {
		const tag = this.#uint(1);
		if (tag <= 0x7f) return tag;
		if (tag <= 0x8f) return this.#map(tag & 0x0f);
		if (tag <= 0x9f) return this.#array(tag & 0x0f);
		if (tag <= 0xbf) return this.#string(tag & 0x1f);
		if (tag >= 0xe0) return tag - 0x100;
		if (tag >= 0xd4 && tag <= 0xd8) return this.#extension(1 << (tag - 0xd4));
		switch (tag) {
			case 0xc0: return null;
			case 0xc2: return false;
			case 0xc3: return true;
			case 0xc4: case 0xd9: return this.#string(this.#uint(1));
			case 0xc5: case 0xda: return this.#string(this.#uint(2));
			case 0xc6: case 0xdb: return this.#string(this.#uint(4));
			case 0xc7: return this.#extension(this.#uint(1));
			case 0xc8: return this.#extension(this.#uint(2));
			case 0xc9: return this.#extension(this.#uint(4));
			case 0xca: return this.#take(4).readFloatBE(0);
			case 0xcb: return this.#take(8).readDoubleBE(0);
			case 0xcc: return this.#uint(1);
			case 0xcd: return this.#uint(2);
			case 0xce: return this.#uint(4);
			case 0xcf: return Number(this.#take(8).readBigUInt64BE(0));
			case 0xd0: return this.#take(1).readInt8(0);
			case 0xd1: return this.#take(2).readInt16BE(0);
			case 0xd2: return this.#take(4).readInt32BE(0);
			case 0xd3: return Number(this.#take(8).readBigInt64BE(0));
			case 0xdc: return this.#array(this.#uint(2));
			case 0xdd: return this.#array(this.#uint(4));
			case 0xde: return this.#map(this.#uint(2));
			case 0xdf: return this.#map(this.#uint(4));
			default: throw new Error(`unsupported msgpack tag 0x${tag.toString(16)}`);
		}
	}
}

export function connectNvim(command, { onNotify, onExit }) {
	const [binary, ...args] = command.split(" ").filter(Boolean);
	const child = spawn(binary, [...args, "--embed", "-n", "--cmd", "let g:pi_prompt = 1"], {
		stdio: ["pipe", "pipe", "ignore"],
	});
	const decoder = new Decoder();
	const pending = new Map();
	let nextId = 1;
	let closed = false;

	const close = (reason) => {
		if (closed) return;
		closed = true;
		for (const { reject } of pending.values()) reject(new Error(reason));
		pending.clear();
		child.kill();
		onExit(reason);
	};
	child.on("error", (error) => close(`cannot start ${binary}: ${error.message}`));
	child.on("exit", (code, signal) => close(`${binary} exited (${code ?? signal})`));
	child.stdin.on("error", () => {});
	child.stdout.on("data", (chunk) => {
		if (closed) return;
		let messages;
		try {
			messages = decoder.push(chunk);
		} catch (error) {
			return close(error.message);
		}
		for (const [kind, ...rest] of messages) {
			if (kind === 2) {
				onNotify(rest[0], rest[1]);
				continue;
			}
			const [id, error, result] = rest;
			const call = pending.get(id);
			pending.delete(id);
			if (error) call?.reject(new Error(Array.isArray(error) ? error[1] : String(error)));
			else call?.resolve(result);
		}
	});

	return {
		request(method, ...params) {
			if (closed) return Promise.reject(new Error("nvim is closed"));
			const id = nextId++;
			return new Promise((resolve, reject) => {
				pending.set(id, { resolve, reject });
				child.stdin.write(encode([0, id, method, params]));
			});
		},
		dispose() {
			closed = true;
			pending.clear();
			child.stdin.destroy();
			child.kill();
		},
	};
}
