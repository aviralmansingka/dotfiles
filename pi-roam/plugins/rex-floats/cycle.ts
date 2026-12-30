export function cycle<T>(items: readonly T[], current: T | undefined, step: 1 | -1) {
  if (!items.length) return undefined;
  const index = current === undefined ? -1 : items.indexOf(current);
  if (index < 0) return items.at(step === 1 ? 0 : -1);
  return items[(index + step + items.length) % items.length];
}
