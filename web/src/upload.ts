import './styles/cottagecore.css'
import { setupShell, appendLog, escapeHtml } from './lib/shell.ts'

const titles: Record<string, string> = {
  task: '转存任务',
  list: '分享列举',
  kdocs: '文档抽链',
  wash: '洗码模式',
  history: '任务历史',
  settings: '工具设置',
}

const { switchView } = setupShell({ titles, defaultView: 'task' })

const logBox = document.getElementById('run-log')!
const steps = Array.from(document.querySelectorAll('.stepper .step')) as HTMLElement[]
const resultBox = document.getElementById('task-result')!

function setStep(n: number) {
  steps.forEach((el, i) => {
    el.classList.toggle('on', i === n)
    el.classList.toggle('done', i < n)
  })
}

function sleep(ms: number) {
  return new Promise((r) => setTimeout(r, ms))
}

async function runOfficialSave() {
  const link = (document.getElementById('share-link') as HTMLInputElement).value.trim()
  const dest = (document.getElementById('dest-path') as HTMLInputElement).value.trim() || '/预处理/待整理'
  const post = document.getElementById('opt-post')!.classList.contains('on')
  const delImg = document.getElementById('opt-img')!.classList.contains('on')
  const delArc = document.getElementById('opt-arc')!.classList.contains('on')
  const iso = document.getElementById('opt-iso')!.classList.contains('on')

  if (!link) {
    appendLog(logBox, '请先填写分享链接')
    return
  }

  const btn = document.getElementById('btn-start') as HTMLButtonElement
  btn.disabled = true
  resultBox.innerHTML = ''
  setStep(0)
  appendLog(logBox, `开始官方整夹转存 · dest=${dest}`)
  appendLog(logBox, `链接 · ${link}`)
  await sleep(500)
  setStep(1)
  appendLog(logBox, '调用 createOuterLinkBatchOprTask …')
  await sleep(900)
  appendLog(logBox, '服务端任务已创建，等待可见 …')
  setStep(2)
  await sleep(700)
  if (post) {
    appendLog(
      logBox,
      `后处理 · 删图=${delImg ? '开' : '关'} · 删压缩包=${delArc ? '开' : '关'} · iso→mkv=${iso ? '开' : '关'}`,
    )
    await sleep(600)
    if (delImg) appendLog(logBox, '已清理图片杂项')
    if (delArc) appendLog(logBox, '已清理 zip/rar/7z')
    if (iso) appendLog(logBox, '已将 *.iso 显示为 *.mkv')
  }
  setStep(3)
  appendLog(logBox, '转存完成 ✿（前端模拟，真实执行请接 sharedlupload）')
  resultBox.innerHTML = `
    <div class="card" style="margin-top:14px">
      <h3>本轮收成</h3>
      <table>
        <tr><th>项目</th><th>结果</th></tr>
        <tr><td>模式</td><td>官方整夹转存</td></tr>
        <tr><td>目标目录</td><td>${escapeHtml(dest)}</td></tr>
        <tr><td>后处理</td><td>${post ? '已开启' : '跳过'}</td></tr>
        <tr><td>状态</td><td><span class="badge b-ok">模拟成功</span></td></tr>
      </table>
    </div>`
  btn.disabled = false
}

async function runListOnly() {
  const link = (document.getElementById('list-link') as HTMLInputElement).value.trim()
  const out = document.getElementById('list-out')!
  if (!link) {
    appendLog(logBox, '列举：缺少分享链接')
    return
  }
  appendLog(logBox, `list-only · ${link}`)
  out.innerHTML = `<p style="font-style:italic;color:var(--ink-soft)">正在读取分享目录树…</p>`
  await sleep(700)
  out.innerHTML = `
    <table>
      <tr><th>路径</th><th>类型</th><th>大小</th></tr>
      <tr><td>/剧集/S01E01.mkv</td><td>文件</td><td>1.2GB</td></tr>
      <tr><td>/剧集/S01E02.mkv</td><td>文件</td><td>1.1GB</td></tr>
      <tr><td>/封面/poster.jpg</td><td>图片</td><td>2.4MB</td></tr>
      <tr><td>/字幕/</td><td>文件夹</td><td>-</td></tr>
      <tr><td>/字幕/chs.ass</td><td>文件</td><td>86KB</td></tr>
    </table>
    <p style="margin-top:10px;font-size:13px;font-style:italic;color:var(--ink-soft)">共 5 项（模拟数据，验收用 -list-only）</p>`
  appendLog(logBox, '列举完成 · 5 项')
}

