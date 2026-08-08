import { useEffect, useState } from 'react'
import './App.css'
import { Library } from './components/Library'
import { TaskList } from './components/TaskList'
import { LoginScreen } from './components/LoginScreen'
import { getAuthStatus, getConfig, logout, setUnauthorizedHandler } from './api'

type Tab = 'library' | 'tasks'

export default function App() {
  const [tab, setTab] = useState<Tab>('library')
  const [toast, setToast] = useState<string | null>(null)
  const [version, setVersion] = useState<string | null>(null)
  const [authEnabled, setAuthEnabled] = useState(false)
  const [authenticated, setAuthenticated] = useState(false)
  const [authChecked, setAuthChecked] = useState(false)

  // Surfaced so "did my fix actually get deployed" is a glance at the
  // header instead of a guessing game from symptoms.
  useEffect(() => {
    getConfig()
      .then((c) => setVersion(c.version))
      .catch(() => { })
  }, [])

  useEffect(() => {
    setUnauthorizedHandler(() => setAuthenticated(false))
    getAuthStatus()
      .then((s) => {
        setAuthEnabled(s.authEnabled)
        setAuthenticated(s.authenticated)
      })
      .catch(() => { })
      .finally(() => setAuthChecked(true))
  }, [])

  function handleOrganizeStarted(count: number) {
    setToast(`Queued ${count} folder${count === 1 ? '' : 's'} for organizing.`)
    setTab('tasks')
    setTimeout(() => setToast(null), 4000)
  }

  async function handleLogout() {
    await logout().catch(() => { })
    setAuthenticated(false)
  }

  if (!authChecked) return null

  if (authEnabled && !authenticated) {
    return <LoginScreen onLoggedIn={() => setAuthenticated(true)} />
  }

  return (
    <div className="app">
      <header className="app-header">
        <div className="app-brand">
          <img src="/favicon.png" alt="" width={52} height={52} />
          <span>Mangarium</span>
          {version && (
            <span className="version-badge" title="Build version - confirm this matches what you expect to be deployed">
              {version}
            </span>
          )}
        </div>
        <nav className="app-nav">
          <button className={`nav-btn ${tab === 'library' ? 'active' : ''}`} onClick={() => setTab('library')}>
            Library
          </button>
          <button className={`nav-btn ${tab === 'tasks' ? 'active' : ''}`} onClick={() => setTab('tasks')}>
            Tasks
          </button>
        </nav>
        {authEnabled && (
          <button className="btn btn-sm btn-ghost" onClick={handleLogout}>
            Log out
          </button>
        )}
      </header>

      {toast && <div className="toast">{toast}</div>}

      <main className="app-main">{tab === 'library' ? <Library onOrganizeStarted={handleOrganizeStarted} /> : <TaskList />}</main>
    </div>
  )
}
