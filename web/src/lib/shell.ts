/** Shared shell: sidebar open/close + single-handler nav */
export type NavItem = { id: string; label: string }

export function setupShell(opts: {
  titles: Record<string, string>
  defaultView?: string
  onView?: (id: string) => void
}) {
  const burger = document.getElementById('burger')
  const sidebar = document.getElementById('sidebar')
  const overlay = document.getElementById('overlay')
  const crumbs = document.getElementById('crumbs')
  const nav = document.querySelector('nav.side-nav')

  if (!burger || !sidebar || !overlay || !nav) {
    console.warn('[shell] missing required nodes')
    return { switchView: () => undefined }
  }

  // clone to drop any double listeners from HMR
  const cleanBurger = burger.cloneNode(true) as HTMLButtonElement
  burger.replaceWith(cleanBurger)
  const cleanOverlay = overlay.cloneNode(true) as HTMLDivElement
  overlay.replaceWith(cleanOverlay)

  const b = document.getElementById('burger')!
  const o = document.getElementById('overlay')!
  const s = document.getElementById('sidebar')!

  const closeMenu = () => {
    s.classList.remove('open')
    b.classList.remove('active')
    o.classList.remove('show')
  }

  const openMenu = () => {
    s.classList.add('open')
    b.classList.add('active')
    o.classList.add('show')
  }

  b.addEventListener('click', () => {
    if (s.classList.contains('open')) closeMenu()
    else openMenu()
  })
  o.addEventListener('click', closeMenu)

  window.addEventListener('resize', () => {
    if (window.matchMedia('(min-width: 901px)').matches) closeMenu()
  })

  const switchView = (id: string) => {
    document.querySelectorAll('.view').forEach((el) => el.classList.remove('show'))
    const panel = document.getElementById(`view-${id}`)
    if (panel) panel.classList.add('show')

    nav.querySelectorAll('button[data-view]').forEach((btn) => {
      btn.classList.toggle('on', (btn as HTMLElement).dataset.view === id)
    })

    if (crumbs) {
      const label = opts.titles[id] ?? id
      crumbs.textContent = `小屋 / ${label}`
    }
    closeMenu()
    window.scrollTo({ top: 0, behavior: 'smooth' })
    opts.onView?.(id)
  }

  nav.querySelectorAll('button[data-view]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const id = (btn as HTMLElement).dataset.view
      if (id) switchView(id)
    })
  })

  // toggles
  document.querySelectorAll('.sw').forEach((el) => {
    el.addEventListener('click', () => el.classList.toggle('on'))
  })

  const start = opts.defaultView ?? 'dashboard'
  switchView(start)
  ;(window as unknown as { __sidebarFixed?: boolean }).__sidebarFixed = true

  return { switchView, closeMenu }
}

export function simulateQueue(
  container: HTMLElement,
  files: FileList | File[],
  emptyHint = '暂无进行中的任务，花圃静悄悄的。',
) {
  const list = Array.from(files)
  if (!list.length) return
  if (container.querySelector('p')) container.innerHTML = ''

  list.forEach((f) => {
    const row = document.createElement('div')
    row.className = 'queue-row'
    row.innerHTML = `
      <div class="top">
        <span class="name">🌿 ${escapeHtml(f.name)}</span>
        <span class="pct">0%</span>
      </div>
      <div class="pbar"><i></i></div>`
    container.appendChild(row)
    const bar = row.querySelector('.pbar i') as HTMLElement
    const pct = row.querySelector('.pct') as HTMLElement
    let p = 0
    const timer = window.setInterval(() => {
      p = Math.min(100, p + Math.random() * 14 + 4)
      bar.style.width = `${p}%`
      pct.textContent = `${Math.floor(p)}%`
      if (p >= 100) {
        window.clearInterval(timer)
        pct.textContent = '已入库 ✿'
        pct.style.color = 'var(--moss-deep)'
      }
    }, 220)
  })

  if (!container.children.length) {
    container.innerHTML = `<p style="font-size:13px;font-style:italic;color:var(--ink-soft)">${emptyHint}</p>`
  }
}

export function escapeHtml(s: string) {
  return s
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
}

export function appendLog(box: HTMLElement, msg: string) {
  const line = document.createElement('div')
  line.className = 'line'
  const ts = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  line.innerHTML = `<span class="ts">${ts}</span>${escapeHtml(msg)}`
  box.prepend(line)
}
