const name = "OPENGATEWAY_API_KEY";
const value = process.env[name];
delete process.env[name];
if (value) globalThis[Symbol.for(name)] = value;
