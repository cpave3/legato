// sentenceCase gives a word or phrase from the server ("needs you",
// "chapter") the capital a label starts with (DESIGN.md § Voice & Content
// Strategy: labels in sentence case).
export function sentenceCase(text: string): string {
  return text ? text[0].toUpperCase() + text.slice(1) : text
}
