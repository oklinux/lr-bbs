<script setup>
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { applySession } from '../state'

const router = useRouter()
const mode = ref('login')
const username = ref('')
const password = ref('')
const email = ref('')
const busy = ref(false)
const msg = ref('')

async function submit() {
  busy.value = true
  msg.value = ''
  try {
    const d = mode.value === 'login'
      ? await api.login(username.value.trim(), password.value)
      : await api.register(username.value.trim(), email.value.trim(), password.value)
    // 开了邮箱验证时注册不返回会话，只回一句「去点邮件」
    if (d && d.need_activate) {
      msg.value = d.msg || '注册成功，请去邮箱点激活链接'
      mode.value = 'login'
      return
    }
    applySession(d)
    router.push('/')
  } catch (e) {
    msg.value = e.message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div>
    <div class="tabs">
      <button class="tab" :class="{ active: mode === 'login' }" @click="mode = 'login'">登录</button>
      <button class="tab" :class="{ active: mode === 'register' }" @click="mode = 'register'">注册</button>
    </div>

    <div class="card" style="padding: 16px">
      <div class="field">
        <label class="label">用户名</label>
        <input id="f-user" v-model="username" class="input" autocomplete="username" placeholder="用户名" />
      </div>
      <div class="field" v-if="mode === 'register'">
        <label class="label">邮箱（可空）</label>
        <input v-model="email" class="input" autocomplete="email" placeholder="you@example.com" />
      </div>
      <div class="field">
        <label class="label">密码</label>
        <input id="f-pass" v-model="password" class="input" type="password" autocomplete="current-password" placeholder="至少 6 位" @keyup.enter="submit" />
      </div>
      <div class="toolbar" style="margin-bottom: 0">
        <button id="f-submit" class="btn primary" :disabled="busy" @click="submit">{{ mode === 'login' ? '登录' : '注册' }}</button>
        <span class="row-sub">{{ msg }}</span>
      </div>
      <div class="toolbar" style="margin: 4px 0 0" v-if="mode === 'login'">
        <router-link to="/forgot" class="row-sub">忘记密码</router-link>
      </div>
    </div>

  </div>
</template>
