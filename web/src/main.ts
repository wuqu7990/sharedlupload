import './styles/cottagecore.css'
import { setupShell, simulateQueue } from './lib/shell.ts'

const titles: Record<string, string> = {
  dashboard: '仪表盘',
  library: '媒体库',
  albums: '相册集',
  upload: '上传播种',
  drive: '云盘谷仓',
  settings: '小屋设置',
}

setupShell({ titles, defaultView: 'dashboard' })

const drop = document.getElementById('drop')
const input = document.getElementById('fileInput') as HTMLInputElement | null
const queue = document.getElementById('queue')

if (drop && input && queue) {
  drop.addEventListener('click', (e) => {
    if ((e.target as HTMLElement).closest('button, input')) return
    input.click()
  })
  drop.querySelector('button')?.addEventListener('click', (e) => {
    e.stopPropagation()
    input.click()
  })

  ;['dragover', 'dragenter'].forEach((ev) =>
    drop.addEventListener(ev, (e) => {
      e.preventDefault()
      drop.classList.add('over')
    }),
  )
  ;['dragleave', 'drop'].forEach((ev) =>
    drop.addEventListener(ev, (e) => {
      e.preventDefault()
      drop.classList.remove('over')
    }),
  )
  drop.addEventListener('drop', (e) => {
    const dt = (e as DragEvent).dataTransfer
    if (dt?.files) simulateQueue(queue, dt.files)
  })
  input.addEventListener('change', () => {
    if (input.files) simulateQueue(queue, input.files)
  })
}

// filter chips on library
document.querySelectorAll('#lib-filters .chip').forEach((chip) => {
  chip.addEventListener('click', () => {
    document.querySelectorAll('#lib-filters .chip').forEach((c) => c.classList.remove('on'))
    chip.classList.add('on')
  })
})

console.info('[139media] cottagecore main ready')
