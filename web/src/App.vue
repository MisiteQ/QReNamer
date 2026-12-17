<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { api } from './api.js'

// --- state ---
const health = ref('checking…')
const sources = ref([])  // list of folders or individual files
const recursive = ref(true)
const extFilter = ref('')

// toast notification system
const toast = ref({ show: false, msg: '', type: 'info' })
let toastTimer = null
function showToast(msg, type = 'info') {
  toast.value = { show: true, msg, type }
  if (toastTimer) clearTimeout(toastTimer)
  toastTimer = setTimeout(() => { toast.value.show = false }, 3000)
}

// --- custom confirm dialog ---
const confirmDlg = ref({ show: false, msg: '', resolve: null })
function confirmDlgPromise(msg) {
  return new Promise((resolve) => {
    confirmDlg.value = { show: true, msg, resolve }
  })
}
function confirmOk() {
  confirmDlg.value.show = false
  if (confirmDlg.value.resolve) { confirmDlg.value.resolve(true); confirmDlg.value.resolve = null }
}
function confirmCancel() {
  confirmDlg.value.show = false
  if (confirmDlg.value.resolve) { confirmDlg.value.resolve(false); confirmDlg.value.resolve = null }
}

const rules = reactive([
  { kind: 'case', enabled: true, config: { mode: 'upper' } },
])

const plan = ref([])
const previewing = ref(false)
const executing = ref(false)
const execResult = ref(null)

// presets
const presetNames = ref([])
const presetName = ref('')
const presetMsg = ref('')

// --- rule kind catalog (mirrors Go engine) ---
const KIND_LABELS = {
  insert: '插入',
  remove: '删除',
  replace: '替换',
  regex: '正则替换',
  case: '大小写',
  serialize: '连续编号',
  cleanup: '清理',
  rearrange: '重排',
  strip: '剥离',
  padding: '填充',
  translit: '音译',
  meta: '文件时间',
}

const ruleSummary = (r) => {
  switch (r.kind) {
    case 'insert': return `插入 "${r.config.text || ''}"`
    case 'remove': return `删除 ${r.config.which === 'text' ? `"${r.config.text || ''}"` : r.config.which}`
    case 'replace': return `${r.config.from || ''} → ${r.config.to || ''}`
    case 'regex': return `${r.config.pattern || ''} ⇒ ${r.config.repl || ''}`
    case 'case': return { upper: '转大写', lower: '转小写', title: '标题', sentence: '句首' }[r.config.mode] || '大小写'
    case 'serialize': return `编号 ${r.config.pad || 0} 位`
    case 'cleanup': return '清理字符'
    case 'rearrange': return `按 "${r.config.pattern || '{1} {2}'}"`
    case 'strip': return `剥离${{ digits: '数字', letters: '字母', symbols: '符号', spaces: '空格' }[r.config.class] || ''}`
    case 'padding': return `填充至 ${r.config.width || 0} 位`
    case 'translit': return r.config.mode === 't2s' ? '繁→简' : '简→繁'
    case 'meta': return `插入修改时间${r.config.where === 'end' ? '结尾' : '开头'}`
    default: return r.kind
  }
}

const addRule = (kind) => {
  const presets = {
    case: { mode: 'upper' },
    insert: { text: '', where: 'start' },
    remove: { text: '', which: 'text' },
    replace: { from: '', to: '' },
    regex: { pattern: '', repl: '' },
    serialize: { start: '1', pad: '3', step: '1', where: 'start' },
    cleanup: { stripSpaces: 'true' },
    rearrange: { pattern: '{1} {2}' },
    strip: { class: 'digits' },
    padding: { width: '5', char: '0', side: 'left' },
    translit: { mode: 's2t' },
    meta: { format: 'ymd', where: 'start' },
  }
  rules.push({ kind, enabled: true, showConfig: true, config: { ...(presets[kind] || {}) } })
  schedulePreview()
}

const removeRule = (idx) => {
  rules.splice(idx, 1)
  schedulePreview()
}

// --- preview ---
async function preview() {
  if (!sources.value.length) {
    showToast('请先添加文件夹或文件', 'warn')
    return
  }
  previewing.value = true
  execResult.value = null
  try {
    const payload = {
      paths: sources.value,
      recursive: recursive.value,
      extFilter: extFilter.value,
      rules: rules.map((r, i) => ({
        ...r,
        config: r.kind === 'serialize' ? { ...r.config, __counter: String(i) } : r.config,
      })),
    }
    const data = await api.scan(payload)
    if (data.ok) {
      plan.value = data.plan || []
    } else {
      plan.value = []
      showToast(data.error || '扫描失败', 'error')
    }
  } catch (e) {
    showToast('请求失败: ' + e.message, 'error')
  } finally {
    previewing.value = false
  }
}

// --- execute ---
async function execute() {
  if (!plan.value.length) return
  if (!await confirmDlgPromise(`确认重命名 ${plan.value.length} 个文件？`)) return
  executing.value = true
  try {
    const data = await api.execute(plan.value)
    execResult.value = data
    if (data.ok) {
      const done = data.done?.length || 0
      const failed = data.failed?.length || 0
      showToast(`重命名完成：成功 ${done} 个，失败 ${failed} 个`, 'success')
      // Clear preview so user sees a clean state
      plan.value = []
      // Auto-refresh preview to show new state
      if (sources.value.length) schedulePreview()
    } else {
      showToast('重命名失败：' + (data.error || '未知错误'), 'error')
    }
  } catch (e) {
    showToast('请求失败：' + e.message, 'error')
  } finally {
    executing.value = false
  }
}

const conflictCount = computed(() => plan.value.filter((p) => p.conflict).length)

// --- presets ---
async function loadPresetList() {
  try {
    const data = await api.presets()
    presetNames.value = data.presets || []
  } catch { /* ignore */ }
}

async function savePreset() {
  const name = prompt('预设名称：', presetName.value)
  if (!name) return
  try {
    await api.presetSave(name, rules)
    presetMsg.value = '已保存'
    presetName.value = name
    await loadPresetList()
  } catch (e) {
    presetMsg.value = '保存失败'
  }
}

async function applyPreset(name) {
  try {
    const data = await api.presetLoad(name)
    if (data.ok && data.rules) {
      rules.splice(0, rules.length, ...data.rules)
      presetName.value = name
      presetMsg.value = '已加载'
    }
  } catch (e) {
    presetMsg.value = '加载失败'
  }
}

