'use strict'

// Everything about other servers comes from those servers, so it is shown only
// as text and never as HTML.

const $ = id => document.getElementById(id)
const svgNS = 'http://www.w3.org/2000/svg'
const maxStates = 400
const alternatives = 5

const states = [] // pictures of the network, the last one is now
let shown = -1 // index in states, -1 follows the last one
let events = []
let samples = []
let selected = ''
let view = 'all'
let allMetrics = false
let asTable = false
let wasConnected = false

const names = JSON.parse(localStorage.getItem('sonoryx-names') || '{}')

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag)
  for (const [key, value] of Object.entries(props)) {
    if (key.startsWith('on')) node.addEventListener(key.slice(2), value)
    else if (key in node && key !== 'list') node[key] = value
    else node.setAttribute(key, value)
  }
  node.append(...children)
  return node
}

function svg(tag, attrs = {}, ...children) {
  const node = document.createElementNS(svgNS, tag)
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value)
  node.append(...children)
  return node
}

const short = id => id.slice(0, 6)
const nameOf = id => names[id] || short(id)
const clock = ms => new Date(ms).toLocaleTimeString('ru')
const number = new Intl.NumberFormat('ru', { maximumFractionDigits: 1 })

function age(ms) {
  const minutes = Math.max(0, Math.floor(ms / 60000))
  if (minutes < 1) return 'меньше минуты'
  if (minutes < 60) return `${minutes} мин`
  if (minutes < 1440) return `${Math.floor(minutes / 60)} ч ${minutes % 60} мин`
  return `${Math.floor(minutes / 1440)} д ${Math.floor(minutes % 1440 / 60)} ч`
}

// ---- State ----

const key = (a, b) => a < b ? `${a} ${b}` : `${b} ${a}`

// read turns a picture into a graph.
function read(picture, before) {
  const servers = new Map()
  for (const s of picture.servers) servers.set(s.report.id, { ...s.report, seen: s.seen, lost: !!s.lost })
  const links = new Map()
  for (const server of servers.values()) {
    if (server.lost) continue
    for (const link of server.links || []) {
      const id = key(server.id, link.to)
      let edge = links.get(id)
      if (!edge) links.set(id, edge = { id, a: server.id, b: link.to, weight: link.weight || 1, ping: link.ping, visit: true, near: false, sent: {} })
      if (!link.visit) edge.visit = false
      if (link.near) edge.near = true
      edge.weight = Math.max(edge.weight, link.weight || 1)
      edge.sent[server.id] = { messages: link.messages, frames: link.frames, since: link.since }
    }
  }
  const unknown = new Set()
  for (const edge of links.values()) for (const id of [edge.a, edge.b]) if (!servers.has(id)) unknown.add(id)
  const state = { time: picture.time, self: picture.self, servers, links, unknown, fresh: new Set(), gone: [] }
  const seconds = before ? (state.time - before.time) / 1000 : 0
  for (const edge of links.values()) {
    const old = before && before.links.get(edge.id)
    edge.messages = edge.frames = 0
    for (const [from, now] of Object.entries(edge.sent)) {
      const was = old && old.sent[from]
      if (!was && before) continue
      const same = was && was.since === now.since
      if (!before || seconds <= 0) continue
      edge.messages += (now.messages - (same ? was.messages : 0)) / seconds * 60
      edge.frames += (now.frames - (same ? was.frames : 0)) / seconds * 60
    }
    if (before && !old && !edge.visit) state.fresh.add(edge.id)
  }
  if (before) for (const edge of before.links.values()) if (!links.has(edge.id) && !edge.visit) state.gone.push(edge)
  return state
}

const current = () => states[shown < 0 ? states.length - 1 : shown]

function roots(state) {
  const self = state.servers.get(state.self)
  return ((self && self.trees) || []).map(tree => tree.root)
}

// ---- Paths ----

function neighbours(state, id, banned, cut) {
  const result = []
  for (const edge of state.adjacent.get(id) || []) {
    const next = edge.a === id ? edge.b : edge.a
    if (!banned.has(next) && !cut.has(edge.id)) result.push([next, edge.weight])
  }
  return result
}

function prepare(state) {
  if (state.adjacent) return
  state.adjacent = new Map()
  for (const edge of state.links.values()) {
    if (!edge.near) continue
    for (const id of [edge.a, edge.b]) {
      if (!state.adjacent.has(id)) state.adjacent.set(id, [])
      state.adjacent.get(id).push(edge)
    }
  }
}

function lightest(state, from, to, banned = new Set(), cut = new Set()) {
  const cost = new Map([[from, 0]]), previous = new Map(), open = new Set([from])
  while (open.size) {
    let id = null
    for (const other of open) if (id === null || cost.get(other) < cost.get(id)) id = other
    open.delete(id)
    if (id === to) break
    for (const [next, weight] of neighbours(state, id, banned, cut)) {
      const total = cost.get(id) + weight
      if (!cost.has(next) || total < cost.get(next)) {
        cost.set(next, total)
        previous.set(next, id)
        open.add(next)
      }
    }
  }
  if (!cost.has(to)) return null
  const path = [to]
  while (path[0] !== from) path.unshift(previous.get(path[0]))
  return { path, cost: cost.get(to) }
}

