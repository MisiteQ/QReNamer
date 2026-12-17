// Unified API client — mirrors the Go backend exactly.
// Base path auto-detects:
//   - fnOS gateway mode:  /app/qrenamer/api/...
//   - local dev / direct: /api/...
const API_BASE = (() => {
  const path = window.location.pathname
  // fnOS gateway prefix pattern: /app/<appname>/...
  const m = path.match(/^\/app\/[^\/]+/)
  if (m) {
    return m[0] + '/api/'
  }
  // Legacy CGI reverse-proxy pattern: /index.cgi
  const marker = '/index.cgi'
  const pos = path.indexOf(marker)
  if (pos !== -1) {
    const prefix = path.slice(0, pos + marker.length)
    return prefix.endsWith('/') ? prefix : prefix + '/'
  }
  return '/api/'
})()

async function request(endpoint, opts = {}) {
  const res = await fetch(API_BASE + endpoint.replace(/^\//, ''), {
    headers: { 'Content-Type': 'application/json' },
    ...opts,
  })
  if (!res.ok) {
    throw new Error(`${endpoint} ${res.status}`)
  }
  return res.json()
}

export const api = {
  health: () => request('/health'),
  scan: (payload) => request('/scan', { method: 'POST', body: JSON.stringify(payload) }),
  execute: (plan) => request('/execute', { method: 'POST', body: JSON.stringify({ plan }) }),
  presets: () => request('/presets'),
  presetSave: (name, rules) => request('/preset/save', { method: 'POST', body: JSON.stringify({ name, rules }) }),
  presetLoad: (name) => request('/preset/load?name=' + encodeURIComponent(name)),
  presetDelete: (name) => request('/preset/delete?name=' + encodeURIComponent(name), { method: 'POST' }),
  analyze: (path) => request('/analyze', { method: 'POST', body: JSON.stringify({ path }) }),
  browse: (path, showFiles = false) => request('/browse?path=' + encodeURIComponent(path) + '&showFiles=' + showFiles),
  undo: () => request('/undo', { method: 'POST' }),
  allowedFolders: () => request('/allowed-folders'),
  saveAllowedFolders: (folders) => request('/allowed-folders', { method: 'POST', body: JSON.stringify({ folders }) }),
}