async function removePreset(name) {
  if (!await confirmDlgPromise(`删除预设 "${name}"？`)) return
  try {
    await api.presetDelete(name)
    await loadPresetList()
  } catch { /* ignore */ }
}

// --- about modal ---
const aboutOpen = ref(false)

// --- folder browser ---
const browserOpen = ref(false)
const browserPath = ref('')
const browserEntries = ref([])
const browserParent = ref('')
const browserLoading = ref(false)
const allowedFolders = ref([])
const browseError = ref('')

// --- resizable left/right split pane ---
// Left pane (rule chain) width in px. Dragging the divider adjusts it.
// We bind mousemove/mouseup to the document during drag so the divider keeps
// following the cursor even when it moves outside the 6px strip.
const leftPaneWidth = ref(380)
const draggingPane = ref(false)
let bodyRect = null
function startDrag(e) {
  draggingPane.value = true
  e.preventDefault()
  const body = document.querySelector('.body')
  bodyRect = body ? body.getBoundingClientRect() : null
  // Bind to document so the drag doesn't break when the cursor leaves the strip.
  document.addEventListener('mousemove', onDrag)
  document.addEventListener('mouseup', endDrag)
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
}
function onDrag(e) {
  if (!draggingPane.value || !bodyRect) return
  let w = e.clientX - bodyRect.left
  if (w < 240) w = 240
  if (w > 700) w = 700
  leftPaneWidth.value = w
}
function endDrag() {
  if (!draggingPane.value) return
  draggingPane.value = false
  document.removeEventListener('mousemove', onDrag)
  document.removeEventListener('mouseup', endDrag)
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
}

async function openBrowser() {
  browserOpen.value = true
  // Load allowed folders first
  try {
    const data = await api.allowedFolders()
    if (data.ok && data.folders && data.folders.length) {
      allowedFolders.value = data.folders
      const startPath = allowedFolders.value[0]
      await browseDir(startPath)
      return
    }
  } catch { /* ignore */ }
  allowedFolders.value = []
  browserPath.value = ''
  browserEntries.value = []
  browserParent.value = ''
}

async function browseDir(p) {
  browserLoading.value = true
  browseError.value = ''
  try {
    const data = await api.browse(p, true)  // show files too
    if (data.ok) {
      browserPath.value = data.current
      browserEntries.value = data.entries || []
      browserParent.value = data.parent || ''
    } else {
      browserPath.value = p
      browserEntries.value = []
      browserParent.value = ''
      browseError.value = data.error || '无法访问该路径'
    }
  } catch (e) {
    browserPath.value = p
    browserEntries.value = []
    browseError.value = '请求失败：' + e.message
  } finally {
    browserLoading.value = false
  }
}

// Add a folder or single file to the source list
function addSource(p, isFile = false) {
  if (!p) return
  if (!sources.value.includes(p)) {
    sources.value.push(p)
  }
  // Auto-save to quick-access list
  if (!allowedFolders.value.includes(p)) {
    allowedFolders.value.push(p)
    try {
      api.saveAllowedFolders(allowedFolders.value)
    } catch { /* ignore save errors */ }
  }
  browserOpen.value = false
  // Auto-preview after adding
  schedulePreview()
}

// Remove a source from the list
function removeSource(idx) {
  sources.value.splice(idx, 1)
  schedulePreview()
}

// Debounced auto-preview — fires after sources/rules/filters change.
let previewTimer = null
function schedulePreview() {
  if (previewTimer) clearTimeout(previewTimer)
  previewTimer = setTimeout(() => {
    if (sources.value.length) preview()
  }, 400)
}

// --- analyze ---
async function analyze() {
  if (!sources.value.length) {
    showToast('请先添加文件夹或文件', 'warn')
    return
  }
  try {
    const data = await api.analyze(sources.value[0])
    if (data.ok && data.pattern) {
      showToast('猜测的命名模式：' + data.pattern, 'info')
    }
  } catch (e) {
    showToast('分析失败: ' + e.message, 'error')
  }
}

// --- undo ---
async function undo() {
  if (!await confirmDlgPromise('撤销上一次重命名操作？')) return
  try {
    const data = await api.undo()
    if (data.ok) {
      showToast(`已恢复 ${data.reverted?.length || 0} 个文件`, 'success')
      plan.value = []
    } else {
      showToast(data.error || '撤销失败', 'error')
    }
  } catch (e) {
    showToast('撤销失败: ' + e.message, 'error')
  }
}

// --- add rule dialog ---
const dialogOpen = ref(false)
const dialogKind = ref('insert')
const dialogConfig = ref({})

// Grouped categories matching ReNamer Pro's Add Rule dialog
const ruleCats = [
  { name: '常用', rules: [
    { kind: 'insert', label: '插入' },
    { kind: 'remove', label: '删除' },
    { kind: 'replace', label: '替换' },
    { kind: 'case', label: '大小写' },
    { kind: 'serialize', label: '连续编号' },
  ]},
  { name: '高级', rules: [
    { kind: 'regex', label: '正则替换' },
    { kind: 'cleanup', label: '清理' },
    { kind: 'strip', label: '剥离' },
    { kind: 'rearrange', label: '重排' },
    { kind: 'padding', label: '填充' },
  ]},
  { name: '元数据', rules: [
    { kind: 'meta', label: '文件时间' },
    { kind: 'translit', label: '音译转换' },
  ]},
]

function openAddDialog() {
  dialogOpen.value = true
  dialogKind.value = 'insert'
  dialogConfig.value = {}
}

function selectDialogKind(kind) {
  dialogKind.value = kind
  const presets = {
    insert: { text: '', where: 'start', pos: '1', fromRight: 'false', skipExt: 'false' },
    remove: { text: '', which: 'text', count: '1', pos: '1', casesensitive: 'false', skipExt: 'false' },
    replace: { from: '', to: '', casesensitive: 'false', wildcard: 'false', skipExt: 'false' },
    regex: { pattern: '', repl: '', skipExt: 'false' },
    case: { mode: 'upper', skipExt: 'false' },
    serialize: { start: '1', pad: '3', step: '1', where: 'start', sep: '_' },
    cleanup: { stripSpaces: 'true', stripBrackets: 'false', stripDigits: 'false', stripLetters: 'false', stripSymbols: 'false' },
    strip: { class: 'digits' },
    rearrange: { pattern: '{1} {2}', sep: '' },
    padding: { width: '5', char: '0', side: 'left' },
    translit: { mode: 's2t' },
    meta: { format: 'ymd', where: 'start', sep: '_' },
  }
  dialogConfig.value = { ...(presets[kind] || {}) }
}