// lightestPaths is Yen's algorithm.
function lightestPaths(state, from, to, count) {
  prepare(state)
  const first = lightest(state, from, to)
  if (!first) return []
  const found = [first], candidates = new Map()
  const price = path => path.slice(1).reduce((sum, id, i) => sum + state.links.get(key(path[i], id)).weight, 0)
  while (found.length < count) {
    const last = found[found.length - 1].path
    for (let i = 0; i < last.length - 1; i++) {
      const start = last.slice(0, i + 1)
      const cut = new Set()
      for (const { path } of found) if (start.every((id, j) => path[j] === id)) cut.add(key(path[i], path[i + 1]))
      const rest = lightest(state, last[i], to, new Set(start.slice(0, -1)), cut)
      if (!rest) continue
      const path = start.concat(rest.path.slice(1))
      candidates.set(path.join(' '), { path, cost: price(path) })
    }
    for (const { path } of found) candidates.delete(path.join(' '))
    if (!candidates.size) break
    const best = [...candidates.values()].sort((a, b) => a.cost - b.cost || a.path.length - b.path.length)[0]
    found.push(best)
  }
  return found
}

// activePath follows the rules that servers follow for a message now: hand it
// to a connected mailbox, else connect to a reachable one, else use the table
// of routes.
function activePath(state, from, to) {
  const hops = []
  let id = from, before = ''
  while (id !== to) {
    const server = state.servers.get(id), target = state.servers.get(to)
    if (!server || server.lost) return { hops, problem: `сервер ${nameOf(id)} не отвечает` }
    const route = (server.routes || []).find(r => r.to === to)
    let next, how
    if ((server.links || []).some(l => l.to === to)) [next, how] = [to, 'link']
    else if (target && !target.lost && (target.addrs || []).length) [next, how] = [to, 'direct']
    else if (route && route.via !== before) [next, how] = [route.via, 'route']
    else return { hops, problem: `${nameOf(id)} пока не знает дороги. Перед отправкой сервер сделает поиск, и маршрут появится` }
    if (next === from || hops.some(h => h.to === next)) return { hops, problem: 'маршрут идёт по кругу; сервер это заметит и начнёт новый поиск' }
    hops.push({ from: id, to: next, how })
    before = id
    id = next
  }
  return { hops }
}

// weakPoints are servers whose loss splits the network (Tarjan).
function weakPoints(state) {
  if (state.weak) return state.weak
  prepare(state)
  const order = new Map(), low = new Map(), weak = new Set()
  for (const start of state.adjacent.keys()) {
    if (order.has(start)) continue
    let children = 0
    order.set(start, order.size)
    low.set(start, order.get(start))
    const stack = [{ id: start, parent: '', next: 0 }]
    while (stack.length) {
      const top = stack[stack.length - 1], edges = state.adjacent.get(top.id) || []
      if (top.next < edges.length) {
        const edge = edges[top.next++], to = edge.a === top.id ? edge.b : edge.a
        if (to === top.parent) continue
        if (order.has(to)) {
          low.set(top.id, Math.min(low.get(top.id), order.get(to)))
          continue
        }
        order.set(to, order.size)
        low.set(to, order.get(to))
        if (top.id === start) children++
        stack.push({ id: to, parent: top.id, next: 0 })
        continue
      }
      stack.pop()
      const above = stack[stack.length - 1]
      if (!above) continue
      low.set(above.id, Math.min(low.get(above.id), low.get(top.id)))
      if (above.id !== start && low.get(top.id) >= order.get(above.id)) weak.add(above.id)
    }
    if (children > 1) weak.add(start)
  }
  return state.weak = weak
}

// ---- Map ----

const places = new Map() // id → {x, y, vx, vy}
let heat = 0
let camera = { x: 0, y: 0, width: 800, height: 560 }
let follow = true // the camera shows everything until the user moves it
let moving = false

function place(state) {
  let added = false
  for (const id of [...state.servers.keys(), ...state.unknown]) {
    if (places.has(id)) continue
    // Next to a neighbour that already has a place.
    let near = null
    for (const edge of state.links.values()) {
      if (edge.a === id && places.has(edge.b)) near = places.get(edge.b)
      if (edge.b === id && places.has(edge.a)) near = places.get(edge.a)
    }
    const angle = places.size * 2.4, distance = near ? 60 : 40 * Math.sqrt(places.size + 1)
    places.set(id, { x: (near ? near.x : 0) + Math.cos(angle) * distance, y: (near ? near.y : 0) + Math.sin(angle) * distance, vx: 0, vy: 0 })
    added = true
  }
  if (added || state.fresh.size || state.gone.length) warm(added ? 1 : 0.3)
}

function warm(value) {
  heat = Math.max(heat, value)
  if (!moving) {
    moving = true
    requestAnimationFrame(step)
  }
}

