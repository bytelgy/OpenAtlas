<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { ApiError, login } from '../api'
import type { SessionInfo } from '../types'

const emit = defineEmits<{ (e: 'success', session: SessionInfo): void }>()

const username = ref('admin')
const password = ref('')
const showPassword = ref(false)
const submitting = ref(false)
const errorMessage = ref('')
const cooldown = ref(0)
let timer: number | undefined

function startCooldown(seconds: number): void {
  cooldown.value = Math.max(1, seconds)
  if (timer) window.clearInterval(timer)
  timer = window.setInterval(() => {
    cooldown.value -= 1
    if (cooldown.value <= 0 && timer) {
      window.clearInterval(timer)
      timer = undefined
    }
  }, 1000)
}

onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer)
})

async function submit(): Promise<void> {
  if (submitting.value || cooldown.value > 0) return
  errorMessage.value = ''
  if (!username.value.trim() || !password.value) {
    errorMessage.value = '请输入用户名和密码'
    return
  }
  submitting.value = true
  try {
    const session = await login(username.value.trim(), password.value)
    password.value = ''
    emit('success', session)
  } catch (err) {
    if (err instanceof ApiError) {
      if (err.status === 429) {
        if (err.code === 'login_busy') {
          errorMessage.value = '当前登录请求较多，请稍后重试'
        } else {
          const wait = err.retryAfter || 60
          startCooldown(wait)
          errorMessage.value = `登录失败次数过多，请在 ${wait} 秒后重试`
        }
      } else if (err.status === 401) {
        errorMessage.value = '用户名或密码错误'
      } else if (err.status === 404) {
        errorMessage.value = '当前为本地模式，请通过桌面程序启动 OpenAtlas'
      } else {
        errorMessage.value = err.message
      }
    } else {
      errorMessage.value = '登录失败，请稍后重试'
    }
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <main class="auth-page">
    <section class="auth-card" aria-labelledby="login-title">
      <div class="auth-brand">
        <span class="brand-mark brand-mark-lg" aria-hidden="true">
          <svg viewBox="0 0 64 64"><circle cx="32" cy="32" r="19" fill="none" stroke="currentColor" stroke-width="3.5"/><ellipse cx="32" cy="32" rx="8.5" ry="19" fill="none" stroke="currentColor" stroke-width="3.5"/><path d="M13 32h38M17 22h30M17 42h30" fill="none" stroke="currentColor" stroke-width="3.5" stroke-linecap="round"/></svg>
        </span>
        <div>
          <h1 id="login-title">登录 OpenAtlas</h1>
          <p class="auth-sub">服务器模式 · 仅部署者本人可访问</p>
        </div>
      </div>
      <form class="auth-form" @submit.prevent="submit">
        <label class="field-label" for="login-username">用户名</label>
        <input id="login-username" v-model="username" class="text-input" type="text" name="username" autocomplete="username" maxlength="64" placeholder="admin" required />
        <label class="field-label" for="login-password">密码</label>
        <div class="password-wrap">
          <input
            id="login-password"
            v-model="password"
            class="text-input"
            :type="showPassword ? 'text' : 'password'"
            name="password"
            autocomplete="current-password"
            maxlength="256"
            placeholder="请输入管理员密码"
            required
          />
          <button type="button" class="password-toggle" :aria-label="showPassword ? '隐藏密码' : '显示密码'" @click="showPassword = !showPassword">
            {{ showPassword ? '隐藏' : '显示' }}
          </button>
        </div>
        <p v-if="errorMessage" class="form-error" role="alert">{{ errorMessage }}</p>
        <button class="primary-btn auth-submit" type="submit" :disabled="submitting || cooldown > 0">
          {{ submitting ? '正在登录…' : cooldown > 0 ? `请等待 ${cooldown} 秒` : '登录' }}
        </button>
      </form>
      <p class="auth-note">OpenAtlas 不含任何在线追踪或第三方资源；登录会话保存在内存中，重启服务后需重新登录。</p>
    </section>
  </main>
</template>