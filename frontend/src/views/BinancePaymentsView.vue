<template>
  <AppLayout title="币安收款通知" subtitle="监听 Binance Pay 和 BSC 钱包的 USDT 入账">
    <p v-if="error" role="alert" class="card p-4 text-sm text-red-600">{{ error }}</p>
    <p v-if="!form && !error" class="card p-6 text-sm">正在加载收款配置…</p>
    <form v-if="form" class="space-y-5" @submit.prevent="save">
      <div v-for="(message, source) in status" :key="source" class="card p-4 text-sm text-amber-700">
        {{ source }} · {{ message }}
      </div>
      <section class="card">
        <div class="card-header"><h2 class="font-semibold">币安 UID 收款</h2></div>
        <div class="space-y-4 p-6">
          <SwitchRow v-model="form.pay_enabled" label="监听 Binance Pay 个人转账" description="每分钟查询一次，从启用时开始记录 USDT 入账。" />
          <div class="grid gap-4 sm:grid-cols-2">
            <Field v-model="form.api_key" label="API Key" type="password" autocomplete="new-password" :placeholder="keyHint" />
            <Field v-model="form.api_secret" label="Secret Key" type="password" autocomplete="new-password"
              :placeholder="keyHint" hint="同账户轮换只读 HMAC 密钥时同时填写两项。切换到其他账户，请先关闭 UID 监听并保存，再重新启用。" />
          </div>
        </div>
      </section>
      <section class="card">
        <div class="card-header"><h2 class="font-semibold">BSC 钱包收款</h2></div>
        <div class="space-y-4 p-6">
          <SwitchRow v-model="form.bsc_enabled" label="监听 BNB Smart Chain 主网" description="每 15 秒查询一次，区块最终确认后记录 USDT 入账。" />
          <Field v-model="form.address" label="BSC 公开收款地址" placeholder="0x…" />
        </div>
      </section>
      <section class="card">
        <div class="card-header"><h2 class="font-semibold">企业微信应用</h2></div>
        <div class="space-y-4 p-6">
          <SwitchRow v-model="form.wecom.enabled" label="启用收款通知" description="关闭后暂停投递，重新启用时补发已记录的待发通知。" />
          <div class="grid gap-4 sm:grid-cols-2">
            <Field v-model="form.wecom.corp_id" label="CorpID" placeholder="ww…" />
            <Field v-model="form.wecom.agent_id" label="AgentID" type="number" :min="0" />
            <Field v-model="form.wecom.secret" label="应用 Secret" type="password" autocomplete="new-password"
              :placeholder="form.wecom.has_secret ? '已保存，留空保留' : '请输入应用 Secret'" />
            <Field v-model="form.wecom.target" label="默认接收人" placeholder="@all 或 zhangsan|lisi" />
          </div>
          <div class="flex flex-wrap items-center gap-3">
            <button class="btn btn-primary btn-sm" :disabled="!!busy">{{ busy === 'save' ? '保存中…' : '保存配置' }}</button>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="!!busy" @click="test">测试企微</button>
            <span class="text-xs text-gray-500">测试使用已保存的企微配置。</span>
          </div>
        </div>
      </section>
    </form>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import AppLayout from '@/components/AppLayout.vue'
import Field from '@/components/Field.vue'
import SwitchRow from '@/components/SwitchRow.vue'
import { api } from '@/lib/api'
import type { BinancePaymentSettings, BinancePaymentView } from '@/lib/types'
import { useUIStore } from '@/stores/ui'

const ui = useUIStore()
const form = ref<BinancePaymentSettings>()
const keyHint = ref('')
const status = ref<Record<string, string>>({})
const error = ref('')
const busy = ref<'save' | 'test' | undefined>()

function apply({ has_pay_keys, status: errors, ...settings }: BinancePaymentView) {
  form.value = settings
  status.value = errors
  keyHint.value = has_pay_keys ? '已保存，留空保留' : ''
}

let timer: number | undefined
let closed = false

async function refresh() {
  try {
    const config = await api.binancePayments()
    if (closed) return
    if (form.value) {
      status.value = config.status
    } else {
      apply(config)
      error.value = ''
    }
  } catch (err) {
    if (form.value) status.value = { ...status.value, '状态刷新': (err as Error).message }
    else error.value = (err as Error).message
  } finally {
    if (!closed) timer = window.setTimeout(refresh, 15_000)
  }
}

onMounted(refresh)
onUnmounted(() => {
  closed = true
  window.clearTimeout(timer)
})

async function save() {
  if (!form.value || busy.value) return
  busy.value = 'save'
  error.value = ''
  try {
    apply(await api.saveBinancePayments(form.value))
    ui.notify('success', '收款配置已保存')
  } catch (err) { error.value = (err as Error).message }
  finally { busy.value = undefined }
}

async function test() {
  busy.value = 'test'
  error.value = ''
  try {
    await api.testBinancePayments()
    ui.notify('success', '企微测试消息已发送')
  } catch (err) { error.value = (err as Error).message }
  finally { busy.value = undefined }
}
</script>
