import { useState } from 'react'
import './App.css'
import { Library } from './components/Library'
import { TaskList } from './components/TaskList'

type Tab = 'library' | 'tasks'

export default function App() {
  const [tab, setTab] = useState<Tab>('library')
  const [toast, setToast] = useState<string | null>(null)

  function handleOrganizeStarted(count: number) {
    setToast(`Queued ${count} folder${count === 1 ? '' : 's'} for organizing.`)
    setTab('tasks')
    setTimeout(() => setToast(null), 4000)
  }

  return (
    <div className="app">
      <header className="app-header">
        <div className="app-brand">
          <img src="/favicon.svg" alt="" width={26} height={26} />
          <span>Mangarium</span>
        </div>
        <nav className="app-nav">
          <button className={`nav-btn ${tab === 'library' ? 'active' : ''}`} onClick={() => setTab('library')}>
            Library
          </button>
          <button className={`nav-btn ${tab === 'tasks' ? 'active' : ''}`} onClick={() => setTab('tasks')}>
            Tasks
          </button>
        </nav>
      </header>

      {toast && <div className="toast">{toast}</div>}

      <main className="app-main">{tab === 'library' ? <Library onOrganizeStarted={handleOrganizeStarted} /> : <TaskList />}</main>
    </div>
  )
}
