// Callers supply fixed headings and validated calendar dates and counts only.
export function downloadReportCsv(filename: string, lines: string[]) {
  const link = document.createElement('a')
  const csv = new Blob(['\uFEFF', lines.join('\r\n')], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(csv)
  try {
    link.href = url
    link.download = filename
    link.click()
  } finally {
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
}
