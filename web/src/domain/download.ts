export interface DownloadFile {
  filename: string
  content_base64: string
}

export function downloadFile(file: DownloadFile, mimeType = 'application/octet-stream') {
  if (typeof file?.content_base64 !== 'string' || !file.content_base64 || !file.filename)
    throw new Error('服务端未返回可下载文件')
  const raw = atob(file.content_base64)
  const bytes = new Uint8Array(raw.length)
  for (let offset = 0; offset < raw.length; offset++) bytes[offset] = raw.charCodeAt(offset)
  const url = URL.createObjectURL(new Blob([bytes], { type: mimeType }))
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = file.filename
  document.body.append(anchor)
  try {
    anchor.click()
  } finally {
    anchor.remove()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
}
