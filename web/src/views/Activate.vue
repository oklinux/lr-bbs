<script setup>
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'

const route = useRoute()
const router = useRouter()
const state = ref('doing')
const msg = ref('')

onMounted(async () => {
  const token = route.query.token || ''
  if (!token) {
    state.value = 'bad'
    msg.value = '链接里没有令牌，可能是复制时截断了'
    return
  }
  try {
    await api.activate(token)
    state.value = 'ok'
  } catch (e) {
    state.value = 'bad'
    msg.value = e.message
  }
})
</script>

<template>
  <div class="card" style="padding: 20px; text-align: center">
    <p v-if="state === 'doing'" style="margin: 0">正在激活…</p>
    <template v-else-if="state === 'ok'">
      <p style="margin: 0 0 12px"><b>账号已激活</b>，现在可以登录了。</p>
      <button class="btn primary" @click="router.push('/login')">去登录</button>
    </template>
    <template v-else>
      <p class="err" style="margin: 0 0 10px">{{ msg }}</p>
      <p class="row-sub" style="margin: 0 0 12px">令牌只能用一次，有效期 7 天。需要新的可以让管理员重发。</p>
      <button class="btn" @click="router.push('/login')">回登录</button>
    </template>
  </div>
</template>