function confirmAddRule() {
  rules.push({ kind: dialogKind.value, enabled: true, showConfig: true, config: { ...dialogConfig.value } })
  dialogOpen.value = false
}

// move rule up/down
function moveRule(idx, dir) {
  const target = idx + dir
  if (target < 0 || target >= rules.length) return
  const tmp = rules[idx]
  rules.splice(idx, 1)
  rules.splice(target, 0, tmp)
}

onMounted(async () => {
  try {
    const h = await api.health()
    health.value = h.ok ? `已连接 · v${h.version}` : '异常'
  } catch {
    health.value = '未连接'
  }
  // 加载 fnOS 授权的路径
  try {
    const data = await api.allowedFolders()
    if (data.ok && data.folders && data.folders.length) {
      allowedFolders.value = data.folders
    }
  } catch { /* ignore */ }
  await loadPresetList()
})
</script>

<template>
  <div class="layout">
    <header class="topbar">
      <div class="brand">
        <span class="logo">Q</span>
        <div>
          <div class="title">QReNamer</div>
          <div class="subtitle">批量重命名工作台</div>
        </div>
      </div>
      <div class="topbar-right">
        <div class="status">{{ health }}</div>
        <button class="about-btn" @click="aboutOpen = true" title="关于">关于</button>
      </div>
    </header>

    <!-- About modal -->
    <div v-if="aboutOpen" class="modal-overlay" @click.self="aboutOpen = false">
      <div class="about-modal">
        <div class="about-header">
          <span class="logo">Q</span>
          <div>
            <div class="about-title">QReNamer</div>
            <div class="about-subtitle">批量重命名工作台</div>
          </div>
          <button class="about-close" @click="aboutOpen = false">×</button>
        </div>
        <div class="about-body">
          <div class="about-row"><span class="about-label">版本</span><span class="about-value">v0.1.0</span></div>
          <div class="about-row"><span class="about-label">作者</span><span class="about-value">MisiteQ</span></div>
          <div class="about-row"><span class="about-label">平台</span><span class="about-value">飞牛 fnOS</span></div>
          <div class="about-row"><span class="about-label">功能</span><span class="about-value">规则链 · 实时预览 · 冲突检测 · 预设保存</span></div>
          <div class="about-row"><span class="about-label">源码</span><span class="about-value">github.com/MisiteQ</span></div>
          <div class="about-desc">在 NAS 上对文件批量重命名，对标桌面端 renamer 交互。</div>
        </div>
      </div>
    </div>

    <section class="steps">
      <div class="step" :class="{ active: !sources.length }">① 选择文件/文件夹</div>
      <div class="step" :class="{ active: sources.length && !rules.length }">② 添加规则</div>
      <div class="step" :class="{ active: sources.length && rules.length && !plan.length }">③ 预览效果</div>
      <div class="step" :class="{ active: plan.length }">④ 执行重命名</div>
    </section>

    <section class="toolbar">
      <div class="toolbar-group">
        <label class="toolbar-label">① 来源</label>
        <button @click="openBrowser">+ 添加文件夹/文件</button>
      </div>
      <div v-if="sources.length" class="source-list">
        <div v-for="(s, i) in sources" :key="i" class="source-item">
          <span class="source-path">{{ s }}</span>
          <button class="source-remove" @click="removeSource(i)" title="移除">×</button>
        </div>
      </div>
      <div class="toolbar-group">
        <label class="toolbar-label">过滤</label>
        <input v-model="extFilter" placeholder="jpg,png（留空全部）" class="ext-input" title="只处理这些扩展名" @input="schedulePreview" />
        <label class="chk"><input type="checkbox" v-model="recursive" @change="schedulePreview" /> 递归</label>
      </div>
      <div class="toolbar-group">
        <button class="primary" :disabled="previewing || !sources.length" @click="preview">
          {{ previewing ? '预览中…' : '刷新预览' }}
        </button>
        <button class="primary accent" :disabled="executing || !plan.length" @click="execute">
          {{ executing ? '执行中…' : '④ 执行重命名' }}
        </button>
        <button @click="undo" title="撤销上一次操作">撤销</button>
      </div>
      <span v-if="plan.length" class="stat">
        {{ plan.length }} 个文件 · <span :class="{ warn: conflictCount }">{{ conflictCount }} 冲突</span>
      </span>
    </section>

    <main class="body" :style="{ gridTemplateColumns: leftPaneWidth + 'px 6px 1fr' }">
      <!-- rules pane -->
      <aside class="pane rules">
        <div class="pane-head">
          <h2>② 规则链</h2>
          <p class="pane-desc">按顺序执行，上一条的结果是下一条的输入</p>
          <div class="preset-row">
            <button class="mini" @click="savePreset">保存预设</button>
            <button class="mini" @click="analyze">分析文件名</button>
            <span v-if="presetMsg" class="preset-msg">{{ presetMsg }}</span>
          </div>
        </div>

        <div v-if="presetNames.length" class="preset-list">
          <span class="preset-label">预设：</span>
          <button v-for="n in presetNames" :key="n" class="preset-chip" @click="applyPreset(n)">
            {{ n }}
            <span class="del" @click.stop="removePreset(n)">×</span>
          </button>
        </div>

        <button class="primary add-rule-btn" @click="openAddDialog">+ 添加规则</button>

        <div v-if="!rules.length" class="empty-hint">
          <p>还没有规则。点击「+ 添加规则」开始</p>
        </div>

        <div class="rule-table">
          <div v-for="(r, i) in rules" :key="i" class="rule-row" :class="{ off: !r.enabled }">
            <div class="rule-head">
              <span class="rule-num">{{ i + 1 }}</span>
              <label class="rule-toggle">
                <input type="checkbox" v-model="r.enabled" :title="r.enabled ? '点击禁用' : '点击启用'" />
                <span class="toggle-track"></span>
              </label>
              <span class="rule-kind">{{ KIND_LABELS[r.kind] }}</span>
              <span class="rule-summary">{{ ruleSummary(r) }}</span>
              <div class="rule-row-ops">
                <button class="mini" @click="r.showConfig = !r.showConfig" :title="r.showConfig ? '收起配置' : '编辑配置'">⚙</button>
                <button class="mini" :disabled="i === 0" @click="moveRule(i, -1)" title="上移">↑</button>
                <button class="mini" :disabled="i === rules.length - 1" @click="moveRule(i, 1)" title="下移">↓</button>
                <button class="mini danger" @click="removeRule(i)" title="删除">×</button>
              </div>
            </div>
            <div v-if="r.showConfig" class="rule-config">
              <select v-if="r.kind === 'case'" v-model="r.config.mode">
                <option value="upper">转大写 (ABC)</option>
                <option value="lower">转小写 (abc)</option>
                <option value="title">标题式 (Abc Def)</option>
                <option value="sentence">句首大写 (Abc def)</option>
              </select>
              <template v-if="r.kind === 'insert'">
                <input v-model="r.config.text" placeholder="插入文字" />
                <select v-model="r.config.where">
                  <option value="start">开头</option>
                  <option value="end">结尾</option>
                </select>
              </template>
              <template v-if="r.kind === 'replace'">
                <input v-model="r.config.from" placeholder="查找" />
                <input v-model="r.config.to" placeholder="替换为" />
              </template>
              <template v-if="r.kind === 'regex'">
                <input v-model="r.config.pattern" placeholder="正则，如 \d+" />
                <input v-model="r.config.repl" placeholder="替换" />
              </template>
              <template v-if="r.kind === 'serialize'">
                <input v-model="r.config.start" placeholder="起始" type="number" style="width:60px" />
                <input v-model="r.config.pad" placeholder="位数" type="number" style="width:60px" />
              </template>
              <template v-if="r.kind === 'remove'">
                <input v-model="r.config.text" placeholder="删除文字" />
              </template>
              <template v-if="r.kind === 'rearrange'">
                <input v-model="r.config.pattern" placeholder="模板，如 {2} - {1}" />
              </template>
              <template v-if="r.kind === 'strip'">
                <select v-model="r.config.class">
                  <option value="digits">数字</option>
                  <option value="letters">字母</option>
                  <option value="symbols">符号</option>
                  <option value="spaces">空格</option>
                </select>
              </template>
              <template v-if="r.kind === 'padding'">
                <input v-model="r.config.width" placeholder="宽度" type="number" style="width:60px" />
                <input v-model="r.config.char" placeholder="字符" maxlength="1" style="width:40px" />
                <select v-model="r.config.side">
                  <option value="left">左补</option>
                  <option value="right">右补</option>
                </select>
              </template>
              <template v-if="r.kind === 'translit'">
                <select v-model="r.config.mode">
                  <option value="s2t">简→繁</option>
                  <option value="t2s">繁→简</option>
                </select>
              </template>
              <template v-if="r.kind === 'meta'">
                <select v-model="r.config.format">
                  <option value="ymd">年-月-日</option>
                  <option value="ym">年-月</option>
                  <option value="ymd_hm">年月日_时分</option>
                </select>
                <select v-model="r.config.where">
                  <option value="start">开头</option>
                  <option value="end">结尾</option>
                </select>
              </template>
            </div>
          </div>
        </div>
      </aside>

      <!-- draggable divider between rules pane and preview pane -->
      <div
        class="pane-divider"
        :class="{ dragging: draggingPane }"
        @mousedown.prevent="startDrag"
        title="拖拽调整左右面板宽度"
      ></div>

      <!-- files pane -->
      <section class="pane files">
        <h2>③ 文件预览</h2>
        <p v-if="!sources.length" class="hint">先添加文件夹或文件</p>
        <p v-else-if="!rules.length" class="hint">先添加至少一条规则</p>
        <p v-else-if="!plan.length" class="hint">等待预览…</p>

        <table v-if="plan.length" class="file-table">
          <thead>
            <tr><th>原名</th><th>新名（可手动修改）</th><th>状态</th></tr>
          </thead>
          <tbody>
            <tr v-for="(p, i) in plan" :key="i" :class="{ conflict: p.conflict, changed: p.newName !== p.original }">
              <td class="orig">{{ p.original }}</td>
              <td><input v-model="p.newName" class="edit-name" /></td>
              <td class="state">
                <span v-if="p.conflict" class="badge bad">{{ p.reason || '冲突' }}</span>
                <span v-else-if="p.newName === p.original" class="badge">未变更</span>
                <span v-else class="badge ok">将重命名</span>
              </td>
            </tr>
          </tbody>
        </table>

        <div v-if="execResult" class="exec-result">
          ✅ 成功 {{ execResult.done?.length || 0 }} 个
          <span v-if="execResult.failed?.length" class="warn">，失败 {{ execResult.failed.length }} 个</span>
        </div>
      </section>
    </main>

    <!-- add rule modal (aligned with ReNamer Pro layout) -->
    <div v-if="dialogOpen" class="modal-mask" @click.self="dialogOpen = false">
      <div class="modal modal-wide">
        <div class="modal-head">
          <h3>添加规则</h3>
          <button class="mini" @click="dialogOpen = false">×</button>
        </div>
        <div class="add-dialog-body">
          <!-- left: rule category list -->
          <div class="add-cats">
            <div v-for="cat in ruleCats" :key="cat.name" class="add-cat-group">
              <div class="add-cat-title">{{ cat.name }}</div>
              <button
                v-for="rule in cat.rules"
                :key="rule.kind"
                class="add-cat-item"
                :class="{ active: dialogKind === rule.kind }"
                @click="selectDialogKind(rule.kind)"
              >
                {{ rule.label }}
              </button>
            </div>
          </div>
          <!-- right: config panel -->
          <div class="add-config">
            <!-- Insert: 插入 -->
            <template v-if="dialogKind === 'insert'">
              <label>插入文字</label>
              <input v-model="dialogConfig.text" placeholder="如 照片_" />
              <label>插入位置</label>
              <select v-model="dialogConfig.where">
                <option value="start">前缀（开头）</option>
                <option value="end">后缀（结尾）</option>
                <option value="at">指定位置（按字符索引）</option>
              </select>
              <template v-if="dialogConfig.where === 'at'">
                <label>位置索引（从 1 开始）</label>
                <input v-model="dialogConfig.pos" type="number" placeholder="3" />
                <label class="chk"><input type="checkbox" v-model="dialogConfig.fromRight" /> 从右往左数</label>
              </template>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.skipExt" /> 跳过文件扩展名</label>
              <p class="hint-text">例："Vacation" 在 "IMG_123.jpg" 开头插入 → "Vacation_IMG_123.jpg"</p>
            </template>

            <!-- Remove: 删除 -->
            <template v-if="dialogKind === 'remove'">
              <label>删除模式</label>
              <select v-model="dialogConfig.which">
                <option value="text">删除指定文字</option>
                <option value="left">删除开头 N 个字符</option>
                <option value="right">删除结尾 N 个字符</option>
                <option value="chars">删除指定区间的字符</option>
              </select>
              <template v-if="dialogConfig.which === 'text'">
                <label>要删除的文字</label>
                <input v-model="dialogConfig.text" placeholder="如 (副本)" />
                <label class="chk"><input type="checkbox" v-model="dialogConfig.casesensitive" /> 区分大小写</label>
              </template>
              <template v-if="dialogConfig.which === 'left' || dialogConfig.which === 'right'">
                <label>字符数量</label>
                <input v-model="dialogConfig.count" type="number" placeholder="3" />
              </template>
              <template v-if="dialogConfig.which === 'chars'">
                <label>起始位置（从 1 开始）</label>
                <input v-model="dialogConfig.pos" type="number" placeholder="1" />
                <label>删除数量</label>
                <input v-model="dialogConfig.count" type="number" placeholder="5" />
              </template>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.skipExt" /> 跳过文件扩展名</label>
            </template>

            <!-- Replace: 替换 -->
            <template v-if="dialogKind === 'replace'">
              <label>查找</label>
              <input v-model="dialogConfig.from" placeholder="如空格" />
              <label>替换为</label>
              <input v-model="dialogConfig.to" placeholder="如 _" />
              <label class="chk"><input type="checkbox" v-model="dialogConfig.casesensitive" /> 区分大小写</label>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.wildcard" /> 使用通配符（* 任意字符, ? 单字符）</label>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.skipExt" /> 跳过文件扩展名</label>
            </template>

            <!-- Regex: 正则替换 -->
            <template v-if="dialogKind === 'regex'">
              <label>正则表达式</label>
              <input v-model="dialogConfig.pattern" placeholder="如 \d+" />
              <label>替换为</label>
              <input v-model="dialogConfig.repl" placeholder="如 #" />
              <p class="hint-text">支持 $1 $2 等捕获组。例：(\d{4})-(\d{2})-(\d{2}) → $1年$2月$3日</p>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.skipExt" /> 跳过文件扩展名</label>
            </template>

            <!-- Case: 大小写 -->
            <template v-if="dialogKind === 'case'">
              <label>大小写模式</label>
              <select v-model="dialogConfig.mode">
                <option value="upper">转大写 (ABC)</option>
                <option value="lower">转小写 (abc)</option>
                <option value="title">标题式 (Abc Def)</option>
                <option value="sentence">句首大写 (Abc def)</option>
              </select>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.skipExt" /> 跳过文件扩展名</label>
            </template>

            <!-- Serialize: 连续编号 -->
            <template v-if="dialogKind === 'serialize'">
              <div class="form-row">
                <div>
                  <label>起始编号</label>
                  <input v-model="dialogConfig.start" type="number" placeholder="1" />
                </div>
                <div>
                  <label>步长</label>
                  <input v-model="dialogConfig.step" type="number" placeholder="1" />
                </div>
                <div>
                  <label>位数（填充 0）</label>
                  <input v-model="dialogConfig.pad" type="number" placeholder="3" />
                </div>
              </div>
              <label>插入位置</label>
              <select v-model="dialogConfig.where">
                <option value="start">开头</option>
                <option value="end">结尾</option>
              </select>
              <label>分隔符（编号与名称之间）</label>
              <input v-model="dialogConfig.sep" placeholder="如 _，留空无分隔" />
              <p class="hint-text">例：start=1, pad=3, where=start → "001_文件A.jpg"</p>
            </template>

            <!-- Cleanup: 清理 -->
            <template v-if="dialogKind === 'cleanup'">
              <label>清理选项（可多选）</label>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.stripSpaces" /> 去除多余空格（合并为单个）</label>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.stripBrackets" /> 去除括号内容（含括号）</label>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.stripDigits" /> 去除所有数字</label>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.stripLetters" /> 去除所有字母</label>
              <label class="chk"><input type="checkbox" v-model="dialogConfig.stripSymbols" /> 去除符号字符</label>
            </template>

            <!-- Strip: 剥离字符类 -->
            <template v-if="dialogKind === 'strip'">
              <label>剥离类别</label>
              <select v-model="dialogConfig.class">
                <option value="digits">仅保留非数字（删除所有数字 0-9）</option>
                <option value="letters">仅保留非字母（删除 a-z, A-Z）</option>
                <option value="symbols">仅保留非符号（删除标点和符号）</option>
                <option value="spaces">仅保留非空格（删除所有空白）</option>
              </select>
              <p class="hint-text">例：strip digits on "IMG_123.jpg" → "IMG_.jpg"</p>
            </template>

            <!-- Rearrange: 重排 -->
            <template v-if="dialogKind === 'rearrange'">
              <label>分隔符（拆分 token）</label>
              <input v-model="dialogConfig.sep" placeholder="默认空格" />
              <label>排列模板</label>
              <input v-model="dialogConfig.pattern" placeholder="如 {2} - {1}" />
              <p class="hint-text">{1}=第1部分, {2}=第2部分, 以此类推</p>
              <p class="hint-text">例："IMG 123" 用 "{2}_{1}" → "123_IMG"</p>
            </template>

            <!-- Padding: 填充 -->
            <template v-if="dialogKind === 'padding'">
              <div class="form-row">
                <div>
                  <label>目标宽度</label>
                  <input v-model="dialogConfig.width" type="number" placeholder="5" />
                </div>
                <div>
                  <label>填充字符</label>
                  <input v-model="dialogConfig.char" maxlength="1" placeholder="0" />
                </div>
                <div>
                  <label>填充侧</label>
                  <select v-model="dialogConfig.side">
                    <option value="left">左侧补</option>
                    <option value="right">右侧补</option>
                  </select>
                </div>
              </div>
              <p class="hint-text">例：width=5, char=0, left on "42" → "00042"</p>
            </template>

            <!-- Translit: 音译 -->
            <template v-if="dialogKind === 'translit'">
              <label>转换方向</label>
              <select v-model="dialogConfig.mode">
                <option value="s2t">简体 → 繁体</option>
                <option value="t2s">繁体 → 简体</option>
              </select>
            </template>

            <!-- Meta: 文件时间 -->
            <template v-if="dialogKind === 'meta'">
              <label>日期格式</label>
              <select v-model="dialogConfig.format">
                <option value="ymd">年-月-日（2026-12-16）</option>
                <option value="ym">年-月（2026-12）</option>
                <option value="ymd_hm">年月日_时分（20261216_1430）</option>
              </select>
              <label>位置</label>
              <select v-model="dialogConfig.where">
                <option value="start">开头</option>
                <option value="end">结尾</option>
              </select>
              <label>分隔符</label>
              <input v-model="dialogConfig.sep" placeholder="默认 _" />
            </template>
          </div>
        </div>
        <div class="modal-foot">
          <button @click="dialogOpen = false">取消</button>
          <button class="primary" @click="confirmAddRule">确定</button>
        </div>
      </div>
    </div>

    <!-- folder browser modal -->
    <div v-if="browserOpen" class="modal-mask" @click.self="browserOpen = false">
      <div class="modal">
        <div class="modal-head">
          <h3>选择文件夹或文件</h3>
          <button class="mini" @click="browserOpen = false">×</button>
        </div>
        <div class="modal-path">
          <input v-model="browserPath" placeholder="输入路径，如 /vol2/1000/书籍" @keyup.enter="browseDir(browserPath)" />
        </div>

        <!-- quick access: allowed folders -->
        <div v-if="allowedFolders.length" class="modal-quick">
          <div class="modal-quick-title">快速访问（已授权的文件夹）</div>
          <button v-for="f in allowedFolders" :key="f" class="dir-row" @click="browseDir(f)">📁 {{ f }}</button>
        </div>

        <div class="modal-list">
          <div v-if="browserParent" class="dir-row" @click="browseDir(browserParent)">📁 ..</div>
          <div
            v-for="e in browserEntries"
            :key="e.path"
            class="dir-row"
            :class="{ file: !e.dir }"
            @click="e.dir ? browseDir(e.path) : addSource(e.path)"
          >
            <span class="dir-icon">{{ e.dir ? '📁' : '📄' }}</span>
            <span class="dir-name">{{ e.name }}</span>
            <span v-if="!e.dir" class="dir-add-file" title="添加此文件">＋</span>
          </div>
          <p v-if="browseError" class="browse-error">⚠️ {{ browseError }}</p>
          <p v-else-if="!browserEntries.length && !browserLoading" class="hint">
            （该路径下没有内容）
          </p>
        </div>
        <div class="modal-foot">
          <button @click="browserOpen = false">取消</button>
          <button class="primary" @click="addSource(browserPath)">添加当前文件夹</button>
        </div>
      </div>
    </div>

    <!-- toast notification -->
    <transition name="toast-fade">
      <div v-if="toast.show" class="toast" :class="toast.type">
        {{ toast.msg }}
      </div>
    </transition>

    <!-- custom confirm dialog -->
    <transition name="toast-fade">
      <div v-if="confirmDlg.show" class="modal-overlay" @click.self="confirmCancel">
        <div class="modal confirm-modal">
          <div class="confirm-msg">{{ confirmDlg.msg }}</div>
          <div class="confirm-actions">
            <button @click="confirmCancel">取消</button>
            <button class="primary" @click="confirmOk">确定</button>
          </div>
        </div>
      </div>
    </transition>
  </div>
