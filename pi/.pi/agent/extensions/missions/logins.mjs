import { request } from "node:http";
import { existsSync } from "node:fs";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

const MINUTE = 60_000;
const RENEW_BEFORE = 10 * MINUTE;
const LAST_USE = MINUTE;
const TRIES = 5;

function ask(socketPath, body) {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath, agent: false, method: "POST", path: "/", timeout: MINUTE, headers: { "content-type": "application/json" } }, res => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", chunk => { text += chunk; });
      res.on("error", reject);
      res.on("end", () => {
        let answer;
        try { answer = JSON.parse(text); } catch { return reject(new Error("the dispatcher sent no login")); }
        if (res.statusCode === 200) resolve(answer);
        else reject(new Error(answer.error || "the dispatcher refused"));
      });
    });
    req.on("timeout", () => req.destroy(new Error("the dispatcher did not answer")));
    req.on("error", reject);
    req.end(JSON.stringify(body));
  });
}

export class Logins {
  constructor({ state, actor, now = Date.now, pause = 1000 }) {
    Object.assign(this, { socket: join(state, "logins", "sock"), actor, now, pause });
  }
  offered() { return existsSync(this.socket); }
  begin(channel) {
    if (channel !== this.channel) this.held = undefined;
    this.channel = channel;
  }
  end() { this.channel = this.held = undefined; }
  lasts(ms) { return Boolean(this.held) && this.held.expires > this.now() + ms; }
  async fetch(channel) {
    for (let left = TRIES; ; left--) {
      try { return await ask(this.socket, { actor: this.actor, channel }); }
      catch (e) {
        if (left <= 1 || !["ECONNREFUSED", "ECONNRESET", "EPIPE"].includes(e.code)) throw e;
        await sleep(this.pause);
      }
    }
  }
  async renew() {
    while (this.channel && this.offered() && !this.lasts(RENEW_BEFORE)) {
      const channel = this.channel;
      let answer;
      try { answer = await this.fetch(channel); }
      catch (e) {
        if (channel !== this.channel) continue;
        if (this.lasts(LAST_USE)) return;
        this.held = undefined;
        throw new Error("Your GitHub and Linear logins could not be renewed, so the command did not run: " + e.message);
      }
      if (channel !== this.channel) continue;
      this.held = { env: answer.env || {}, expires: answer.expires ? Date.parse(answer.expires) : Infinity };
      return;
    }
  }
  env(base) { return this.channel && this.lasts(0) ? { ...base, ...this.held.env } : base; }
}

export function bashWithLogins(logins, createBash, cwd) {
  const bash = createBash(cwd, { spawnHook: ({ command, cwd, env }) => ({ command, cwd, env: logins.env(env) }) });
  return { ...bash, execute: async (...args) => { await logins.renew(); return bash.execute(...args); } };
}
