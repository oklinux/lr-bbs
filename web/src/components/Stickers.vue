<script setup>
// 斗图用的表情面板：点一下把表情插到正文里。emoji 走 Unicode，不依赖图片资源，
// 手机和电脑都能显示；正文里存的就是这个字符，跟贴图混着用也没问题。
import { onBeforeUnmount, ref, watch } from 'vue'

const emit = defineEmits(['pick'])
const open = ref(false)

// 点面板外面就收起来。面板是 fixed 的，贴在视口底部，
// 这样不会被卡片或楼层容器裁掉（absolute 版在楼层列表上方点不到）。
function onDocDown(e) {
  const el = e.target
  if (el && el.closest && (el.closest('.sticker-panel') || el.closest('.sticker-wrap'))) return
  open.value = false
}
watch(open, (v) => {
  if (v) document.addEventListener('pointerdown', onDocDown, true)
  else document.removeEventListener('pointerdown', onDocDown, true)
})
onBeforeUnmount(() => document.removeEventListener('pointerdown', onDocDown, true))

const groups = [
  { name: '笑脸', list: ['😀', '😄', '😁', '😆', '😂', '🤣', '😊', '😇', '🙂', '😉', '😍', '🥰', '😘', '😜', '🤪', '😝', '🤗', '🤔', '😐', '😑', '🙄', '😴', '😮', '😲', '🥺', '😢', '😭', '😤', '😡', '🤯'] },
  { name: '手势', list: ['👍', '👎', '👌', '✌️', '🤞', '🤝', '🙏', '👏', '🙌', '💪', '👋', '🤙', '🫡', '🤡'] },
  { name: '动物', list: ['🐶', '🐱', '🐭', '🐹', '🐰', '🦊', '🐻', '🐼', '🐨', '🐯', '🦁', '🐸', '🐵', '🐔', '🐧', '🐦', '🐤', '🦆', '🦉', '🐺', '🐗', '🐴', '🦄', '🐝', '🐛', '🦋', '🐌', '🐞', '🐢', '🐍', '🐙', '🐟', '🐳', '🦈'] },
  { name: '吃的', list: ['🍺', '🍻', '🍷', '☕', '🍵', '🍜', '🍚', '🍖', '🍗', '🍕', '🍔', '🍟', '🌭', '🥟', '🍉', '🍎', '🍌', '🍇', '🌰', '🥜', '🎂'] },
  { name: '其他', list: ['🔥', '💩', '🎉', '🎊', '❤️', '💔', '💯', '⭐', '🌙', '☀️', '🌚', '👀', '💤', '🚀', '💻', '🐧', '⌨️', '🖥️', '⚙️', '🧠', '📌', '✅', '❌', '⚠️'] },
  { name: '颜文字', list: ['(╯°□°)╯︵ ┻━┻', '┬─┬ノ( º _ ºノ)', '(・∀・)', '(￣▽￣)', '(╥﹏╥)', '(*/ω＼*)', '(￣ε￣)', 'Orz', 'orz', '_(:з」∠)_', '(๑•̀ㅂ•́)و✧', 'ヾ(≧▽≦*)o'] }
]

// 选完就收起：面板贴在视口底部，一直开着会压住"发表回复"那排按钮
function pick(e) {
  emit('pick', e)
  open.value = false
}
</script>

<template>
  <span class="sticker-wrap">
    <button class="btn" type="button" @click="open = !open">{{ open ? '收起表情' : '表情' }}</button>
    <div v-if="open" class="sticker-panel">
      <div v-for="g in groups" :key="g.name" class="sticker-group">
        <div class="sticker-title">{{ g.name }}</div>
        <div class="sticker-grid">
          <button v-for="(e, i) in g.list" :key="g.name + i" type="button" class="sticker" @click="pick(e)">{{ e }}</button>
        </div>
      </div>
    </div>
  </span>
</template>

<style scoped>
.sticker-wrap {
  position: relative;
  display: inline-block;
}
.sticker-panel {
  position: fixed;
  z-index: 70;
  left: 50%;
  transform: translateX(-50%);
  bottom: calc(64px + env(safe-area-inset-bottom));
  width: min(360px, 92vw);
  max-height: 46vh;
  overflow-y: auto;
  padding: 8px 10px;
  background: var(--card, #fff);
  border: 1px solid var(--line, #e5e5e5);
  border-radius: 10px;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.12);
}
.sticker-title {
  font-size: 12px;
  color: var(--muted, #888);
  margin: 6px 0 4px;
}
.sticker-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 2px;
}
.sticker {
  background: none;
  border: none;
  font-size: 20px;
  line-height: 1.2;
  padding: 3px 4px;
  cursor: pointer;
  border-radius: 6px;
}
.sticker:hover {
  background: rgba(0, 0, 0, 0.06);
}
</style>