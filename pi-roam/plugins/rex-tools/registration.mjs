export const defineTool = tool => tool;
export const Type = new Proxy({}, { get: () => value => value });
export const Text = null, truncateToWidth = null, wrapTextWithAnsi = null, highlightCode = null, initTheme = null;