function step() {
  const state = current()
  const ids = [...state.servers.keys(), ...state.unknown]
  for (let round = 0; round < 3; round++) {
    for (let i = 0; i < ids.length; i++) {
      const a = places.get(ids[i])
      a.vx -= a.x * 0.008 * heat // the map is wider than high
      a.vy -= a.y * 0.02 * heat
      for (let j = i + 1; j < ids.length; j++) {
        const b = places.get(ids[j])
        const dx = a.x - b.x || 0.1, dy = a.y - b.y || 0.1, square = Math.max(dx * dx + dy * dy, 100)
        const push = 9000 * heat / square
        const distance = Math.sqrt(square)
        a.vx += dx / distance * push; a.vy += dy / distance * push
        b.vx -= dx / distance * push; b.vy -= dy / distance * push
      }
    }
    for (const edge of state.links.values()) {
      if (edge.visit) continue
      const a = places.get(edge.a), b = places.get(edge.b)
      const dx = b.x - a.x, dy = b.y - a.y, distance = Math.hypot(dx, dy) || 1
      const pull = (distance - 130) * 0.015 * heat / distance
      a.vx += dx * pull; a.vy += dy * pull
      b.vx -= dx * pull; b.vy -= dy * pull
    }
    for (const id of ids) {
      const p = places.get(id)
      if (p.held) { p.vx = p.vy = 0; continue }
      p.x += p.vx *= 0.6
      p.y += p.vy *= 0.6
    }
  }
  heat *= 0.97
  if (follow) fit(state)
  move()
  if (heat > 0.02) requestAnimationFrame(step)
  else moving = false
}

function fit(state) {
  const all = [...state.servers.keys(), ...state.unknown].map(id => places.get(id))
  if (!all.length) return
  const box = $('graph').getBoundingClientRect()
  const left = Math.min(...all.map(p => p.x)) - 45, right = Math.max(...all.map(p => p.x)) + 45
  const top = Math.min(...all.map(p => p.y)) - 30, bottom = Math.max(...all.map(p => p.y)) + 40
  const scale = Math.max((right - left) / (box.width || 1), (bottom - top) / (box.height || 1), 0.6)
  const width = scale * box.width, height = scale * box.height
  camera = { x: (left + right - width) / 2, y: (top + bottom - height) / 2, width, height }
}

let drawnEdges = [], drawnNodes = []

function move() {
  $('graph').setAttribute('viewBox', `${camera.x} ${camera.y} ${camera.width} ${camera.height}`)
  for (const { node, a, b } of drawnEdges) {
    const from = places.get(a), to = places.get(b)
    if (!from || !to) continue
    node.setAttribute('x1', from.x); node.setAttribute('y1', from.y)
    node.setAttribute('x2', to.x); node.setAttribute('y2', to.y)
  }
  for (const { node, id } of drawnNodes) {
    const p = places.get(id)
    node.setAttribute('transform', `translate(${p.x} ${p.y})`)
  }
}

function describe(edge) {
  let text = `${nameOf(edge.a)} – ${nameOf(edge.b)}\nВес ${edge.weight}, ping ${number.format(edge.ping / 1000)} мс`
  text += `\nСообщений в минуту: ${number.format(edge.messages)}\nВсех кадров в минуту: ${number.format(edge.frames)}`
  if (edge.visit) text += '\nВременное соединение для передачи сообщений'
  else if (!edge.near) text += '\nСоединение без места соседа: поиск по нему не идёт'
  return text
}

const legends = {
  all: [['edge', 'Связь'], ['edge new', 'Новая связь'], ['edge gone', 'Пропавшая связь']],
  tree: [['edge on', 'Ветка дерева'], ['edge faint', 'Другая связь']],
  messages: [['edge on', 'По связи сейчас идут сообщения'], ['edge faint', 'Сообщений нет']],
  path: [['edge on', 'Активный путь'], ['edge on direct', 'Прямое подключение к адресату'], ['edge alt', 'Запасной путь'], ['edge faint', 'Другая связь']],
}

let chosenPaths = null // what the path tab shows