async function runKdocs() {
  const url = (document.getElementById('kdocs-url') as HTMLInputElement).value.trim()
  const out = document.getElementById('kdocs-out')!
  if (!url) {
    appendLog(logBox, '抽链：缺少金山文档链接')
    return
  }
  appendLog(logBox, `kdocs extract · ${url}`)
  out.innerHTML = `<p style="font-style:italic;color:var(--ink-soft)">扫描 OTL 全量 APP._otl_data_ …</p>`
  await sleep(800)
  const links = [
    'https://yun.139.com/shareweb/#/w/i/demoLinkA',
    'https://yun.139.com/shareweb/#/w/i/demoLinkB',
    'https://yun.139.com/shareweb/#/w/i/demoLinkC',
  ]
  out.innerHTML = `
    <div class="field"><label>抽出的分享链（${links.length}）</label>
      <textarea readonly>${links.join('\n')}</textarea>
    </div>
    <button class="btn ghost" type="button" id="btn-use-links">填入转存任务</button>`
  document.getElementById('btn-use-links')?.addEventListener('click', () => {
    ;(document.getElementById('share-link') as HTMLInputElement).value = links[0]
    switchView('task')
    appendLog(logBox, '已将首条链接填入转存任务')
  })
  appendLog(logBox, `抽链完成 · ${links.length} 条`)
}

async function runWash() {
  const link = (document.getElementById('wash-link') as HTMLInputElement).value.trim()
  const dest = (document.getElementById('wash-dest') as HTMLInputElement).value.trim() || '/预处理/待整理'
  const disguise = (document.getElementById('wash-disguise') as HTMLSelectElement).value
  const saveFolder = document.getElementById('opt-folder')!.classList.contains('on')
  if (!link) {
    appendLog(logBox, '洗码：缺少分享链接')
    return
  }
  const btn = document.getElementById('btn-wash') as HTMLButtonElement
  btn.disabled = true
  appendLog(logBox, `洗码模式 · disguise=${disguise} · save-folder=${saveFolder}`)
  appendLog(logBox, '跳过图片/压缩包下载 …')
  await sleep(500)
  appendLog(logBox, '本地下载媒体文件 …')
  await sleep(700)
  appendLog(logBox, `伪装后缀 ${disguise} 后上传至 ${dest}`)
  await sleep(800)
  appendLog(logBox, 'iso 以 mkv 显示名上传 · 完成 ✿（模拟）')
  const box = document.getElementById('wash-result')!
  box.innerHTML = `<span class="badge b-ok">洗码模拟完成</span>
    <p style="margin-top:10px;font-size:13px;font-style:italic;color:var(--ink-soft)">
      真实链路对接 sharedlupload -wash -disguise ${escapeHtml(disguise)}
    </p>`
  btn.disabled = false
}

document.getElementById('btn-start')?.addEventListener('click', () => void runOfficialSave())
document.getElementById('btn-list')?.addEventListener('click', () => void runListOnly())
document.getElementById('btn-kdocs')?.addEventListener('click', () => void runKdocs())
document.getElementById('btn-wash')?.addEventListener('click', () => void runWash())
document.getElementById('btn-clear-log')?.addEventListener('click', () => {
  logBox.innerHTML = ''
  appendLog(logBox, '日志已清空')
})

appendLog(logBox, '上传工具 Web 就绪 · 风格对齐 k3 cottagecore · 当前为前端模拟')
console.info('[139media] upload tool ready')