</template>

<style scoped>
.toast {
  position: fixed; top: 20px; left: 50%; transform: translateX(-50%);
  padding: 10px 20px; border-radius: 8px; font-size: 14px;
  color: #fff; z-index: 9999; box-shadow: 0 4px 12px rgba(0,0,0,0.15);
  max-width: 80%; text-align: center;
}
.toast.success { background: var(--blue-deep, #2563eb); }
.toast.error { background: #dc2626; }
.toast.warn { background: var(--orange-deep, #f0a832); color: #1a1a1a; }
.toast.info { background: #374151; }
.toast-fade-enter-active, .toast-fade-leave-active { transition: opacity 0.3s; }
.toast-fade-enter-from, .toast-fade-leave-to { opacity: 0; }

.modal-overlay {
  position: fixed; inset: 0; background: rgba(0,0,0,0.3); z-index: 9998;
  display: grid; place-items: center;
}
.confirm-modal {
  background: var(--bg-panel, #fff); border-radius: 12px; padding: 24px;
  min-width: 320px; max-width: 480px; box-shadow: 0 8px 24px rgba(0,0,0,0.2);
}
.confirm-msg { font-size: 15px; color: var(--text, #1a1a1a); margin-bottom: 20px; line-height: 1.5; }
.confirm-actions { display: flex; gap: 8px; justify-content: flex-end; }
.confirm-actions button { min-width: 80px; }
.layout { display: flex; flex-direction: column; height: 100%; }
.topbar {
  display: flex; align-items: center; justify-content: space-between;
  padding: 12px 20px; border-bottom: 1px solid var(--border); background: var(--bg-panel);
}
.brand { display: flex; align-items: center; gap: 12px; }
.logo {
  width: 36px; height: 36px; border-radius: 8px; background: var(--orange); color: #ffffff;
  display: grid; place-items: center; font-weight: 800; font-size: 20px;
}
.title { font-weight: 700; }
.subtitle { color: var(--text-dim); font-size: 12px; }
.status { color: var(--blue-deep); font-size: 13px; }
.topbar-right { display: flex; align-items: center; gap: 12px; }
.about-btn {
  background: transparent; border: 1px solid var(--border); border-radius: 6px;
  padding: 4px 12px; font-size: 12px; color: var(--text-dim); cursor: pointer;
  transition: all 0.15s;
}
.about-btn:hover { border-color: var(--orange); color: var(--orange); }

.about-modal {
  background: var(--bg-panel, #fff); border-radius: 12px; padding: 0;
  width: 400px; max-width: 90vw; box-shadow: 0 8px 32px rgba(0,0,0,0.25);
  overflow: hidden;
}
.about-header {
  display: flex; align-items: center; gap: 12px; padding: 20px 24px 12px;
  border-bottom: 1px solid var(--border);
}
.about-header .logo { width: 40px; height: 40px; font-size: 22px; }
.about-title { font-weight: 700; font-size: 18px; }
.about-subtitle { color: var(--text-dim); font-size: 12px; margin-top: 2px; }
.about-close {
  margin-left: auto; background: none; border: none; font-size: 22px;
  color: var(--text-dim); cursor: pointer; line-height: 1;
}
.about-close:hover { color: var(--text); }
.about-body { padding: 16px 24px 20px; }
.about-row {
  display: flex; padding: 8px 0; border-bottom: 1px solid var(--border-faint, #eee);
  font-size: 13px;
}
.about-row:last-of-type { border-bottom: none; }
.about-label { color: var(--text-dim); width: 60px; flex-shrink: 0; }
.about-value { color: var(--text); }
.about-desc { margin-top: 14px; font-size: 12px; color: var(--text-dim); line-height: 1.6; }

.steps {
  display: flex; gap: 4px; padding: 8px 16px; background: var(--bg-panel);
  border-bottom: 1px solid var(--border);
}
.step { font-size: 12px; color: var(--text-dim); padding: 4px 12px; border-radius: 6px; }
.step.active { color: var(--blue-deep); background: var(--blue-soft); font-weight: 600; }

.toolbar {
  display: flex; align-items: center; gap: 12px; padding: 12px 16px;
  border-bottom: 1px solid var(--border); background: var(--bg-panel); flex-wrap: wrap;
}
.toolbar-group { display: flex; align-items: center; gap: 8px; }
.toolbar-label { color: var(--text-dim); font-size: 12px; white-space: nowrap; }
.path-input { flex: 1; min-width: 180px; }
.ext-input { width: 140px; font-size: 13px; }
.chk { color: var(--text-dim); font-size: 13px; display: flex; align-items: center; gap: 4px; }
.stat { color: var(--text-dim); font-size: 13px; margin-left: auto; }
.stat .warn { color: var(--danger); }
.primary.accent { background: var(--blue); color: #ffffff; }

.body { display: grid; grid-template-columns: 380px 6px 1fr; gap: 12px; padding: 12px; flex: 1; min-height: 0; }
.pane { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 10px; padding: 14px; overflow: auto; }
.pane-divider {
  cursor: col-resize;
  background: var(--border, #ddd);
  border-radius: 3px;
  transition: background 0.15s;
  justify-self: stretch;
}
.pane-divider:hover, .pane-divider.dragging { background: var(--orange, #e8833a); }
.pane-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 4px; flex-wrap: wrap; }
.pane h2 { font-size: 14px; color: var(--orange-deep); }
.pane-desc { color: var(--text-dim); font-size: 11px; margin: 2px 0 8px; }
.hint { color: var(--text-dim); font-size: 12px; margin: 20px 0; text-align: center; }
.empty-hint { color: var(--text-dim); font-size: 12px; padding: 8px 0; text-align: center; }

/* add rule button */
.add-rule-btn { width: 100%; margin: 10px 0 12px; padding: 10px; font-size: 14px; }

/* rule chain: compact cards */
.rule-table { display: flex; flex-direction: column; gap: 8px; }
.rule-row {
  background: var(--bg-elevated);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 8px 10px;
  transition: border-color 0.15s;
}
.rule-row:hover { border-color: var(--orange); }
.rule-row.off { opacity: 0.55; }
.rule-row.off .rule-head { filter: grayscale(0.6); }
.rule-head { display: flex; align-items: center; gap: 8px; }
.rule-num {
  width: 22px; height: 22px; border-radius: 50%;
  background: var(--orange-soft); color: var(--orange-deep);
  font-size: 12px; font-weight: 700;
  display: grid; place-items: center; flex-shrink: 0;
}
.rule-toggle { position: relative; display: inline-block; width: 32px; height: 18px; flex-shrink: 0; cursor: pointer; }
.rule-toggle input { opacity: 0; width: 0; height: 0; }
.rule-toggle .toggle-track {
  position: absolute; inset: 0; background: var(--border); border-radius: 10px;
  transition: 0.2s;
}
.rule-toggle .toggle-track::before {
  content: ""; position: absolute; width: 14px; height: 14px; left: 2px; top: 2px;
  background: #fff; border-radius: 50%; transition: 0.2s;
}
.rule-toggle input:checked + .toggle-track { background: var(--orange); }
.rule-toggle input:checked + .toggle-track::before { transform: translateX(14px); }
.rule-kind {
  color: var(--orange-deep); font-weight: 600; font-size: 13px;
  background: var(--orange-soft); padding: 2px 8px; border-radius: 6px;
  white-space: nowrap;
}
.rule-summary { color: var(--text-dim); font-size: 12px; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.rule-row-ops { display: flex; gap: 3px; flex-shrink: 0; }
.rule-row-ops .mini {
  width: 24px; height: 24px; padding: 0; font-size: 12px;
  display: grid; place-items: center; background: var(--bg-panel);
}
.rule-row-ops .mini.danger:hover { color: var(--danger); border-color: var(--danger); }

.rule-config { display: flex; gap: 6px; margin-top: 8px; flex-wrap: wrap; padding-left: 30px; }
.rule-config input { flex: 1; min-width: 100px; font-size: 12px; padding: 4px 8px; }
.rule-config select { font-size: 12px; padding: 4px 8px; }

.preset-row { display: flex; gap: 6px; align-items: center; }
.preset-msg { color: var(--blue-deep); font-size: 12px; }
.preset-list { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; margin-bottom: 10px; }
.preset-label { color: var(--text-dim); font-size: 12px; }
.preset-chip { font-size: 12px; padding: 3px 10px; }
.preset-chip .del { color: var(--danger); margin-left: 4px; cursor: pointer; }
.mini { padding: 0 6px; font-size: 14px; line-height: 1.4; }

.add-section { display: flex; flex-direction: column; gap: 8px; margin-top: 12px; padding-top: 12px; border-top: 1px solid var(--border); }
.add-group { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.add-group-label { color: var(--text-dim); font-size: 11px; min-width: 32px; }
.add-group button { font-size: 12px; padding: 4px 10px; }

.file-table { width: 100%; border-collapse: separate; border-spacing: 0; font-size: 13px; border: 1px solid var(--border); border-radius: 10px; overflow: hidden; }
.file-table th { text-align: left; color: var(--text-dim); font-weight: 600; padding: 10px 12px; border-bottom: 1px solid var(--border); background: var(--bg-elevated); font-size: 12px; text-transform: uppercase; letter-spacing: 0.5px; }
.file-table td { padding: 8px 12px; border-bottom: 1px solid var(--border); }
.file-table tbody tr:last-child td { border-bottom: none; }
.file-table tbody tr:hover { background: var(--orange-soft); }
.file-table tr.changed td.newname { color: var(--blue-deep); font-weight: 500; }
.file-table tr.conflict { background: rgba(229, 83, 75, 0.08); }
.file-table tr.conflict:hover { background: rgba(229, 83, 75, 0.12); }
.orig { color: var(--text-dim); }
.edit-name { width: 100%; font-size: 13px; padding: 4px 8px; border: 1px solid transparent; background: transparent; border-radius: 6px; }
.edit-name:hover { border-color: var(--border); }
.edit-name:focus { border-color: var(--blue); background: var(--bg-panel); }
.badge { font-size: 11px; padding: 3px 10px; border-radius: 12px; background: var(--bg-elevated); color: var(--text-dim); font-weight: 500; }
.badge.ok { color: var(--blue-deep); background: var(--blue-soft); }
.badge.bad { color: var(--danger); background: rgba(229, 83, 75, 0.15); }

.exec-result { margin-top: 10px; font-size: 13px; color: var(--blue-deep); }
.exec-result .warn { color: var(--danger); }

/* folder browser modal */
.modal-mask {
  position: fixed; inset: 0; background: rgba(0, 0, 0, 0.6);
  display: grid; place-items: center; z-index: 100;
}
.modal {
  width: 520px; max-width: 90vw; max-height: 80vh;
  background: var(--bg-panel); border: 1px solid var(--border);
  border-radius: 12px; display: flex; flex-direction: column; overflow: hidden;
}
.modal-head {
  display: flex; align-items: center; justify-content: space-between;
  padding: 12px 16px; border-bottom: 1px solid var(--border);
}
.modal-head h3 { font-size: 15px; color: var(--orange-deep); }
.modal-path {
  padding: 8px 16px; font-size: 12px; color: var(--text-dim);
  border-bottom: 1px solid var(--border); font-family: monospace;
}
.modal-path input { width: 100%; font-size: 13px; padding: 6px 10px; font-family: monospace; }
.modal-quick { padding: 8px 14px; background: var(--orange-soft); border-bottom: 1px solid var(--border); }
.modal-quick-title { font-size: 11px; color: var(--text-dim); margin-bottom: 6px; }
.modal-quick .dir-row { background: transparent; padding: 4px 0; font-size: 12px; }
.browse-error { color: var(--danger); font-size: 12px; padding: 8px 10px; background: #fef2f2; border-radius: 6px; margin: 4px 0; line-height: 1.5; }
.modal-list { overflow: auto; padding: 8px; flex: 1; }
.dir-row {
  display: flex; align-items: center; width: 100%; text-align: left; font-size: 13px;
  padding: 6px 10px; border: none; background: transparent; cursor: pointer;
}
.dir-row:hover { background: var(--orange-soft); color: var(--orange-deep); }
.dir-row.file { color: var(--text-dim); }
.dir-icon { width: 20px; flex-shrink: 0; }
.dir-name { flex: 1; }
.dir-add-file {
  font-weight: bold; color: var(--blue-deep);
  padding: 0 6px; border-radius: 3px; font-size: 16px;
}
.source-list { display: flex; flex-wrap: wrap; gap: 6px; margin: 6px 0; }
.source-item {
  display: inline-flex; align-items: center; gap: 6px;
  background: var(--orange-soft); color: var(--orange-deep);
  padding: 3px 8px; border-radius: 12px; font-size: 12px;
}
.source-remove {
  border: none; background: transparent; color: inherit;
  cursor: pointer; font-size: 14px; line-height: 1; padding: 0 2px;
}
.source-remove:hover { color: var(--danger); }
.modal-foot {
  display: flex; justify-content: flex-end; gap: 8px;
  padding: 12px 16px; border-top: 1px solid var(--border);
}
.add-folder-row { display: flex; gap: 6px; margin-top: 10px; padding-top: 10px; border-top: 1px solid var(--border); }
.add-folder-row input { flex: 1; font-size: 13px; padding: 4px 8px; }

/* add rule modal (ReNamer Pro style) */
.modal-wide { width: 560px; max-width: 90vw; }
.add-dialog-body { display: flex; gap: 0; min-height: 240px; }
.add-cats { width: 160px; border-right: 1px solid var(--border); padding: 12px; overflow-y: auto; }
.add-cat-group { margin-bottom: 14px; }
.add-cat-title { color: var(--text-dim); font-size: 11px; font-weight: 600; margin-bottom: 6px; text-transform: uppercase; }
.add-cat-item { display: block; width: 100%; text-align: left; padding: 5px 10px; font-size: 13px; border: none; background: transparent; color: var(--text); border-radius: 4px; cursor: pointer; margin-bottom: 2px; }
.add-cat-item:hover { background: var(--bg-elevated); }
.add-cat-item.active { background: var(--orange-soft); color: var(--orange-deep); font-weight: 600; }
.add-config { flex: 1; padding: 14px; overflow-y: auto; }
.add-config label { display: block; color: var(--text-dim); font-size: 12px; margin: 10px 0 4px; }
.add-config label:first-child { margin-top: 0; }
.add-config label.chk { display: flex; align-items: center; gap: 6px; margin: 6px 0; color: var(--text); font-size: 13px; }
.add-config label.chk input { width: auto; margin: 0; }
.add-config input, .add-config select { width: 100%; font-size: 13px; padding: 6px 10px; }
.add-config .form-row { display: flex; gap: 8px; }
.add-config .form-row > div { flex: 1; }
.add-config .form-row > div:last-child { flex: 0 0 110px; }
.hint-text { color: var(--text-dim); font-size: 11px; margin: 4px 0 0; line-height: 1.5; }
</style>
