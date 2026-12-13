<script setup lang="ts">
import AppIcon from '@/components/AppIcon.vue'
</script>

<template>
  <div class="auth-shell">
    <div class="auth-card">
      <div class="brand">
        <span class="mark"><AppIcon name="logo" :size="22" /></span>
        <span class="name">FRP.HK</span>
      </div>
      <slot />
    </div>
    <p class="foot">frphk-server console</p>
  </div>
</template>

<style scoped>
.auth-shell {
  min-height: 100vh;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 18px;
  padding: 24px;
  background:
    radial-gradient(1100px 500px at 20% -10%, var(--primary-soft), transparent 60%),
    var(--bg);
}

.auth-card {
  width: min(400px, 100%);
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius-l);
  box-shadow: var(--shadow-2);
  padding: 30px 28px;
}

.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 24px;
}

.mark {
  width: 38px;
  height: 38px;
  border-radius: 11px;
  display: grid;
  place-items: center;
  color: var(--primary);
  background: var(--primary-soft);
}

.name {
  font-size: 17px;
  font-weight: 700;
  letter-spacing: -0.01em;
}

.foot {
  font-size: 12px;
  color: var(--text-3);
}
</style>
