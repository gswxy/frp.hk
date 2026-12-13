<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'

import { apiSetup, ApiError } from '@/api/client'
import AuthLayout from './AuthLayout.vue'
import { errText, t } from '@/i18n'
import { probeAuth, store } from '@/lib/store'

const router = useRouter()

const code = ref('')
const password = ref('')
const submitting = ref(false)
const error = ref('')

async function submit(): Promise<void> {
  if (submitting.value) return
  if (password.value.length < 10) {
    error.value = errText('password.too_short')
    return
  }
  error.value = ''
  submitting.value = true
  try {
    await apiSetup(code.value.trim(), password.value)
    store.setupRequired = false
    const ok = await probeAuth()
    router.replace(ok ? '/' : '/login')
  } catch (e) {
    error.value = e instanceof ApiError ? errText(e.code) : errText('network.unreachable')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AuthLayout>
    <h1 class="title">{{ t('setup.title') }}</h1>
    <p class="subtitle">{{ t('setup.subtitle') }}</p>

    <form class="form" @submit.prevent="submit">
      <div class="field">
        <label for="setup-code">{{ t('setup.codeLabel') }}</label>
        <input
          id="setup-code"
          v-model="code"
          class="input mono"
          type="text"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          :placeholder="t('setup.codePlaceholder')"
          :aria-invalid="error ? 'true' : undefined"
          data-autofocus
          required
        />
        <p class="hint">{{ t('setup.codeHint') }}</p>
      </div>

      <div class="field">
        <label for="setup-password">{{ t('setup.passwordLabel') }}</label>
        <input
          id="setup-password"
          v-model="password"
          class="input"
          type="password"
          autocomplete="new-password"
          :placeholder="t('setup.passwordPlaceholder')"
          required
        />
        <p class="hint">{{ t('setup.passwordHint') }}</p>
      </div>

      <p v-if="error" class="hint hint-danger" role="alert">{{ error }}</p>

      <button
        class="btn btn-primary btn-block"
        type="submit"
        :disabled="submitting || !code || password.length < 10"
      >
        <span v-if="submitting" class="spinner" aria-hidden="true" />
        {{ submitting ? t('setup.submitting') : t('setup.submit') }}
      </button>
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
  gap: 16px;
}
</style>