function draw() {
  const state = current()
  if (!state) return
  place(state)
  const tree = view.startsWith('tree ') ? view.slice(5) : ''
  const branches = new Set()
  if (tree) {
    for (const server of state.servers.values()) {
      const at = !server.lost && (server.trees || []).find(t => t.root === tree)
      const path = at && at.path || []
      if (path.length > 1) branches.add(key(path[path.length - 2], server.id))
    }
  }
  const edges = svg('g'), nodes = svg('g')
  drawnEdges = []
  drawnNodes = []
  const active = new Set(), spare = new Set()
  if (view === 'path' && chosenPaths) {
    for (const hop of chosenPaths.active.hops) active.add(key(hop.from, hop.to))
    if (chosenPaths.marked) for (let i = 1; i < chosenPaths.marked.length; i++) spare.add(key(chosenPaths.marked[i - 1], chosenPaths.marked[i]))
  }
  const line = (a, b, style, title) => {
    const node = svg('line', { class: style })
    node.append(svg('title', {}, title))
    edges.append(node)
    drawnEdges.push({ node, a, b })
  }
  const later = []
  for (const edge of state.links.values()) {
    if (edge.visit && view !== 'messages') continue
    let style = 'edge'
    if (tree) style += branches.has(edge.id) ? ' on' : ' faint'
    else if (view === 'messages') style += edge.messages > 0 ? ' on' : ' faint'
    else if (view === 'path') style += active.has(edge.id) ? ' on' : spare.has(edge.id) ? ' alt' : ' faint'
    else if (state.fresh.has(edge.id)) style += ' new'
    if (style === 'edge' || style === 'edge faint') line(edge.a, edge.b, style, describe(edge))
    else later.push([edge.a, edge.b, style, describe(edge)])
  }
  if (view === 'all') for (const edge of state.gone) later.push([edge.a, edge.b, 'edge gone', `Связь пропала: ${nameOf(edge.a)} – ${nameOf(edge.b)}`])
  if (view === 'path' && chosenPaths) {
    for (const hop of chosenPaths.active.hops) if (!state.links.has(key(hop.from, hop.to))) later.push([hop.from, hop.to, 'edge on direct', 'Прямое подключение на время передачи'])
  }
  for (const args of later) line(...args)
  const rootIDs = roots(state), many = state.servers.size > 60
  for (const id of [...state.servers.keys(), ...state.unknown]) {
    const server = state.servers.get(id)
    const grey = !server || !(server.addrs || []).length
    const node = svg('g', { class: `node${grey ? ' grey' : ''}${server && server.lost ? ' lost' : ''}`, tabindex: 0, role: 'button', 'aria-label': nameOf(id) })
    node.append(svg('circle', { class: 'hit', r: 16 }))
    if (id === selected) node.append(svg('circle', { class: 'chosen', r: 14 }))
    if (rootIDs.includes(id)) node.append(svg('circle', { class: 'ring', r: 11 }))
    node.append(svg('circle', { class: 'dot', r: 7 }))
    if (server && server.lost) node.append(svg('path', { class: 'cross', d: 'M-3-3 3 3M3-3-3 3' }))
    if (!many || id === selected || rootIDs.includes(id) || names[id]) node.append(svg('text', { y: 25 }, nameOf(id)))
    const about = !server ? 'Не прислал отчёт' : server.lost ? 'Не отвечает' : `${grey ? 'Серый' : 'Белый'}, связей: ${(server.links || []).length}`
    node.append(svg('title', {}, `${nameOf(id)}\n${about}`))
    node.addEventListener('keydown', e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); select(id) } })
    node.addEventListener('pointerdown', e => grab(e, id))
    nodes.append(node)
    drawnNodes.push({ node, id })
  }
  $('graph').replaceChildren(edges, nodes)
  if (follow && !moving) fit(state)
  move()

  const legend = legends[tree ? 'tree' : view].map(([style, text]) => el('span', {}, svg('svg', { width: 26, height: 10 }, svg('line', { class: style, x1: 0, y1: 5, x2: 26, y2: 5 })), text))
  const dot = (cls, ring, text) => {
    const mark = svg('g', { class: `node ${cls}`, transform: 'translate(8 8) scale(.6)' }, svg('circle', { class: 'dot', r: 7 }))
    if (ring) mark.append(svg('circle', { class: 'ring', r: 11 }))
    if (cls === 'lost') mark.append(svg('path', { class: 'cross', d: 'M-3-3 3 3M3-3-3 3' }))
    return el('span', {}, svg('svg', { width: 16, height: 16 }, mark), text)
  }
  $('legend').replaceChildren(...legend, dot('', false, 'Белый'), dot('grey', false, 'Серый или без отчёта'), dot('', true, 'Корень'), dot('lost', false, 'Не отвечает'))
}

// Dragging moves a server or the map; a click without a move selects.
function grab(event, id) {
  event.stopPropagation()
  const graph = $('graph'), from = { x: event.clientX, y: event.clientY }, scale = camera.width / graph.getBoundingClientRect().width
  const start = id ? { ...places.get(id) } : { ...camera }
  let moved = false
  const drag = e => {
    const dx = (e.clientX - from.x) * scale, dy = (e.clientY - from.y) * scale
    if (!moved && Math.hypot(e.clientX - from.x, e.clientY - from.y) < 4) return
    moved = true
    follow = false
    if (id) Object.assign(places.get(id), { x: start.x + dx, y: start.y + dy, held: true })
    else camera = { ...camera, x: start.x - dx, y: start.y - dy }
    move()
  }
  const drop = () => {
    removeEventListener('pointermove', drag)
    removeEventListener('pointerup', drop)
    removeEventListener('pointercancel', drop)
    if (!moved) select(id || '')
  }
  addEventListener('pointermove', drag)
  addEventListener('pointerup', drop)
  addEventListener('pointercancel', drop)
}

