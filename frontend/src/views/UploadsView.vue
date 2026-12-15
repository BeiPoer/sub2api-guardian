<template>
  <AppLayout title="上传服务" subtitle="通过 API 或面板上传文件，获取可直接访问的链接">
    <section v-if="!data" class="card flex min-h-48 items-center justify-center">
      <span v-if="busy" class="spinner text-primary-500" />
      <button v-else class="btn btn-secondary" @click="load(1)">重新加载</button>
    </section>
    <template v-else>
      <section class="card">
        <div class="card-header flex flex-wrap items-center justify-between gap-3">
          <div class="flex items-center gap-3">
            <h2 class="text-base font-semibold text-gray-900 dark:text-white">上传接口</h2>
            <Badge :tone="data.has_key ? 'success' : 'gray'" dot>
              {{ data.has_key ? '已启用' : '未启用' }}
            </Badge>
          </div>
          <div class="flex items-center gap-2">
            <button v-if="data.has_key" class="btn btn-ghost text-red-500" :disabled="busy" @click="changeKey(false)">撤销密钥</button>
            <button class="btn" :class="data.has_key ? 'btn-secondary' : 'btn-primary'" :disabled="busy" @click="changeKey(true)">
              <Icon name="key" size="sm" />{{ data.has_key ? '重置 API Key' : '生成 API Key' }}
            </button>
          </div>
        </div>
        <div class="card-body space-y-4">
          <div class="flex items-center gap-3">
            <Badge tone="success">POST</Badge>
            <code class="break-all text-sm">{{ endpoint }}</code>
            <button class="btn btn-ghost btn-icon shrink-0" title="复制接口地址" aria-label="复制接口地址" @click="copy(endpoint)">
              <Icon name="copy" size="sm" />
            </button>
          </div>
          <div class="overflow-hidden rounded-xl bg-gray-900 text-gray-100 dark:bg-dark-950">
            <div class="flex items-center justify-between border-b border-white/10 px-4 py-2 text-xs text-gray-300">
              <span class="flex items-center gap-2"><Icon name="terminal" size="sm" />cURL 调用示例</span>
              <button class="flex items-center gap-1.5 py-1 hover:text-white" @click="copy(example)">
                <Icon name="copy" size="sm" />复制示例
              </button>
            </div>
            <pre class="overflow-x-auto p-4 text-sm leading-6">{{ example }}</pre>
          </div>
          <p class="text-sm text-gray-500 dark:text-dark-400">
            将 UPLOAD_API_KEY 设为上传密钥，替换文件路径。每次通过 file 字段提交一个文件，成功后从 JSON 的 <code class="code">url</code> 字段获取链接。
          </p>
        </div>
      </section>

      <section class="card">
        <div class="card-header flex flex-wrap items-center justify-between gap-4">
          <div>
            <h2 class="text-base font-semibold text-gray-900 dark:text-white">已上传文件 <span class="ml-1 text-sm font-normal text-gray-500">{{ data.total }}</span></h2>
            <div class="mt-1 flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-dark-400">
              <div class="h-1.5 w-20 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
                <div class="h-full rounded-full" :class="percent >= 90 ? 'bg-amber-500' : 'bg-primary-500'" :style="{ width: percent + '%' }" />
              </div>
              {{ bytes(data.used_bytes) }} / {{ bytes(data.settings.quota_mib * mib) }} · 单文件上限 {{ data.settings.max_file_mib }} MiB
            </div>
          </div>
          <div class="flex items-center gap-2">
            <button class="btn btn-ghost btn-icon" title="刷新文件列表" aria-label="刷新文件列表" :disabled="busy" @click="load(data.page)">
              <Icon name="refresh" size="sm" />
            </button>
            <button class="btn btn-secondary" :disabled="busy" @click="draft = { ...data.settings }">
              <Icon name="cog" size="sm" />存储设置
            </button>
            <input ref="picker" type="file" hidden @change="upload" />
            <button class="btn btn-primary" :disabled="busy" @click="picker?.click()">
              <Icon name="upload" size="sm" />{{ uploading ? '上传中…' : '上传文件' }}
            </button>
          </div>
        </div>
        <p class="flex items-start gap-2 bg-amber-50 px-6 py-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-200">
          <Icon name="link" class="mt-0.5 shrink-0" size="sm" />
          持有链接的任何人都能访问文件。链接在删除文件后失效，重置或撤销密钥不影响已有链接。
        </p>
        <div v-if="data.items.length" class="overflow-x-auto">
          <table class="table">
            <thead>
              <tr><th>文件名</th><th>大小</th><th>上传时间</th><th>操作</th></tr>
            </thead>
            <tbody>
              <tr v-for="file in data.items" :key="file.id">
                <td>
                  <a class="flex w-fit max-w-xs items-center gap-2 text-primary-600 hover:underline dark:text-primary-400" :href="fileURL(file)" target="_blank" rel="noopener noreferrer">
                    <Icon name="document" size="sm" class="shrink-0" />
                    <span class="truncate" :title="file.name">{{ file.name }}</span>
                  </a>
                </td>
                <td>{{ bytes(file.size) }}</td>
                <td>{{ formatTime(file.created_at) }}</td>
                <td>
                  <div class="flex items-center gap-2">
                    <button class="btn btn-ghost btn-sm" @click="copy(fileURL(file))"><Icon name="copy" size="sm" />复制链接</button>
                    <button class="btn btn-ghost btn-icon text-red-500" :disabled="busy" title="删除文件" :aria-label="'删除 ' + file.name" @click="remove(file)">
                      <Icon name="trash" size="sm" />
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <EmptyState v-else icon="upload" title="暂无文件" description="可直接在面板上传，外部调用需先生成 API Key。" />
        <div v-if="data.total > data.page_size" class="card-footer flex items-center justify-end gap-3 text-sm">
          <button class="btn btn-secondary btn-sm" :disabled="busy || data.page === 1" @click="load(data.page - 1)">上一页</button>
          {{ data.page }} / {{ Math.ceil(data.total / data.page_size) }}
          <button class="btn btn-secondary btn-sm" :disabled="busy || data.page * data.page_size >= data.total" @click="load(data.page + 1)">下一页</button>
        </div>
      </section>
    </template>
    <Modal :open="!!secret" title="保存上传 API Key" subtitle="密钥只显示这一次，关闭后无法再次查看。" @close="secret = ''">
      <code class="block select-all break-all rounded-lg bg-gray-100 p-4 dark:bg-dark-900">{{ secret }}</code>
      <template #footer>
        <button class="btn btn-secondary" @click="secret = ''">关闭</button>
        <button class="btn btn-primary" @click="copy(secret)"><Icon name="copy" size="sm" />复制密钥</button>
      </template>
    </Modal>
    <Modal :open="!!draft" title="存储设置" @close="draft = null">
      <form v-if="draft" id="upload-settings" class="space-y-4" @submit.prevent="save">
        <Field v-model="draft.public_url" label="文件访问地址" placeholder="https://files.example.com"
          hint="留空时跟随请求地址。使用独立域名时，请将 /uploads/ 反代到 Guardian。" />
        <div class="grid gap-4 sm:grid-cols-2">
          <Field v-model="draft.max_file_mib" label="单文件上限" type="number" suffix="MiB" :min="1" :max="512" />
          <Field v-model="draft.quota_mib" label="总容量" type="number" suffix="MiB" :min="draft.max_file_mib" :max="1048576" />
        </div>
        <p class="text-sm text-gray-500 dark:text-dark-400">文件保存在本机数据目录中。容量不足时会拒绝新上传，已有文件不会自动删除。</p>
      </form>
      <template #footer>
        <button class="btn btn-secondary" @click="draft = null">取消</button>
        <button type="submit" form="upload-settings" class="btn btn-primary" :disabled="busy">保存设置</button>
      </template>
    </Modal>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AppLayout from '@/components/AppLayout.vue'
