<script setup lang="ts">
/*
 * App shell: routed view plus global overlays (toasts, confirm/prompt).
 */
import DialogHosts from '@/components/DialogHosts.vue'
import Toaster from '@/components/Toaster.vue'
</script>

<template>
  <RouterView />
  <DialogHosts />
  <Toaster />
</template>
