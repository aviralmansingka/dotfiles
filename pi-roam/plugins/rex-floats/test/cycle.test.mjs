import assert from "node:assert/strict";
import { cycle } from "../cycle.ts";

const agents = ["a", "b", "c"];
assert.equal(cycle([], undefined, 1), undefined);
assert.equal(cycle(agents, undefined, 1), "a");
assert.equal(cycle(agents, "archived", -1), "c");
assert.equal(cycle(agents, "a", -1), "c");
assert.equal(cycle(agents, "c", 1), "a");
assert.equal(cycle(agents, "b", 1), "c");
