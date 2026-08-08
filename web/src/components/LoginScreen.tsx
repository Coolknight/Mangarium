import { useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, login } from '../api'

interface Props {
  onLoggedIn: () => void
}

/** Full-screen login gate shown when the server has ADMIN_USERNAME and
 * ADMIN_PASSWORD configured and the current session isn't authenticated. */
export function LoginScreen({ onLoggedIn }: Props) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    setSubmitting(true)
    setError(null)
    try {
      await login(username, password)
      onLoggedIn()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : String(err))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="login-screen">
      <form className="dialog card login-dialog" onSubmit={handleSubmit}>
        <div className="app-brand login-brand">
          <img src="/favicon.png" alt="" width={52} height={52} />
          <span>Mangarium</span>
        </div>

        <label className="field">
          Username
          <input
            type="text"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            autoFocus
            autoComplete="username"
          />
        </label>
        <label className="field">
          Password
          <input
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="current-password"
          />
        </label>

        {error && <p className="login-error">{error}</p>}

        <div className="dialog-actions">
          <button type="submit" className="btn btn-primary" disabled={submitting || !username || !password}>
            {submitting ? 'Signing in...' : 'Sign in'}
          </button>
        </div>
      </form>
    </div>
  )
}