function zoom(event) {
  event.preventDefault()
  follow = false
  const box = $('graph').getBoundingClientRect(), factor = event.deltaY > 0 ? 1.15 : 1 / 1.15
  const x = camera.x + (event.clientX - box.left) / box.width * camera.width, y = camera.y + (event.clientY - box.top) / box.height * camera.height
  camera = { x: x - (x - camera.x) * factor, y: y - (y - camera.y) * factor, width: camera.width * factor, height: camera.height * factor }
  move()
}

function select(id) {
  selected = id
  if (id) openTab('servers')
  renderServers()
  draw()
}

// ---- Panels ----

const metricNames = {
  'network.servers': 'Серверов в сети', 'network.grey': 'Серых серверов', 'network.links': 'Связей', 'network.ping_ms': 'Средний ping, мс', 'network.changes': 'Изменений в сети',
  'mail.stored': 'Сообщений в ящиках', 'mail.waiting': 'Ждут отправки', 'mail.sending': 'Отправляются сейчас', 'mail.passing': 'Недавно прошли через серверы',
  'mail.accepted': 'Принято от людей', 'mail.received': 'Получено людьми', 'mail.passed': 'Передано за других', 'mail.sender_told_stored': 'Стали «Отправлено»', 'mail.sender_told_failed': 'Не доставлены',
  'delivery.stored': 'Копий сохранено в ящиках', 'delivery.no_route': 'Не нашлось дороги', 'delivery.not_here': 'Адресат переехал', 'delivery.full': 'Ящик полон', 'delivery.rate': 'Остановлено лимитом', 'delivery.invalid': 'Отклонено ящиком', 'delivery.ms': 'Время на отправку копий, мс',
  'search.trees': 'Поисков по дереву', 'search.circles': 'Поисков кругом', 'search.found': 'Успешных поисков', 'search.failed': 'Неудачных поисков', 'search.running': 'Поисков сейчас',
  'trees.parent_changed': 'Смен родителя в деревьях', 'links.opened': 'Открыто соединений', 'links.closed': 'Закрыто соединений', 'links.all': 'Соединений у серверов', 'links.neighbours': 'Мест соседей занято',
  'known.servers': 'Известных серверов', 'known.users': 'Адресов людей в памяти', 'known.routes': 'Маршрутов в памяти', 'known.missing': 'Ненайденных ключей в памяти',
  'servers.banned': 'Серверов в бане', 'servers.punished': 'Выдано банов', 'servers.unreachable': 'Недоступных напрямую', 'blocked.all': 'Заблокировано владельцами',
  'users.attached': 'Прикреплённых людей', 'users.mailboxes': 'Открытых ящиков', 'users.online': 'Людей на связи',
  'process.goroutines': 'Горутин', 'process.heap_bytes': 'Память, МБ',
}
const important = ['network.servers', 'network.links', 'network.changes', 'network.ping_ms', 'mail.accepted', 'delivery.stored', 'delivery.no_route', 'mail.waiting', 'search.trees', 'search.circles', 'search.failed', 'trees.parent_changed']
const perMinute = new Set() // metrics that are rates

function metricTitle(name) {
  const [, side, kind] = name.match(/^(?:users\.)?(sent|received)\.(.+)$/) || []
  const title = metricNames[name] || (kind ? `${side === 'sent' ? 'Отправлено' : 'Получено'}${name.startsWith('users.') ? ' людям' : ''}: ${kind}` : name)
  return perMinute.has(name) ? title + ', в минуту' : title
}

const metricValue = (name, value) => number.format(name.endsWith('_bytes') ? value / 1048576 : value)

function tile(value, label) {
  return el('div', { className: 'tile' }, el('b', {}, value), el('span', {}, label))
}

function renderTiles() {
  const state = current(), alive = [...state.servers.values()].filter(s => !s.lost)
  let sample = samples[samples.length - 1]
  for (const s of samples) if (s.time <= state.time) sample = s
  const values = sample ? sample.values : {}
  const weak = weakPoints(state)
  const recent = events.filter(e => e.time <= state.time && e.time > state.time - 300000).length
  $('tiles').replaceChildren(
    tile(number.format(alive.length), `серверов, серых: ${alive.filter(s => !(s.addrs || []).length).length}`),
    tile(number.format(values['network.links'] || 0), 'связей между ними'),
    tile(number.format(values['delivery.stored'] || 0), 'копий сообщений сохранено в минуту'),
    tile(number.format(values['mail.waiting'] || 0), 'сообщений ждут отправки'),
    tile(number.format(weak.size), 'серверов, без которых сеть распадётся'),
    tile(number.format(recent), 'изменений за 5 минут'),
  )
}

const link = id => el('button', { type: 'button', className: 'plain', onclick: () => select(id) }, nameOf(id))

function table(head, rows) {
  const cells = (row, tag) => row.map((cell, i) => el(tag, { className: i && typeof cell === 'string' && /^[\d\s,.–<-]+$/.test(cell) ? 'n' : '' }, cell))
  return el('table', {}, el('thead', {}, el('tr', {}, ...cells(head, 'th'))), el('tbody', {}, ...rows.map(row => el('tr', {}, ...cells(row, 'td')))))
}

