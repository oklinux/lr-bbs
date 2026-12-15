// 往 textarea 的光标处插一段文字，插完把光标放到末尾。
// 直接改 value 再派发 input 事件，Vue 的 v-model 才认这个改动。
export function insertInto(el, text) {
  if (!el) return
  const start = typeof el.selectionStart === 'number' ? el.selectionStart : el.value.length
  const end = typeof el.selectionEnd === 'number' ? el.selectionEnd : start
  el.value = el.value.slice(0, start) + text + el.value.slice(end)
  el.dispatchEvent(new Event('input'))
  el.focus()
  const pos = start + text.length
  try {
    el.setSelectionRange(pos, pos)
  } catch (e) {
    // 某些输入类型不支持 setSelectionRange，忽略
  }
}