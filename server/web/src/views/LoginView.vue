<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'

import { apiLogin, ApiError } from '@/api/client'
import AuthLayout from './AuthLayout.vue'
import { errText, t } from '@/i18n'
import { probeAuth, store } from '@/lib/store'

const router = useRouter()

const password = ref('')
const submitting = ref(false)
const error = ref('')
const probing = ref(true)

// A valid session (page reload) hops straight to the workspace.
onMounted(async () => {
  const ok = await probeAuth()
  if (ok) router.replace('/')
  else probing.value = false
})

async function submit(): Promise<void> {
  if (!password.value || submitting.value) return
  error.value = ''
  submitting.value = true
  try {
    await apiLogin(password.value)
    const ok = await probeAuth()
    if (ok) {
      router.replace('/')
    } else {
      error.value = errText('internal.error')
    }
  } catch (e) {
    if (e instanceof ApiError && e.code === 'setup.required') {
      store.setupRequired = true
      router.replace('/setup')
      return
    }
    error.value = e instanceof ApiError ? errText(e.code) : errText('network.unreachable')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AuthLayout>
    <h1 class="title">{{ t('login.title') }}</h1>
    <p class="subtitle">{{ t('login.subtitle') }}</p>

    <form class="form" @submit.prevent="submit">
      <div class="field">
        <label for="login-password">{{ t('login.passwordLabel') }}</label>
        <input
          id="login-password"
          v-model="password"
          class="input"
          type="password"
          autocomplete="current-password"
          :placeholder="t('login.passwordPlaceholder')"
          :aria-invalid="error ? 'true' : undefined"
          data-autofocus
          required
        />
        <p v-if="error" class="hint hint-danger" role="alert">{{ error }}</p>
      </div>
      <button class="btn btn-primary btn-block" type="submit" :disabled="submitting || probing || !password">
        <span v-if="submitting || probing" class="spinner" aria-hidden="true" />
        {{ submitting ? t('login.submitting') : t('login.submit') }}
      </button>
      <p class="hint">{{ t('login.sessionHint') }}</p>
    </form>
  </AuthLayout>
</template>

<style scoped>
.title {
  font-size: 20px;
  font-weight: 700;
  letter-spacing: -0.02em;
}

.subtitle {
  margin-top: 6px;
  font-size: 13.5px;
  color: var(--text-2);
}

.form {
  margin-top: 22px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}
</style>