function renderServers() {
  const state = current(), box = $('servers')
  if (box.contains(document.activeElement) && document.activeElement.tagName === 'INPUT') return // a name is being typed
  const server = state.servers.get(selected), scroll = box.scrollTop
  if (!selected) {
    const rows = [...state.servers.values()].sort((a, b) => nameOf(a.id).localeCompare(nameOf(b.id)))
    const weak = weakPoints(state)
    box.replaceChildren(table(['Сервер', 'Вид', 'Связей', 'Работает'], rows.map(s => [
      link(s.id),
      s.lost ? '✕ не отвечает' : ((s.addrs || []).length ? 'белый' : 'серый') + (weak.has(s.id) ? ', узкое место' : ''),
      String((s.links || []).length), s.lost ? '–' : age(state.time - s.started),
    ])))
    box.scrollTop = scroll
    return
  }
  const rename = el('input', { value: names[selected] || '', placeholder: 'Своё имя сервера', maxLength: 30, 'aria-label': 'Своё имя сервера' })
  rename.addEventListener('change', () => {
    if (rename.value.trim()) names[selected] = rename.value.trim()
    else delete names[selected]
    localStorage.setItem('sonoryx-names', JSON.stringify(names))
    rename.blur()
    render()
  })
  const parts = [el('button', { type: 'button', onclick: () => select('') }, '← Все серверы'), el('h3', {}, nameOf(selected)), rename, el('p', { className: 'id' }, selected)]
  if (!server) parts.push(el('p', {}, 'Этот сервер не прислал отчёт: у него старая версия или другой список корней.'))
  else {
    const rows = [['Состояние', server.lost ? `✕ Не отвечает, последний отчёт в ${clock(server.seen)}` : 'Работает'],
      ['Адрес', (server.addrs || []).join(', ') || 'Внешний адрес пока не подтверждён другим сервером'], ['Роли', (server.roles || []).join(', ')],
      ['Версия', server.version || '–'], ['Запущен', new Date(server.started).toLocaleString('ru')]]
    if (server.cut) rows.push(['Отчёт', 'Неполный: не все связи и маршруты поместились'])
    parts.push(table(['', ''], rows))
    parts.push(el('div', { className: 'switch' }, ...[['from', 'Путь отсюда'], ['to', 'Путь сюда']].map(([field, text]) => el('button', { type: 'button', onclick: () => { $(field).value = selected; openTab('path') } }, text))))
    parts.push(el('h3', {}, 'Связи'), table(['С кем', 'Вес', 'Ping, мс', 'Сообщений'], (server.links || []).map(l => [link(l.to), String(l.weight || '–'), l.weight ? (l.ping < 50 ? '<0,1' : number.format(l.ping / 1000)) : '–', number.format(l.messages)])))
    parts.push(el('h3', {}, 'Место в деревьях'), table(['Корень', 'Родитель', 'Вес пути', 'Шагов'], (server.trees || []).map(t => {
      const path = t.path || []
      return [link(t.root), path.length > 1 ? link(path[path.length - 2]) : t.root === server.id ? 'сам корень' : 'нет пути', String(t.cost), path.length ? String(path.length - 1) : '–']
    })))
    if ((server.routes || []).length) parts.push(el('h3', {}, 'Таблица маршрутов'), table(['Куда', 'Через кого'], server.routes.map(r => [link(r.to), link(r.via)])))
    parts.push(el('h3', {}, 'Все показатели'), table(['Показатель', 'Значение'], [...Object.entries(server.now || {}), ...Object.entries(server.total || {})].map(([name, value]) => [(metricNames[name] || name), metricValue(name, value)])))
  }
  box.replaceChildren(...parts)
  box.scrollTop = scroll
}

let mark = 0 // which spare path is on the map

function renderPath() {
  const state = current()
  const ids = [...state.servers.keys()].sort((a, b) => nameOf(a).localeCompare(nameOf(b)))
  for (const [field, fallback] of [['from', 0], ['to', 1]]) {
    const list = $(field), value = list.value
    if (document.activeElement === list) continue
    list.replaceChildren(...ids.map(id => el('option', { value: id }, nameOf(id))))
    list.value = ids.includes(value) ? value : ids[fallback] || ids[0] || ''
  }
  const from = $('from').value, to = $('to').value
  if (!from || !to || from === to) {
    chosenPaths = null
    $('paths').replaceChildren(el('p', { className: 'muted' }, 'Выберите два разных сервера.'))
    return
  }
  const active = activePath(state, from, to), all = lightestPaths(state, from, to, alternatives)
  mark = Math.min(mark, Math.max(all.length - 1, 0))
  chosenPaths = { active, marked: all[mark] && all[mark].path }
  const parts = [el('h3', {}, 'Активный путь: как сообщение пойдёт сейчас')]
  const how = { link: 'по постоянной связи', direct: 'прямым подключением', route: 'по таблице маршрутов' }
  if (active.hops.length) parts.push(el('div', {}, nameOf(from), ...active.hops.map(h => ` → ${nameOf(h.to)} (${how[h.how]})`)))
  if (active.problem) parts.push(el('p', { className: 'muted' }, `Дальше: ${active.problem}.`))
  parts.push(el('h3', {}, `Возможные пути через соседей, самые лёгкие`))
  if (!all.length) parts.push(el('p', {}, 'Пути нет: серверы в разных частях сети.'))
  all.forEach(({ path, cost }, i) => parts.push(el('div', { className: 'route' },
    el('button', { type: 'button', 'aria-pressed': String(i === mark), onclick: () => { mark = i; view = 'path'; render() } }, `Вес ${cost}, шагов ${path.length - 1}`),
    el('div', {}, path.map(nameOf).join(' → ')))))
  if (all.length === alternatives) parts.push(el('p', { className: 'muted' }, 'Показаны пять самых лёгких путей, могут быть и другие.'))
  $('paths').replaceChildren(...parts)
}

