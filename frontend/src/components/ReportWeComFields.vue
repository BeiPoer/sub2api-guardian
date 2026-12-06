<template>
  <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
    <label class="block">
      <span class="input-label">企微配置</span>
      <select v-model="mode" class="input">
        <option value="global">使用「通知配置」</option>
        <option value="custom">自定义企微应用</option>
      </select>
    </label>
    <template v-if="custom">
      <SwitchRow v-model="custom.enabled" label="启用企微通知" />
      <Field v-model="custom.corp_id" label="CorpID" placeholder="ww..." />
      <Field v-model="custom.agent_id" label="AgentID" type="number" :min="1" />
      <Field v-model="custom.secret" label="Secret" type="password" autocomplete="new-password"
        :placeholder="custom.has_secret ? '已设置，留空保留' : '请输入应用 Secret'" />
      <Field v-model="custom.target" label="企微接收人" placeholder="@all 或 zhangsan|lisi" />
    </template>
    <Field v-else v-model="target" label="企微接收人" placeholder="留空使用「通知配置」中的接收人" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import Field from './Field.vue'
import SwitchRow from './SwitchRow.vue'
import type { ReportNotificationWeComConfig } from '@/lib/types'

const custom = defineModel<ReportNotificationWeComConfig>()
const target = defineModel<string>('target', { required: true })
const mode = computed({
  get: () => custom.value ? 'custom' : 'global',
  set: (value: string) => {
    custom.value = value === 'custom'
      ? { enabled: true, corp_id: '', agent_id: 0, secret: '', has_secret: false, target: target.value }
      : undefined
  }
})
</script>
