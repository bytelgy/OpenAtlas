<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { ApiError, login } from '../api'
import type { SessionInfo } from '../types'
import { errorText, t, toggleLocale } from '../i18n'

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
    errorMessage.value = t('auth.error.required')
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
          errorMessage.value = t('auth.error.busy')
        } else {
          const wait = err.retryAfter || 60
          startCooldown(wait)
          errorMessage.value = t('auth.error.tooMany', { seconds: wait })
        }
      } else if (err.status === 401) {
        errorMessage.value = t('auth.error.invalid')
      } else if (err.status === 404) {
        errorMessage.value = t('auth.error.localMode')
      } else {
        errorMessage.value = errorText(err, 'auth.error.generic')
      }
    } else {
      errorMessage.value = t('auth.error.generic')
    }
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <main class="auth-page">
    <section class="auth-card" aria-labelledby="login-title">
      <div class="auth-top">
        <div class="auth-brand">
          <span class="brand-mark brand-mark-lg" aria-hidden="true">
            <svg viewBox="0 0 64 64"><circle cx="32" cy="32" r="19" fill="none" stroke="currentColor" stroke-width="3.5"/><ellipse cx="32" cy="32" rx="8.5" ry="19" fill="none" stroke="currentColor" stroke-width="3.5"/><path d="M13 32h38M17 22h30M17 42h30" fill="none" stroke="currentColor" stroke-width="3.5" stroke-linecap="round"/></svg>
          </span>
          <div>
            <h1 id="login-title">{{ t('auth.loginTitle') }}</h1>
            <p class="auth-sub">{{ t('auth.loginSub') }}</p>
          </div>
        </div>
        <button type="button" class="lang-inline-btn" :aria-label="t('lang.switchAria')" @click="toggleLocale">
          {{ t('lang.button') }}
        </button>
      </div>
      <form class="auth-form" @submit.prevent="submit">
        <label class="field-label" for="login-username">{{ t('auth.username') }}</label>
        <input id="login-username" v-model="username" class="text-input" type="text" name="username" autocomplete="username" maxlength="64" placeholder="admin" required />
        <label class="field-label" for="login-password">{{ t('auth.password') }}</label>
        <div class="password-wrap">
          <input
            id="login-password"
            v-model="password"
            class="text-input"
            :type="showPassword ? 'text' : 'password'"
            name="password"
            autocomplete="current-password"
            maxlength="256"
            :placeholder="t('auth.passwordPlaceholder')"
            required
          />
          <button type="button" class="password-toggle" :aria-label="showPassword ? t('auth.hidePassword') : t('auth.showPassword')" @click="showPassword = !showPassword">
            {{ showPassword ? t('auth.hide') : t('auth.show') }}
          </button>
        </div>
        <p v-if="errorMessage" class="form-error" role="alert">{{ errorMessage }}</p>
        <button class="primary-btn auth-submit" type="submit" :disabled="submitting || cooldown > 0">
          {{ submitting ? t('auth.signingIn') : cooldown > 0 ? t('auth.wait', { seconds: cooldown }) : t('auth.signIn') }}
        </button>
      </form>
      <p class="auth-note">{{ t('auth.note') }}</p>
    </section>
  </main>
</template>