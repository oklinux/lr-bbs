<script setup>
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'

const route = useRoute()
const router = useRouter()

// 同一个页面两种状态：没 token 是「申请重置」，带 token 是「设置新密码」
const token = ref(route.query.token || '')
const isReset = computed(() => !!token.value)

const email = ref('')
const password = ref('')
const password2 = ref('')
const busy = ref(false)
const msg = ref('')
const done = ref(false)
const err = ref('')

async function askReset() {
  if (!email.value.trim()) return
  busy.value = true
  err.value = ''
  try {
    const d = await api.forgot(email.value.trim())
    msg.value = d.msg || '如果这个邮箱注册过，链接已经发出'
    done.value = true
  } catch (e) {
    err.value = e.message
  } finally {
    busy.value = false
  }
}

async function doReset() {
  err.value = ''
  if (password.value.length < 6) {
    err.value = '密码至少 6 位'
    return
  }
  if (password.value !== password2.value) {
    err.value = '两次输入不一致'
    return
  }
  busy.value = true
  try {
    await api.reset(token.value, password.value)
    done.value = true
    msg.value = '密码已改，去登录'
  } catch (e) {
    err.value = e.message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div>
    <div class="card" style="padding: 16px">
      <template v-if="!isReset">
        <p style="margin: 0 0 12px">填注册时用的邮箱，系统会发一封带重置链接的信。</p>
        <div class="field">
          <label class="label">邮箱</label>
          <input v-model="email" class="input" autocomplete="email" placeholder="you@example.com" @keyup.enter="askReset" />
        </div>
        <div class="toolbar" style="margin-bottom: 0">
          <button class="btn primary" :disabled="busy" @click="askReset">发送重置链接</button>
        </div>
      </template>

      <template v-else>
        <p style="margin: 0 0 12px">设置新密码。改完之后这个账号的所有登录都会失效，需要重新登录。</p>
        <div class="field">
          <label class="label">新密码</label>
          <input v-model="password" class="input" type="password" autocomplete="new-password" placeholder="至少 6 位" />
        </div>
        <div class="field">
          <label class="label">再输一遍</label>
          <input v-model="password2" class="input" type="password" autocomplete="new-password" @keyup.enter="doReset" />
        </div>
        <div class="toolbar" style="margin-bottom: 0">
          <button class="btn primary" :disabled="busy" @click="doReset">确认修改</button>
        </div>
      </template>

      <p class="err" v-if="err" style="margin: 10px 0 0">{{ err }}</p>
      <p class="row-sub" v-if="msg" style="margin: 10px 0 0">{{ msg }}</p>
    </div>

    <p class="row-sub" style="margin-top: 12px">
      <router-link to="/login">回登录</router-link>
    </p>
  </div>
</template>