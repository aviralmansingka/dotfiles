export function safeLine(value) {
  return (typeof value === "string" ? value : "")
    .replace(/\x1b\][^\x07]*(?:\x07|\x1b\\)/g, "")
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "")
    .replace(/\t/g, "  ")
    .replace(/[\u0000-\u001f\u007f-\u009f]/g, " ");
}

export function clean(value) {
  return safeLine(value).replace(/\s+/g, " ").trim();
}

export function plural(count, unit) {
  return `${count} ${unit}${count === 1 ? "" : "s"}`;
}

export function formatElapsed(milliseconds) {
  if (milliseconds < 1000) return "";
  if (milliseconds < 60000) return `${(milliseconds / 1000).toFixed(1)}s`;
  return `${Math.floor(milliseconds / 60000)}m${Math.floor((milliseconds % 60000) / 1000)}s`;
}