function eventText(e) {
  const server = () => link(e.server), other = () => link(e.other)
  switch (e.kind) {
    case 'server_new': return ['Новый сервер ', server()]
    case 'server_back': return ['Вернулся ', server()]
    case 'server_lost': return ['✕ Не отвечает ', server()]
    case 'server_restarted': return ['Перезапустился ', server()]
    case 'server_white': return ['Стал белым ', server()]
    case 'server_grey': return ['Стал серым ', server()]
    case 'link_new': return ['Новая связь ', server(), ' – ', other()]
    case 'link_lost': return ['✕ Пропала связь ', server(), ' – ', other()]
    case 'parent_changed': return ['Дерево ', link(e.root), ': ', server(), ...(e.other ? [' теперь идёт через ', other()] : [' потерял путь к корню']), ...(e.before ? [', раньше через ', link(e.before)] : [])]
  }
  return [e.kind, ' ', server()]
}

function renderEvents() {
  const state = current(), box = $('events')
  const list = events.filter(e => e.time <= state.time).slice(-300).reverse()
  const scroll = box.scrollTop
  box.replaceChildren(...(list.length ? list.map(e => el('div', { className: 'event' }, el('time', {}, clock(e.time)), el('div', {}, ...eventText(e)))) : [el('p', { className: 'muted' }, 'Пока сеть не менялась.')]))
  box.scrollTop = scroll
}

function renderMetrics() {
  const found = new Set()
  for (const s of samples) for (const name of Object.keys(s.values)) found.add(name)
  for (const s of current().servers.values()) for (const name of Object.keys(s.total || {})) perMinute.add(name)
  const query = $('search').value.trim().toLowerCase()
  let list = [...found].sort((a, b) => (important.indexOf(a) + 1 || 99) - (important.indexOf(b) + 1 || 99) || a.localeCompare(b))
  const total = list.length
  if (query) list = list.filter(name => (name + ' ' + metricTitle(name)).toLowerCase().includes(query))
  else if (!allMetrics) list = list.filter(name => important.includes(name))
  $('more').textContent = allMetrics ? 'Только главные' : `Все метрики (${total})`
  const lastValues = samples.length ? samples[samples.length - 1].values : {}
  const box = $('charts')
  box.className = asTable ? '' : 'grid'
  if (!list.length) return box.replaceChildren(el('p', { className: 'muted' }, 'Таких метрик нет.'))
  if (asTable) {
    box.replaceChildren(table(['Метрика', 'Имя в коде', 'Сейчас', 'Наименьшее', 'Наибольшее'], list.map(name => {
      const values = samples.map(s => s.values[name] || 0)
      return [metricTitle(name), name, metricValue(name, lastValues[name] || 0), metricValue(name, Math.min(...values)), metricValue(name, Math.max(...values))]
    })))
    return
  }
  box.replaceChildren(...list.map(name => chart(name, lastValues[name] || 0)))
}