import Badge from '@/components/Badge.vue'
import EmptyState from '@/components/EmptyState.vue'
import Field from '@/components/Field.vue'
import Icon from '@/components/Icon.vue'
import Modal from '@/components/Modal.vue'
import { api } from '@/lib/api'
import { formatTime } from '@/lib/format'
import type { UploadedFile, UploadPage, UploadSettings } from '@/lib/types'
import { useUIStore } from '@/stores/ui'

const ui = useUIStore()
const data = ref<UploadPage>()
const draft = ref<UploadSettings | null>(null)
const secret = ref('')
const picker = ref<HTMLInputElement>()
const busy = ref(false)
const uploading = ref(false)
const mib = 1024 ** 2
const endpoint = window.location.origin + '/api/upload'
const example = `curl "${endpoint}" \\
  -H "Authorization: Bearer $UPLOAD_API_KEY" \\
  -F "file=@./example.png"`
const percent = computed(() => data.value
  ? Math.min(100, 100 * data.value.used_bytes / (data.value.settings.quota_mib * mib))
  : 0)

function bytes(value: number) {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let index = 0
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024
    index++
  }
  return `${Number(value.toFixed(2))} ${units[index]}`
}

function fileURL(file: UploadedFile) {
  return `${data.value?.settings.public_url || window.location.origin}/uploads/${file.id}`
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    ui.notify('success', '已复制到剪贴板')
  } catch {
    window.prompt('浏览器无法自动复制，请手动复制', text)
  }
}

async function run(action: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  try {
    await action()
  } catch (err) {
    ui.notify('error', (err as Error).message)
  } finally {
    busy.value = false
  }
}

function load(page: number) {
  return run(async () => {
    data.value = await api.uploads(page)
  })
}

function save() {
  const settings = draft.value
  const current = data.value
  if (!current || !settings) return
  run(async () => {
    current.settings = await api.saveUploadSettings(settings)
    draft.value = null
    ui.notify('success', '存储设置已保存')
  })
}

function changeKey(generate: boolean) {
  const current = data.value
  if (!current) return
  if (current.has_key && !window.confirm(generate
    ? '重置后旧密钥立即失效，需要更新所有调用方。确定重置吗？'
    : '撤销后将关闭外部上传接口。确定撤销吗？')) return
  run(async () => {
    if (generate) {
      secret.value = (await api.generateUploadKey()).api_key
    } else {
      await api.revokeUploadKey()
      ui.notify('success', '已撤销上传密钥')
    }
    current.has_key = generate
  })
}

function upload(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || !data.value) return
  const limit = data.value.settings.max_file_mib
  if (!file.size || file.size > limit * mib) {
    ui.notify('error', file.size ? `文件不能超过 ${limit} MiB` : '不能上传空文件')
    return
  }
  run(async () => {
    uploading.value = true
    try {
      await api.uploadFile(file)
      ui.notify('success', '上传成功，可在列表中复制链接')
      data.value = await api.uploads(1)
    } finally {
      uploading.value = false
    }
  })
}

function remove(file: UploadedFile) {
  if (!window.confirm(`确定删除「${file.name}」吗？删除后原链接将失效，文件无法恢复。`)) return
  run(async () => {
    await api.deleteUpload(file.id)
    ui.notify('success', '文件已删除')
    data.value = await api.uploads(data.value?.page ?? 1)
  })
}

onMounted(() => load(1))
</script>
