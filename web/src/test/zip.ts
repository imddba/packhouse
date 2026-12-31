export function zipWithEntry(name: string): Uint8Array<ArrayBuffer> {
  const encoded = new TextEncoder().encode(name);
  const bytes = new Uint8Array(30 + encoded.length);
  const view = new DataView(bytes.buffer);
  view.setUint32(0, 0x04034b50, true);
  view.setUint16(26, encoded.length, true);
  bytes.set(encoded, 30);
  return bytes;
}