function chart(name, now) {
  const values = samples.map(s => s.values[name] || 0), top = Math.max(...values, 1e-9), start = samples[0].time
  const span = Math.max(samples[samples.length - 1].time - start, 1)
  const x = i => (samples[i].time - start) / span * 200, y = v => 46 - v / top * 42
  const plot = svg('svg', { viewBox: '0 0 200 48', preserveAspectRatio: 'none', 'aria-hidden': 'true' })
  plot.append(svg('path', { d: values.map((v, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)} ${y(v).toFixed(1)}`).join('') + (values.length === 1 ? 'h200' : '') }))
  const cursor = svg('line', { y1: 0, y2: 48, visibility: 'hidden' })
  plot.append(cursor)
  plot.addEventListener('pointermove', e => {
    const box = plot.getBoundingClientRect(), at = (e.clientX - box.left) / box.width * 200
    let best = 0
    for (let i = 1; i < values.length; i++) if (Math.abs(x(i) - at) < Math.abs(x(best) - at)) best = i
    cursor.setAttribute('x1', x(best)); cursor.setAttribute('x2', x(best)); cursor.setAttribute('visibility', 'visible')
    const tip = $('tip')
    tip.textContent = `${clock(samples[best].time)}: ${metricValue(name, values[best])}`
    tip.hidden = false
    tip.style.left = Math.min(e.clientX + 12, innerWidth - 180) + 'px'
    tip.style.top = e.clientY + 14 + 'px'
  })
  plot.addEventListener('pointerleave', () => { $('tip').hidden = true; cursor.setAttribute('visibility', 'hidden') })
  return el('div', { className: 'chart' }, el('div', { className: 'name' }, metricTitle(name)), el('b', {}, metricValue(name, now)), el('span', { className: 'muted' }, `  наибольшее ${metricValue(name, top < 1e-8 ? 0 : top)}`), plot, metricNames[name] ? '' : el('div', { className: 'raw' }, name))
}

function renderViews() {
  const list = [['all', 'Все связи'], ['messages', 'Сообщения'], ...roots(current()).map((root, i) => ['tree ' + root, `Дерево ${i + 1}: ${nameOf(root)}`]), ['path', 'Путь']]
  if (!list.some(([id]) => id === view)) view = 'all'
  $('views').replaceChildren(...list.map(([id, text]) => el('button', { type: 'button', 'aria-pressed': String(id === view), onclick: () => { view = id; if (id === 'path') openTab('path'); render() } }, text)))
}

function openTab(name) {
  for (const button of document.querySelectorAll('[data-tab]')) {
    button.setAttribute('aria-pressed', String(button.dataset.tab === name))
    $(button.dataset.tab).hidden = button.dataset.tab !== name
  }
  if (name === 'path') { view = 'path'; if (states.length) render() }
}

function render() {
  if (!states.length) return
  const state = current(), slider = $('time')
  slider.max = states.length - 1
  slider.value = shown < 0 ? states.length - 1 : shown
  $('moment').textContent = clock(state.time)
  $('live').disabled = shown < 0
  renderViews()
  renderTiles()
  renderServers()
  renderPath()
  renderEvents()
  renderMetrics()
  draw()
}

// ---- Connection ----

function receive(picture) {
  if (!wasConnected) { // the first picture of a connection has all the history
    events = []
    samples = []
    wasConnected = true
  }
  events = events.concat(picture.events || []).slice(-1000)
  samples = samples.concat(picture.samples || []).slice(-720)
  states.push(read(picture, states[states.length - 1]))
  if (states.length > maxStates) {
    states.shift()
    if (shown > 0) shown--
  }
  $('notice').hidden = !picture.limited
  $('notice').textContent = 'Виден только этот сервер. Другие присылают отчёты только корням сети: добавьте ключ этого сервера в -network-root на всех серверах.'
  $('state').textContent = `Обновлено в ${clock(picture.time)}`
  refresh()
}

// New data replaces the buttons on the page. It waits while one is being
// pressed, or the click would be lost, and returns the focus to the same one.
let pressed = false, waiting = false

function refresh() {
  if (pressed) {
    waiting = true
    return
  }
  waiting = false
  const old = document.activeElement, area = old && old.id === '' && old.closest('[id]')
  const same = area && [old.textContent, old.getAttribute('aria-label')].join()
  render()
  if (!area || old.isConnected) return
  for (const node of area.querySelectorAll('button, [tabindex]')) {
    if ([node.textContent, node.getAttribute('aria-label')].join() === same) return node.focus({ preventScroll: true })
  }
}

addEventListener('pointerdown', () => { pressed = true }, true)
for (const type of ['pointerup', 'pointercancel']) {
  addEventListener(type, () => {
    pressed = false
    if (waiting) setTimeout(refresh) // after the click
  }, true)
}

function connect() {
  const source = new EventSource('events')
  source.onmessage = e => receive(JSON.parse(e.data))
  source.onerror = () => {
    wasConnected = false
    $('state').textContent = 'Нет связи с сервером, подключаюсь снова…'
    if (source.readyState === EventSource.CLOSED) setTimeout(connect, 3000)
  }
}

$('time').addEventListener('input', () => {
  const value = Number($('time').value)
  shown = value >= states.length - 1 ? -1 : value
  render()
})
$('live').addEventListener('click', () => { shown = -1; render() })
$('fit').addEventListener('click', () => { follow = true; for (const p of places.values()) p.held = false; warm(0.3) })
$('from').addEventListener('change', () => { $('from').blur(); mark = 0; view = 'path'; render() })
$('to').addEventListener('change', () => { $('to').blur(); mark = 0; view = 'path'; render() })
$('search').addEventListener('input', renderMetrics)
$('more').addEventListener('click', () => { allMetrics = !allMetrics; renderMetrics() })
$('table').addEventListener('click', () => { asTable = !asTable; $('table').setAttribute('aria-pressed', String(asTable)); renderMetrics() })
$('graph').addEventListener('pointerdown', e => grab(e, ''))
$('graph').addEventListener('wheel', zoom, { passive: false })
addEventListener('resize', () => { if (states.length) draw() })
for (const button of document.querySelectorAll('[data-tab]')) button.addEventListener('click', () => { openTab(button.dataset.tab) })
openTab('servers')
connect()
