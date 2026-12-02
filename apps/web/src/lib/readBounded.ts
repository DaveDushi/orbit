/** The body of `response`, or null when it is larger than `limit` bytes (the rest is not read). */
export async function readBounded(response: Response, limit: number): Promise<Uint8Array | null> {
  const announced = Number(response.headers.get('content-length') ?? '')
  if (Number.isFinite(announced) && announced > limit) {
    await response.body?.cancel()
    return null
  }
  const reader = response.body?.getReader()
  if (!reader) {
    const bytes = new Uint8Array(await response.arrayBuffer())
    return bytes.byteLength > limit ? null : bytes
  }
  const chunks: Uint8Array[] = []
  let size = 0
  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    size += value.byteLength
    if (size > limit) {
      await reader.cancel()
      return null
    }
    chunks.push(value)
  }
  const bytes = new Uint8Array(size)
  let offset = 0
  for (const chunk of chunks) {
    bytes.set(chunk, offset)
    offset += chunk.byteLength
  }
  return bytes
}
