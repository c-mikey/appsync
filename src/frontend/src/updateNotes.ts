// Older clients show the entire GitHub body. Only accept our compact,
// plain-text list here, so a legacy or manually edited release stays on GitHub.
export function updateHighlights(body = ""): string[] {
  const lines = body.trim().split(/\r?\n/).map(line => line.trim()).filter(Boolean);
  if (!lines.length || lines.length > 3) return [];
  const items: string[] = [];
  for (const line of lines) {
    if (!line.startsWith("• ")) return [];
    const text = line.slice(2).trim();
    if (!text || text.length > 72 || items.includes(text) ||
        /[`#<>*\[\]•]|https?:\/\/|sha-?256|[0-9a-f]{64}|^AppSync\s+v?\d+\./i.test(text)) return [];
    items.push(text);
  }
  return items;
}
