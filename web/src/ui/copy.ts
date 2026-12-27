/** 复制文字。经 http 从别的电脑打开时没有 navigator.clipboard，退回选中复制。 */
export async function copyText(text: string): Promise<void> {
  if (navigator.clipboard && window.isSecureContext) return navigator.clipboard.writeText(text)
  const box = document.createElement('textarea')
  box.value = text
  box.style.cssText = 'position:fixed;opacity:0'
  // 模态对话框打开时，框外的元素不能取得焦点
  const host = document.querySelector('dialog:modal') ?? document.body
  host.append(box)
  box.select()
  const ok = document.execCommand('copy')
  box.remove()
  if (!ok) throw new Error('copy failed')
}
